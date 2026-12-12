package analysis

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/tools/go/analysis/passes/printf"
	"golang.org/x/tools/go/analysis/unitchecker"

	"github.com/faustbrian/glippy/internal/source"
)

const (
	// UnitcheckerModeEnvironment selects one hidden exact analyzer mode in the
	// Glippy binary when it is invoked by the Go command as a vet tool.
	UnitcheckerModeEnvironment = "GLIPPY_INTERNAL_UNITCHECKER"
	// UnitcheckerPrintfIdentity is the versioned exact printf analyzer mode.
	UnitcheckerPrintfIdentity = "printf-v1"
	defaultUnitcheckerParallelism = 2
	maximumUnitcheckerOutputBytes = 64 << 20
	maximumUnitcheckerErrorBytes = 1 << 20
)

// UnitcheckerFactAnalyzerRunnerOptions configure the bounded Go unitchecker
// subprocess used for exact dependency-fact propagation.
type UnitcheckerFactAnalyzerRunnerOptions struct {
	Executable string
	GoBinary string
	Parallelism int
}

type unitcheckerFactAnalyzerRunner struct {
	executable string
	goBinary string
	parallelism int
	semaphore chan struct{}
}

type unitcheckerJSONEdit struct {
	Filename string `json:"filename"`
	Start int `json:"start"`
	End int `json:"end"`
	New string `json:"new"`
}

type unitcheckerJSONSuggestedFix struct {
	Message string `json:"message"`
	Edits []unitcheckerJSONEdit `json:"edits"`
}

type unitcheckerJSONDiagnostic struct {
	Posn string `json:"posn"`
	End string `json:"end"`
	Message string `json:"message"`
	SuggestedFixes []unitcheckerJSONSuggestedFix `json:"suggested_fixes"`
}

type boundedCommandBuffer struct {
	limit int
	overflowed bool
	bytes.Buffer
}

// RunUnitcheckerMode dispatches one hidden exact analyzer mode. The selected
// unitchecker owns process termination under the Go vet protocol.
func RunUnitcheckerMode(mode string) bool {
	if mode != UnitcheckerPrintfIdentity {
		return false
	}
	unitchecker.Main(printf.Analyzer)
	return true
}

func (b *boundedCommandBuffer) Write(input []byte) (int, error) {
	remaining := b.limit - b.Len()
	if remaining <= 0 {
		b.overflowed = true
		return 0, fmt.Errorf("command output exceeds %d-byte limit", b.limit)
	}
	if len(input) > remaining {
		b.overflowed = true
		_, _ = b.Buffer.Write(input[:remaining])
		return remaining, fmt.Errorf("command output exceeds %d-byte limit", b.limit)
	}
	return b.Buffer.Write(input)
}

// NewUnitcheckerFactAnalyzerRunner creates one process-wide bounded runner.
func NewUnitcheckerFactAnalyzerRunner(
	options UnitcheckerFactAnalyzerRunnerOptions,
) (PackageFactAnalyzerRunner, error) {
	executable := filepath.Clean(options.Executable)
	if options.Executable == "" || !filepath.IsAbs(executable) {
		return nil, fmt.Errorf(
			"unitchecker executable %q is not a normalized absolute path",
			options.Executable,
		)
	}
	goBinary := options.GoBinary
	if goBinary == "" {
		goBinary = "go"
	}
	if strings.TrimSpace(goBinary) != goBinary || goBinary == "" {
		return nil, fmt.Errorf("unitchecker Go binary is empty or not canonical")
	}
	parallelism := options.Parallelism
	if parallelism == 0 {
		parallelism = defaultUnitcheckerParallelism
	}
	if parallelism < 1 || parallelism > 8 {
		return nil, fmt.Errorf(
			"unitchecker parallelism %d is outside the supported range 1-8",
			parallelism,
		)
	}
	return &unitcheckerFactAnalyzerRunner{
		executable: executable,
		goBinary: goBinary,
		parallelism: parallelism,
		semaphore: make(chan struct{}, 1),
	}, nil
}

func (r *unitcheckerFactAnalyzerRunner) RunPackageFactAnalyzer(
	ctx context.Context,
	request PackageFactAnalyzerRequest,
) ([]PackageFactAnalyzerDiagnostic, error) {
	if ctx == nil {
		return nil, fmt.Errorf("unitchecker execution requires a context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if request.Identity != UnitcheckerPrintfIdentity || request.Analyzer != "printf" {
		return nil, fmt.Errorf(
			"unsupported external fact analyzer %q (%q)",
			request.Analyzer,
			request.Identity,
		)
	}
	if !request.LoadOptions.Tests {
		return nil, fmt.Errorf("unitchecker execution requires test variants")
	}
	if err := validatePackageOverlay(request.LoadOptions.Overlay); err != nil {
		return nil, err
	}
	arguments, flags, err := r.vetArguments(request.LoadOptions)
	if err != nil {
		return nil, err
	}
	// A prefetch never has an overlay, so a request with one runs its own.
	var run *unitcheckerRun
	if len(request.LoadOptions.Overlay) == 0 {
		run = claimUnitcheckerPrefetch(
			ctx,
			unitcheckerRunKey(arguments, request.LoadOptions),
		)
	}
	owned := run == nil
	if owned {
		options := request.LoadOptions
		options.Overlay = unitcheckerOverlay(options.Overlay, request.Sources)
		run = r.start(ctx, arguments, flags, options)
	}
	select {
	case <-run.done:
	case <-ctx.Done():
		// The context stops a process this request started; it returns
		// once the process has stopped. A claimed prefetch is stopped
		// by its run's release.
		if owned {
			<-run.done
		}
		return nil, ctx.Err()
	}
	if contextErr := ctx.Err(); contextErr != nil {
		return nil, contextErr
	}
	if run.setupErr != nil {
		return nil, run.setupErr
	}
	stdout, stderr, runErr := run.stdout, run.stderr, run.err
	diagnostics, decodeErr := decodeUnitcheckerDiagnostics(
		stdout,
		request.Analyzer,
		request.Sources,
	)
	if decodeErr != nil {
		return nil, decodeErr
	}
	if runErr == nil {
		return diagnostics, nil
	}
	var exitErr *exec.ExitError
	// go vet vets nothing when any package fails to load, and vets only
	// the test variant of a package whose test files fail, so after a
	// load with package errors its output is incomplete.
	if errors.As(runErr, &exitErr) && exitErr.ExitCode() == 1 && request.PackageErrors {
		return nil, ErrPackageFactAnalyzerIncomplete
	}
	if errors.As(runErr, &exitErr) && exitErr.ExitCode() == 1 && len(diagnostics) > 0 {
		return diagnostics, nil
	}
	message := strings.TrimSpace(string(stderr))
	if message == "" {
		message = runErr.Error()
	}
	return nil, fmt.Errorf("run external %s analyzer: %s", request.Analyzer, message)
}

// unitcheckerStopDelay bounds how long a stopped go vet may hold its output
// open before its process is killed.
const unitcheckerStopDelay = 5 * time.Second

// unitcheckerRun is one go vet process, started ahead of its request or by
// it.
type unitcheckerRun struct {
	done chan struct{}
	stdout []byte
	stderr []byte
	err error
	setupErr error
}

// unitcheckerPrefetch is the go vet process one run started ahead of its
// request. It travels in that run's context, so only a request of the same
// run can claim it.
type unitcheckerPrefetch struct {
	key string
	mu sync.Mutex
	run *unitcheckerRun
}

type unitcheckerPrefetchContextKey struct{}

// prefetchPackageFactAnalyzer starts the go vet process a later request
// with the same load options would run, so it runs while the packages are
// analyzed. The returned context carries the process, and a request made
// with it, or with a context derived from it, claims the output. The
// returned release, called when the run ends, stops an unclaimed process
// and waits for it to exit, so a run whose analyzer never asks leaves no
// go vet behind. It also reports whether it started a process. A process
// always belongs to the run that started it: a prefetch on a context that
// already carries one starts its own, which shadows the earlier one.
func (r *unitcheckerFactAnalyzerRunner) prefetchPackageFactAnalyzer(
	ctx context.Context,
	options PackageLoadOptions,
) (context.Context, func(), bool) {
	if !options.Tests || len(options.Overlay) != 0 {
		return ctx, func() {}, false
	}
	arguments, flags, err := r.vetArguments(options)
	if err != nil {
		return ctx, func() {}, false
	}
	key := unitcheckerRunKey(arguments, options)
	runContext, cancel := context.WithCancel(ctx)
	run := r.start(runContext, arguments, flags, options)
	prefetch := &unitcheckerPrefetch{key: key, run: run}
	release := sync.OnceFunc(
		func() {
			prefetch.mu.Lock()
			prefetch.run = nil
			prefetch.mu.Unlock()
			cancel()
			<-run.done
		},
	)
	return context.WithValue(ctx, unitcheckerPrefetchContextKey{}, prefetch), release, true
}

// claimUnitcheckerPrefetch takes the process the context's run started
// for this key, if it has not been claimed or released.
func claimUnitcheckerPrefetch(ctx context.Context, key string) *unitcheckerRun {
	prefetch, _ := ctx.Value(unitcheckerPrefetchContextKey{}).(*unitcheckerPrefetch)
	if prefetch == nil {
		return nil
	}
	prefetch.mu.Lock()
	defer prefetch.mu.Unlock()
	if prefetch.key != key {
		return nil
	}
	run := prefetch.run
	prefetch.run = nil
	return run
}

// unitcheckerRunKey identifies a go vet process by its directory, arguments
// and environment, kept apart so that no value can stand in for another.
func unitcheckerRunKey(arguments []string, options PackageLoadOptions) string {
	var key strings.Builder
	for _, section := range
		[][]string{{options.Dir}, arguments, unitcheckerEnvironment(options)} {
		key.WriteString(strconv.Itoa(len(section)))
		for _, value := range section {
			key.WriteString(":" + strconv.Itoa(len(value)) + ":" + value)
		}
		key.WriteString(";")
	}
	return key.String()
}

// vetArguments returns the go vet arguments for a load, without an overlay,
// which start writes, and how many of them are flags before the patterns.
func (r *unitcheckerFactAnalyzerRunner) vetArguments(
	options PackageLoadOptions,
) ([]string, int, error) {
	buildFlags, err := packageBuildFlags(options)
	if err != nil {
		return nil, 0, err
	}
	arguments := []string{
		"vet",
		"-json",
		"-p=" + strconv.Itoa(r.parallelism),
		"-vettool=" + r.executable,
		// Under -trimpath the vet cache would replay output that names
		// another checkout's absolute paths.
		"-trimpath=false",
	}
	arguments = append(arguments, buildFlags...)
	vetPatterns, err := unitcheckerVetPatterns(options.Dir, options.Patterns)
	if err != nil {
		return nil, 0, err
	}
	return append(arguments, vetPatterns...), len(arguments), nil
}

// start runs one go vet process in the background, one at a time.
func (r *unitcheckerFactAnalyzerRunner) start(
	ctx context.Context,
	arguments []string,
	flags int,
	options PackageLoadOptions,
) *unitcheckerRun {
	run := &unitcheckerRun{done: make(chan struct{})}
	go func() {
		defer close(run.done)
		select {
		case r.semaphore <- struct{}{}:
			defer func() {
				<-r.semaphore
			}()
		case <-ctx.Done():
			run.setupErr = ctx.Err()
			return
		}
		overlayPath, cleanup, err := writeUnitcheckerOverlay(options.Overlay)
		if err != nil {
			run.setupErr = err
			return
		}
		defer cleanup()
		full := slices.Clone(arguments)
		if overlayPath != "" {
			// The overlay flag goes before the patterns.
			full = slices.Insert(full, flags, "-overlay=" + overlayPath)
		}
		command := exec.CommandContext(ctx, r.goBinary, full...)
		stopProcessGroupOnCancel(command)
		// A stopped go vet cannot remove its work directory, so each runs
		// in a temporary directory of its own that is removed afterwards.
		// It is made under GOTMPDIR from the environment, resolved against
		// the directory go runs in as go would; a GOTMPDIR set only with
		// go env -w is not read, and the system's is used instead.
		environment := unitcheckerEnvironment(options)
		parent := environmentValue(environment, "GOTMPDIR")
		if parent != "" && !filepath.IsAbs(parent) {
			parent = filepath.Join(options.Dir, parent)
		}
		// go runs in options.Dir, so it gets an absolute path.
		if parent != "" {
			parent, err = filepath.Abs(parent)
			if err != nil {
				run.setupErr = fmt.Errorf("resolve GOTMPDIR: %w", err)
				return
			}
		}
		temporary, err := os.MkdirTemp(parent, "glippy-vet-")
		if err != nil {
			run.setupErr = fmt.Errorf("create go vet temporary directory: %w", err)
			return
		}
		defer func() {
			_ = os.RemoveAll(temporary)
		}()
		command.WaitDelay = unitcheckerStopDelay
		command.Dir = options.Dir
		command.Env = append(environment, "GOTMPDIR=" + temporary)
		stdout := &boundedCommandBuffer{limit: maximumUnitcheckerOutputBytes}
		stderr := &boundedCommandBuffer{limit: maximumUnitcheckerErrorBytes}
		command.Stdout = stdout
		command.Stderr = stderr
		run.err = command.Run()
		// WaitDelay also ends the wait for output that a process go started,
		// such as a cache helper, holds open after go has exited. go's own
		// output is complete once it exits successfully.
		// Output cut at its limit is never complete.
		if errors.Is(run.err, exec.ErrWaitDelay) &&
			command.ProcessState.Success() &&
			!stdout.overflowed &&
			!stderr.overflowed {
			run.err = nil
		}
		run.stdout = stdout.Bytes()
		run.stderr = stderr.Bytes()
	}()
	return run
}

func unitcheckerVetPatterns(directory string, patterns []string) ([]string, error) {
	result := make([]string, 0, len(patterns))
	for _, pattern := range patterns {
		if !strings.HasPrefix(pattern, "file=") {
			result = append(result, pattern)
			continue
		}
		path := strings.TrimPrefix(pattern, "file=")
		if path == "" {
			return nil, fmt.Errorf("unitchecker file query is empty")
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(directory, path)
		}
		relative, err := filepath.Rel(directory, filepath.Dir(filepath.Clean(path)))
		if err != nil ||
			relative == ".." ||
			strings.HasPrefix(relative, ".." + string(filepath.Separator)) {
			return nil, fmt.Errorf(
				"unitchecker file query %q is outside package root %q",
				pattern,
				directory,
			)
		}
		if relative == "." {
			result = append(result, ".")
			continue
		}
		result = append(result, "./" + filepath.ToSlash(relative))
	}
	sort.Strings(result)
	return slices.Compact(result), nil
}

func unitcheckerEnvironment(options PackageLoadOptions) []string {
	environment := packageLoadEnvironment(options)
	values := make(map[string]string, len(environment) + 1)
	for _, entry := range environment {
		name, value, found := strings.Cut(entry, "=")
		if found && name != "" {
			values[name] = value
		}
	}
	values[UnitcheckerModeEnvironment] = UnitcheckerPrintfIdentity
	// As go/packages does, PWD names the load directory: without it, the go
	// command resolves a directory reached through a symlink to its real
	// path, and vet then names files that match no retained source. A load
	// request's directory is always absolute; the go command would ignore
	// a PWD that is not.
	if filepath.IsAbs(options.Dir) {
		values["PWD"] = options.Dir
	}
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	result := make([]string, len(names))
	for index, name := range names {
		result[index] = name + "=" + values[name]
	}
	return result
}

// unitcheckerOverlayFile is the overlay file shape the go command reads; it
// silently ignores any other.
type unitcheckerOverlayFile struct {
	Replace map[string]string
}

// unitcheckerReplacementPrefix starts the name of every overlay replacement
// file, which then holds a digest of the original path. The go build cache
// keys a vet result on file contents and original names, not replacement
// names, so a later run can replay output that names an earlier run's
// replacement; the digest still maps it back.
const unitcheckerReplacementPrefix = "glippy-overlay-"

func unitcheckerReplacementName(path string) string {
	digest := sha256.Sum256([]byte(path))
	return unitcheckerReplacementPrefix + hex.EncodeToString(digest[:]) + ".go"
}

// unitcheckerReplacements maps the replacement file name each retained
// source would have back to that source.
func unitcheckerReplacements(sources PackageSourceSet) map[string]string {
	result := make(map[string]string, len(sources.paths))
	for _, path := range sources.paths {
		result[unitcheckerReplacementName(path)] = path
	}
	return result
}

// unitcheckerSourcePath maps a path vet reports, which names a replacement
// file for an overlaid source, back to the retained source it stands for.
func unitcheckerSourcePath(path string, replacements map[string]string) string {
	path = filepath.Clean(path)
	name := filepath.Base(path)
	if !strings.HasPrefix(name, unitcheckerReplacementPrefix) {
		return path
	}
	if original, found := replacements[name]; found {
		return original
	}
	return path
}

// unitcheckerOverlay returns the overlay entries go vet receives. go vet
// vets whole directories, so it would also compile an unsaved external
// test file beside a queried file that the load never saw; such a file of
// a package named <name>_test is left out, and every other entry, such as
// an unsaved dependency the load built from its buffer, is kept.
func unitcheckerOverlay(overlay map[string][]byte, sources PackageSourceSet) map[string][]byte {
	result := make(map[string][]byte, len(overlay))
	for path, contents := range overlay {
		if _, retained := sources.Lookup(path);
			!retained && strings.HasSuffix(path, "_test.go") {
			parsed, err := parser.ParseFile(
				token.NewFileSet(),
				path,
				contents,
				parser.PackageClauseOnly,
			)
			if err == nil && strings.HasSuffix(parsed.Name.Name, "_test") {
				continue
			}
		}
		result[path] = contents
	}
	return result
}

func writeUnitcheckerOverlay(overlay map[string][]byte) (string, func(), error) {
	if len(overlay) == 0 {
		return "", func() {}, nil
	}
	root, err := os.MkdirTemp("", "glippy-unitchecker-overlay-*")
	if err != nil {
		return "", nil, fmt.Errorf("create unitchecker overlay: %w", err)
	}
	cleanup := func() {
		_ = os.RemoveAll(root)
	}
	paths := make([]string, 0, len(overlay))
	for path := range overlay {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	replacements := make(map[string]string, len(paths))
	for _, path := range paths {
		replacement := filepath.Join(root, unitcheckerReplacementName(path))
		if err := os.WriteFile(replacement, overlay[path], 0o600); err != nil {
			cleanup()
			return "", nil, fmt.Errorf("write unitchecker overlay source: %w", err)
		}
		replacements[path] = replacement
	}
	encoded, err := json.Marshal(unitcheckerOverlayFile{Replace: replacements})
	if err != nil {
		cleanup()
		return "", nil, fmt.Errorf("encode unitchecker overlay: %w", err)
	}
	path := filepath.Join(root, "overlay.json")
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("write unitchecker overlay manifest: %w", err)
	}
	return path, cleanup, nil
}

func decodeUnitcheckerDiagnostics(
	input []byte,
	analyzer string,
	sources PackageSourceSet,
) ([]PackageFactAnalyzerDiagnostic, error) {
	if len(bytes.TrimSpace(input)) == 0 {
		return []PackageFactAnalyzerDiagnostic{}, nil
	}
	type packageOutput struct {
		path string
		raw json.RawMessage
	}
	outputs := make([]packageOutput, 0)
	decoder := json.NewDecoder(bytes.NewReader(input))
	for {
		packages := make(map[string]map[string]json.RawMessage)
		if err := decoder.Decode(&packages); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("decode external %s diagnostics: %w", analyzer, err)
		}
		for packagePath, packageAnalyzers := range packages {
			raw, found := packageAnalyzers[analyzer]
			if found {
				outputs = append(
					outputs,
					packageOutput{path: packagePath, raw: raw},
				)
			}
		}
	}
	sort.Slice(
		outputs,
		func(left, right int) bool {
			return outputs[left].path < outputs[right].path
		},
	)
	result := make([]PackageFactAnalyzerDiagnostic, 0)
	seen := make(map[string]struct{})
	replacements := unitcheckerReplacements(sources)
	for _, output := range outputs {
		var failure struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(output.raw, &failure) == nil && failure.Error != "" {
			return nil, fmt.Errorf(
				"external %s analyzer failed for %q: %s",
				analyzer,
				output.path,
				failure.Error,
			)
		}
		var diagnostics []unitcheckerJSONDiagnostic
		if err := json.Unmarshal(output.raw, &diagnostics); err != nil {
			return nil, fmt.Errorf(
				"decode external %s diagnostics for %q: %w",
				analyzer,
				output.path,
				err,
			)
		}
		for index, diagnostic := range diagnostics {
			mapped, found, err := mapUnitcheckerDiagnostic(
				replacements,
				analyzer,
				diagnostic,
				sources,
			)
			if err != nil {
				return nil, fmt.Errorf(
					"external %s diagnostic %d for %q: %w",
					analyzer,
					index,
					output.path,
					err,
				)
			}
			if !found {
				continue
			}
			encoded, err := json.Marshal(mapped)
			if err != nil {
				return nil, fmt.Errorf("identify external diagnostic: %w", err)
			}
			identity := string(encoded)
			if _, duplicate := seen[identity]; duplicate {
				continue
			}
			seen[identity] = struct{}{}
			result = append(result, mapped)
		}
	}
	sort.Slice(
		result,
		func(left, right int) bool {
			if result[left].Path != result[right].Path {
				return result[left].Path < result[right].Path
			}
			if result[left].Range.Start != result[right].Range.Start {
				return result[left].Range.Start < result[right].Range.Start
			}
			if result[left].Range.End != result[right].Range.End {
				return result[left].Range.End < result[right].Range.End
			}
			return result[left].Message < result[right].Message
		},
	)
	return result, nil
}

func mapUnitcheckerDiagnostic(
	replacements map[string]string,
	analyzer string,
	diagnostic unitcheckerJSONDiagnostic,
	sources PackageSourceSet,
) (PackageFactAnalyzerDiagnostic, bool, error) {
	path, start, found, err := unitcheckerPosition(diagnostic.Posn, sources, replacements)
	if err != nil || !found {
		return PackageFactAnalyzerDiagnostic{}, found, err
	}
	end := start
	if diagnostic.End != "" {
		endPath, resolved, endFound, err := unitcheckerPosition(
			diagnostic.End,
			sources,
			replacements,
		)
		if err != nil {
			return PackageFactAnalyzerDiagnostic{}, false, err
		}
		if !endFound || endPath != path {
			return PackageFactAnalyzerDiagnostic{}, false, fmt.Errorf(
				"diagnostic positions do not belong to one retained source",
			)
		}
		end = resolved
	}
	file, _ := sources.Lookup(path)
	range_ := source.Range{Start: start, End: end}
	if _, valid := file.Slice(range_); !valid {
		return PackageFactAnalyzerDiagnostic{}, false, fmt.Errorf(
			"diagnostic maps to an invalid physical range",
		)
	}
	fixes := make([]PackageFactAnalyzerSuggestedFix, len(diagnostic.SuggestedFixes))
	for fixIndex, suggested := range diagnostic.SuggestedFixes {
		edits := make([]PackageFactAnalyzerEdit, len(suggested.Edits))
		for editIndex, edit := range suggested.Edits {
			editPath := unitcheckerSourcePath(edit.Filename, replacements)
			if editPath != path {
				return PackageFactAnalyzerDiagnostic{}, false, fmt.Errorf(
					"suggested fix %q edit %d belongs to another source file",
					suggested.Message,
					editIndex,
				)
			}
			editRange := source.Range{Start: edit.Start, End: edit.End}
			if _, valid := file.Slice(editRange); !valid {
				return PackageFactAnalyzerDiagnostic{}, false, fmt.Errorf(
					"suggested fix %q edit %d maps to an invalid physical range",
					suggested.Message,
					editIndex,
				)
			}
			edits[editIndex] = PackageFactAnalyzerEdit{
				Path: editPath,
				Range: editRange,
				NewText: edit.New,
			}
		}
		fixes[fixIndex] = PackageFactAnalyzerSuggestedFix{
			Message: suggested.Message,
			Edits: edits,
		}
	}
	return PackageFactAnalyzerDiagnostic{
		Analyzer: analyzer,
		Path: path,
		Range: range_,
		Message: diagnostic.Message,
		SuggestedFixes: fixes,
	}, true, nil
}

func unitcheckerPosition(
	position string,
	sources PackageSourceSet,
	replacements map[string]string,
) (string, int, bool, error) {
	lastColon := strings.LastIndexByte(position, ':')
	if lastColon <= 0 {
		return "", 0, false, fmt.Errorf("invalid position %q", position)
	}
	previousColon := strings.LastIndexByte(position[:lastColon], ':')
	if previousColon <= 0 {
		return "", 0, false, fmt.Errorf("invalid position %q", position)
	}
	line, err := strconv.Atoi(position[previousColon + 1:lastColon])
	if err != nil || line < 1 {
		return "", 0, false, fmt.Errorf("invalid position line in %q", position)
	}
	column, err := strconv.Atoi(position[lastColon + 1:])
	if err != nil || column < 1 {
		return "", 0, false, fmt.Errorf("invalid position column in %q", position)
	}
	path := unitcheckerSourcePath(position[:previousColon], replacements)
	file, found := sources.Lookup(path)
	if !found {
		return path, 0, false, nil
	}
	input := file.Bytes()
	fileSet := token.NewFileSet()
	tokenFile := fileSet.AddFile(path, -1, len(input))
	tokenFile.SetLinesForContent(input)
	if line > tokenFile.LineCount() {
		return "", 0, false, fmt.Errorf("position line is outside %q", path)
	}
	lineStart := tokenFile.Offset(tokenFile.LineStart(line))
	lineEnd := len(input)
	if newline := bytes.IndexByte(input[lineStart:], '\n'); newline >= 0 {
		lineEnd = lineStart + newline
		if lineEnd > lineStart && input[lineEnd - 1] == '\r' {
			lineEnd--
		}
	}
	offset := lineStart + column - 1
	if offset > lineEnd {
		return "", 0, false, fmt.Errorf("position column is outside %q", path)
	}
	if _, valid := file.Slice(source.Range{Start: offset, End: offset}); !valid {
		return "", 0, false, fmt.Errorf("position column is outside %q", path)
	}
	return path, offset, true, nil
}
