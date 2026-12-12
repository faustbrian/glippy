package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestErrorPathSilentPassReportsErrorsThatPass(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"testing"
)

type parseError struct{}

func (*parseError) Error() string { return "parse" }

func parse(s string) (int, error) { return len(s), nil }

func detail(s string) (int, *parseError) { return 0, nil }

func TestReturn(t *testing.T) {
	_, err := parse("a")
	if err != nil {
		return
	}
}

func TestLog(t *testing.T) {
	_, err := parse("a")
	if nil != err {
		t.Logf("parse failed: %v", err)
	} else {
		t.Log("parsed")
	}
}

func TestLoop(t *testing.T) {
	for _, in := range []string{"a", "b"} {
		if _, err := parse(in); err != nil {
			t.Log(err)
			continue
		}
	}
}

func TestSubtest(t *testing.T) {
	t.Run("case", func(t *testing.T) {
		if _, err := detail("a"); err != nil {
			return
		}
	})
}

func BenchmarkParse(b *testing.B) {
	if _, err := parse("a"); (err != nil) {
		b.Log(errors.Unwrap(err))
		return
	}
}

func check(tb testing.TB, s string) {
	if _, err := parse(s); err != nil {
		return
	}
}

func count(t *testing.T) (n int) {
	if _, err := parse("a"); err != nil {
		return
	}
	return 1
}

func TestContinue(t *testing.T) {
	for _, s := range []string{"a"} {
		if _, err := parse(s); err != nil {
			continue
		}
	}
}
`
	result := runErrorPathSilentPass(t, map[string]string{"sample_test.go": input})
	want := []string{
		"err != nil",
		"nil != err",
		"err != nil",
		"err != nil",
		"(err != nil)",
		"err != nil",
		"err != nil",
		"err != nil",
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("error-path-silent-pass diagnostics = %#v", diagnostics)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		start := searchFrom + strings.Index(input[searchFrom:], want[index])
		text := input[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.Range.Start != start || text != want[index] {
			t.Fatalf(
				"diagnostic[%d] = %q at %d, want %q at %d",
				index,
				text,
				diagnostic.Range.Start,
				want[index],
				start,
			)
		}
		searchFrom = diagnostic.Range.End
	}
	first := diagnostics[0]
	if first.Message != "a non-nil error here is never reported as a test failure" ||
		first.Help !=
			"fail with t.Fatal or t.Error, skip with t.Skip when the case cannot run, or say in a comment why the error is expected" ||
		len(first.Fixes) != 0 {
		t.Fatalf("error-path-silent-pass diagnostic = %#v", first)
	}
}

func TestErrorPathSilentPassIgnoresErrorsThatFailOrSkip(t *testing.T) {
	t.Parallel()

	input := `package sample

import "testing"

func parse(s string) (int, error) { return len(s), nil }

func helper() error {
	_, err := parse("a")
	if err != nil {
		return err
	}
	return nil
}

func open(t *testing.T) (n int, err error) {
	n, err = parse("a")
	if err != nil {
		return
	}
	return n, nil
}

func FuzzParse(f *testing.F) {
	f.Fuzz(func(t *testing.T, s string) {
		if _, err := parse(s); err != nil {
			return
		}
	})
}

func TestOutcomes(t *testing.T) {
	_, err := parse("a")
	if err != nil {
		t.Fatal(err)
	}
	if err != nil {
		t.Skip("needs a server")
	}
	if err != nil {
		t.Skipf("needs %s", "a server")
	}
	if err == nil {
		return
	}
	if err != nil {
	}
	if err != nil {
		t.Log(err)
		t.Error(err)
	}
	if err != nil && false {
		return
	}
	n, _ := parse("a")
	if n != 0 {
		return
	}
	var p *int
	if p != nil {
		return
	}
	expectError := func() error {
		if _, err := parse(""); err != nil {
			return err
		}
		return nil
	}
	_ = expectError
	for range 2 {
		if err != nil {
			break
		}
	}
	if err != nil {
		t.Logf("%v", err)
		cleanup()
	}
	check := func(t *testing.T) error {
		if err != nil {
			return err
		}
		return nil
	}
	_ = check
	if err != nil {
		count := 1
		_ = count
	}
	done := make(chan struct{}, 1)
	if err != nil {
		<-done
	}
	hooks := struct{ log func() }{log: func() {}}
	if err != nil {
		hooks.log()
	}
}

func cleanup() {}

func helperWithoutTest() {
	if _, err := parse("a"); err != nil {
		return
	}
}
`
	other := `package sample

import "testing"

func load() error { return nil }

func runner(t *testing.T) {
	if err := load(); err != nil {
		return
	}
}
`
	result := runErrorPathSilentPass(
		t,
		map[string]string{"sample_test.go": input, "other.go": other},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("%s diagnostics = %#v", file.Path, file.Diagnostics)
		}
	}
	rule := rules.NewErrorPathSilentPassRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil) = %#v, %v", findings, err)
	}
}

func runErrorPathSilentPass(t *testing.T, files map[string]string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/silentpass\n\ngo 1.25.0\n",
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"error-path-silent-pass": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 {
		t.Fatalf("fixture = %#v, %v", result, err)
	}
	return result
}
