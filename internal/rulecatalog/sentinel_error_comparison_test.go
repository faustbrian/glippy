package rulecatalog_test

import (
	"go/ast"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	fixengine "github.com/faustbrian/glippy/internal/fix"
	glippyformat "github.com/faustbrian/glippy/internal/format"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// sentinelErrorComparisonInput holds the positives of go-errorlint's
// comparison check that have a package-level sentinel, the allow-listed
// unwrapped sources, and near misses written for this rule.
const sentinelErrorComparisonInput = `package sample

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/xml"
	"errors"
	"io"

	"github.com/jackc/pgx/v5"
)

var ErrNotFound = errors.New("not found")

var ErrOther = errors.New("other")

type codeError struct{ code int }

func (e *codeError) Error() string { return "code" }

func (e *codeError) Is(target error) bool { return target == ErrNotFound }

func (e *codeError) As(target any) bool {
	check := func(err error) bool { return err == ErrOther }
	return check(e)
}

var ErrCode = &codeError{code: 1}

var check = func(err error) bool { return err == ErrNotFound }

func positives(err error, read func() error, use func(*error)) bool {
	if err == ErrNotFound {
		return true
	}
	if ErrNotFound != err {
		return false
	}
	switch err {
	case nil:
	case ErrNotFound, io.EOF:
	}
	mixed := read()
	if err != nil {
		mixed = err
	}
	_ = mixed == ErrOther
	taken := read()
	use(&taken)
	_ = taken == io.EOF
	return err == ErrCode
}

func wrongSentinel(reader *bufio.Reader) bool {
	_, err := reader.ReadString('\n')
	return err == ErrNotFound
}

func nearMisses(
	ctx context.Context,
	reader io.Reader,
	lines *bufio.Reader,
	row *sql.Row,
	pgxRow pgx.Row,
	err error,
	other error,
	code *codeError,
) {
	if err == nil || nil != err {
		return
	}
	_ = ErrNotFound == ErrOther
	_ = err == other
	_ = code == ErrCode
	buffer := make([]byte, 8)
	_, readErr := reader.Read(buffer)
	if readErr == io.EOF {
		return
	}
	copied := readErr
	_ = copied == io.EOF
	if ctx.Err() == context.DeadlineExceeded {
		return
	}
	ctxErr := ctx.Err()
	_ = ctxErr == context.Canceled
	var name string
	_ = row.Scan(&name) == sql.ErrNoRows
	if scanErr := pgxRow.Scan(&name); scanErr == pgx.ErrNoRows {
		return
	}
	line, lineErr := lines.ReadString('\n')
	_ = line
	switch lineErr {
	case nil, io.EOF:
	}
}

func moreNearMisses(err error, decoder *xml.Decoder, lines *bufio.Reader) {
	for _, known := range []error{ErrNotFound, ErrOther} {
		if errors.Is(err, known) {
			switch known {
			case ErrNotFound:
			}
			_ = known == ErrOther
		}
	}
	chosen := ErrNotFound
	if err != nil {
		chosen = ErrOther
	}
	_ = chosen == ErrOther
	_, tokenErr := decoder.Token()
	_ = tokenErr == io.EOF
	_, sliceErr := lines.ReadSlice('\n')
	_ = sliceErr == bufio.ErrBufferFull
}

func reused(row pgx.Row, read func() error) error {
	err := read()
	if err != nil {
		return err
	}
	var name string
	err = row.Scan(&name)
	if err == pgx.ErrNoRows {
		return nil
	}
	for range 2 {
		err := row.Scan(&name)
		_ = err == pgx.ErrNoRows
	}
	if err = row.Scan(&name); err == pgx.ErrNoRows {
		return nil
	}
	return err
}

func branched(row pgx.Row, read func() error, retry bool) bool {
	var name string
	err := row.Scan(&name)
	if retry {
		err = read()
	}
	return err == pgx.ErrNoRows
}

func looped(row pgx.Row, read func() error) {
	var name string
	err := row.Scan(&name)
	for range 2 {
		_ = err == pgx.ErrNoRows
		err = read()
	}
}

type embeddedReader struct{ io.Reader }

func literalScopes(reader io.Reader, buffer []byte, read func() error) []func(error) bool {
	var text bytes.Buffer
	_, textErr := text.ReadString('\n')
	_ = textErr == io.EOF
	var embedded embeddedReader
	_, embeddedErr := embedded.Read(buffer)
	_ = embeddedErr == io.EOF
	task := func() error {
		err := read()
		if err != nil {
			return err
		}
		_, err = reader.Read(buffer)
		if err == io.EOF {
			return nil
		}
		return err
	}
	_ = task
	classify := func(err error) bool {
		if err == nil {
			_, err = reader.Read(buffer)
		}
		return err == io.EOF
	}
	pick := func(known error) bool {
		if known == nil {
			known = ErrNotFound
		}
		return known == ErrOther
	}
	return []func(error) bool{classify, pick}
}
`

const pgxStubSource = `package pgx

import "errors"

var ErrNoRows = errors.New("no rows in result set")

type Row interface {
	Scan(dest ...any) error
}
`

func runSentinelErrorComparison(t *testing.T, input string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sentinel\n\ngo 1.25.0\n\n" +
			"require (\n\tgithub.com/jackc/pgx/v5 v5.0.0\n\tgithub.com/pkg/errors v0.9.1\n)\n\n" +
			"replace github.com/jackc/pgx/v5 => ./pgx\n\n" +
			"replace github.com/pkg/errors => ./pkgerrors\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "pgx", "go.mod"),
		"module github.com/jackc/pgx/v5\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "pgx", "pgx.go"), pgxStubSource)
	writeFixture(
		t,
		filepath.Join(root, "pkgerrors", "go.mod"),
		"module github.com/pkg/errors\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "pkgerrors", "errors.go"),
		"package errors\n\nimport stderrors \"errors\"\n\nfunc New(text string) error { return stderrors.New(text) }\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	result := runOneRulePackages(t, root, "sentinel-error-comparison")
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"sentinel-error-comparison load = %#v, %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}

func TestSentinelErrorComparisonReportsComparisonsThatMissWrapping(t *testing.T) {
	t.Parallel()

	result := runSentinelErrorComparison(t, sentinelErrorComparisonInput)
	want := []struct {
		key, text string
	}{
		{"sentinel-comparison", "err == ErrNotFound"},
		{"sentinel-comparison", "err == ErrNotFound"},
		{"sentinel-comparison", "ErrNotFound != err"},
		{"sentinel-switch-case", "ErrNotFound"},
		{"sentinel-switch-case", "io.EOF"},
		{"sentinel-comparison", "mixed == ErrOther"},
		{"sentinel-comparison", "taken == io.EOF"},
		{"sentinel-comparison", "err == ErrCode"},
		{"sentinel-comparison", "err == ErrNotFound"},
		{"sentinel-comparison", "err == pgx.ErrNoRows"},
		{"sentinel-comparison", "err == pgx.ErrNoRows"},
		{"sentinel-comparison", "err == io.EOF"},
		{"sentinel-comparison", "known == ErrOther"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("sentinel-error-comparison diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		reported := sentinelErrorComparisonInput[diagnostic.
			Range.
			Start:diagnostic.Range.End]
		if diagnostic.RuleID != "sentinel-error-comparison" ||
			diagnostic.MessageKey != want[index].key ||
			diagnostic.Label != "compared by identity here" ||
			reported != want[index].text {
			t.Fatalf(
				"diagnostic[%d] = %s %q, want %s %q",
				index,
				diagnostic.MessageKey,
				reported,
				want[index].key,
				want[index].text,
			)
		}
		switchCase := diagnostic.MessageKey == "sentinel-switch-case"
		if switchCase != (len(diagnostic.Fixes) == 0) {
			t.Fatalf("diagnostic[%d] fixes = %#v", index, diagnostic.Fixes)
		}
		if !switchCase &&
			(diagnostic.Fixes[0].Name != "use-errors-is" ||
				diagnostic.Fixes[0].Safety != rules.FixUnsafe) {
			t.Fatalf("diagnostic[%d] fix = %#v", index, diagnostic.Fixes[0])
		}
	}
	if diagnostics[0].Message !=
		"comparing an error with ErrNotFound by == misses wrapped errors" ||
		diagnostics[2].Message !=
			"comparing an error with ErrNotFound by != misses wrapped errors" ||
		diagnostics[3].Message !=
			"switch case ErrNotFound compares the error by == and misses wrapped errors" {
		t.Fatalf(
			"messages = %q, %q, %q",
			diagnostics[0].Message,
			diagnostics[2].Message,
			diagnostics[3].Message,
		)
	}
}

func applyUnsafeFixes(t *testing.T, result analysis.PackageResult) string {
	t.Helper()
	file, found := result.Sources.Lookup(result.Files[0].Path)
	if !found {
		t.Fatal("fixture source is missing")
	}
	selections := make([]fixengine.Selection, 0, len(result.Files[0].Diagnostics))
	for _, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) == 1 {
			selections = append(
				selections,
				fixengine.Selection{
					Diagnostic: diagnostic,
					FixName: diagnostic.Fixes[0].Name,
				},
			)
		}
	}
	applied, err := fixengine.Coordinate(
		file,
		selections,
		fixengine.Options{
			AllowUnsafe: true,
			Format: glippyformat.Options{Width: 100, TabWidth: 8, FitBudget: 10_000},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied.Applied) != len(selections) || len(applied.Rejected) != 0 {
		t.Fatalf("use-errors-is result = %#v", applied)
	}
	return string(applied.Bytes)
}

func TestSentinelErrorComparisonFixUsesErrorsIs(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, input, fixed string
		fixes int
	}{
		{
			name: "adds the errors import",
			input: "package sample\n\nimport \"io\"\n\nfunc f(err error) bool {\n\treturn err == io.EOF || io.EOF != (err)\n}\n",
			fixed: "package sample\n\nimport \"io\"\n\nimport \"errors\"\n\nfunc f(err error) bool {\n\treturn errors.Is(err, io.EOF) || !errors.Is((err), io.EOF)\n}\n",
			fixes: 2,
		},
		{
			name: "keeps a renamed errors import",
			input: "package sample\n\nimport (\n\tstderrors \"errors\"\n\t\"io\"\n)\n\nvar errBad = stderrors.New(\"bad\")\n\nfunc f(err error) bool { return err != errBad && err == io.EOF }\n",
			fixed: "package sample\n\nimport (\n\tstderrors \"errors\"\n\t\"io\"\n)\n\nvar errBad = stderrors.New(\"bad\")\n\nfunc f(err error) bool {\n\treturn !stderrors.Is(err, errBad) && stderrors.Is(err, io.EOF)\n}\n",
			fixes: 2,
		},
		{
			name: "withholds when errors names another package",
			input: "package sample\n\nimport (\n\t\"io\"\n\n\t\"github.com/pkg/errors\"\n)\n\nvar errWrapped = errors.New(\"wrapped\")\n\nfunc f(err error) bool { return err == io.EOF || err == errWrapped }\n",
			fixes: 0,
		},
		{
			name: "withholds for a dot errors import",
			input: "package sample\n\nimport (\n\t. \"errors\"\n\t\"io\"\n)\n\nvar errDot = New(\"dot\")\n\nfunc f(err error) bool { return err == io.EOF || err == errDot }\n",
			fixes: 0,
		},
		{
			name: "withholds for a blank errors import",
			input: "package sample\n\nimport (\n\t_ \"errors\"\n\t\"io\"\n)\n\nfunc f(err error) bool { return err == io.EOF || err != io.ErrUnexpectedEOF }\n",
			fixes: 0,
		},
		{
			name: "withholds when errors is shadowed or commented",
			input: "package sample\n\nimport \"io\"\n\nfunc f(err error, errors []error) bool {\n\treturn err == io.EOF\n}\n\nfunc g(err error) bool {\n\treturn err == /* end */ io.EOF\n}\n",
			fixes: 0,
		},
	}
	for _, current := range cases {
		t.Run(
			current.name,
			func(t *testing.T) {
				t.Parallel()
				result := runSentinelErrorComparison(t, current.input)
				fixes := 0
				for _, diagnostic := range result.Files[0].Diagnostics {
					fixes += len(diagnostic.Fixes)
				}
				if len(result.Files[0].Diagnostics) != 2 || fixes != current.fixes {
					t.Fatalf("diagnostics = %#v", result.Files[0].Diagnostics)
				}
				if current.fixes == 0 {
					return
				}
				if fixed := applyUnsafeFixes(t, result); fixed != current.fixed {
					t.Fatalf("fixed source =\n%s", fixed)
				}
			},
		)
	}
}

func TestSentinelErrorComparisonRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewSentinelErrorComparisonRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.File{}); err == nil {
		t.Fatal("sentinel-error-comparison accepted a missing context")
	}
}

func TestErrorIdentityRulesSkipTestFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/identity\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "sample.go"),
		"package sample\n\nimport \"errors\"\n\nvar ErrNotFound = errors.New(\"not found\")\n\ntype codeError struct{}\n\nfunc (*codeError) Error() string { return \"code\" }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sample_test.go"),
		"package sample\n\nimport \"testing\"\n\nfunc TestFind(t *testing.T) {\n\tvar err error\n\tif err != ErrNotFound {\n\t\tt.Fatal(err)\n\t}\n\tif _, ok := err.(*codeError); !ok {\n\t\tt.Fatal(err)\n\t}\n}\n",
	)
	for _, ruleID := range []string{"sentinel-error-comparison", "error-type-assertion"} {
		registry, err := rulecatalog.NewRegistry()
		if err != nil {
			t.Fatal(err)
		}
		result, err := runFixturePackages(
			t.Context(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
				SourceGoVersion: "go1.25",
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"./..."},
				ModuleMode: analysis.ModuleReadonly,
				Tests: true,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		analysedTest := false
		for _, file := range result.Files {
			analysedTest = analysedTest || strings.HasSuffix(file.Path, "_test.go")
			if len(file.Diagnostics) != 0 {
				t.Fatalf("%s reported a test file: %#v", ruleID, file.Diagnostics)
			}
		}
		if !analysedTest {
			t.Fatalf("%s did not analyse the test file: %#v", ruleID, result.Files)
		}
	}
}

const nonSentinelComparisonFixture = `package sample

import (
	"errors"
	"fmt"
	"io"
	"os"
)

var ErrA = errors.New("a")

var ErrB = errors.New("b")

type codeError struct{}

func (*codeError) Error() string { return "code" }

type result struct{ err error }

func compare(err error, last error, value any, path *os.PathError, code *codeError, out result) bool {
	same := err == last
	different := last != err
	anyValue := err == value
	concrete := err == path
	typed := code == err
	nilled := err == nil
	sentinels := ErrA == ErrB
	sentinel := err == ErrA
	concreteSentinel := path == ErrA
	field := out.err == last
	fieldSentinel := out.err == ErrB
	return same || different || anyValue || concrete || typed || nilled ||
		sentinels || sentinel || concreteSentinel || field || fieldSentinel
}

func walk(visit func(func() error) error) error {
	errStop := errors.New("stop")
	err := visit(func() error { return errStop })
	if err == errStop {
		return nil
	}
	return err
}

func fresh(err error) bool {
	return err == fmt.Errorf("wrap: %w", ErrA)
}

func protect(run func()) (aborted bool) {
	defer func() {
		r := recover()
		aborted = r == ErrA
	}()
	run()
	return false
}

func eq[E interface {
	error
	comparable
}](a, b E) bool {
	return a == b
}

func known(err error) bool {
	for _, target := range []error{ErrA, ErrB} {
		if err == target || target == ErrA {
			return true
		}
	}
	return false
}

func read(reader io.Reader, buffer []byte) bool {
	var value any
	_, err := reader.Read(buffer)
	_, value = reader.Read(buffer)
	return err == io.EOF || value == io.EOF
}

func classify(err error, last error) int {
	switch err {
	case nil:
		return 0
	case ErrA:
		return 1
	case last:
		return 2
	case fmt.Errorf("x"):
		return 3
	}
	switch len(last.Error()) {
	case 0:
		return 6
	}
	for _, target := range []error{ErrA, ErrB} {
		switch target {
		case ErrB:
			return 4
		}
	}
	return 5
}

func (*codeError) Is(target error) bool { return target == ErrA }
`

func TestSentinelErrorComparisonReportsNonSentinelComparisonsWhenEnabled(t *testing.T) {
	t.Parallel()

	for _, enabled := range []bool{false, true} {
		root := t.TempDir()
		writeFixture(
			t,
			filepath.Join(root, "go.mod"),
			"module example.com/compare\n\ngo 1.25.0\n",
		)
		writeFixture(t, filepath.Join(root, "sample.go"), nonSentinelComparisonFixture)
		registry, err := rulecatalog.NewRegistry()
		if err != nil {
			t.Fatal(err)
		}
		result, err := runFixturePackages(
			t.Context(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"sentinel-error-comparison": rules.SeverityWarn,
					"fresh-error-comparison": rules.SeverityWarn,
				},
				RuleOptions: map[string]rules.OptionSet{
					"sentinel-error-comparison": rules.NewOptionSet(
						map[string]rules.OptionValue{
							"report-non-sentinel-comparisons": rules.BooleanOption(
								enabled,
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
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, diagnostic := range result.Files[0].Diagnostics {
			text := nonSentinelComparisonFixture[diagnostic.
				Range.
				Start:diagnostic.Range.End]
			got = append(got, diagnostic.MessageKey + ": " + text)
			if diagnostic.MessageKey == "error-comparison" &&
				(len(diagnostic.Fixes) != 0 ||
					diagnostic.Help !=
						"use errors.Is with the error you expect as its target") {
				t.Fatalf("error-comparison diagnostic = %#v", diagnostic)
			}
		}
		want := []string{
			"sentinel-comparison: err == ErrA",
			"sentinel-comparison: out.err == ErrB",
			"fresh-error-comparison: err == fmt.Errorf(\"wrap: %w\", ErrA)",
			"sentinel-switch-case: ErrA",
			"fresh-error-comparison: fmt.Errorf(\"x\")",
		}
		if enabled {
			// The generic eq, err == io.EOF and value == io.EOF after Read,
			// the nil comparisons and the Is method stay unreported, as in
			// go-errorlint.
			want = []string{
				"error-comparison: err == last",
				"error-comparison: last != err",
				"error-comparison: err == value",
				"error-comparison: err == path",
				"error-comparison: code == err",
				"error-comparison: ErrA == ErrB",
				"sentinel-comparison: err == ErrA",
				"error-comparison: path == ErrA",
				"error-comparison: out.err == last",
				"sentinel-comparison: out.err == ErrB",
				"error-comparison: err == errStop",
				"fresh-error-comparison: err == fmt.Errorf(\"wrap: %w\", ErrA)",
				"error-comparison: r == ErrA",
				"error-comparison: err == target",
				"error-comparison: target == ErrA",
				"sentinel-switch-case: ErrA",
				"error-switch-case: last",
				"fresh-error-comparison: fmt.Errorf(\"x\")",
				"error-switch-case: ErrB",
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("enabled=%v diagnostics = %q, want %q", enabled, got, want)
		}
	}
}
