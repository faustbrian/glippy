package fix

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func TestNewlyUnusedDotImportsRejectsAnUntypedTransactionThatRemovesAUse(t *testing.T) {
	t.Parallel()

	syntax, err := parser.ParseFile(
		token.NewFileSet(),
		"sample.go",
		"package p\n\nimport . \"fmt\"\n",
		0,
	)
	if err != nil {
		t.Fatal(err)
	}
	original := dotUses{unresolved: map[string]int{"Sprint": 1}}
	edited := dotUses{unresolved: map[string]int{}}
	_, err = newlyUnusedDotImports(syntax, newImportNames(nil, nil), original, edited)
	if err == nil || !strings.Contains(err.Error(), `dot import "fmt"`) {
		t.Fatalf("newlyUnusedDotImports() error = %v", err)
	}
	unused, err := newlyUnusedDotImports(syntax, newImportNames(nil, nil), original, original)
	if err != nil || len(unused) != 0 {
		t.Fatalf("newlyUnusedDotImports() = %v, %v", unused, err)
	}
}
