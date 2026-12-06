package rulecatalog_test

import "testing"

const freshErrorComparisonInput = `package sample

import (
	"errors"
	"fmt"
)

var ErrNotFound = errors.New("not found")

var ErrTarget = errors.New("target")

func direct(err error) bool {
	return err == fmt.Errorf("lookup: %w", ErrNotFound)
}

func reversed(err error) bool {
	return errors.New("gone") != err
}

func joined(err error) bool {
	return err == errors.Join(ErrNotFound, fmt.Errorf("extra"))
}

func local(err error) bool {
	wrapped := fmt.Errorf("lookup: %w", ErrNotFound)
	return err == wrapped
}

func declared(err error) bool {
	var built = errors.New("built")
	return built == err
}

func notNil() bool {
	return fmt.Errorf("x") != nil
}

func switched(err error) string {
	switch err {
	case fmt.Errorf("lookup: %w", ErrNotFound):
		return "missing"
	}
	return ""
}

func switchedTag() string {
	switch errors.New("x") {
	case ErrTarget:
		return "same"
	}
	return ""
}

func sentinel(err error) bool {
	return err == ErrNotFound
}

func wrappedIs(err error) bool {
	return errors.Is(err, ErrNotFound)
}

func joinedNil(err, other error) bool {
	return err == errors.Join(err, other)
}

func reassigned(err error) bool {
	current := fmt.Errorf("x")
	current = err
	return err == current
}

func addressed(err error, set func(*error)) bool {
	held := fmt.Errorf("x")
	set(&held)
	return err == held
}

func self() bool {
	same := fmt.Errorf("x")
	return same == same
}

func ranged(errs []error, err error) bool {
	looped := fmt.Errorf("x")
	for _, looped = range errs {
	}
	return err == looped
}

func tagless(err error) bool {
	switch {
	case err != nil:
		return true
	}
	return false
}

func paired(err error) bool {
	first, second := fmt.Errorf("a"), 1
	_ = second
	return err == first
}

func other(err error) bool {
	value := compute()
	return err == value
}

func compute() error { return nil }

func injected(run func(error) error) bool {
	want := errors.New("injected")
	got := run(want)
	return got == want
}

func captured(err error) func() bool {
	kept := fmt.Errorf("x")
	return func() bool { return err == kept }
}

var isMissing = func(err error) bool {
	return err == fmt.Errorf("lookup: %w", ErrTarget)
}

func bothFresh() bool {
	return fmt.Errorf("a") == errors.New("a")
}

func shadowed(err error) bool {
	errors := struct{ New func(string) error }{New: func(string) error { return nil }}
	return err == errors.New("x")
}

func closureAssigns(err error, other error) bool {
	changed := fmt.Errorf("x")
	reset := func() { changed = other }
	reset()
	return err == changed
}

func closureAddresses(err error, set func(*error)) bool {
	pointed := fmt.Errorf("x")
	func() { set(&pointed) }()
	return err == pointed
}

func selfSwitch() int {
	e := fmt.Errorf("x")
	switch e {
	case e:
		return 1
	}
	return 0
}

func localSwitches() int {
	tagged := fmt.Errorf("x")
	switch tagged {
	case ErrTarget:
		return 1
	}
	listed := errors.New("y")
	if ErrNotFound == listed {
		return 2
	}
	switch ErrNotFound {
	case listed:
		return 3
	}
	return 0
}

type holder struct{ err error }

func stored(h *holder, err error, a, b int) bool {
	h.err = fmt.Errorf("x")
	return a+b > 0 && err == h.err
}
`

func TestFreshErrorComparisonReportsNewErrors(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "fresh-error-comparison", freshErrorComparisonInput)
	assertRuleRanges(
		t,
		freshErrorComparisonInput,
		result,
		"fresh-error-comparison",
		"fresh-error-comparison",
		[]string{
			"err == fmt.Errorf(\"lookup: %w\", ErrNotFound)",
			"errors.New(\"gone\") != err",
			"err == errors.Join(ErrNotFound, fmt.Errorf(\"extra\"))",
			"err == wrapped",
			"built == err",
			"fmt.Errorf(\"x\") != nil",
			"fmt.Errorf(\"lookup: %w\", ErrNotFound)",
			"ErrTarget",
			"err == first",
			"err == kept",
			"err == fmt.Errorf(\"lookup: %w\", ErrTarget)",
			"fmt.Errorf(\"a\") == errors.New(\"a\")",
			"ErrTarget",
			"ErrNotFound == listed",
			"listed",
		},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"fmt.Errorf(\"lookup: %w\", ErrNotFound) is a new error value, so this comparison is always false" ||
		result.Files[0].Diagnostics[1].Message !=
			"errors.New(\"gone\") is a new error value, so this comparison is always true" {
		t.Fatalf("fresh-error-comparison messages = %#v", result.Files[0].Diagnostics)
	}
}
