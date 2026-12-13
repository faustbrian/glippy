package rules

import (
	"errors"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

// TestEnumRulesFailWhenAnImportedSourceCannotBeRead requires both rules to
// fail rather than drop an imported package's directives when its sources
// are not listed, cannot be read or do not parse.
func TestEnumRulesFailWhenAnImportedSourceCannotBeRead(t *testing.T) {
	t.Parallel()

	broken := []ImportSource{
		{Path: "broken.go", Contents: []byte("//exhaustive:ignore\ntype (")},
	}
	for message, lookup := range
		map[string]func(
			string,
		) (
			[]ImportSource,
			bool,
			error,
		){
			"read enum directives of example.com/dep": func(
				string,
			) ([]ImportSource, bool, error) {
				return nil, true, errors.New("unreadable")
			},
			"parse enum directives of example.com/dep": func(
				string,
			) ([]ImportSource, bool, error) {
				return broken, true, nil
			},
			"sources of example.com/dep are not listed": func(
				string,
			) ([]ImportSource, bool, error) {
				return nil, false, nil
			},
		} {
		for _, rule := range
			[]TypesRule{
				NewMissingEnumSwitchCaseRule().(TypesRule),
				NewMissingEnumMapKeyRule().(TypesRule),
			} {
			ctx, file, _ := enumImportContext(t, lookup)
			if _, err := rule.RunTypes(ctx, file);
				err == nil || !strings.Contains(err.Error(), message) {
				t.Errorf(
					"%s: error = %v, want %q",
					rule.Metadata().ID,
					err,
					message,
				)
			}
		}
	}
}

// TestImportedEnumMembersReadOnlyCheckedEnums reads an imported package's
// sources only for a type that has enum constants there, once per analyzed
// package, memoized on the context when it has no package syntax.
func TestImportedEnumMembersReadOnlyCheckedEnums(t *testing.T) {
	t.Parallel()

	reads := 0
	ctx, _, dep := enumImportContext(
		t,
		func(string) ([]ImportSource, bool, error) {
			reads++
			return nil, true, nil
		},
	)
	plain := dep.Scope().Lookup("Plain").(*types.TypeName)
	mode := dep.Scope().Lookup("Mode").(*types.TypeName)
	if members, found := enumMembersOf(ctx, plain); found || members != nil || reads != 0 {
		t.Fatalf("Plain = %v, %t after %d reads", members, found, reads)
	}
	for range 2 {
		if members, found := enumMembersOf(ctx, mode);
			!found || len(members) != 1 || reads != 1 {
			t.Fatalf("Mode = %v, %t after %d reads", members, found, reads)
		}
	}
	if importedEnumSetsOf(ctx) != importedEnumSetsOf(ctx) {
		t.Fatal("imported enum sets are not memoized")
	}
}

// enumImportContext type-checks a file that switches on, and keys a map by,
// every member of example.com/dep's enum Mode, so nothing is reported before
// an error; dep also declares Plain, which has no constants. The context has
// no package syntax and reads dep's sources through lookup.
func enumImportContext(
	t *testing.T,
	lookup func(string) ([]ImportSource, bool, error),
) (*TypesContext, *ast.File, *types.Package) {
	t.Helper()
	dep := types.NewPackage("example.com/dep", "dep")
	named := make(map[string]*types.Named)
	for _, name := range []string{"Mode", "Plain"} {
		named[name] = types.NewNamed(
			types.NewTypeName(token.NoPos, dep, name, nil),
			types.Typ[types.Int],
			nil,
		)
		dep.Scope().Insert(named[name].Obj())
	}
	mode := named["Mode"]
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
	)
	return ctx.WithImportSources(lookup), syntax, dep
}

// packageImporter imports its one package for every path.
type packageImporter struct {
	*types.Package
}

func (i packageImporter) Import(string) (*types.Package, error) {
	return i.Package, nil
}
