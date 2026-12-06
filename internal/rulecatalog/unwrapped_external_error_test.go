package rulecatalog_test

import (
	"strings"
	"testing"
)

func TestUnwrappedExternalErrorReportsBareExternalErrors(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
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
