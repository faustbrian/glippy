package analysis

import (
	"context"
	"net/url"
	"fmt"
	"encoding/base64"
	"go/ast"
	"go/parser"
	"go/token"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/rules"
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
		[]string{"printf"},
		PackageSourceSet{paths: []string{path}, files: map[string]*source.File{path: file}},
		nil,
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

	_, err := decodeUnitcheckerDiagnostics(
		[]byte("{"),
		[]string{"printf"},
		PackageSourceSet{},
		nil,
	)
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

	root := t.TempDir()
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
		"\" > \"$GLIPPY_TEST_ENVIRONMENT\"\n" +
		"printf '{\"example.com/sample\":{\"printf\":[{\"posn\":\"%s:2:6\",\"end\":\"%s:2:9\",\"message\":\"external diagnostic\"}]}}' \"$GLIPPY_TEST_SOURCE\" \"$GLIPPY_TEST_SOURCE\"\n" +
		"exit 0\n"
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
			Identity: UnitcheckerAnalyzersIdentity,
			Analyzers: printfSelection,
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
	wantArguments := "vet\n-json\n-p=2\n-vettool=/opt/glippy\n-trimpath=false\n" +
		printfSelectionArgument +
		"\n-mod=readonly\n-tags=integration\n./...\n"
	if string(arguments) != wantArguments {
		t.Fatalf("arguments = %q, want %q", arguments, wantArguments)
	}
	environment, err := os.ReadFile(environmentPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(environment) != UnitcheckerAnalyzersIdentity + "\n" {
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
			Identity: UnitcheckerAnalyzersIdentity,
			Analyzers: printfSelection,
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
	want := "vet\n-json\n-p=2\n-vettool=/opt/glippy\n-trimpath=false\n" +
		printfSelectionArgument +
		"\n-mod=readonly\n.\n./existing\n./nested\n"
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
			Identity: UnitcheckerAnalyzersIdentity,
			Analyzers: printfSelection,
			PackageErrors: true,
			LoadOptions: PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				Tests: true,
			},
		},
	)
	if err != nil || len(diagnostics) != 0 {
		t.Fatalf("known package failure = %#v, %v", diagnostics, err)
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
			Identity: UnitcheckerAnalyzersIdentity,
			Analyzers: printfSelection,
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
		[]byte(
			"#!/bin/sh\nprintf '%s\\n' \"$@\" >\"$GLIPPY_TEST_ARGUMENTS\"\n" +
				"for argument in \"$@\"; do case \"$argument\" in -overlay=*) " +
				"cp \"${argument#-overlay=}\" \"$GLIPPY_TEST_MANIFEST\";; esac; done\n",
		),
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
			Identity: UnitcheckerAnalyzersIdentity,
			Analyzers: printfSelection,
			LoadOptions: PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				Tests: true,
				Overlay: map[string][]byte{path: []byte("package sample\n")},
				Env: append(
					os.Environ(),
					"GLIPPY_TEST_ARGUMENTS=" + argumentsPath,
					"GLIPPY_TEST_MANIFEST=" + filepath.Join(root, "manifest"),
				),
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
	manifest, err := os.ReadFile(filepath.Join(root, "manifest"))
	if err != nil {
		t.Fatal(err)
	}
	// The Go command decodes only this shape; it ignores any other.
	var decoded struct {
		Replace map[string]string
	}
	if err := json.Unmarshal(manifest, &decoded);
		err != nil ||
			len(decoded.Replace) != 1 ||
			filepath.Base(decoded.Replace[path]) != overlayReplacementName(path) {
		t.Fatalf("overlay manifest = %s, %v", manifest, err)
	}
	if _, err := os.Stat(overlayPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unitchecker overlay still exists: %v", err)
	}
}

func TestUnitcheckerFactAnalyzerRunnerExecutesExactPrintfFacts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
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
	diagnostics, err := runner.RunPackageFactAnalyzer(
		context.Background(),
		PackageFactAnalyzerRequest{
			Identity: UnitcheckerAnalyzersIdentity,
			Analyzers: printfSelection,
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

var printfSelection = []PackageFactAnalyzerSelection{{Rule: "printf-arguments", Analyzer: "printf"}}

const printfSelectionArgument = `-glippy.selection=[{"rule":"printf-arguments","analyzer":"printf","options":{}}]`

func TestUnitcheckerSelectionArgumentDecodesOnlyTheSelectionFlag(t *testing.T) {
	t.Parallel()

	selections, err := unitcheckerSelectionArgument([]string{"-V=full"})
	if err != nil || selections != nil {
		t.Fatalf("selection without flag = %#v, %v", selections, err)
	}
	selections, err = unitcheckerSelectionArgument(
		[]string{"-json", printfSelectionArgument, "vet.cfg"},
	)
	if err != nil || !reflect.DeepEqual(selections, printfSelection) {
		t.Fatalf("selection = %#v, %v", selections, err)
	}
	if _, err := unitcheckerSelectionArgument([]string{"-glippy.selection=["}); err == nil {
		t.Fatal("malformed selection decoded")
	}
}

func TestRunUnitcheckerModeIgnoresOtherModes(t *testing.T) {
	t.Parallel()

	handled, err := RunUnitcheckerMode(
		"",
		nil,
		func() (*rules.Registry, error) {
			t.Fatal("registry built for another mode")
			return nil, nil
		},
	)
	if handled || err != nil {
		t.Fatalf("RunUnitcheckerMode() = %t, %v", handled, err)
	}
	handled, err = RunUnitcheckerMode(
		UnitcheckerAnalyzersIdentity,
		[]string{"-glippy.selection=["},
		nil,
	)
	if !handled || err == nil {
		t.Fatalf("RunUnitcheckerMode(malformed) = %t, %v", handled, err)
	}
	failure := errors.New("no registry")
	handled, err = RunUnitcheckerMode(
		UnitcheckerAnalyzersIdentity,
		[]string{printfSelectionArgument},
		func() (*rules.Registry, error) {
			return nil, failure
		},
	)
	if !handled || !errors.Is(err, failure) {
		t.Fatalf("RunUnitcheckerMode(registry failure) = %t, %v", handled, err)
	}
}

func TestUnitcheckerAnalyzersRejectsSelectionsTheRegistryCannotRun(t *testing.T) {
	t.Parallel()

	inProcess, err := AdaptAnalyzer(
		&goanalysis.Analyzer{
			Name: "inprocess",
			Doc: "has facts but no external execution",
			Run: func(*goanalysis.Pass) (any, error) {
				return nil, nil
			},
			FactTypes: []goanalysis.Fact{new(unitcheckerTestFact)},
		},
		AnalyzerAdapterOptions{
			Metadata: unitcheckerTestMetadata("in-process"),
			ReadOnlyAudited: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	external, err := AdaptAnalyzer(
		&goanalysis.Analyzer{
			Name: "external",
			Doc: "runs externally",
			Run: func(pass *goanalysis.Pass) (any, error) {
				pass.Report(
					goanalysis.Diagnostic{
						Message: "seen",
						URL: "https://example.com",
					},
				)
				return nil, nil
			},
			FactTypes: []goanalysis.Fact{new(unitcheckerTestFact)},
		},
		AnalyzerAdapterOptions{
			Metadata: unitcheckerTestMetadata("external-rule"),
			ReadOnlyAudited: true,
			ExternalFactExecution: &AnalyzerExternalFactExecution{
				Identity: UnitcheckerAnalyzersIdentity,
				Analyzer: "external",
				Audited: true,
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(inProcess, external)
	if err != nil {
		t.Fatal(err)
	}
	for _, selection := range
		[]PackageFactAnalyzerSelection{
			{Rule: "missing", Analyzer: "missing"},
			{Rule: "in-process", Analyzer: "inprocess"},
			{Rule: "external-rule", Analyzer: "other"},
		} {
		if _, err := UnitcheckerAnalyzers(
			registry,
			[]PackageFactAnalyzerSelection{selection},
		);
			err == nil {
			t.Fatalf("UnitcheckerAnalyzers(%#v) succeeded", selection)
		}
	}
	analyzers, err := UnitcheckerAnalyzers(
		registry,
		[]PackageFactAnalyzerSelection{{Rule: "external-rule", Analyzer: "external"}},
	)
	if err != nil || len(analyzers) != 1 || analyzers[0].Name != "external" {
		t.Fatalf("UnitcheckerAnalyzers() = %#v, %v", analyzers, err)
	}
	var reported []goanalysis.Diagnostic
	pass := &goanalysis.Pass{
		Report: func(diagnostic goanalysis.Diagnostic) {
			reported = append(reported, diagnostic)
		},
	}
	if _, err := analyzers[0].Run(pass); err != nil {
		t.Fatal(err)
	}
	if len(reported) != 1 ||
		reported[0].Category !=
			unitcheckerCarrierSeparator +
				base64.RawURLEncoding.EncodeToString(
					[]byte(`{"url":"https://example.com"}`),
				) {
		t.Fatalf("carried diagnostics = %#v", reported)
	}
}

func TestDecodeUnitcheckerDiagnosticsCarriesCategoryURLAndRelated(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "sample.go")
	input := "package sample\n\nvar value = 1\n"
	file, err := source.Load(path, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	sources := PackageSourceSet{
		paths: []string{path},
		files: map[string]*source.File{path: file},
	}
	encoded := `{"example.com/sample":{"external":[{"category":"` +
		carriedCategory("kind", `{"url":"https://example.com/doc"}`) +
		`","posn":"` +
		path +
		`:3:5","end":"` +
		path +
		`:3:10","message":"diagnostic","related":[{"posn":"` +
		path +
		`:1:1","end":"` +
		path +
		`:1:8","message":"here"}]}]}}`
	diagnostics, err := decodeUnitcheckerDiagnostics(
		[]byte(encoded),
		[]string{"external"},
		sources,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []PackageFactAnalyzerDiagnostic{
		{
			Analyzer: "external",
			Category: "kind",
			URL: "https://example.com/doc",
			Path: path,
			Range: source.Range{Start: 20, End: 25},
			Message: "diagnostic",
			SuggestedFixes: []PackageFactAnalyzerSuggestedFix{},
			Related: []PackageFactAnalyzerRelated{
				{Range: source.Range{Start: 0, End: 7}, Message: "here"},
			},
		},
	}
	if !reflect.DeepEqual(diagnostics, want) {
		t.Fatalf("diagnostics = %#v, want %#v", diagnostics, want)
	}
	for _, related := range
		[]string{
			`{"posn":"/elsewhere.go:1:1","message":"x"}`,
			`{"posn":"` + path + `:1:1","end":"/elsewhere.go:1:2","message":"x"}`,
			`{"posn":"` + path + `:1:1","end":"` + path + `:9:9","message":"x"}`,
		} {
		malformed := `{"p":{"external":[{"posn":"` +
			path +
			`:3:5","message":"m","related":[` +
			related +
			`]}]}}`
		if _, err := decodeUnitcheckerDiagnostics(
			[]byte(malformed),
			[]string{"external"},
			sources,
			nil,
		);
			err == nil {
			t.Fatalf("related %s decoded", related)
		}
	}
}

type unitcheckerTestFact struct{}

func (*unitcheckerTestFact) AFact() {}

func unitcheckerTestMetadata(id string) rules.Metadata {
	return rules.Metadata{
		ID: id,
		Summary: "tests external execution",
		Documentation: "Tests external execution.",
		DefaultSeverity: rules.SeverityWarn,
		Presets: []rules.Preset{rules.PresetRestriction},
		MinimumGoVersion: "1.21",
		Requirement: rules.RequireTypes,
		NodeInterests: []rules.NodeKind{rules.NodeFile},
		Categories: []rules.Category{rules.CategoryCorrectness},
		Examples: []rules.Example{
			{Title: "Report it", Incorrect: "var x = 1", Correct: "var y = 1"},
		},
	}
}

func TestUnitcheckerCarrierKeepsPhysicalPositionsUnderLineDirectives(t *testing.T) {
	t.Parallel()

	// A percent sign in the path must not break the vet tool's parse of
	// the category as a URL fragment.
	path := filepath.Join(t.TempDir(), "50%off", "generated.go")
	input := "package sample\n\n//line grammar.y:40\nvar value = 1\n"
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, path, input, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	specification := syntax.Decls[0].(*ast.GenDecl).Specs[0].(*ast.ValueSpec)
	name := specification.Names[0]
	start := strings.Index(input, "value")
	carried := carryUnitcheckerDiagnostic(
		fileSet,
		goanalysis.Diagnostic{
			Pos: name.Pos(),
			End: name.End(),
			Category: "kind",
			Message: "diagnostic",
			Related: []goanalysis.RelatedInformation{
				{Pos: name.Pos(), Message: "here"},
			},
			SuggestedFixes: []goanalysis.SuggestedFix{
				{
					Message: "rename",
					TextEdits: []goanalysis.TextEdit{
						{
							Pos: name.Pos(),
							End: name.End(),
							NewText: []byte("other"),
						},
					},
				},
			},
		},
	)
	file, err := source.Load(path, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	sources := PackageSourceSet{
		paths: []string{path},
		files: map[string]*source.File{path: file},
	}
	if _, err := url.Parse("#" + carried.Category); err != nil {
		t.Fatalf("carried category is not a valid URL fragment: %v", err)
	}
	adjusted := fileSet.Position(name.Pos()).String()
	encoded, err := json.Marshal(
		map[string]map[string][]unitcheckerJSONDiagnostic{
			"example.com/sample": {
				"external": {
					{
						Category: carried.Category,
						Posn: adjusted,
						End: adjusted,
						Message: "diagnostic",
						SuggestedFixes: []unitcheckerJSONSuggestedFix{
							{
								Message: "rename",
								Edits: []unitcheckerJSONEdit{
									{
										Filename: "grammar.y",
										Start: start,
										End: start + 5,
										New: "other",
									},
								},
							},
						},
						Related: []unitcheckerJSONRelated{
							{Posn: adjusted, Message: "here"},
						},
					},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	diagnostics, err := decodeUnitcheckerDiagnostics(
		encoded,
		[]string{"external"},
		sources,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := source.Range{Start: start, End: start + len("value")}
	if len(diagnostics) != 1 ||
		diagnostics[0].Category != "kind" ||
		diagnostics[0].Range != want ||
		diagnostics[0].Related[0].Range != (source.Range{Start: start, End: start}) ||
		diagnostics[0].SuggestedFixes[0].Edits[0].Range != want {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	unmoved := carryUnitcheckerDiagnostic(
		fileSet,
		goanalysis.Diagnostic{Pos: syntax.Package, Category: "kind", Message: "plain"},
	)
	if unmoved.Category != "kind" {
		t.Fatalf("unmoved diagnostic category = %q", unmoved.Category)
	}
}

func TestDecodeUnitcheckerDiagnosticsMapsOverlayReplacements(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "sample.go")
	input := "package sample\n\nvar value = 1\n"
	file, err := source.Load(path, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	sources := PackageSourceSet{
		paths: []string{path},
		files: map[string]*source.File{path: file},
	}
	// The replacement directory belongs to an earlier run whose result the Go
	// command cached; only the file name identifies the original.
	replacement := filepath.Join("/earlier/run", overlayReplacementName(path))
	encoded := `{"p":{"external":[{"posn":"` +
		replacement +
		`:3:5","end":"` +
		replacement +
		`:3:10","message":"m","suggested_fixes":[{"message":"f","edits":[{"filename":"` +
		replacement +
		`","start":20,"end":25,"new":"x"}]}]}]}}`
	diagnostics, err := decodeUnitcheckerDiagnostics(
		[]byte(encoded),
		[]string{"external"},
		sources,
		replacementPaths(PackageSourceSet{}, map[string][]byte{path: []byte(input)}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(diagnostics) != 1 ||
		diagnostics[0].Path != path ||
		diagnostics[0].Range != (source.Range{Start: 20, End: 25}) ||
		diagnostics[0].SuggestedFixes[0].Edits[0].Path != path {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	// A later run without the overlay can replay the same cached output.
	replayed, err := decodeUnitcheckerDiagnostics(
		[]byte(encoded),
		[]string{"external"},
		sources,
		replacementPaths(sources, nil),
	)
	if err != nil || len(replayed) != 1 || replayed[0].Path != path {
		t.Fatalf("replayed diagnostics = %#v, %v", replayed, err)
	}
	physical := func(end int) string {
		return carriedCategory(
			"k",
			fmt.Sprintf(`{"physical":{"path":%q,"start":20,"end":%d}}`, path, end),
		)
	}
	for _, malformed := range
		[]string{
			`{"p":{"external":[{"category":"k\u0000!!","posn":"` +
				path +
				`:3:5","message":"m"}]}}`,
			`{"p":{"external":[{"category":"` +
				carriedCategory("k", "{") +
				`","posn":"` +
				path +
				`:3:5","message":"m"}]}}`,
			`{"p":{"external":[{"category":"` +
				physical(25) +
				`","posn":"` +
				path +
				`:3:5","message":"m","related":[{"posn":"` +
				path +
				`:1:1","message":"r"}]}]}}`,
			`{"p":{"external":[{"category":"` +
				physical(99) +
				`","posn":"` +
				path +
				`:3:5","message":"m"}]}}`,
			`{"p":{"external":[{"posn":"` +
				path +
				`:3:5","message":"m","suggested_fixes":` +
				`[{"message":"f","edits":[{"filename":"/other.go","start":0,"end":1}]}]}]}}`,
			`{"p":{"external":[{"category":"` +
				physical(25) +
				`","posn":"` +
				path +
				`:3:5","message":"m","suggested_fixes":[{"message":"f","edits":[{"filename":"x",` +
				`"start":0,"end":1}]}]}]}}`,
		} {
		if _, err := decodeUnitcheckerDiagnostics(
			[]byte(malformed),
			[]string{"external"},
			sources,
			nil,
		);
			err == nil {
			t.Fatalf("decoded %s", malformed)
		}
	}
	carriedElsewhere := `{"p":{"external":[{"category":"` +
		carriedCategory("k", `{"physical":{"path":"/x/y.cgo1.go","start":0,"end":1}}`) +
		`","posn":"` +
		path +
		`:3:5","message":"m"}]}}`
	diagnostics, err = decodeUnitcheckerDiagnostics(
		[]byte(carriedElsewhere),
		[]string{"external"},
		sources,
		nil,
	)
	if err != nil || len(diagnostics) != 0 {
		t.Fatalf("diagnostic in an unretained physical file = %#v, %v", diagnostics, err)
	}
}

func TestUnitcheckerFactAnalyzerRunnerRejectsExitOneWithoutPackageErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}

	root := t.TempDir()
	goBinary := filepath.Join(root, "go")
	if err := os.WriteFile(
		goBinary,
		[]byte("#!/bin/sh\nprintf '%s\\n' 'analyzer panicked' >&2\nexit 1\n"),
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
			Identity: UnitcheckerAnalyzersIdentity,
			Analyzers: printfSelection,
			LoadOptions: PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				Tests: true,
			},
		},
	)
	if err == nil || !strings.Contains(err.Error(), "analyzer panicked") {
		t.Fatalf("RunPackageFactAnalyzer() error = %v", err)
	}
}

func TestUnitcheckerFactAnalyzerRunnerKeepsDiagnosticsBesidePackageErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Glippy does not support Windows runtime execution")
	}

	root := t.TempDir()
	path := filepath.Join(root, "sample.go")
	input := "package sample\n\nfunc run() {}\n"
	file, err := source.Load(path, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	goBinary := filepath.Join(root, "go")
	script := "#!/bin/sh\nprintf '{\"example.com/sample\":{\"printf\":[{\"posn\":\"%s:3:6\",\"message\":\"m\"}]}}' \"" +
		path +
		"\"\nexit 1\n"
	if err := os.WriteFile(goBinary, []byte(script), 0o700); err != nil {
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
			Identity: UnitcheckerAnalyzersIdentity,
			Analyzers: printfSelection,
			PackageErrors: true,
			LoadOptions: PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				Tests: true,
			},
			Sources: PackageSourceSet{
				paths: []string{path},
				files: map[string]*source.File{path: file},
			},
		},
	)
	if err != nil || len(diagnostics) != 1 {
		t.Fatalf("RunPackageFactAnalyzer() = %#v, %v", diagnostics, err)
	}
}

func TestUnitcheckerAnalyzersRejectsInProcessOnlyAdapters(t *testing.T) {
	t.Parallel()

	adapted, err := AdaptAnalyzer(
		&goanalysis.Analyzer{
			Name: "external",
			Doc: "runs externally",
			Run: func(*goanalysis.Pass) (any, error) {
				return nil, nil
			},
			FactTypes: []goanalysis.Fact{new(unitcheckerTestFact)},
		},
		AnalyzerAdapterOptions{
			Metadata: unitcheckerTestMetadata("external-rule"),
			ReadOnlyAudited: true,
			ExternalFactExecution: &AnalyzerExternalFactExecution{
				Identity: UnitcheckerAnalyzersIdentity,
				Analyzer: "external",
				Audited: true,
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	adapted.(*packageAnalyzerRule).compiledSyntax = true
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	_, err = UnitcheckerAnalyzers(
		registry,
		[]PackageFactAnalyzerSelection{{Rule: "external-rule", Analyzer: "external"}},
	)
	if err == nil || !strings.Contains(err.Error(), "in-process policy or compiled syntax") {
		t.Fatalf("UnitcheckerAnalyzers() error = %v", err)
	}
}

func TestOverlayReplacementNameKeepsTheOriginalBaseName(t *testing.T) {
	t.Parallel()

	path := "/project/app/app_test.go"
	name := overlayReplacementName(path)
	if !strings.HasSuffix(name, "-app_test.go") {
		t.Fatalf("replacement name %q drops the original base name", name)
	}
	mapped := unitcheckerSourcePath(
		filepath.Join("/earlier/run", name),
		replacementPaths(PackageSourceSet{paths: []string{path}}, nil),
	)
	if mapped != path {
		t.Fatalf("replacement %q maps to %q, want %q", name, mapped, path)
	}
	if got := unitcheckerSourcePath("/x/glippy-overlay-short.go", nil);
		got != "/x/glippy-overlay-short.go" {
		t.Fatalf("short replacement-like name maps to %q", got)
	}
}

func TestDecodeUnitcheckerDiagnosticsReportsAnalyzerFailures(t *testing.T) {
	t.Parallel()

	_, err := decodeUnitcheckerDiagnostics(
		[]byte(`{"example.com/p":{"printf":{"error":"invalid URL escape"}}}`),
		[]string{"printf"},
		PackageSourceSet{},
		nil,
	)
	if err == nil || !strings.Contains(err.Error(), "invalid URL escape") {
		t.Fatalf("decodeUnitcheckerDiagnostics() error = %v", err)
	}
}

// carriedCategory returns a vet JSON category, escaped for a JSON string
// literal, that carries carrier the way the vet tool child does.
func carriedCategory(category, carrier string) string {
	return category + `\u0000` + base64.RawURLEncoding.EncodeToString([]byte(carrier))
}
