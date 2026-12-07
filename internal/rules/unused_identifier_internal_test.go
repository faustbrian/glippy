package rules

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

func TestUnusedIdentifierRequiresTheTypeParameterOption(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", "package sample\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
	}
	checked, err := (&types.Config{}).Check("sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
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
	)
	_, err = unusedIdentifierRule{}.RunPackage(ctx)
	if err == nil ||
		err.Error() != "unused-identifier requires the report-type-parameters option" {
		t.Fatalf("missing option error = %v", err)
	}
}

// TestUnusedTypeParametersPropagateRangeFailures covers the defensive error
// path for a package file whose source does not match its syntax, which the
// loader never produces.
func TestUnusedTypeParametersPropagateRangeFailures(t *testing.T) {
	t.Parallel()

	for _, source := range
		[]string{
			"package sample\n\nfunc Unused[T any]() {}\n",
			"package sample\n\ntype Phantom[T any] struct{}\n",
		} {
		fileSet := token.NewFileSet()
		syntax, err := parser.ParseFile(fileSet, "sample.go", source, 0)
		if err != nil {
			t.Fatal(err)
		}
		info := &types.Info{
			Defs: map[*ast.Ident]types.Object{},
			Uses: map[*ast.Ident]types.Object{},
		}
		checked, err := (&types.Config{}).Check(
			"sample",
			fileSet,
			[]*ast.File{syntax},
			info,
		)
		if err != nil {
			t.Fatal(err)
		}
		ctx := NewPackageContext(
			fileSet,
			"sample",
			checked,
			info,
			nil,
			false,
			[]PackageFile{NewPackageFile(nil, syntax, fileSet, true)},
			nil,
			NewOptionSet(
				map[string]OptionValue{
					"report-type-parameters": BooleanOption(true),
				},
			),
			PackageTests{},
		)
		if _, err := (unusedIdentifierRule{}).RunPackage(ctx); err == nil {
			t.Fatalf("RunPackage(%q) accepted a file without source", source)
		}
	}
}
