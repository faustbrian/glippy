package analysis

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	goanalysis "golang.org/x/tools/go/analysis"
)

// compiledRangeOriginal is the file cgo processed; compiledRangeOutput is
// its compiled form, whose line directives map back to it and, last, to
// another original file.
const compiledRangeOriginal = `package p

var Amount float64

func f() error { return nil }
`

const compiledRangeOutput = `package p

//line /src/c.go:3:1
var Amount float64

func f() error { return nil } // a longer compiled line
//line /src/c.go:3:1
var Amount float64
//line /src/d.go:2:1
var Other float64
`

type compiledFixture struct {
	fileSet *token.FileSet
	file *token.File
	originals map[string]*source.File
}

func newCompiledFixture(t *testing.T) compiledFixture {
	t.Helper()
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(
		fileSet,
		"/build/c.cgo1.go",
		compiledRangeOutput,
		parser.ParseComments,
	)
	if err != nil {
		t.Fatal(err)
	}
	original, err := source.Load("/src/c.go", []byte(compiledRangeOriginal))
	if err != nil {
		t.Fatal(err)
	}
	other, err := source.Load("/src/d.go", []byte("package p\nvar Other float64\n"))
	if err != nil {
		t.Fatal(err)
	}
	return compiledFixture{
		fileSet: fileSet,
		file: fileSet.File(syntax.Pos()),
		originals: map[string]*source.File{"/src/c.go": original, "/src/d.go": other},
	}
}

// pos returns the position of the occurrence-th match of text in the
// compiled output, shifted by delta bytes.
func (f compiledFixture) pos(t *testing.T, text string, occurrence, delta int) token.Pos {
	t.Helper()
	offset := -1
	for range occurrence + 1 {
		next := strings.Index(compiledRangeOutput[offset + 1:], text)
		if next < 0 {
			t.Fatalf("compiled output lacks %q", text)
		}
		offset += next + 1
	}
	return f.file.Pos(offset + delta)
}

func TestCompiledRangeMapsWholeTokensToTheirOriginalFile(t *testing.T) {
	t.Parallel()

	fixture := newCompiledFixture(t)
	start := fixture.pos(t, "Amount", 0, 0)
	amount := strings.Index(compiledRangeOriginal, "Amount")
	tests := []struct {
		name string
		start token.Pos
		end token.Pos
		want source.Range
		exact bool
	}{
		{"token", start, start + 6, source.Range{Start: amount, End: amount + 6}, true},
		{"point", start, token.NoPos, source.Range{Start: amount, End: amount}, true},
		{"inside a token", start + 1, start + 6, source.Range{}, false},
		{"ending inside a token", start, start + 3, source.Range{}, false},
		{
			"before any directive",
			fixture.pos(t, "package", 0, 0),
			start,
			source.Range{},
			false,
		},
		{
			"ending in another file",
			start,
			fixture.pos(t, "Other", 0, 5),
			source.Range{},
			false,
		},
		{
			"ending before it starts",
			fixture.pos(t, "func", 0, 0),
			fixture.pos(t, "Amount", 1, 6),
			source.Range{},
			false,
		},
		{
			"past the original line",
			fixture.pos(t, "// a longer", 0, 4),
			token.NoPos,
			source.Range{},
			false,
		},
	}
	for _, test := range tests {
		file, got, exact := compiledRange(
			fixture.fileSet,
			fixture.originals,
			test.start,
			test.end,
		)
		if exact != test.exact ||
			got != test.want ||
			(exact && file != fixture.originals["/src/c.go"]) {
			t.Fatalf("%s: compiledRange() = %v, %v, %v", test.name, file, got, exact)
		}
	}
}

func compiledRule() *packageAnalyzerRule {
	return &packageAnalyzerRule{
		analyzer: goanalysis.Analyzer{
			Name: "compiled",
			URL: "https://example.com/compiled",
		},
		fixes: map[string]analyzerFix{
			"rename": {name: "rename-amount", safety: rules.FixSafe},
		},
	}
}

func TestCompiledFindingReportsAtTheOriginalPosition(t *testing.T) {
	t.Parallel()

	fixture := newCompiledFixture(t)
	start := fixture.pos(t, "Amount", 0, 0)
	amount := strings.Index(compiledRangeOriginal, "Amount")
	exactEdit := goanalysis.TextEdit{Pos: start, End: start + 6, NewText: []byte("Cents")}
	file, finding, original, err := compiledRule().compiledFinding(
		fixture.fileSet,
		fixture.originals,
		goanalysis.Diagnostic{
			Pos: start,
			End: start + 3,
			Category: "float",
			Message: "float amount",
			Related: []goanalysis.RelatedInformation{
				{Pos: start, End: start + 6, Message: "declared here"},
			},
			SuggestedFixes: []goanalysis.SuggestedFix{
				{Message: "rename", TextEdits: []goanalysis.TextEdit{exactEdit}},
				{
					Message: "rename",
					TextEdits: []goanalysis.TextEdit{
						exactEdit,
						{
							Pos: start + 1,
							End: start + 6,
							NewText: []byte("x"),
						},
					},
				},
			},
		},
	)
	point := source.Range{Start: amount, End: amount}
	token := source.Range{Start: amount, End: amount + 6}
	if err != nil ||
		!original ||
		file != fixture.originals["/src/c.go"] ||
		finding.Range != point ||
		finding.MessageKey != "float" ||
		finding.Message != "float amount" ||
		finding.Help != "https://example.com/compiled#float" ||
		len(finding.Related) != 1 ||
		finding.Related[0] != (rules.Related{Range: token, Message: "declared here"}) ||
		len(finding.Fixes) != 1 ||
		finding.Fixes[0].Name != "rename-amount" ||
		len(finding.Fixes[0].Edits) != 1 ||
		finding.Fixes[0].Edits[0] != (rules.Edit{Range: token, NewText: "Cents"}) {
		t.Fatalf("compiledFinding() = %v, %#v, %v, %v", file, finding, original, err)
	}
}

func TestCompiledFindingSkipsCgoGeneratedCode(t *testing.T) {
	t.Parallel()

	fixture := newCompiledFixture(t)
	_, finding, original, err := compiledRule().compiledFinding(
		fixture.fileSet,
		fixture.originals,
		goanalysis.Diagnostic{Pos: fixture.pos(t, "package", 0, 0), Message: "generated"},
	)
	if err != nil || original || finding.Message != "" {
		t.Fatalf("compiledFinding() = %#v, %v, %v", finding, original, err)
	}
}

func TestCompiledFindingRejectsWhatItCannotMap(t *testing.T) {
	t.Parallel()

	fixture := newCompiledFixture(t)
	start := fixture.pos(t, "Amount", 0, 0)
	tests := map[string]struct {
		diagnostic goanalysis.Diagnostic
		message string
	}{
		"related range": {
			goanalysis.Diagnostic{
				Pos: start,
				Related: []goanalysis.RelatedInformation{{Pos: start + 1}},
			},
			"related range 0 in cgo output does not map",
		},
		"related range in another file": {
			goanalysis.Diagnostic{
				Pos: start,
				Related: []goanalysis.RelatedInformation{
					{Pos: fixture.pos(t, "Other", 0, 0)},
				},
			},
			"related range 0 in cgo output does not map",
		},
		"undeclared fix": {
			goanalysis.Diagnostic{
				Pos: start,
				SuggestedFixes: []goanalysis.SuggestedFix{{Message: "unknown"}},
			},
			`undeclared suggested fix "unknown"`,
		},
		"diagnostic URL": {
			goanalysis.Diagnostic{Pos: start, URL: "%zz"},
			"invalid diagnostic URL",
		},
	}
	for name, test := range tests {
		_, _, _, err := compiledRule().compiledFinding(
			fixture.fileSet,
			fixture.originals,
			test.diagnostic,
		)
		if err == nil || !strings.Contains(err.Error(), test.message) {
			t.Fatalf("%s: compiledFinding() error = %v", name, err)
		}
	}
}

func TestCompiledFixDropsAnEditInAnotherFile(t *testing.T) {
	t.Parallel()

	fixture := newCompiledFixture(t)
	fix, err := compiledRule().compiledFix(
		fixture.fileSet,
		fixture.originals,
		fixture.originals["/src/c.go"],
		goanalysis.SuggestedFix{
			Message: "rename",
			TextEdits: []goanalysis.TextEdit{
				{
					Pos: fixture.pos(t, "Other", 0, 0),
					End: fixture.pos(t, "Other", 0, 5),
				},
			},
		},
	)
	if err != nil || fix != nil {
		t.Fatalf("compiledFix() = %#v, %v", fix, err)
	}
}
