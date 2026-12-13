package analysis

import (
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"
)

// TestAnalyzerDiagnosticURL resolves a diagnostic's URL against its
// analyzer's, and gives no help link when neither names a page, even for
// a diagnostic with a category.
func TestAnalyzerDiagnosticURL(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			name string
			analyzerURL string
			diagnostic goanalysis.Diagnostic
			want string
		}{
			{name: "no URL", want: ""},
			{
				name: "category without URL",
				diagnostic: goanalysis.Diagnostic{Category: "missing-cases"},
				want: "",
			},
			{
				name: "category with analyzer URL",
				analyzerURL: "https://example.test/analyzer",
				diagnostic: goanalysis.Diagnostic{Category: "missing-cases"},
				want: "https://example.test/analyzer#missing-cases",
			},
			{
				name: "diagnostic URL",
				diagnostic: goanalysis.Diagnostic{URL: "https://example.test/page"},
				want: "https://example.test/page",
			},
		} {
		got, err := analyzerDiagnosticURL(
			&goanalysis.Analyzer{URL: test.analyzerURL},
			test.diagnostic,
		)
		if err != nil || got != test.want {
			t.Errorf("%s: URL = %q, %v, want %q", test.name, got, err, test.want)
		}
	}
}
