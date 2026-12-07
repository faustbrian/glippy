package rulecatalog_test

import (
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// reassignDefaultsFixture is the reassign linter's defaults testdata, with
// its packages placed under the fixture module, followed by further cases.
var reassignDefaultsFixture = map[string]string{
	"a/a.go": "package a\n\nimport (\n\t\"errors\"\n\t\"io\"\n\n" +
		"\t\"example.com/annotated/b\"\n\tcc \"example.com/annotated/c\"\n\t\"example.com/annotated/d\"\n" +
		"\t\"example.com/annotated/d/e\"\n\t\"example.com/annotated/d/e/f\"\n)\n\n" +
		"var st = struct {\n\tErrSt error\n}{}\n\n" +
		"func foo() {\n" +
		"\tb.ErrB = nil //@ diag(`reassigning variable`)\n\n" +
		"\tcc.ErrC = nil //@ diag(`reassigning variable`)\n\n" +
		"\td.ErrD = nil //@ diag(`reassigning variable`)\n\n" +
		"\te.ErrE = nil //@ diag(`reassigning variable`)\n\n" +
		"\tf.ErrF = nil //@ diag(`reassigning variable`)\n\n" +
		"\tio.EOF = nil //@ diag(`reassigning variable`)\n\n" +
		"\tst.ErrSt = errors.New(\"foo\")\n\n" +
		"\tb.NotErr = \"is error\"\n}\n",
	"b/b.go": "package b\n\nimport \"errors\"\n\nvar ErrB = errors.New(\"b\")\n\nvar NotErr = \"not an error\"\n",
	"c/c.go": "package c\n\nimport \"errors\"\n\nvar (\n\tErrC = errors.New(\"c\")\n)\n",
	"d/d.go": "package d\n\nimport \"errors\"\n\nvar ErrD = errors.New(\"d\")\n",
	"d/e/e.go": "package e\n\nimport \"errors\"\n\nvar ErrE = errors.New(\"e\")\n",
	"d/e/f/f.go": "package f\n\nimport \"errors\"\n\nvar ErrF = errors.New(\"f\")\n",
	"dotimport/dotimport.go": "package dotimport\n\nimport . \"io\"\n\nfunc direct() {\n\tEOF = nil //@ diag(`reassigning variable`)\n}\n",
	"shadow/shadow.go": "package shadow\n\nimport \"fmt\"\n\nfunc use() {\n\tfmt.Println(\"hi\")\n}\n\nfunc shadow() any {\n\tfmt := struct{ EOF int }{}\n\tfmt.EOF = 5\n\treturn fmt\n}\n",
	"logcfg/logcfg.go": "package logcfg\n\nvar ErrorFieldName = \"error\"\n\nvar ErrorStackMarshaler func(error) any\n\nvar ErrPlain error\n",
	"more/more.go": "package more\n\nimport (\n\t\"errors\"\n\t\"io\"\n\n\t\"example.com/annotated/b\"\n\t\"example.com/annotated/logcfg\"\n)\n\n" +
		"var ErrLocal = errors.New(\"local\")\n\n" +
		"func more() (count int) {\n" +
		"\tErrLocal = io.EOF\n" +
		"\tlogcfg.ErrorFieldName = \"err\"\n" +
		"\tlogcfg.ErrorStackMarshaler = nil\n" +
		"\tlogcfg.ErrPlain = nil //@ diag(`error-typed sentinel`)\n" +
		"\tio.EOF, count = nil, 1 //@ diag(`multiple targets`)\n" +
		"\t(io.ErrUnexpectedEOF) = nil //@ diag(`parenthesized`)\n" +
		"\tb.NotErr += \"!\"\n" +
		"\tholder := struct{ Inner struct{ ErrX error } }{}\n" +
		"\tholder.Inner.ErrX = nil\n" +
		"\tlist := []error{nil}\n" +
		"\tlist[0] = nil\n" +
		"\tio, ok := 1, true\n" +
		"\t_, _ = io, ok\n" +
		"\treturn count\n}\n",
}

// reassignTestFileFixture replaces another package's sentinel in a test
// and restores it, which the rule leaves alone.
var reassignTestFileFixture = map[string]string{
	"b/b.go": "package b\n\nimport \"errors\"\n\nvar ErrB = errors.New(\"b\")\n",
	"more/more.go": "package more\n",
	"more/more_test.go": "package more\n\nimport (\n\t\"errors\"\n\t\"testing\"\n\n\t\"example.com/annotated/b\"\n)\n\n" +
		"func TestStub(t *testing.T) {\n" +
		"\tprevious := b.ErrB\n" +
		"\tb.ErrB = errors.New(\"stub\")\n" +
		"\tt.Cleanup(func() { b.ErrB = previous })\n}\n",
}

// reassignPatternFixture is the reassign linter's packagepattern testdata.
var reassignPatternFixture = map[string]string{
	"a/a.go": "package a\n\nimport (\n\t\"io\"\n\t\"net/http\"\n\n\t\"example.com/annotated/config\"\n)\n\n" +
		"var DefaultClient = &http.Client{}\n\n" +
		"func reassignPattern() {\n" +
		"\tio.EOF = nil\n\n" +
		"\tconfig.DefaultClient = nil\n" +
		"\tDefaultClient = nil\n\n" +
		"\thttp.DefaultClient = nil    //@ diag(`reassigning variable`)\n" +
		"\thttp.DefaultTransport = nil //@ diag(`reassigning variable`)\n}\n",
	"config/config.go": "package config\n\nimport \"net/http\"\n\nvar DefaultClient = &http.Client{}\n",
}

func TestForeignPackageVariableAssignmentMatchesReassignFixture(t *testing.T) {
	t.Parallel()

	got, want, messages := runAnnotatedRule(
		t,
		"foreign-package-variable-assignment",
		reassignDefaultsFixture,
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("foreign-package-variable-assignment lines = %v\nwant %v", got, want)
	}
	for key, message := range
		map[string]string{
			"a/a.go:19": "assignment to b.ErrB changes it for every package that uses example.com/annotated/b | b.ErrB",
			"a/a.go:21": "assignment to cc.ErrC changes it for every package that uses example.com/annotated/c | cc.ErrC",
			"dotimport/dotimport.go:6": "assignment to EOF changes it for every package that uses io | EOF",
		} {
		if messages[key] != message {
			t.Fatalf(
				"foreign-package-variable-assignment %s = %q, want %q",
				key,
				messages[key],
				message,
			)
		}
	}
}

func TestForeignPackageVariableAssignmentHonorsPattern(t *testing.T) {
	t.Parallel()

	got, want := runReassignPattern(
		t,
		reassignPatternFixture,
		rules.StringOption(`^net/http\.Default.*$`),
		false,
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("pattern lines = %v, want %v", got, want)
	}
}

func TestForeignPackageVariableAssignmentSkipsTestFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/annotated\n\ngo 1.25.0\n",
	)
	for name, content := range reassignTestFileFixture {
		writeFixture(t, filepath.Join(root, name), content)
	}
	result, err := runReassignWithOptions(t, root, rules.StringOption(`^(Err.*|EOF)$`), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 {
		t.Fatalf("test file load diagnostics = %v", result.LoadDiagnostics)
	}
	loaded := false
	for _, file := range result.Files {
		loaded = loaded || filepath.Base(file.Path) == "more_test.go"
		if len(file.Diagnostics) != 0 {
			t.Fatalf("test file diagnostics = %#v", file.Diagnostics)
		}
	}
	if !loaded {
		t.Fatalf("test file was not analysed: %#v", result.Files)
	}
}

func TestForeignPackageVariableAssignmentRejectsInvalidPattern(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/annotated\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "a.go"),
		"package a\n\nimport \"io\"\n\nfunc f() { io.EOF = nil }\n",
	)
	_, err := runReassignWithOptions(t, root, rules.StringOption("("), false)
	if err == nil ||
		!strings.Contains(
			err.Error(),
			"foreign-package-variable-assignment pattern \"(\"",
		) {
		t.Fatalf("invalid pattern error = %v", err)
	}
}

func runReassignPattern(
	t *testing.T,
	files map[string]string,
	pattern rules.OptionValue,
	tests bool,
) (got, want []string) {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/annotated\n\ngo 1.25.0\n",
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
		for index, line := range strings.Split(content, "\n") {
			if strings.Contains(line, "//@ diag") {
				want = append(want, fmt.Sprintf("%s:%d", name, index + 1))
			}
		}
	}
	result, err := runReassignWithOptions(t, root, pattern, tests)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range result.Files {
		name := filepath.ToSlash(strings.TrimPrefix(file.Path, root + "/"))
		for _, diagnostic := range file.Diagnostics {
			got = append(
				got,
				fmt.Sprintf(
					"%s:%d",
					name,
					strings.Count(files[name][:diagnostic.Range.Start], "\n") +
						1,
				),
			)
		}
	}
	sort.Strings(got)
	sort.Strings(want)
	return got, want
}

func runReassignWithOptions(
	t *testing.T,
	root string,
	pattern rules.OptionValue,
	tests bool,
) (analysis.PackageResult, error) {
	t.Helper()
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	return analysis.RunPackages(
		t.Context(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"foreign-package-variable-assignment": rules.SeverityError,
			},
			RuleOptions: map[string]rules.OptionSet{
				"foreign-package-variable-assignment": rules.NewOptionSet(
					map[string]rules.OptionValue{"pattern": pattern},
				),
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: tests,
		},
	)
}
