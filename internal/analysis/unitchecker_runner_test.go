package analysis

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/source"
)

func TestDecodeUnitcheckerDiagnosticsPreservesRangesAndFixes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "sample.go")
	input := []byte(
		"package sample\n\nimport \"fmt\"\n\nfunc bad(format string) {\n\tfmt.Printf(format)\n}\n",
	)
	file, err := source.Load(path, input)
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(input), "format)")
	end := start + len("format")
	payloadDiagnostic := unitcheckerJSONDiagnostic{
		Posn: path + ":6:13",
		End: path + ":6:19",
		Message: "non-constant format string in call to fmt.Printf",
		SuggestedFixes: []unitcheckerJSONSuggestedFix{
			{
				Message: "Insert \"%s\" format string",
				Edits: []unitcheckerJSONEdit{
					{Filename: path, Start: start, End: start, New: "\"%s\", "},
				},
			},
		},
	}
	payload, err := json.Marshal(
		map[string]map[string][]unitcheckerJSONDiagnostic{
			"example.com/sample": {"printf": {payloadDiagnostic}},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	payload = append(payload, payload...)
	diagnostics, err := decodeUnitcheckerDiagnostics(
		payload,
		"printf",
		PackageSourceSet{paths: []string{path}, files: map[string]*source.File{path: file}},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []PackageFactAnalyzerDiagnostic{
		{
			Analyzer: "printf",
			Path: path,
			Range: source.Range{Start: start, End: end},
			Message: "non-constant format string in call to fmt.Printf",
			SuggestedFixes: []PackageFactAnalyzerSuggestedFix{
				{
					Message: "Insert \"%s\" format string",
					Edits: []PackageFactAnalyzerEdit{
						{
							Path: path,
							Range: source.Range{
								Start: start,
								End: start,
							},
							NewText: "\"%s\", ",
						},
					},
				},
			},
		},
	}
	if !reflect.DeepEqual(diagnostics, want) {
		t.Fatalf("diagnostics = %#v, want %#v", diagnostics, want)
	}
}

func TestUnitcheckerPositionRejectsColumnsBeyondPhysicalLine(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "sample.go")
	input := []byte("package sample\nfunc run() {}\n")
	file, err := source.Load(path, input)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = unitcheckerPosition(
		path + ":1:16",
		PackageSourceSet{paths: []string{path}, files: map[string]*source.File{path: file}},
		nil,
	)
	if err == nil || !strings.Contains(err.Error(), "position column is outside") {
		t.Fatalf("unitcheckerPosition() error = %v", err)
	}
}

func TestDecodeUnitcheckerDiagnosticsRejectsMalformedJSON(t *testing.T) {
	t.Parallel()

	_, err := decodeUnitcheckerDiagnostics([]byte("{"), "printf", PackageSourceSet{})
	if err == nil || !strings.Contains(err.Error(), "decode external printf diagnostics") {
		t.Fatalf("decodeUnitcheckerDiagnostics() error = %v", err)
	}
}

func TestBoundedCommandBufferRejectsOversizedOutput(t *testing.T) {
	t.Parallel()

	buffer := &boundedCommandBuffer{limit: 3}
	written, err := buffer.Write([]byte("four"))
	if written != 3 || err == nil || buffer.String() != "fou" {
		t.Fatalf("bounded write = %d, %v, %q", written, err, buffer.String())
	}
}

func TestUnitcheckerFactAnalyzerRunnerUsesBoundedExactGoInvocation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}

	// The root is reached through a symlink on every platform, so the PWD
	// check below fails if the run inherits the caller's directory.
	root := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(t.TempDir(), root); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	input := []byte("package sample\nfunc run() {}\n")
	file, err := source.Load(path, input)
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(input), "run")
	argumentsPath := filepath.Join(root, "arguments")
	environmentPath := filepath.Join(root, "environment")
	goBinary := filepath.Join(root, "go")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > \"$GLIPPY_TEST_ARGUMENTS\"\n" +
		"printf '%s\\n' \"$" +
		UnitcheckerModeEnvironment +
		"\" \"$PWD\" > \"$GLIPPY_TEST_ENVIRONMENT\"\n" +
		"printf '{\"example.com/sample\":{\"printf\":[{\"posn\":\"%s:2:6\",\"end\":\"%s:2:9\",\"message\":\"external diagnostic\"}]}}' \"$GLIPPY_TEST_SOURCE\" \"$GLIPPY_TEST_SOURCE\"\n" +
		"exit 1\n"
	if err := os.WriteFile(goBinary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{
			Executable: "/opt//glippy",
			GoBinary: goBinary,
			Parallelism: 2,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	diagnostics, err := runner.RunPackageFactAnalyzer(
		context.Background(),
		PackageFactAnalyzerRequest{
			Identity: UnitcheckerPrintfIdentity,
			Analyzer: "printf",
			LoadOptions: PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				Tests: true,
				BuildTags: []string{"integration"},
				ModuleMode: ModuleReadonly,
				Env: append(
					os.Environ(),
					"GLIPPY_TEST_ARGUMENTS=" + argumentsPath,
					"GLIPPY_TEST_ENVIRONMENT=" + environmentPath,
					"GLIPPY_TEST_SOURCE=" + path,
				),
			},
			Sources: PackageSourceSet{
				paths: []string{path},
				files: map[string]*source.File{path: file},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(diagnostics) != 1 ||
		diagnostics[0].Range != (source.Range{Start: start, End: start + 3}) {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	arguments, err := os.ReadFile(argumentsPath)
	if err != nil {
		t.Fatal(err)
	}
	wantArguments := "vet\n-json\n-p=2\n-vettool=/opt/glippy\n-trimpath=false\n-mod=readonly\n-tags=integration\n./...\n"
	if string(arguments) != wantArguments {
		t.Fatalf("arguments = %q, want %q", arguments, wantArguments)
	}
	environment, err := os.ReadFile(environmentPath)
	if err != nil {
		t.Fatal(err)
	}
	// PWD names the load directory, as go/packages sets it.
	if string(environment) != UnitcheckerPrintfIdentity + "\n" + root + "\n" {
		t.Fatalf("unitchecker environment = %q", environment)
	}
}

func TestUnitcheckerFactAnalyzerRunnerTranslatesFileQueryForGoVet(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}

	root := t.TempDir()
	argumentsPath := filepath.Join(root, "arguments")
	goBinary := filepath.Join(root, "go")
	if err := os.WriteFile(
		goBinary,
		[]byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$GLIPPY_TEST_ARGUMENTS\"\n"),
		0o700,
	);
		err != nil {
		t.Fatal(err)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{Executable: "/opt/glippy", GoBinary: goBinary},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = runner.RunPackageFactAnalyzer(
		context.Background(),
		PackageFactAnalyzerRequest{
			Identity: UnitcheckerPrintfIdentity,
			Analyzer: "printf",
			LoadOptions: PackageLoadOptions{
				Dir: root,
				Patterns: []string{
					"file=" + filepath.Join(root, "source.go"),
					"file=" + filepath.Join(root, "nested", "source.go"),
					"file=" + filepath.Join(root, "source.go"),
					"./existing",
				},
				Tests: true,
				Env: append(os.Environ(), "GLIPPY_TEST_ARGUMENTS=" + argumentsPath),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	arguments, err := os.ReadFile(argumentsPath)
	if err != nil {
		t.Fatal(err)
	}
	want := "vet\n-json\n-p=2\n-vettool=/opt/glippy\n-trimpath=false\n-mod=readonly\n.\n./existing\n./nested\n"
	if string(arguments) != want {
		t.Fatalf("arguments = %q, want %q", arguments, want)
	}
	_, err = unitcheckerVetPatterns(
		root,
		[]string{"file=" + filepath.Join(filepath.Dir(root), "outside.go")},
	)
	if err == nil || !strings.Contains(err.Error(), "outside package root") {
		t.Fatalf("outside-root file query error = %v", err)
	}
}

func TestUnitcheckerFactAnalyzerRunnerDefersKnownPackageErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}

	root := t.TempDir()
	goBinary := filepath.Join(root, "go")
	if err := os.WriteFile(
		goBinary,
		[]byte("#!/bin/sh\nprintf '%s\\n' 'package failed' >&2\nexit 1\n"),
		0o700,
	);
		err != nil {
		t.Fatal(err)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{Executable: "/opt/glippy", GoBinary: goBinary},
	)
	if err != nil {
		t.Fatal(err)
	}
	diagnostics, err := runner.RunPackageFactAnalyzer(
		context.Background(),
		PackageFactAnalyzerRequest{
			Identity: UnitcheckerPrintfIdentity,
			Analyzer: "printf",
			PackageErrors: true,
			LoadOptions: PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				Tests: true,
			},
		},
	)
	if !errors.Is(err, ErrPackageFactAnalyzerIncomplete) || diagnostics != nil {
		t.Fatalf(
			"known package failure = %#v, %v, want an incomplete run",
			diagnostics,
			err,
		)
	}
}

// TestUnitcheckerFactAnalyzerRunnerReportsPartialVetAsIncomplete covers go
// vet failing one package's test variant after a load with package errors:
// its findings for the other packages leave that package's own files
// unvetted, so the run is incomplete rather than a partial result.
func TestUnitcheckerFactAnalyzerRunnerReportsPartialVetAsIncomplete(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}

	root := t.TempDir()
	path := filepath.Join(root, "sample.go")
	input := []byte("package sample\nfunc run() {}\n")
	file, err := source.Load(path, input)
	if err != nil {
		t.Fatal(err)
	}
	goBinary := filepath.Join(root, "go")
	script := "#!/bin/sh\n" +
		"printf '{\"example.com/sample\":{\"printf\":[{\"posn\":\"%s:2:6\",\"end\":\"%s:2:9\",\"message\":\"external diagnostic\"}]}}' \"$GLIPPY_TEST_SOURCE\" \"$GLIPPY_TEST_SOURCE\"\n" +
		"printf '%s\\n' 'c_test.go: type error' >&2\n" +
		"exit 1\n"
	if err := os.WriteFile(goBinary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{Executable: "/opt/glippy", GoBinary: goBinary},
	)
	if err != nil {
		t.Fatal(err)
	}
	request := PackageFactAnalyzerRequest{
		Identity: UnitcheckerPrintfIdentity,
		Analyzer: "printf",
		PackageErrors: true,
		LoadOptions: PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: true,
			Env: append(os.Environ(), "GLIPPY_TEST_SOURCE=" + path),
		},
		Sources: PackageSourceSet{
			paths: []string{path},
			files: map[string]*source.File{path: file},
		},
	}
	if _, err := runner.RunPackageFactAnalyzer(context.Background(), request);
		!errors.Is(err, ErrPackageFactAnalyzerIncomplete) {
		t.Fatalf("partial vet after package errors = %v, want an incomplete run", err)
	}
	// Without package errors the same output is go vet's answer.
	request.PackageErrors = false
	diagnostics, err := runner.RunPackageFactAnalyzer(context.Background(), request)
	if err != nil || len(diagnostics) != 1 {
		t.Fatalf("vet findings without package errors = %#v, %v", diagnostics, err)
	}
}

func TestUnitcheckerFactAnalyzerRunnerHonorsCancellation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}

	root := t.TempDir()
	goBinary := filepath.Join(root, "go")
	if err := os.WriteFile(goBinary, []byte("#!/bin/sh\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{Executable: "/opt/glippy", GoBinary: goBinary},
	)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100 * time.Millisecond)
	defer cancel()
	_, err = runner.RunPackageFactAnalyzer(
		ctx,
		PackageFactAnalyzerRequest{
			Identity: UnitcheckerPrintfIdentity,
			Analyzer: "printf",
			LoadOptions: PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				Tests: true,
			},
		},
	)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("canceled unitchecker error = %v", err)
	}
}

func TestUnitcheckerFactAnalyzerRunnerRemovesOverlayFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}

	root := t.TempDir()
	argumentsPath := filepath.Join(root, "arguments")
	goBinary := filepath.Join(root, "go")
	if err := os.WriteFile(
		goBinary,
		[]byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >\"$GLIPPY_TEST_ARGUMENTS\"\n"),
		0o700,
	);
		err != nil {
		t.Fatal(err)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{Executable: "/opt/glippy", GoBinary: goBinary},
	)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.go")
	_, err = runner.RunPackageFactAnalyzer(
		context.Background(),
		PackageFactAnalyzerRequest{
			Identity: UnitcheckerPrintfIdentity,
			Analyzer: "printf",
			LoadOptions: PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				Tests: true,
				Overlay: map[string][]byte{path: []byte("package sample\n")},
				Env: append(os.Environ(), "GLIPPY_TEST_ARGUMENTS=" + argumentsPath),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	arguments, err := os.ReadFile(argumentsPath)
	if err != nil {
		t.Fatal(err)
	}
	overlayPath := ""
	for _, argument := range strings.Split(string(arguments), "\n") {
		if strings.HasPrefix(argument, "-overlay=") {
			overlayPath = strings.TrimPrefix(argument, "-overlay=")
			break
		}
	}
	if overlayPath == "" {
		t.Fatalf("unitchecker arguments have no overlay: %q", arguments)
	}
	if _, err := os.Stat(overlayPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unitchecker overlay still exists: %v", err)
	}
}

func TestUnitcheckerFactAnalyzerRunnerExecutesExactPrintfFacts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}

	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(t.TempDir(), "glippy")
	build := exec.Command("go", "build", "-o", executable, "./cmd/glippy")
	build.Dir = filepath.Clean(filepath.Join(workingDirectory, "..", ".."))
	build.Env = append(os.Environ(), "GOWORK=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build Glippy vettool: %v: %s", err, output)
	}
	t.Run(
		"real directory",
		func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			assertExactPrintfFacts(t, executable, root)
		},
	)
	// The root is reached through a symlink, so the go command must not
	// report its real path.
	t.Run(
		"symlinked directory",
		func(t *testing.T) {
			real, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(real, root); err != nil {
				t.Fatal(err)
			}
			assertExactPrintfFacts(t, executable, root)
		},
	)
}

func assertExactPrintfFacts(t *testing.T, executable, root string) {
	t.Helper()
	write := func(path, contents string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "go.mod"), "module example.com/external\n\ngo 1.25\n")
	write(
		filepath.Join(root, "wrapped", "wrapped.go"),
		"package wrapped\n\nimport \"fmt\"\n\nfunc Warnf(format string, arguments ...any) { fmt.Printf(format, arguments...) }\n",
	)
	path := filepath.Join(root, "app", "app.go")
	input := "package app\n\nimport \"example.com/external/wrapped\"\n\nfunc run(format string) {\n\twrapped.Warnf(\"%d\", \"text\")\n\twrapped.Warnf(format)\n}\n"
	write(path, input)
	file, err := source.Load(path, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{Executable: executable},
	)
	if err != nil {
		t.Fatal(err)
	}
	diagnostics, err := runner.RunPackageFactAnalyzer(
		context.Background(),
		PackageFactAnalyzerRequest{
			Identity: UnitcheckerPrintfIdentity,
			Analyzer: "printf",
			LoadOptions: PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./app"},
				Tests: true,
				ModuleMode: ModuleReadonly,
				Env: append(
					os.Environ(),
					"GOWORK=off",
					"GOENV=off",
					"CGO_ENABLED=0",
				),
			},
			Sources: PackageSourceSet{
				paths: []string{path},
				files: map[string]*source.File{path: file},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(diagnostics) != 2 {
		t.Fatalf("printf diagnostics = %#v", diagnostics)
	}
	if got := input[diagnostics[0].Range.Start:diagnostics[0].Range.End]; got != "%d" {
		t.Fatalf("first printf range = %q", got)
	}
	if got := input[diagnostics[1].Range.Start:diagnostics[1].Range.End]; got != "format" {
		t.Fatalf("second printf range = %q", got)
	}
	if len(diagnostics[1].SuggestedFixes) != 1 ||
		diagnostics[1].SuggestedFixes[0].Message != "Insert \"%s\" format string" {
		t.Fatalf("printf suggestion = %#v", diagnostics[1].SuggestedFixes)
	}
}

func TestDecodeUnitcheckerDiagnosticsReportsAnalyzerFailures(t *testing.T) {
	t.Parallel()

	_, err := decodeUnitcheckerDiagnostics(
		[]byte(`{"example.com/p":{"printf":{"error":"analysis failed"}}}`),
		"printf",
		PackageSourceSet{},
	)
	if err == nil || !strings.Contains(err.Error(), "analysis failed") {
		t.Fatalf("decodeUnitcheckerDiagnostics() error = %v", err)
	}
}

func TestUnitcheckerFactAnalyzerRunnerReportsEachCheckoutUnderTrimpath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}

	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(t.TempDir(), "glippy")
	build := exec.Command("go", "build", "-o", executable, "./cmd/glippy")
	build.Dir = filepath.Clean(filepath.Join(workingDirectory, "..", ".."))
	build.Env = append(os.Environ(), "GOWORK=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build Glippy vettool: %v: %s", err, output)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{Executable: executable},
	)
	if err != nil {
		t.Fatal(err)
	}
	// Two checkouts with identical content share one build cache, with
	// -trimpath in GOFLAGS, which drops the package directory from the vet
	// cache key; the second run must still report its own files.
	cache := t.TempDir()
	input := "package app\n\nimport \"fmt\"\n\nfunc run() { fmt.Printf(\"%d\", \"text\") }\n"
	for _, name := range []string{"first", "second"} {
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		root = filepath.Join(root, name)
		path := filepath.Join(root, "app", "app.go")
		for file, contents := range
			map[string]string{
				filepath.Join(
					root,
					"go.mod",
				): "module example.com/trimmed\n\ngo 1.25\n",
				path: input,
			} {
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		file, err := source.Load(path, []byte(input))
		if err != nil {
			t.Fatal(err)
		}
		diagnostics, err := runner.RunPackageFactAnalyzer(
			context.Background(),
			PackageFactAnalyzerRequest{
				Identity: UnitcheckerPrintfIdentity,
				Analyzer: "printf",
				LoadOptions: PackageLoadOptions{
					Dir: root,
					Patterns: []string{"./app"},
					Tests: true,
					ModuleMode: ModuleReadonly,
					Env: append(
						os.Environ(),
						"GOWORK=off",
						"GOENV=off",
						"CGO_ENABLED=0",
						"GOFLAGS=-trimpath",
						"GOCACHE=" + cache,
					),
				},
				Sources: PackageSourceSet{
					paths: []string{path},
					files: map[string]*source.File{path: file},
				},
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		if len(diagnostics) != 1 || diagnostics[0].Path != path {
			t.Fatalf("%s checkout diagnostics = %#v", name, diagnostics)
		}
	}
}

// TestUnitcheckerPrefetchRunsGoVetOncePerRun covers starting go vet ahead
// of its request: the request takes the started process instead of running
// another, and once a run releases an unclaimed process, a later request runs
// go vet anew rather than reading the old output.
func TestUnitcheckerPrefetchRunsGoVetOncePerRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}

	root := t.TempDir()
	path := filepath.Join(root, "sample.go")
	input := []byte("package sample\nfunc run() {}\n")
	file, err := source.Load(path, input)
	if err != nil {
		t.Fatal(err)
	}
	invocations := filepath.Join(root, "invocations")
	goBinary := filepath.Join(root, "go")
	script := "#!/bin/sh\necho run >> \"$GLIPPY_TEST_INVOCATIONS\"\nprintf '{}'\n"
	if err := os.WriteFile(goBinary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{Executable: "/opt/glippy", GoBinary: goBinary},
	)
	if err != nil {
		t.Fatal(err)
	}
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"./..."},
		Tests: true,
		ModuleMode: ModuleReadonly,
		Env: append(os.Environ(), "GLIPPY_TEST_INVOCATIONS=" + invocations),
	}
	request := PackageFactAnalyzerRequest{
		Identity: UnitcheckerPrintfIdentity,
		Analyzer: "printf",
		LoadOptions: options,
		Sources: PackageSourceSet{
			paths: []string{path},
			files: map[string]*source.File{path: file},
		},
	}
	count := func() int {
		t.Helper()
		contents, err := os.ReadFile(invocations)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return strings.Count(string(contents), "run")
	}
	unitchecker := runner.(*unitcheckerFactAnalyzerRunner)
	runContext, release, _ := unitchecker.prefetchPackageFactAnalyzer(
		context.Background(),
		options,
	)
	if _, err := runner.RunPackageFactAnalyzer(runContext, request); err != nil {
		t.Fatal(err)
	}
	release()
	if got := count(); got != 1 {
		t.Fatalf("a prefetched request ran go vet %d times, want once", got)
	}
	// An unclaimed process is dropped when its run ends.
	runContext, release, _ = unitchecker.prefetchPackageFactAnalyzer(
		context.Background(),
		options,
	)
	prefetch := runContext.Value(unitcheckerPrefetchContextKey{}).(*unitcheckerPrefetch)
	<-prefetch.run.done
	release()
	if _, err := runner.RunPackageFactAnalyzer(runContext, request); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 3 {
		t.Fatalf("after a released prefetch go vet ran %d times, want 3", got)
	}
}

// TestUnitcheckerPutsTheOverlayBeforeThePatterns covers a request with an
// overlay whose only pattern is spelled like the vet command: the overlay
// flag still goes before every pattern.
func TestUnitcheckerPutsTheOverlayBeforeThePatterns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}

	root := t.TempDir()
	path := filepath.Join(root, "sample.go")
	file, err := source.Load(path, []byte("package sample\n"))
	if err != nil {
		t.Fatal(err)
	}
	logged := filepath.Join(root, "arguments")
	goBinary := filepath.Join(root, "go")
	script := "#!/bin/sh\nfor argument in \"$@\"; do echo \"$argument\" >> \"$GLIPPY_TEST_ARGUMENTS\"; done\nprintf '{}'\n"
	if err := os.WriteFile(goBinary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{Executable: "/opt/glippy", GoBinary: goBinary},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.RunPackageFactAnalyzer(
		context.Background(),
		PackageFactAnalyzerRequest{
			Identity: UnitcheckerPrintfIdentity,
			Analyzer: "printf",
			LoadOptions: PackageLoadOptions{
				Dir: root,
				Patterns: []string{"vet"},
				Tests: true,
				ModuleMode: ModuleReadonly,
				Env: append(os.Environ(), "GLIPPY_TEST_ARGUMENTS=" + logged),
				Overlay: map[string][]byte{path: []byte("package sample\n")},
			},
			Sources: PackageSourceSet{
				paths: []string{path},
				files: map[string]*source.File{path: file},
			},
		},
	);
		err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(logged)
	if err != nil {
		t.Fatal(err)
	}
	arguments := strings.Split(strings.TrimSpace(string(contents)), "\n")
	overlay := slices.IndexFunc(
		arguments,
		func(argument string) bool {
			return strings.HasPrefix(argument, "-overlay=")
		},
	)
	if overlay < 0 || arguments[len(arguments) - 1] != "vet" || overlay > len(arguments) - 2 {
		t.Fatalf(
			"go vet arguments = %q, want the overlay flag before the vet pattern",
			arguments,
		)
	}
}

// TestUnitcheckerRequestIgnoresAPrefetchWithOtherInputs covers requests
// whose load options differ from the prefetch's: each runs its own go vet
// instead of reading output the prefetch computed from other inputs.
func TestUnitcheckerRequestIgnoresAPrefetchWithOtherInputs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}

	root := t.TempDir()
	other := t.TempDir()
	path := filepath.Join(root, "sample.go")
	file, err := source.Load(path, []byte("package sample\nfunc run() {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	invocations := filepath.Join(root, "invocations")
	goBinary := filepath.Join(root, "go")
	script := "#!/bin/sh\necho \"$PWD $GOOS $*\" >> \"$GLIPPY_TEST_INVOCATIONS\"\nprintf '{}'\n"
	if err := os.WriteFile(goBinary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	base := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"./..."},
		Tests: true,
		ModuleMode: ModuleReadonly,
		Env: append(os.Environ(), "GLIPPY_TEST_INVOCATIONS=" + invocations),
	}
	for name, change := range
		map[string]func(
			*PackageLoadOptions,
		){
			"directory": func(options *PackageLoadOptions) {
				options.Dir = other
			},
			"environment": func(options *PackageLoadOptions) {
				options.Env = append(slices.Clone(options.Env), "GOFLAGS=-mod=mod")
			},
			"build tags": func(options *PackageLoadOptions) {
				options.BuildTags = []string{"integration"}
			},
			"patterns": func(options *PackageLoadOptions) {
				options.Patterns = []string{"./sample"}
			},
			"platform": func(options *PackageLoadOptions) {
				options.GOOS = "windows"
			},
			"overlay": func(options *PackageLoadOptions) {
				options.Overlay = map[string][]byte{
					path: []byte("package sample\n"),
				}
			},
		} {
		if err := os.Remove(invocations); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		runner, err := NewUnitcheckerFactAnalyzerRunner(
			UnitcheckerFactAnalyzerRunnerOptions{
				Executable: "/opt/glippy",
				GoBinary: goBinary,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		unitchecker := runner.(*unitcheckerFactAnalyzerRunner)
		runContext, release, _ := unitchecker.prefetchPackageFactAnalyzer(
			context.Background(),
			base,
		)
		requested := base
		change(&requested)
		if _, err := runner.RunPackageFactAnalyzer(
			runContext,
			PackageFactAnalyzerRequest{
				Identity: UnitcheckerPrintfIdentity,
				Analyzer: "printf",
				LoadOptions: requested,
				Sources: PackageSourceSet{
					paths: []string{path},
					files: map[string]*source.File{path: file},
				},
			},
		);
			err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		prefetch := runContext.Value(unitcheckerPrefetchContextKey{}).(*unitcheckerPrefetch)
		prefetch.mu.Lock()
		claimed := prefetch.run == nil
		prefetch.mu.Unlock()
		release()
		if claimed {
			t.Errorf(
				"%s: the request claimed a prefetch started with other inputs",
				name,
			)
		}
	}
}

// TestUnitcheckerRunKeyKeepsArgumentsAndEnvironmentApart covers inputs that
// would read the same if joined: a pattern spelled like an environment entry
// and that entry in the environment name different go vet runs.
func TestUnitcheckerRunKeyKeepsArgumentsAndEnvironmentApart(t *testing.T) {
	t.Parallel()

	options := PackageLoadOptions{Dir: "/m", Env: []string{"HOME=/h"}}
	withEntry := options
	withEntry.Env = append(slices.Clone(options.Env), "AAA=1")
	if unitcheckerRunKey([]string{"vet", "./...", "AAA=1"}, options) ==
		unitcheckerRunKey([]string{"vet", "./..."}, withEntry) {
		t.Fatal("a pattern and an environment entry with the same text give one key")
	}
}

// TestUnitcheckerPrefetchReportsWhetherItStarted covers the prefetch's
// report, which decides whether the freed typed graph stays with the
// process: it is true for every process it starts and false for an
// overlay.
func TestUnitcheckerPrefetchReportsWhetherItStarted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}
	t.Parallel()

	root := t.TempDir()
	goBinary := filepath.Join(root, "go")
	if err := os.WriteFile(goBinary, []byte("#!/bin/sh\nprintf '{}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{Executable: "/opt/glippy", GoBinary: goBinary},
	)
	if err != nil {
		t.Fatal(err)
	}
	unitchecker := runner.(*unitcheckerFactAnalyzerRunner)
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"./..."},
		Tests: true,
		ModuleMode: ModuleReadonly,
		Env: os.Environ(),
	}
	runContext, release, started := unitchecker.prefetchPackageFactAnalyzer(
		context.Background(),
		options,
	)
	t.Cleanup(release)
	if !started {
		t.Fatal("a first prefetch reported no started go vet")
	}
	// A nested run starts its own process instead of taking the outer one.
	nested, again, startedAgain := unitchecker.prefetchPackageFactAnalyzer(runContext, options)
	t.Cleanup(again)
	if !startedAgain ||
		nested.Value(unitcheckerPrefetchContextKey{}) ==
			runContext.Value(unitcheckerPrefetchContextKey{}) {
		t.Fatal("a nested prefetch shared its outer run's go vet")
	}
	overlaid := options
	overlaid.Overlay = map[string][]byte{filepath.Join(root, "a.go"): []byte("package a\n")}
	if _, _, startedOverlaid := unitchecker.prefetchPackageFactAnalyzer(
		context.Background(),
		overlaid,
	);
		startedOverlaid {
		t.Fatal("a prefetch with an overlay reported a started go vet")
	}
	// Once the run released its process, a restart of the run starts anew.
	release()
	_, restarted, startedAfterRelease := unitchecker.prefetchPackageFactAnalyzer(
		runContext,
		options,
	)
	t.Cleanup(restarted)
	if !startedAfterRelease {
		t.Fatal("a prefetch after its run's release reported no started go vet")
	}
}

// TestUnitcheckerPrefetchStaysWithItsRun covers two overlapping runs with
// the same load options at the runner: each run's request reads the go vet
// its own run started.
func TestUnitcheckerPrefetchStaysWithItsRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "sample.go")
	file, err := source.Load(path, []byte("package sample\nfunc run() {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	counter := filepath.Join(root, "counter")
	goBinary := filepath.Join(root, "go")
	script := "#!/bin/sh\n" +
		"n=$(( $(cat \"$GLIPPY_TEST_COUNTER\" 2>/dev/null || echo 0) + 1 ))\n" +
		"echo $n > \"$GLIPPY_TEST_COUNTER\"\n" +
		"printf '{\"example.com/sample\":{\"printf\":[{\"posn\":\"%s:2:6\",\"end\":\"%s:2:9\",\"message\":\"go vet %s\"}]}}' \"$GLIPPY_TEST_SOURCE\" \"$GLIPPY_TEST_SOURCE\" \"$n\"\n" +
		"exit 1\n"
	if err := os.WriteFile(goBinary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{Executable: "/opt/glippy", GoBinary: goBinary},
	)
	if err != nil {
		t.Fatal(err)
	}
	unitchecker := runner.(*unitcheckerFactAnalyzerRunner)
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"./..."},
		Tests: true,
		ModuleMode: ModuleReadonly,
		Env: append(
			os.Environ(),
			"GLIPPY_TEST_COUNTER=" + counter,
			"GLIPPY_TEST_SOURCE=" + path,
		),
	}
	request := PackageFactAnalyzerRequest{
		Identity: UnitcheckerPrintfIdentity,
		Analyzer: "printf",
		LoadOptions: options,
		Sources: PackageSourceSet{
			paths: []string{path},
			files: map[string]*source.File{path: file},
		},
	}
	read := func(ctx context.Context) string {
		t.Helper()
		diagnostics, err := runner.RunPackageFactAnalyzer(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		if len(diagnostics) != 1 {
			t.Fatalf("diagnostics = %#v", diagnostics)
		}
		return diagnostics[0].Message
	}
	first, releaseFirst, startedFirst := unitchecker.prefetchPackageFactAnalyzer(
		context.Background(),
		options,
	)
	t.Cleanup(releaseFirst)
	// The first run's go vet finishes before the second starts, so the
	// counter numbers them in order.
	<-first.Value(unitcheckerPrefetchContextKey{}).(*unitcheckerPrefetch).run.done
	second, releaseSecond, startedSecond := unitchecker.prefetchPackageFactAnalyzer(
		context.Background(),
		options,
	)
	t.Cleanup(releaseSecond)
	if !startedFirst || !startedSecond {
		t.Fatalf("overlapping runs started go vet: %v, %v", startedFirst, startedSecond)
	}
	<-second.Value(unitcheckerPrefetchContextKey{}).(*unitcheckerPrefetch).run.done
	if got := read(second); got != "go vet 2" {
		t.Fatalf("the second run read %q, want its own go vet 2", got)
	}
	if got := read(first); got != "go vet 1" {
		t.Fatalf("the first run read %q, want its own go vet 1", got)
	}
	// A released run's request runs go vet anew.
	releaseFirst()
	releaseSecond()
	if got := read(second); got != "go vet 3" {
		t.Fatalf("the released second run read %q, want a new go vet 3", got)
	}
}

// TestUnitcheckerFactAnalyzerRunnerVetsOverlays covers unsaved buffers:
// go vet analyzes the overlay bytes, its findings and fix edits map back to
// the overlaid source, an unsaved dependency and an unsaved package beside
// an external test query stay in the vet run, and an unsaved external test
// file the load never saw is left out of it.
func TestUnitcheckerFactAnalyzerRunnerVetsOverlays(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}

	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(t.TempDir(), "glippy")
	build := exec.Command("go", "build", "-o", executable, "./cmd/glippy")
	build.Dir = filepath.Clean(filepath.Join(workingDirectory, "..", ".."))
	build.Env = append(os.Environ(), "GOWORK=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build Glippy vettool: %v: %s", err, output)
	}
	runner, err := NewUnitcheckerFactAnalyzerRunner(
		UnitcheckerFactAnalyzerRunnerOptions{Executable: executable},
	)
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(path, contents string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "go.mod"), "module example.com/overlay\n\ngo 1.25\n")
	appPath := filepath.Join(root, "app", "app.go")
	libPath := filepath.Join(root, "lib", "lib.go")
	externalPath := filepath.Join(root, "app", "app_external_test.go")
	// On disk, neither Logf is a printf wrapper, and app has no misuse.
	write(
		appPath,
		"package app\n\nimport \"example.com/overlay/lib\"\n\nfunc run() { lib.Logf(\"saved\") }\n\nfunc Logf(format string, arguments ...any) {}\n",
	)
	write(libPath, "package lib\n\nfunc Logf(format string, arguments ...any) {}\n")
	write(externalPath, "package app_test\n")
	unsavedApp := "package app\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/overlay/lib\"\n)\n\nfunc run(format string) {\n\tfmt.Printf(\"%d\\n\", \"unsaved\")\n\tfmt.Printf(format)\n\tlib.Logf(\"%d\", \"through lib\")\n}\n\nfunc Logf(format string, arguments ...any) { fmt.Printf(format, arguments...) }\n"
	unsavedLib := "package lib\n\nimport \"fmt\"\n\nfunc Logf(format string, arguments ...any) { fmt.Printf(format, arguments...) }\n"
	unsavedExternal := "package app_test\n\nimport \"example.com/overlay/app\"\n\nfunc use() { app.Logf(\"%d\", \"external\") }\n"
	vet := func(
		query string,
		overlay map[string][]byte,
		retained map[string]string,
	) []PackageFactAnalyzerDiagnostic {
		t.Helper()
		sources := PackageSourceSet{files: map[string]*source.File{}}
		for path, input := range retained {
			file, err := source.Load(path, []byte(input))
			if err != nil {
				t.Fatal(err)
			}
			sources.paths = append(sources.paths, path)
			sources.files[path] = file
		}
		slices.Sort(sources.paths)
		diagnostics, err := runner.RunPackageFactAnalyzer(
			context.Background(),
			PackageFactAnalyzerRequest{
				Identity: UnitcheckerPrintfIdentity,
				Analyzer: "printf",
				LoadOptions: PackageLoadOptions{
					Dir: root,
					Patterns: []string{"file=" + query},
					Tests: true,
					ModuleMode: ModuleReadonly,
					Env: append(
						os.Environ(),
						"GOWORK=off",
						"GOENV=off",
						"CGO_ENABLED=0",
					),
					Overlay: overlay,
				},
				Sources: sources,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return diagnostics
	}
	texts := func(
		diagnostics []PackageFactAnalyzerDiagnostic,
		inputs map[string]string,
	) []string {
		t.Helper()
		result := make([]string, 0, len(diagnostics))
		for _, diagnostic := range diagnostics {
			text := filepath.Base(diagnostic.Path) +
				":" +
				inputs[diagnostic.Path][diagnostic.Range.Start:diagnostic.Range.End]
			for _, fix := range diagnostic.SuggestedFixes {
				for _, edit := range fix.Edits {
					if edit.Path != diagnostic.Path {
						t.Fatalf(
							"fix edit path %q, want %q",
							edit.Path,
							diagnostic.Path,
						)
					}
				}
				text += " fix"
			}
			result = append(result, text)
		}
		slices.Sort(result)
		return result
	}
	// A query on app.go retains app.go only. The unsaved lib must stay in
	// the vet run for its wrapper fact, and a broken unsaved external test
	// beside app.go, which the load never saw, must be left out.
	retained := map[string]string{appPath: unsavedApp}
	got := texts(
		vet(
			appPath,
			map[string][]byte{
				appPath: []byte(unsavedApp),
				libPath: []byte(unsavedLib),
				externalPath: []byte("package app_test\n\nfunc broken( {\n"),
			},
			retained,
		),
		retained,
	)
	// The second %d is the call through lib's unsaved wrapper.
	if want := []string{"app.go:%d", "app.go:%d", "app.go:format fix"};
		!slices.Equal(got, want) {
		t.Fatalf("query on app.go = %q, want %q", got, want)
	}
	// A query on the external test retains its own file; the unsaved
	// app.go it imports stays in the vet run.
	retained = map[string]string{externalPath: unsavedExternal}
	got = texts(
		vet(
			externalPath,
			map[string][]byte{
				appPath: []byte(unsavedApp),
				externalPath: []byte(unsavedExternal),
			},
			retained,
		),
		retained,
	)
	if want := []string{"app_external_test.go:%d"}; !slices.Equal(got, want) {
		t.Fatalf("query on the external test = %q, want %q", got, want)
	}
}

// TestUnitcheckerPositionMapsAnyRunsReplacementFile covers a result the
// build cache replays from an earlier run with an overlay: it names that
// run's replacement file in a directory long removed, and still maps to the
// retained source by the digest in its name.
func TestUnitcheckerPositionMapsAnyRunsReplacementFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "sample.go")
	file, err := source.Load(path, []byte("package sample\nfunc run() {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	sources := PackageSourceSet{
		paths: []string{path},
		files: map[string]*source.File{path: file},
	}
	replacements := unitcheckerReplacements(sources)
	replayed := filepath.Join(
		"/tmp/glippy-unitchecker-overlay-earlier",
		unitcheckerReplacementName(path),
	)
	mapped, offset, found, err := unitcheckerPosition(replayed + ":2:6", sources, replacements)
	if err != nil || !found || mapped != path || offset != len("package sample\nfunc ") {
		t.Fatalf(
			"unitcheckerPosition(replayed) = %q, %d, %t, %v",
			mapped,
			offset,
			found,
			err,
		)
	}
	other := filepath.Join("/tmp", unitcheckerReplacementName("/elsewhere/other.go"))
	if mapped, _, found, err := unitcheckerPosition(other + ":1:1", sources, replacements);
		err != nil || found || mapped != other {
		t.Fatalf(
			"unitcheckerPosition(unknown replacement) = %q, %t, %v",
			mapped,
			found,
			err,
		)
	}
}
