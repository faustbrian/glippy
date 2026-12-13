package rules

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEnumRulesFailWhenAnImportedSourceCannotBeRead requires both rules to
// fail rather than drop an imported package's directives when one of its
// listed compiled files is missing or does not parse.
func TestEnumRulesFailWhenAnImportedSourceCannotBeRead(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	broken := filepath.Join(directory, "broken.go")
	if err := os.WriteFile(broken, []byte("//exhaustive:ignore\ntype ("), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			file string
			want string
		}{
			{
				file: filepath.Join(directory, "missing.go"),
				want: "read enum directives of example.com/dep",
			},
			{file: broken, want: "parse enum directives of example.com/dep"},
		} {
		for _, rule := range
			[]TypesRule{
				NewMissingEnumSwitchCaseRule().(TypesRule),
				NewMissingEnumMapKeyRule().(TypesRule),
			} {
			ctx, file := enumImportContext(t, test.file)
			if _, err := rule.RunTypes(ctx, file);
				err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf(
					"%s with %s: error = %v",
					rule.Metadata().ID,
					test.file,
					err,
				)
			}
		}
	}
	ctx, _ := enumImportContext(t, broken)
	if ctx := (*TypesContext)(nil).WithImportFiles(nil); ctx != nil {
		t.Fatalf("nil context copy = %v", ctx)
	}
	if files, listed := (*TypesContext)(nil).ImportFiles("x"); listed || files != nil {
		t.Fatalf("nil context files = %v, %t", files, listed)
	}
	// Without package syntax the imported enums are memoized on the
	// context itself.
	if importedEnumSetsOf(ctx) != importedEnumSetsOf(ctx) {
		t.Fatal("imported enum sets are not memoized")
	}
}

// enumImportContext type-checks a file that switches on, and keys a map by,
// every member of an enum of example.com/dep, whose listed compiled file is
// file, so nothing is reported before the error. The context has no
// package syntax.
func enumImportContext(t *testing.T, file string) (*TypesContext, *ast.File) {
	t.Helper()
	fileSet := token.NewFileSet()
	dep, err := (&types.Config{
		Importer: importer.Default(),
	}).Check(
		"example.com/dep",
		fileSet,
		[]*ast.File{
			mustParse(
				t,
				fileSet,
				"dep.go",
				"package dep\n\ntype Mode int\n\nconst ModeA Mode = 0\n",
			),
		},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	syntax := mustParse(
		t,
		fileSet,
		"use.go",
		"package use\n\nimport \"example.com/dep\"\n\nvar table = map[dep.Mode]int{dep.ModeA: 1}\n\nfunc check(mode dep.Mode) {\n\tswitch mode {\n\tcase dep.ModeA:\n\t}\n}\n",
	)
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
	}
	use, err := (&types.Config{
		Importer: importerFunc(
			func(string) (*types.Package, error) {
				return dep, nil
			},
		),
	}).Check("example.com/use", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	ctx := NewTypesContext(
		nil,
		syntax,
		fileSet,
		"example.com/use",
		use,
		info,
		false,
		OptionSet{},
		nil,
	).WithImportFiles(
		func(path string) ([]string, bool) {
			return []string{file}, path == "example.com/dep"
		},
	)
	return ctx, syntax
}

type importerFunc func(string) (*types.Package, error)

func (f importerFunc) Import(path string) (*types.Package, error) {
	return f(path)
}

func mustParse(t *testing.T, fileSet *token.FileSet, name, source string) *ast.File {
	t.Helper()
	file, err := parser.ParseFile(fileSet, name, source, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	return file
}
