package rulecatalog_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestUnwrappedExternalErrorReportsBareExternalErrors(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"io"
	"os"
	"strconv"
)

func direct(path string) error {
	return os.Remove(path)
}

func through(text string) (int, error) {
	value, err := strconv.Atoi(text)
	if err != nil {
		return 0, err
	}
	return value, nil
}

func declared(reader io.Reader) error {
	var _, err = reader.Read(nil)
	return (err)
}

var literal = func(path string) error {
	_, err := os.Stat(path)
	return err
}

func forwarded(text string) (int, error) {
	return strconv.Atoi(text)
}

func bare(path string) (err error) {
	err = os.Remove(path)
	return
}

func logged(text string, done chan struct{}) (int, error) {
	value, err := strconv.Atoi(text)
	if err != nil {
		fmt.Println(err)
	}
	if err != nil {
		<-done
	}
	if len(text) != 0 {
		return 0, nil
	}
	if value != 0 {
		return value, err
	}
	// final
	return value, err
}

func nested(text string) (int, error) {
	value, err := strconv.Atoi(text)
	if err != nil {
		return 0, nil
	}
	if value > 0 {
		return value, err
	}
	return value, nil
}
`
	result := runOnePedanticRule(t, "unwrapped-external-error", input)
	want := []struct {
		after string
		text string
		callee string
	}{
		{"func direct", "os.Remove(path)", "os.Remove"},
		{"func through", "err", "strconv.Atoi"},
		{"func declared", "err", "io.Read"},
		{"var literal", "err\n", "os.Stat"},
		{"func forwarded", "strconv.Atoi(text)", "strconv.Atoi"},
		{"func bare", "return", "os.Remove"},
		{"if value != 0", "err", "strconv.Atoi"},
		{"// final", "err", "strconv.Atoi"},
		{"if value > 0", "err", "strconv.Atoi"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("unwrapped-external-error diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].after)
		start += strings.Index(input[start:], "return")
		start += strings.Index(input[start:], want[index].text)
		end := start + len(strings.TrimSuffix(want[index].text, "\n"))
		if diagnostic.RuleID != "unwrapped-external-error" ||
			diagnostic.MessageKey != "unwrapped-external-error" ||
			diagnostic.Message !=
				"returns the error from " +
					want[index].callee +
					" without saying which operation failed" ||
			diagnostic.Help != `wrap it with fmt.Errorf("...: %w", err)` ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != end {
			t.Fatalf(
				"unwrapped-external-error diagnostic[%d] = %#v, want %#v",
				index,
				diagnostic,
				want[index],
			)
		}
	}
}

func TestUnwrappedExternalErrorKeepsWrappedAndLocalErrors(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
)

var errLocal = errors.New("local")

func local() error { return errLocal }

func wrapped(path string) error {
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	err := os.Remove(path)
	err = local()
	return err
}

func constructors(first, second error) error {
	if first != nil {
		return errors.Join(first, second)
	}
	err := errors.New("x")
	if second != nil {
		return errors.Unwrap(second)
	}
	return err
}

func parameter(err error) error {
	return err
}

func canceled(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return context.Cause(ctx)
}

func noError() int {
	return len(os.Args)
}

func later(path string) error {
	var err error
	if path == "" {
		return err
	}
	err = os.Remove(path)
	_ = err
	go func() { _ = os.Remove(path) }()
	return nil
}

func multiple() (a, b error) {
	a, b = errLocal, errLocal
	var c, d = errLocal, errLocal
	_, _ = c, d
	return
}

func deferredWrap(path string) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("remove %s: %w", path, err)
		}
	}()
	return os.Remove(path)
}

func deferredPointer(path string) (err error) {
	defer annotate(&err)
	return os.Remove(path)
}

func annotate(*error) {}

func checkedFirst(text string) (int, error) {
	value, err := strconv.Atoi(text)
	if err != nil {
		return 0, fmt.Errorf("parse %q: %w", text, err)
	}
	return value, err
}

func checkedClauses(text string, done chan struct{}) (int, error) {
	switch {
	case text != "":
		value, err := strconv.Atoi(text)
		if err != nil {
			return 0, fmt.Errorf("parse: %w", err)
		}
		return value, err
	}
	select {
	case <-done:
		value, err := strconv.Atoi(text)
		if err != nil {
			return 0, fmt.Errorf("parse: %w", err)
		}
		return value, err
	}
}

func checkedPanic(text string) (int, error) {
	value, err := strconv.Atoi(text)
	if err != nil {
		panic(err)
	}
	return value, err
}

func checkedLoop(texts []string) error {
	var err error
	for _, text := range texts {
		_, err = strconv.Atoi(text)
		if err != nil {
			continue
		}
		return err
	}
	return nil
}

func deferredLog(path string) (err error) {
	defer fmt.Println(err)
	err = os.Remove(path)
	if err != nil {
		return fmt.Errorf("remove: %w", err)
	}
	return nil
}

type holder struct{ err error }

func value(h *holder, path string) error {
	err := errLocal
	h.err = os.Remove(path)
	return err
}

func builtin() error {
	var values []int
	_ = append(values, 1)
	return error(nil)
}
`
	result := runOnePedanticRule(t, "unwrapped-external-error", input)
	if diagnostics := result.Files[0].Diagnostics; len(diagnostics) != 0 {
		t.Fatalf("unwrapped-external-error near misses = %#v", diagnostics)
	}
}

func BenchmarkUnwrappedExternalErrorPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"unwrapped-external-error",
		"package sample\nimport \"os\"\nfunc run(path string) error { return os.Remove(path) }\n",
	)
}

func TestUnwrappedExternalErrorHonorsIgnoreCalls(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"sample.go": "package sample\n\nimport (\n\t\"io\"\n\t\"os\"\n\t\"strconv\"\n)\n\n" +
			"func remove(path string) error { return os.Remove(path) }\n\n" +
			"func parse(text string) (int, error) { return strconv.Atoi(text) }\n\n" +
			"func read(reader io.Reader) error {\n\t_, err := reader.Read(nil)\n\treturn err\n}\n\n" +
			"func stat(path string) error {\n\t_, err := os.Stat(path)\n\treturn err\n}\n",
	}
	result := runRuleWithOptions(
		t,
		"unwrapped-external-error",
		files,
		map[string]rules.OptionValue{
			"include-tests": rules.BooleanOption(false),
			"ignore-calls": rules.StringsOption(
				[]string{"os.Remove", "strconv", "(io.Reader).*"},
			),
		},
	)
	var messages []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			messages = append(messages, diagnostic.Message)
		}
	}
	if len(messages) != 1 || !strings.Contains(messages[0], "os.Stat") {
		t.Fatalf("ignore-calls diagnostics = %q", messages)
	}
}
