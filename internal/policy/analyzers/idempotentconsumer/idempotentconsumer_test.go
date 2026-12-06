package idempotentconsumer_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/faustbrian/glippy/internal/policy/analyzers/idempotentconsumer"
)

func TestAnalyzer(t *testing.T) {
	t.Parallel()

	analyzer, err := idempotentconsumer.New([]string{"consumer"})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	analysistest.Run(t, analysistest.TestData(), analyzer, "consumer", "outside")
}

func TestNewRejectsInvalidPatterns(t *testing.T) {
	t.Parallel()

	for _, packages := range
		[][]string{
			{""},
			{"a/*"},
			{"a/.../b"},
			{"/a"},
			{"."},
			{"a/../b"},
			{"a/...", "a/b"},
		} {
		if _, err := idempotentconsumer.New(packages); err == nil {
			t.Fatalf("New(%q) accepted an invalid pattern", packages)
		}
	}
	if _, err := idempotentconsumer.New([]string{"a/...", "b"}); err != nil {
		t.Fatalf("New() error = %v", err)
	}
}
