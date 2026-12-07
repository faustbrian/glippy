package rulecatalog

import (
	"go/token"
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/analysis"
)

func TestSourcesMarkGoFixInline(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			sources []analysis.AnalyzerDependencyFactSource
			want bool
		}{
			{nil, false},
			{
				[]analysis.AnalyzerDependencyFactSource{
					{Path: "c.go", Bytes: []byte("//go:fix\tinline\n")},
				},
				true,
			},
			{
				[]analysis.AnalyzerDependencyFactSource{
					{Path: "d.go", Bytes: []byte("//go:fix   inline\n")},
				},
				true,
			},
			{
				[]analysis.AnalyzerDependencyFactSource{
					{Path: "e.go", Bytes: []byte("//go:fixinline\n")},
				},
				false,
			},
			{
				[]analysis.AnalyzerDependencyFactSource{
					{Path: "a.go", Bytes: []byte("package a\n")},
				},
				false,
			},
			{
				[]analysis.AnalyzerDependencyFactSource{
					{Path: "a.go", Bytes: []byte("package a\n")},
					{
						Path: "b.go",
						Bytes: []byte(
							"package a\n\n//go:fix inline\nfunc Old() {}\n",
						),
					},
				},
				true,
			},
		} {
		got, err := sourcesMarkGoFixInline(test.sources)
		if err != nil || got != test.want {
			t.Fatalf(
				"sourcesMarkGoFixInline(%v) = %v, %v, want %v",
				test.sources,
				got,
				err,
				test.want,
			)
		}
	}
}

func TestGoFixInlineFixesKeepOnlyAFirstFixInTheDiagnosticFile(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	home := fileSet.AddFile("home.go", -1, 100)
	other := fileSet.AddFile("other.go", -1, 100)
	pass := &goanalysis.Pass{Fset: fileSet}
	inHome := goanalysis.SuggestedFix{
		Message: "Inline call of Old",
		TextEdits: []goanalysis.TextEdit{{Pos: home.Pos(1), End: home.Pos(2)}},
	}
	inOther := goanalysis.SuggestedFix{
		Message: "Inline call of Old",
		TextEdits: []goanalysis.TextEdit{{Pos: other.Pos(1), End: other.Pos(2)}},
	}
	if got := goFixInlineFixes(pass, home, nil); got != nil {
		t.Fatalf("no fixes = %#v", got)
	}
	if got := goFixInlineFixes(pass, home, []goanalysis.SuggestedFix{inOther, inHome});
		got != nil {
		t.Fatalf("first fix in another file = %#v", got)
	}
	got := goFixInlineFixes(pass, home, []goanalysis.SuggestedFix{inHome, inOther})
	if len(got) != 1 || got[0].Message != goFixInlineFixMessage || len(got[0].TextEdits) != 1 {
		t.Fatalf("fixes = %#v", got)
	}
}
