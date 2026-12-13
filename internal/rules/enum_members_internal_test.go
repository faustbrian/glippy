package rules

import (
	"go/ast"
	"go/constant"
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
	want := map[string]string{
		filepath.Join(directory, "missing.go"): "read enum directives of example.com/dep",
		broken: "parse enum directives of example.com/dep",
	}
	for path, message := range want {
		for _, rule := range
			[]TypesRule{
				NewMissingEnumSwitchCaseRule().(TypesRule),
				NewMissingEnumMapKeyRule().(TypesRule),
			} {
			ctx, file := enumImportContext(t, path)
			if _, err := rule.RunTypes(ctx, file);
				err == nil || !strings.Contains(err.Error(), message) {
				t.Errorf("%s with %s: error = %v", rule.Metadata().ID, path, err)
			}
		}
	}
	ctx, _ := enumImportContext(t, broken)
	if files, listed := (*TypesContext)(nil).ImportFiles("x");
		listed || files != nil || (*TypesContext)(nil).WithImportFiles(nil) != nil {
		t.Fatalf("nil context files = %v, %t", files, listed)
	}
	// Without package syntax the imported enums are memoized on the
	// context itself.
	if importedEnumSetsOf(ctx) != importedEnumSetsOf(ctx) {
		t.Fatal("imported enum sets are not memoized")
	}
}

// enumImportContext type-checks a file that switches on, and keys a map by,
// every member of example.com/dep's enum, whose listed compiled file is
// file, so nothing is reported before the error. The context has no
// package syntax.
func enumImportContext(t *testing.T, file string) (*TypesContext, *ast.File) {
	t.Helper()
	dep := types.NewPackage("example.com/dep", "dep")
	mode := types.NewNamed(
		types.NewTypeName(token.NoPos, dep, "Mode", nil),
		types.Typ[types.Int],
		nil,
	)
	dep.Scope().Insert(mode.Obj())
	dep.Scope().Insert(types.NewConst(token.NoPos, dep, "ModeA", mode, constant.MakeInt64(0)))
	dep.MarkComplete()
	fileSet := token.NewFileSet()
	source := "package use\n\nimport \"example.com/dep\"\n\nvar table = map[dep.Mode]int{dep.ModeA: 1}\n\nfunc check(mode dep.Mode) {\n\tswitch mode {\n\tcase dep.ModeA:\n\t}\n}\n"
	syntax, err := parser.ParseFile(fileSet, "use.go", source, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
	}
	use, err := (&types.Config{
		Importer: packageImporter{dep},
	}).Check("example.com/use", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(path string) ([]string, bool) {
		return []string{file}, path == "example.com/dep"
	}
	return NewTypesContext(
		nil,
		syntax,
		fileSet,
		"example.com/use",
		use,
		info,
		false,
		OptionSet{},
		nil,
	).WithImportFiles(lookup), syntax
}

// packageImporter imports its one package for every path.
type packageImporter struct {
	*types.Package
}

func (i packageImporter) Import(string) (*types.Package, error) {
	return i.Package, nil
}
