package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const discardedErrorDeferGoInput = `package sample

import (
	"errors"
	"fmt"
	"net/http"
	"os"
)

type store struct{}

func (store) Save() error { return nil }

type closer struct{}

func (closer) Close() error { return nil }
func (closer) Flush() error { return nil }

type logger struct{}

func (logger) Printf(string, ...any) error { return nil }
func (logger) Fprintf(string, ...any) error { return nil }
func (logger) Fingerprint() error { return nil }
func (logger) Eprintln(...any) error { return nil }

func fail() error { return errors.New("failed") }
func quiet() {}

func scheduled(s store) {
	defer fail()
	go fail()
	defer s.Save()
	go s.Save()
}

func standard(resp *http.Response, c closer, l logger) {
	defer resp.Body.Close()
	defer c.Close()
	defer c.Flush()
	defer os.Remove("x")
	defer os.RemoveAll("x")
	defer os.Setenv("A", "b")
	defer os.Unsetenv("A")
	defer os.Stdout.Sync()
	defer l.Printf("x")
	defer l.Fprintf("x")
	defer l.Fingerprint()
	defer l.Eprintln("x")
	go c.Close()
	defer fmt.Println("done")
}

func statements(c closer) {
	c.Close()
}

func literals() {
	defer quiet()
	defer func() {
		fail()
	}()
	go func() {}()
}
`

func runDiscardedErrorDeferGo(t *testing.T, options map[string]rules.OptionValue) []string {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/discardederrordefer\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), discardedErrorDeferGoInput)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	runOptions := analysis.RunOptions{
		Presets: []rules.Preset{},
		Overrides: map[string]rules.Severity{"discarded-error": rules.SeverityWarn},
		SourceGoVersion: "go1.25",
	}
	if options != nil {
		runOptions.RuleOptions = map[string]rules.OptionSet{
			"discarded-error": rules.NewOptionSet(options),
		}
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		runOptions,
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != "discarded-error" {
				t.Fatalf("unexpected diagnostic %#v", diagnostic)
			}
			got = append(
				got,
				discardedErrorDeferGoInput[diagnostic.
					Range.
					Start:diagnostic.Range.End],
			)
		}
	}
	return got
}

func TestDiscardedErrorReportsDeferAndGoCalls(t *testing.T) {
	t.Parallel()

	got := runDiscardedErrorDeferGo(t, nil)
	want := []string{
		"fail()",
		"fail()",
		"s.Save()",
		"s.Save()",
		"l.Fingerprint()",
		"c.Close()",
		"fail()",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diagnostics = %q, want %q", got, want)
	}
}

func TestDiscardedErrorEmptyExcludeListReportsStandardCalls(t *testing.T) {
	t.Parallel()

	got := runDiscardedErrorDeferGo(
		t,
		map[string]rules.OptionValue{"exclude-calls": rules.StringsOption([]string{})},
	)
	want := []string{
		"fail()",
		"fail()",
		"s.Save()",
		"s.Save()",
		"resp.Body.Close()",
		"c.Close()",
		"c.Flush()",
		"os.Remove(\"x\")",
		"os.RemoveAll(\"x\")",
		"os.Setenv(\"A\", \"b\")",
		"os.Unsetenv(\"A\")",
		"os.Stdout.Sync()",
		"l.Printf(\"x\")",
		"l.Fprintf(\"x\")",
		"l.Fingerprint()",
		"l.Eprintln(\"x\")",
		"c.Close()",
		"c.Close()",
		"fail()",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diagnostics = %q, want %q", got, want)
	}
}

func TestDiscardedErrorDeferAndGoCanBeTurnedOff(t *testing.T) {
	t.Parallel()

	noDefer := runDiscardedErrorDeferGo(
		t,
		map[string]rules.OptionValue{"include-defer": rules.BooleanOption(false)},
	)
	if want := []string{"fail()", "s.Save()", "c.Close()", "fail()"};
		!reflect.DeepEqual(noDefer, want) {
		t.Fatalf("include-defer=false diagnostics = %q, want %q", noDefer, want)
	}
	noGo := runDiscardedErrorDeferGo(
		t,
		map[string]rules.OptionValue{"include-go": rules.BooleanOption(false)},
	)
	if want := []string{"fail()", "s.Save()", "l.Fingerprint()", "c.Close()", "fail()"};
		!reflect.DeepEqual(noGo, want) {
		t.Fatalf("include-go=false diagnostics = %q, want %q", noGo, want)
	}
}

func TestDiscardedErrorExcludeListIsConfigurable(t *testing.T) {
	t.Parallel()

	got := runDiscardedErrorDeferGo(
		t,
		map[string]rules.OptionValue{
			"exclude-calls": rules.StringsOption([]string{`s\.save`}),
		},
	)
	for _, call := range got {
		if call == "s.Save()" {
			t.Fatalf("excluded call reported: %q", got)
		}
	}
	if !strings.Contains(strings.Join(got, " "), "resp.Body.Close()") {
		t.Fatalf("a replaced exclude list kept the default entries: %q", got)
	}
}

func TestDiscardedErrorRejectsInvalidExcludeEntries(t *testing.T) {
	t.Parallel()

	for name, entries := range map[string][]string{"empty": {""}, "invalid": {"("}} {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				root := t.TempDir()
				writeFixture(
					t,
					filepath.Join(root, "go.mod"),
					"module example.com/discardederrorinvalid\n\ngo 1.25.0\n",
				)
				writeFixture(
					t,
					filepath.Join(root, "sample.go"),
					"package sample\nfunc fail() error { return nil }\nfunc run() { defer fail() }\n",
				)
				registry, err := rulecatalog.NewRegistry()
				if err != nil {
					t.Fatal(err)
				}
				_, err = analysis.RunPackages(
					context.Background(),
					registry,
					analysis.RunOptions{
						Presets: []rules.Preset{},
						Overrides: map[string]rules.Severity{
							"discarded-error": rules.SeverityWarn,
						},
						RuleOptions: map[string]rules.OptionSet{
							"discarded-error": rules.NewOptionSet(
								map[string]rules.OptionValue{
									"exclude-calls": rules.StringsOption(
										entries,
									),
								},
							),
						},
						SourceGoVersion: "go1.25",
					},
					analysis.PackageLoadOptions{
						Dir: root,
						Patterns: []string{"."},
						ModuleMode: analysis.ModuleReadonly,
					},
				)
				if err == nil || !strings.Contains(err.Error(), "exclude-calls") {
					t.Fatalf("error = %v, want an exclude-calls error", err)
				}
			},
		)
	}
}

func TestDiscardedErrorExcludeListFallsBackToFunctionNames(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"example.com/discardederrorfallback/closeutil"
	"example.com/discardederrorfallback/hooks"
)

type closer struct{}

func (closer) Close() error { return nil }

type holder struct {
	inner closer
	hook func() error
	onClose func() error
}

func get() holder { return holder{} }
func newCloser() closer { return closer{} }

func fallback(h holder, c closer) {
	defer newCloser().Close()
	defer get().inner.Close()
	defer closeutil.Close[closer](c)
	defer (closeutil.PairClose[closer, int])(c, 1)
	defer h.hook()
	defer get().hook()
	defer h.onClose()
	defer hooks.OnClose()
}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/discardederrorfallback\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	writeFixture(
		t,
		filepath.Join(root, "closeutil", "closeutil.go"),
		"package closeutil\n\nfunc Close[T any](T) error { return nil }\n\nfunc PairClose[T, U any](T, U) error { return nil }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "hooks", "hooks.go"),
		"package hooks\n\nvar OnClose = func() error { return nil }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	// A call through a function value is never excluded, even by a pattern
	// that matches its selector text, while an explicitly instantiated
	// generic function is named without its type arguments.
	for _, options := range
		[]map[string]rules.OptionSet{
			nil,
			{
				"discarded-error": rules.NewOptionSet(
					map[string]rules.OptionValue{
						"exclude-calls": rules.StringsOption(
							[]string{`.*Close`, `h\.hook`, `.*hook`},
						),
					},
				),
			},
		} {
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"discarded-error": rules.SeverityWarn,
				},
				RuleOptions: options,
				SourceGoVersion: "go1.25",
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				ModuleMode: analysis.ModuleReadonly,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				if !strings.HasSuffix(file.Path, "sample.go") {
					t.Fatalf(
						"unexpected diagnostic in %s: %#v",
						file.Path,
						diagnostic,
					)
				}
				got = append(
					got,
					input[diagnostic.Range.Start:diagnostic.Range.End],
				)
			}
		}
		want := []string{"h.hook()", "get().hook()", "h.onClose()", "hooks.OnClose()"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("diagnostics = %q, want %q", got, want)
		}
	}
}
