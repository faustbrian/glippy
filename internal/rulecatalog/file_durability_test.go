package rulecatalog_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const uncheckedFileCloseInput = `package sample

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
)

func deferred(path string, data []byte) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.Write(data)
	return err
}

func statement(path string, text string) error {
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = out.WriteString(text)
	out.Close()
	return err
}

func blank(path string, source io.Reader) error {
	target, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(target, source)
	_ = target.Close()
	return err
}

func deferredLiteral(path string) error {
	temp, err := os.CreateTemp("", "x")
	if err != nil {
		return err
	}
	defer func() { _ = temp.Close() }()
	buffered := bufio.NewWriter(temp)
	fmt.Fprintln(buffered, path)
	return buffered.Flush()
}

func checked(path string, data []byte) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

func safetyNet(path string, data []byte) (err error) {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return nil
}

func synced(path string, data []byte) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		return err
	}
	return file.Sync()
}

func readOnly(path string) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

func notWritten(path string) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return nil
}

func returned(path string) (*os.File, error) {
	file, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	_, _ = file.WriteString("header")
	return file, nil
}

func stored(path string, files map[string]*os.File) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	files[path] = file
	defer file.Close()
	_, err = file.WriteString("x")
	return err
}

func variableFlag(path string, flag int) error {
	file, err := os.OpenFile(path, flag, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.WriteString("x")
	return err
}

func declared(path string) error {
	var declaredFile, err = os.Create(path)
	if err != nil {
		return err
	}
	defer declaredFile.Close()
	_, err = declaredFile.WriteString("x")
	return err
}

func pair(left, right string) error {
	first, err := os.Create(left)
	if err != nil {
		return err
	}
	second, err := os.Create(right)
	if err != nil {
		return err
	}
	defer second.Close()
	defer first.Close()
	_, _ = first.WriteString("x")
	_, err = second.WriteString("y")
	return err
}

func reopened(path string) error {
	again, err := os.Create(path)
	if err != nil {
		return err
	}
	_ = again.Close()
	again, err = os.Create(path)
	if err != nil {
		return err
	}
	_, err = again.WriteString("x")
	return err
}

func methodValue(path string) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	write := file.WriteString
	_, err = write("x")
	return err
}

func copied(path string) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	var alias = file
	defer file.Close()
	_, err = alias.WriteString("x")
	return err
}

func failing(path string, data []byte) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	switch {
	case len(data) == 0:
		file.Close()
		return io.ErrUnexpectedEOF
	}
	return finish(file)
}

func finish(file *os.File) error { return file.Close() }

func release(file *os.File) { file.Close() }

func failingThenReleased(path string, data []byte) error {
	kept, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := kept.Write(data); err != nil {
		_ = kept.Close()
		fmt.Println("write failed")
		return err
	}
	_, _ = kept.WriteString("tail")
	return nil
}

func failingInLiteral(path string, data []byte) func() error {
	return func() error {
		inner, err := os.Create(path)
		if err != nil {
			return err
		}
		if _, err := inner.Write(data); err != nil {
			inner.Close()
			return err
		}
		_, _ = inner.WriteString("tail")
		return nil
	}
}

func failingSelect(path string, data []byte, stop chan struct{}) error {
	waiting, err := os.Create(path)
	if err != nil {
		return err
	}
	_, _ = waiting.Write(data)
	select {
	case <-stop:
		waiting.Close()
		return io.ErrClosedPipe
	default:
	}
	_, _ = waiting.WriteString("tail")
	return nil
}

func failingDeferred(path string, data []byte) error {
	deferredInBranch, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := deferredInBranch.Write(data); err != nil {
		defer deferredInBranch.Close()
		return err
	}
	_, _ = deferredInBranch.WriteString("tail")
	return nil
}

func failingNilReturn(path string, data []byte) error {
	nilled, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := nilled.Write(data); err != nil {
		nilled.Close()
		return nil
	}
	_, _ = nilled.WriteString("tail")
	return nil
}

func selected(path string, data []byte, stop chan struct{}) error {
	chosen, err := os.Create(path)
	if err != nil {
		return err
	}
	_, _ = chosen.Write(data)
	select {
	case <-stop:
		chosen.Close()
		return io.ErrClosedPipe
	default:
	}
	return finish(chosen)
}

func logged(path string, data []byte) error {
	noisy, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := noisy.Write(data); err != nil {
		noisy.Close()
		fmt.Println(err)
	}
	return nil
}

func device(data []byte) error {
	stderr, err := os.OpenFile("/dev/stderr", os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	defer stderr.Close()
	_, err = stderr.Write(data)
	return err
}

func succeeding(path string, data []byte) error {
	done, err := os.Create(path)
	if err != nil {
		return err
	}
	_, _ = done.Write(data)
	done.Close()
	return nil
}

func lastStatement(path string, data []byte) {
	ending, err := os.Create(path)
	if err != nil {
		return
	}
	_, _ = ending.Write(data)
	ending.Close()
}

func bareReturn(path string, data []byte) (err error) {
	bare, err := os.Create(path)
	if err != nil {
		return
	}
	_, err = bare.Write(data)
	bare.Close()
	return
}

func readBack(path string) ([]byte, error) {
	both, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	defer both.Close()
	return io.ReadAll(both)
}

func decoded(path string, value any) error {
	source, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer source.Close()
	return json.NewDecoder(source).Decode(value)
}

func copiedOut(path string, sink io.Writer) error {
	origin, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer origin.Close()
	_, err = io.Copy(sink, origin)
	return err
}

type sinkWriter struct{ out io.Writer }

func newSink(out io.Writer) *sinkWriter { return &sinkWriter{out: out} }

func wrapped(path string) (*sinkWriter, error) {
	held, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	defer held.Close()
	return newSink(held), nil
}

func spread(path string, parts ...io.Writer) error {
	return nil
}

func expanded(path string) error {
	given, err := os.Create(path)
	if err != nil {
		return err
	}
	defer given.Close()
	if err := spread(path, given); err != nil {
		return err
	}
	return nil
}

func listed(path string) error {
	inList, err := os.Create(path)
	if err != nil {
		return err
	}
	defer inList.Close()
	return spread(path, []io.Writer{inList}...)
}

func assignedLater(path string) error {
	var later *os.File
	var err error
	later, err = os.Create(path)
	if err != nil {
		return err
	}
	defer later.Close()
	_, err = later.WriteString("x")
	return err
}

func elseFailure(path string, data []byte, ok bool) error {
	branch, err := os.Create(path)
	if err != nil {
		return err
	}
	_, _ = branch.Write(data)
	if ok {
		return branch.Close()
	} else {
		branch.Close()
		fmt.Println("giving up")
		return io.ErrShortWrite
	}
}

func fatal(path string, data []byte) {
	ended, err := os.Create(path)
	if err != nil {
		log.Fatal(err)
	}
	if _, err := ended.Write(data); err != nil {
		ended.Close()
		log.Fatalf("write: %v", err)
	}
	_, _ = ended.WriteString("tail")
}

func panicked(path string, data []byte) {
	thrown, err := os.Create(path)
	if err != nil {
		panic(err)
	}
	if _, err := thrown.Write(data); err != nil {
		thrown.Close()
		panic(err)
	}
	_, _ = thrown.WriteString("tail")
}

func counted(path string, data []byte) int {
	tally, err := os.Create(path)
	if err != nil {
		return -1
	}
	if _, err := tally.Write(data); err != nil {
		tally.Close()
		return -1
	}
	_, _ = tally.WriteString("tail")
	return len(data)
}

type holder struct{ out *bufio.Writer }

func held(path string, h *holder) error {
	stored, err := os.Create(path)
	if err != nil {
		return err
	}
	defer stored.Close()
	h.out = bufio.NewWriter(stored)
	return nil
}

func converted(path string) error {
	asWriter, err := os.Create(path)
	if err != nil {
		return err
	}
	defer asWriter.Close()
	_, err = io.Writer(asWriter).Write(nil)
	return err
}

func appended(path string, files []*os.File) []*os.File {
	collected, err := os.Create(path)
	if err != nil {
		return files
	}
	defer collected.Close()
	return append(files, collected)
}

func switchInit(path string, data []byte) {
	initClosed, err := os.Create(path)
	if err != nil {
		return
	}
	_, _ = initClosed.WriteString("tail")
	switch initClosed.Close(); {
	}
}

func exited(path string, data []byte) {
	gone, err := os.Create(path)
	if err != nil {
		os.Exit(1)
	}
	if _, err := gone.Write(data); err != nil {
		gone.Close()
		os.Exit(1)
	}
	_, _ = gone.WriteString("tail")
}

func check(_ int, err error) {
	if err != nil {
		panic(err)
	}
}

func nestedCall(path string) {
	argument, err := os.Create(path)
	if err != nil {
		return
	}
	defer argument.Close()
	check(io.WriteString(argument, "x"))
}

func checkSink(*sinkWriter) error { return nil }

func openSink(path string) (_ *sinkWriter, err error) {
	sinkFile, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = sinkFile.Close()
		}
	}()
	sink := newSink(sinkFile)
	if err = checkSink(sink); err != nil {
		return nil, err
	}
	return sink, nil
}

func sinkFor(path string) (*sinkWriter, error) {
	heldFile, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	defer heldFile.Close()
	sink := newSink(heldFile)
	return sink, nil
}

func storedWriter(path string, h *holder) {
	fieldFile, err := os.Create(path)
	if err != nil {
		return
	}
	defer fieldFile.Close()
	writer := bufio.NewWriter(fieldFile)
	if h.out != nil {
		writer = bufio.NewWriter(fieldFile)
	}
	h.out = writer
}

func lock(*os.File) error { return nil }

func locked(path string) error {
	lockFile, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer lockFile.Close()
	if err := lock(lockFile); err != nil {
		return err
	}
	return nil
}

func succeeded(path string, data []byte) error {
	positive, err := os.Create(path)
	if err != nil {
		return err
	}
	_, err = positive.Write(data)
	if err == nil {
		_, _ = positive.WriteString("tail")
	} else {
		positive.Close()
		return err
	}
	return positive.Close()
}

func exitElse(path string, data []byte, ok bool) {
	leaving, err := os.Create(path)
	if err != nil {
		os.Exit(1)
	}
	_, _ = leaving.Write(data)
	if ok {
		_, _ = leaving.WriteString("tail")
	} else {
		leaving.Close()
		fmt.Println("abandoned")
		os.Exit(2)
	}
	_, _ = leaving.WriteString("end")
}

func panicElse(path string, data []byte, ok bool) {
	aborted, err := os.Create(path)
	if err != nil {
		return
	}
	_, _ = aborted.Write(data)
	if ok {
		_, _ = aborted.WriteString("tail")
	} else {
		aborted.Close()
		panic("abandoned")
	}
}

func nilElse(path string, data []byte, ok bool) error {
	quiet, err := os.Create(path)
	if err != nil {
		return err
	}
	_, _ = quiet.Write(data)
	if ok {
		_, _ = quiet.WriteString("tail")
	} else {
		quiet.Close()
		return nil
	}
	return nil
}

func literalElse(path string, data []byte, ok bool) func() error {
	return func() error {
		literalFile, err := os.Create(path)
		if err != nil {
			return err
		}
		_, _ = literalFile.Write(data)
		if ok {
			_, _ = literalFile.WriteString("tail")
		} else {
			literalFile.Close()
			return io.ErrShortWrite
		}
		return nil
	}
}

func countElse(path string, data []byte, ok bool) int {
	counter, err := os.Create(path)
	if err != nil {
		return -1
	}
	_, _ = counter.Write(data)
	if ok {
		_, _ = counter.WriteString("tail")
	} else {
		counter.Close()
		return -1
	}
	return len(data)
}

func compared(path string) error {
	maybe, err := os.Create(path)
	if maybe != nil {
		defer maybe.Close()
	}
	if err != nil {
		return err
	}
	_, err = maybe.WriteString("x")
	return err
}
`

func TestUncheckedFileCloseReportsDiscardedCloses(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "unchecked-file-close", uncheckedFileCloseInput)
	assertRuleRanges(
		t,
		uncheckedFileCloseInput,
		result,
		"unchecked-file-close",
		"unchecked-file-close",
		[]string{
			"file.Close()",
			"out.Close()",
			"target.Close()",
			"temp.Close()",
			"declaredFile.Close()",
			"second.Close()",
			"first.Close()",
			"done.Close()",
			"ending.Close()",
			"bare.Close()",
			"given.Close()",
			"later.Close()",
			"initClosed.Close()",
			"argument.Close()",
			"quiet.Close()",
			"counter.Close()",
			"maybe.Close()",
		},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"file.Close() discards the error that reports whether data written to the file reached it" {
		t.Fatalf(
			"unchecked-file-close message = %q",
			result.Files[0].Diagnostics[0].Message,
		)
	}
}

const inPlaceFileRewriteInput = `package sample

import (
	"os"
	"path/filepath"
)

const statePath = "state.json"

var configPath = "config.toml"

type store struct{ path string }

func loadState() ([]byte, error) { return os.ReadFile(statePath) }

func saveState(data []byte) error { return os.WriteFile(statePath, data, 0o600) }

func loadConfig() (*os.File, error) { return os.Open(configPath) }

func saveConfig() error {
	file, err := os.Create(configPath)
	if err != nil {
		return err
	}
	return file.Close()
}

func (s store) load() ([]byte, error) {
	file, err := os.OpenFile(s.path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return nil, nil
}

func (s store) save() error {
	file, err := os.OpenFile(s.path, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	return file.Close()
}

func bump(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

func variableFlag(flag int) error {
	file, err := os.OpenFile(statePath, flag, 0o600)
	if err != nil {
		return err
	}
	return file.Close()
}

func writeOnlyOpen(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	return file.Close()
}

func readWrite(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	return file.Close()
}

type job struct{ Path string }

func move(from, to job) error {
	data, err := os.ReadFile(from.Path)
	if err != nil {
		return err
	}
	return os.WriteFile(to.Path, data, 0o600)
}

func batch(items []job, i, j int) error {
	_, _ = os.ReadFile(items[i].Path)
	return os.WriteFile(items[j].Path, nil, 0o600)
}

func called(next func() job) error {
	_, _ = os.ReadFile(next().Path)
	return os.WriteFile(next().Path, nil, 0o600)
}

func touch(current job) error {
	_, _ = os.ReadFile(current.Path)
	return os.WriteFile(current.Path, nil, 0o600)
}

func pointed(current *job) error {
	_, _ = os.ReadFile((*current).Path)
	return os.WriteFile(current.Path, nil, 0o600)
}

type settings struct{ inner job }

func (s *settings) read() ([]byte, error) { return os.ReadFile(s.inner.Path) }

func (s *settings) write(data []byte) error { return os.WriteFile(s.inner.Path, data, 0o600) }

type pair struct{ in, out job }

func (p *pair) load() ([]byte, error) { return os.ReadFile(p.in.Path) }

func (p *pair) save(b []byte) error { return os.WriteFile(p.out.Path, b, 0o600) }

type transfer struct{ Source, Target job }

func relay(j transfer) error {
	data, err := os.ReadFile(j.Source.Path)
	if err != nil {
		return err
	}
	return os.WriteFile(j.Target.Path, data, 0o600)
}

func writeOnly(data []byte) error { return os.WriteFile("report.txt", data, 0o600) }

func appendOnly(data []byte) error {
	file, err := os.OpenFile(statePath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return file.Close()
}

func otherParameter(path string) error { return os.WriteFile(path, nil, 0o600) }

func joined(directory string) error {
	_, _ = os.ReadFile(filepath.Join(directory, "a"))
	return os.WriteFile(filepath.Join(directory, "a"), nil, 0o600)
}

func replaced(data []byte) error {
	temp := statePath + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, statePath)
}
`

func TestInPlaceFileRewriteReportsTruncatingRewritesOfReadPaths(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "in-place-file-rewrite", inPlaceFileRewriteInput)
	assertRuleRanges(
		t,
		inPlaceFileRewriteInput,
		result,
		"in-place-file-rewrite",
		"in-place-file-rewrite",
		[]string{
			"os.WriteFile(statePath, data, 0o600)",
			"os.Create(configPath)",
			"os.OpenFile(s.path, os.O_WRONLY|os.O_TRUNC, 0o600)",
			"os.WriteFile(path, append(data, '\\n'), 0o600)",
			"os.WriteFile(current.Path, nil, 0o600)",
			"os.WriteFile(current.Path, nil, 0o600)",
			"os.WriteFile(s.inner.Path, data, 0o600)",
		},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"os.WriteFile truncates statePath, which this package also reads, so a crash during the write leaves it empty or half written" {
		t.Fatalf(
			"in-place-file-rewrite message = %q",
			result.Files[0].Diagnostics[0].Message,
		)
	}
}

func TestFileDurabilityRulesReadFlagsFromTheTargetPlatform(t *testing.T) {
	t.Parallel()

	input := `package sample

import "os"

const statePath = "state.json"

func load() (*os.File, error) { return os.OpenFile(statePath, os.O_RDONLY, 0) }

func save(data []byte) error {
	file, err := os.OpenFile(statePath, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.Write(data)
	return err
}
`
	for _, goos := range []string{"linux", "darwin", "windows"} {
		root := t.TempDir()
		writeFixture(
			t,
			filepath.Join(root, "go.mod"),
			"module example.com/durability\n\ngo 1.25.0\n",
		)
		writeFixture(t, filepath.Join(root, "sample.go"), input)
		registry, err := rulecatalog.NewRegistry()
		if err != nil {
			t.Fatal(err)
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"unchecked-file-close": rules.SeverityWarn,
					"in-place-file-rewrite": rules.SeverityWarn,
				},
				SourceGoVersion: "go1.25",
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				ModuleMode: analysis.ModuleReadonly,
				GOOS: goos,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		var found []string
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				found = append(found, diagnostic.RuleID)
			}
		}
		if !slices.Equal(found, []string{"in-place-file-rewrite", "unchecked-file-close"}) {
			t.Fatalf(
				"%s diagnostics = %v, load %#v",
				goos,
				found,
				result.LoadDiagnostics,
			)
		}
	}
}
