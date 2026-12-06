package rulecatalog_test

import (
	"testing"
)

const uncheckedFileCloseInput = `package sample

import (
	"bufio"
	"fmt"
	"io"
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
			"noisy.Close()",
			"done.Close()",
			"ending.Close()",
			"bare.Close()",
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
