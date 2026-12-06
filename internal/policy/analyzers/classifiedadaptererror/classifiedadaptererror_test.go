package classifiedadaptererror_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/faustbrian/glippy/internal/policy/analyzers/classifiedadaptererror"
)

func TestAnalyzer(t *testing.T) {
	t.Parallel()

	analyzer, err := classifiedadaptererror.New([]string{"adapter/..."})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	analysistest.Run(t, analysistest.TestData(), analyzer, "adapter", "adapter/dep", "outside")
}

func TestAnalyzerIsInactiveWithoutPackages(t *testing.T) {
	t.Parallel()

	analyzer, err := classifiedadaptererror.New(nil)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	analysistest.Run(t, analysistest.TestData(), analyzer, "outside")
}

func TestNewRejectsInvalidPatterns(t *testing.T) {
	t.Parallel()

	for _, pattern := range []string{"", "a/.../b", "/a", "a/../b", "a/*", "a/{package}"} {
		if _, err := classifiedadaptererror.New([]string{pattern}); err == nil {
			t.Fatalf("New(%q) accepted an invalid pattern", pattern)
		}
	}
}
