package rulecatalog_test

import (
	"strings"
	"testing"
)

func TestSwallowedErrorReportsNilErrorsFromErrorBranches(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"log"
)

var errMissing = errors.New("missing")

func load() (int, error) { return 0, nil }

func swallowed() error {
	if _, err := load(); err != nil {
		return nil
	}
	return nil
}

func swallowedReversed() (int, error) {
	_, err := load()
	if nil != err {
		for {
			return 0, (nil)
		}
	}
	return 1, nil
}

func returnsNilErr() error {
	_, err := load()
	if err == nil {
		return err
	}
	return errMissing
}

func elseBranches() (int, error) {
	_, err := load()
	if err != nil {
		log.Print("failed")
	} else {
		return 0, err
	}
	if err == nil {
		return 1, nil
	} else {
		return 2, nil
	}
}

func nested() error {
	_, outer := load()
	if outer != nil {
		if _, inner := load(); inner != nil {
			return nil
		}
	}
	return nil
}

func elseIf(flag bool) (int, error) {
	_, err := load()
	if err == nil {
		return 0, nil
	} else if flag {
		return 3, nil
	}
	if err != nil {
		return 1, err
	} else if flag {
		return 4, err
	}
	return 5, nil
}

func conjunctions(retry bool) error {
	_, err := load()
	if err != nil && retry {
		// first
		return nil
	}
	if retry && (err != nil) {
		// second
		return nil
	}
	if err == nil || retry {
		return err
	} else {
		// third
		return nil
	}
}

func joined(flag bool) error {
	_, err := load()
	if err != nil {
		if flag {
			flag = false
		}
		// joined
		return nil
	}
	return nil
}

var literal = func() error {
	_, err := load()
	if err != nil {
		return nil
	}
	return err
}
`
	result := runOnePedanticRule(t, "swallowed-error", input)
	want := []struct {
		after string
		text string
		message string
	}{
		{
			"func swallowed()",
			"return nil",
			"returns a nil error from the branch where err != nil",
		},
		{
			"func swallowedReversed()",
			"return 0, (nil)",
			"returns a nil error from the branch where err != nil",
		},
		{
			"func returnsNilErr()",
			"return err",
			"returns err from the branch where it is nil",
		},
		{
			"func elseBranches()",
			"return 0, err",
			"returns err from the branch where it is nil",
		},
		{
			"func elseBranches()",
			"return 2, nil",
			"returns a nil error from the branch where err != nil",
		},
		{
			"func nested()",
			"return nil",
			"returns a nil error from the branch where inner != nil",
		},
		{
			"func elseIf(",
			"return 3, nil",
			"returns a nil error from the branch where err != nil",
		},
		{"func elseIf(", "return 4, err", "returns err from the branch where it is nil"},
		{"// first", "return nil", "returns a nil error from the branch where err != nil"},
		{"// second", "return nil", "returns a nil error from the branch where err != nil"},
		{"// third", "return nil", "returns a nil error from the branch where err != nil"},
		{"// joined", "return nil", "returns a nil error from the branch where err != nil"},
		{
			"var literal",
			"return nil",
			"returns a nil error from the branch where err != nil",
		},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("swallowed-error diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].after)
		start += strings.Index(input[start:], want[index].text)
		if diagnostic.RuleID != "swallowed-error" ||
			diagnostic.MessageKey != "swallowed-error" ||
			diagnostic.Message != want[index].message ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].text) {
			t.Fatalf(
				"swallowed-error diagnostic[%d] = %#v, want %#v",
				index,
				diagnostic,
				want[index],
			)
		}
	}
}

func TestSwallowedErrorKeepsHandledAndUnrelatedBranches(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"log"
)

type failure struct{}

func (*failure) Error() string { return "failure" }

func load() (int, error) { return 0, nil }

func loadFailure() *failure { return nil }

func handled() error {
	_, err := load()
	if err != nil {
		log.Print(err)
		return nil
	}
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return nil
		}
		return err
	}
	return nil
}

func noError() int {
	_, err := load()
	if err != nil {
		return 0
	}
	return 1
}

func combined(retry bool) error {
	_, err := load()
	if err != nil == retry {
		return nil
	}
	return err
}

func concrete() error {
	failed := loadFailure()
	if failed != nil {
		return nil
	}
	return nil
}

func reassigned() error {
	_, err := load()
	if err == nil {
		_, err = load()
		return err
	}
	if err == nil {
		for _, err = range []error{nil} {
		}
		return err
	}
	if err == nil {
		pointer := &err
		_ = pointer
		return err
	}
	return nil
}

func shapes() (int, error) {
	_, err := load()
	if err != nil {
		go func() error { return nil }()
		return 0, errors.ErrUnsupported
	}
	if err == nil {
		return 0, nil
	}
	if (load) == nil {
		return 0, nil
	}
	if err == err {
		return 0, nil
	}
	var other error
	if err == nil {
		return 0, other
	}
	if err == nil {
		return 0, (error)(nil)
	}
	return 0, err
}

func closure() error {
	_, err := load()
	reload := func() { _, err = load() }
	if err == nil {
		reload()
		return err
	}
	return nil
}

func pointer() error {
	_, err := load()
	target := &err
	if err == nil {
		*target = errors.ErrUnsupported
		return err
	}
	return nil
}

var errMissingRow = errors.New("missing row")

func examined(flag bool) (int, error) {
	_, err := load()
	if err != nil && errors.Is(err, errMissingRow) {
		return 0, nil
	}
	if err != nil && err.Error() == "eof" {
		return 0, nil
	}
	if err == nil || errors.Is(err, errMissingRow) {
		return 1, nil
	} else {
		return 0, err
	}
}

func tagged() error {
	_, err := load()
	flag := false
	switch flag {
	case err != nil:
		return nil
	}
	return err
}

func rangedClosure() error {
	_, err := load()
	reset := func(errs []error) {
		for _, err = range errs {
		}
	}
	if err == nil {
		reset(nil)
		return err
	}
	return nil
}

func named() (err error) {
	_, err = load()
	if err != nil {
		return
	}
	if err == nil {
		return
	}
	if errors.Unwrap(err) != nil {
		return nil
	}
	return nil
}
`
	result := runOnePedanticRule(t, "swallowed-error", input)
	if diagnostics := result.Files[0].Diagnostics; len(diagnostics) != 0 {
		t.Fatalf("swallowed-error near misses = %#v", diagnostics)
	}
}

func BenchmarkSwallowedErrorPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"swallowed-error",
		"package sample\nfunc load() error { return nil }\nfunc run() error {\n\tif err := load(); err != nil {\n\t\treturn nil\n\t}\n\treturn nil\n}\n",
	)
}
