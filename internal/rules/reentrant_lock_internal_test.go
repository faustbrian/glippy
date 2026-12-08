package rules

import (
	"context"
	"errors"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

func TestPackageFixpointRulesStopOnCancellation(t *testing.T) {
	t.Parallel()

	source := `package sample

import "sync"

type node struct {
	mu   sync.Mutex
	next *node
}

func (n *node) Walk() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.next.Walk()
}

func Fail() { panic("stop") }

func Call() { Fail() }

func pair(values ...any) {}

func Pairs(values ...any) { pair(values...) }
`
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
		Implicits: map[ast.Node]types.Object{},
	}
	checked, err := (&types.Config{
		Importer: importer.ForCompiler(fileSet, "source", nil),
	}).Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	ctx := NewPackageContext(
		fileSet,
		"sample",
		checked,
		info,
		nil,
		false,
		[]PackageFile{NewPackageFile(nil, syntax, fileSet, true)},
		nil,
		NewOptionSet(nil),
		PackageTests{},
	).WithCancellation(cancelled)
	if _, err := (reentrantLockRule{}).RunPackage(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("reentrant-lock error = %v, want context.Canceled", err)
	}
	if _, err := (oddPairArgumentRule{}).RunPackage(ctx.WithProgram(nil, NewProgramValues()));
		!errors.Is(err, context.Canceled) {
		t.Fatalf("odd-pair-argument error = %v, want context.Canceled", err)
	}
	if _, err := (exportedFunctionPanicsRule{}).RunPackage(ctx);
		!errors.Is(err, context.Canceled) {
		t.Fatalf("exported-function-panics error = %v, want context.Canceled", err)
	}
}
