package rules

import (
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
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

// partialDep declares Mode's members in sources that disagree with the
// partial scope on ModeA, so its value must come from the scope.
const partialDep = `package dep

import (
	"example.com/far"
	named "example.com/far"
	"example.com/empty"
	"example.com/ghost"
	"unsafe"
)

type Mode int

type Plain int

type Hidden int

type Holder struct{}

const (
	ModeA Mode = 5
	ModeB Mode = far.Base
	ModeC Mode = named.Base + 1
	ModeD Mode = Mode(unsafe.Sizeof(Holder{}))
	ModeE Mode = len(table)
	ModeG Mode = Mode(^uint(0) >> 31)
	modeF Mode = 9
	HiddenA Hidden = 0
)

var table [3]int

func local() {}
`

// partialDepPackage stands for dep as another package's export data
// gives it: an incomplete package with Mode, Plain and ModeA only.
func partialDepPackage() *types.Package {
	dep := types.NewPackage("example.com/dep", "dep")
	for _, name := range []string{"Mode", "Plain"} {
		named := types.NewNamed(
			types.NewTypeName(token.NoPos, dep, name, nil),
			types.Typ[types.Int],
			nil,
		)
		dep.Scope().Insert(named.Obj())
	}
	mode := dep.Scope().Lookup("Mode").Type()
	dep.Scope().Insert(types.NewConst(token.NoPos, dep, "ModeA", mode, constant.MakeInt64(0)))
	return dep
}

// partialContext gives enumImportContext's context a 386 target and an
// import resolver that binds every import of partialDep but ghost, and
// far only when bindFar is set.
func partialContext(
	t *testing.T,
	lookup func(string) ([]ImportSource, bool, error),
	bindFar bool,
) *TypesContext {
	t.Helper()
	names := map[string]string{"example.com/empty": "empty", "unsafe": "unsafe"}
	if bindFar {
		names["example.com/far"] = "far"
	}
	ctx, _, _ := enumImportContext(t, lookup)
	return ctx.
		WithImportResolution(
			func(from, path string) (ImportedPackage, bool) {
				name, bound := names[path]
				return ImportedPackage{
					Path: path,
					Name: name,
				}, bound && from == "example.com/dep"
			},
			types.SizesFor("gc", "386"),
		).
		WithLoadScope(NewLoadScope(), pathIdentity)
}

// pathIdentity identifies every package by its path, as a load without
// test variants does.
func pathIdentity(path string) (any, bool) {
	return path, true
}

// partialSources lists dep, far and an empty package, replacing any
// path's sources with those in overrides.
func partialSources(
	overrides map[string][]ImportSource,
	failures map[string]error,
) func(string) ([]ImportSource, bool, error) {
	files := map[string][]ImportSource{
		"example.com/dep": {{Path: "dep.go", Contents: []byte(partialDep)}},
		"example.com/far": {
			{Path: "far.go", Contents: []byte("package far\n\nconst Base = 2\n")},
		},
		"example.com/empty": {},
	}
	for path, sources := range overrides {
		files[path] = sources
	}
	return func(path string) ([]ImportSource, bool, error) {
		if err := failures[path]; err != nil {
			return nil, true, err
		}
		sources, listed := files[path]
		return sources, listed, nil
	}
}

// TestImportedEnumMembersOfAPartialScopeComeFromSource derives the members
// of an enum whose package the analyzed package reaches only through
// export data from the package's sources: ModeA keeps the scope's value,
// constants of imported packages resolve as the load binds them, sizes
// are the target's, an unbound import nothing uses is dropped, and
// members whose values need left-out declarations, unexported members and
// types the scope lacks drop out.
func TestImportedEnumMembersOfAPartialScopeComeFromSource(t *testing.T) {
	t.Parallel()

	ctx := partialContext(t, partialSources(nil, nil), true)
	dep := partialDepPackage()
	members, found := enumMembersOf(ctx, dep.Scope().Lookup("Mode").(*types.TypeName))
	var got []string
	for _, member := range members {
		got = append(got, member.name + "=" + member.value)
	}
	slices.Sort(got)
	if want := []string{"ModeA=0", "ModeB=2", "ModeC=3", "ModeG=1"};
		!found || !slices.Equal(got, want) || importedEnumError(ctx) != nil {
		t.Fatalf("Mode = %q, %t, %v; want %q", got, found, importedEnumError(ctx), want)
	}
	if _, found := enumMembersOf(ctx, dep.Scope().Lookup("Plain").(*types.TypeName)); found {
		t.Fatal("Plain has members")
	}
	shape := types.NewNamed(
		types.NewTypeName(token.NoPos, dep, "Shape", nil),
		types.NewStruct(nil, nil),
		nil,
	)
	reads := 0
	unread, _, _ := enumImportContext(
		t,
		func(string) ([]ImportSource, bool, error) {
			reads++
			return nil, false, nil
		},
	)
	if _, found := enumMembersOf(unread, shape.Obj()); found || reads != 0 {
		t.Fatalf("Shape is an enum after %d reads", reads)
	}
	checker := enumSourceCheckerOf(ctx)
	first, err := checker.check(ctx, "example.com/far")
	second, _ := checker.check(ctx, "example.com/far")
	if err != nil || first == nil || first != second {
		t.Fatalf("far imports = %v, %v, %v", first, second, err)
	}
}

// TestImportedEnumSourcesAreCheckedOncePerLoad shares the reduced check
// of an enum's package among every analyzed package of one load, and
// checks it again for another load, another target's sizes, or another
// package the load lists under the same path, such as a test variant,
// so none of them sees another's constants (DEVELOP-7449).
func TestImportedEnumSourcesAreCheckedOncePerLoad(t *testing.T) {
	t.Parallel()

	reads := make(map[string]int)
	sources := partialSources(nil, nil)
	lookup := func(path string) ([]ImportSource, bool, error) {
		reads[path]++
		return sources(path)
	}
	mode := partialDepPackage().Scope().Lookup("Mode").(*types.TypeName)
	scope := NewLoadScope()
	analyzed := func(
		scope *LoadScope,
		sizes types.Sizes,
		identify func(string) (any, bool),
	) (*TypesContext, string) {
		ctx := partialContext(t, lookup, true)
		ctx = ctx.WithImportResolution(ctx.resolveImport, sizes).WithLoadScope(
			scope,
			identify,
		)
		members, found := enumMembersOf(ctx, mode)
		if !found || importedEnumError(ctx) != nil {
			t.Fatalf("Mode = %v, %t, %v", members, found, importedEnumError(ctx))
		}
		return ctx, fmt.Sprint(members)
	}
	i386 := types.SizesFor("gc", "386")
	first, want := analyzed(scope, i386, pathIdentity)
	for range 2 {
		if _, got := analyzed(scope, i386, pathIdentity); got != want {
			t.Fatalf("members = %s, want %s", got, want)
		}
	}
	if checker := enumSourceCheckerOf(first);
		reads["example.com/far"] != 1 || checker.checks != 2 {
		t.Fatalf(
			"far read %d times, %d packages checked",
			reads["example.com/far"],
			checker.checks,
		)
	}
	variant := func(path string) (any, bool) {
		return path + " [example.com/dep.test]", true
	}
	for index, run := range
		[]func(){
			func() {
				analyzed(NewLoadScope(), i386, pathIdentity)
			},
			func() {
				analyzed(scope, types.SizesFor("gc", "amd64"), pathIdentity)
			},
			func() {
				analyzed(scope, i386, variant)
			},
		} {
		run()
		if reads["example.com/far"] != index + 2 {
			t.Fatalf("run %d: far read %d times", index, reads["example.com/far"])
		}
	}
}

// TestImportedEnumSourceErrorsAreSharedPerLoad fails every analyzed
// package of a load whose enum's package, or a package its constants
// use, has sources that cannot be read, reading them once.
func TestImportedEnumSourceErrorsAreSharedPerLoad(t *testing.T) {
	t.Parallel()

	mode := partialDepPackage().Scope().Lookup("Mode").(*types.TypeName)
	for _, failing := range []string{"example.com/dep", "example.com/far"} {
		reads := 0
		sources := partialSources(nil, map[string]error{failing: errors.New("unreadable")})
		lookup := func(path string) ([]ImportSource, bool, error) {
			if path == failing {
				reads++
			}
			return sources(path)
		}
		scope := NewLoadScope()
		for range 2 {
			ctx := partialContext(t, lookup, true)
			ctx = ctx.WithLoadScope(scope, pathIdentity)
			enumMembersOf(ctx, mode)
			if err := importedEnumError(ctx);
				err == nil ||
					!strings.Contains(
						err.Error(),
						"read enum constants of " + failing,
					) {
				t.Fatalf("%s: error = %v", failing, err)
			}
		}
		if reads != 1 {
			t.Fatalf("%s read %d times", failing, reads)
		}
	}
}

// TestImportedEnumSourcesNeedTheLoad fails rather than check a package's
// sources when the context has no load scope, or when the load lists no
// package under the enum's package path.
func TestImportedEnumSourcesNeedTheLoad(t *testing.T) {
	t.Parallel()

	mode := partialDepPackage().Scope().Lookup("Mode").(*types.TypeName)
	resolved := partialContext(t, partialSources(nil, nil), true)
	for message, ctx := range
		map[string]*TypesContext{
			"read enum constants of example.com/dep: no load scope": resolved.WithLoadScope(
				nil,
				nil,
			),
			"sources of example.com/dep are not listed": resolved.WithLoadScope(
				NewLoadScope(),
				func(string) (any, bool) {
					return nil, false
				},
			),
		} {
		if _, found := enumMembersOf(ctx, mode); found {
			t.Errorf("%s: Mode has members", message)
		}
		if err := importedEnumError(ctx); err == nil || err.Error() != message {
			t.Errorf("error = %v, want %q", err, message)
		}
	}
}

// TestImportedEnumMembersFailWhenAPartialScopeSourceCannotBeRead records
// an error, which fails both rules, when the sources of a partially known
// enum's package, or of a package its constants use, are not listed,
// cannot be read or do not parse, or when the load binds no package to an
// import its constants use.
func TestImportedEnumMembersFailWhenAPartialScopeSourceCannotBeRead(t *testing.T) {
	t.Parallel()

	broken := []ImportSource{{Path: "broken.go", Contents: []byte("package far\n\nconst (")}}
	unreadable := errors.New("unreadable")
	unlisted := partialSources(nil, nil)
	for message, lookup := range
		map[string]func(
			string,
		) (
			[]ImportSource,
			bool,
			error,
		){
			"sources of example.com/dep are not listed": func(
				path string,
			) ([]ImportSource, bool, error) {
				if path == "example.com/dep" {
					return nil, false, nil
				}
				return unlisted(path)
			},
			"read enum constants of example.com/dep": partialSources(
				nil,
				map[string]error{"example.com/dep": unreadable},
			),
			"parse enum constants of example.com/dep": partialSources(
				map[string][]ImportSource{"example.com/dep": broken},
				nil,
			),
			"read enum constants of example.com/far": partialSources(
				nil,
				map[string]error{"example.com/far": unreadable},
			),
			"parse enum constants of example.com/far": partialSources(
				map[string][]ImportSource{"example.com/far": broken},
				nil,
			),
			"import \"example.com/far\" of example.com/dep is not listed": partialSources(
				map[string][]ImportSource{
					"example.com/dep": {
						{
							Path: "dep.go",
							Contents: []byte(
								strings.
									NewReplacer(
										"\tnamed \"example.com/far\"\n",
										"",
										"\tModeC Mode = named.Base + 1\n",
										"",
									).
									Replace(partialDep),
							),
						},
					},
				},
				nil,
			),
		} {
		ctx := partialContext(
			t,
			lookup,
			message != "import \"example.com/far\" of example.com/dep is not listed",
		)
		mode := partialDepPackage().Scope().Lookup("Mode").(*types.TypeName)
		enumMembersOf(ctx, mode)
		if err := importedEnumError(ctx);
			err == nil || !strings.Contains(err.Error(), message) {
			t.Errorf("error = %v, want %q", err, message)
		}
	}
}

// TestDeclaredAtClampsLinesAsExportData gives a line past the 65,536
// that export data records as line 1, as the export-data importer does,
// and keeps the last recorded line (DEVELOP-7418).
func TestDeclaredAtClampsLinesAsExportData(t *testing.T) {
	t.Parallel()

	const lines = exportDataMaxLines + 2
	fileSet := token.NewFileSet()
	file := fileSet.AddFile("long.go", -1, lines)
	offsets := make([]int, lines)
	for index := range offsets {
		offsets[index] = index
	}
	if !file.SetLines(offsets) {
		t.Fatal("SetLines failed")
	}
	for line, want := range
		map[int]int{
			1: 1,
			exportDataMaxLines: exportDataMaxLines,
			exportDataMaxLines + 1: 1,
		} {
		position := declaredAt(fileSet, file.LineStart(line))
		if position.Filename != "long.go" || position.Line != want || position.Column != 0 {
			t.Errorf("line %d declared at %v, want long.go:%d", line, position, want)
		}
	}
}

// TestTypesContextKeepsTheLoadScope keeps the load scope and import
// identities that WithLoadScope gives across the context's other copies,
// and gives a nil context none.
func TestTypesContextKeepsTheLoadScope(t *testing.T) {
	t.Parallel()

	var missing *TypesContext
	if missing.WithLoadScope(NewLoadScope(), pathIdentity) != nil {
		t.Fatal("a nil context has a load scope")
	}
	scope := NewLoadScope()
	ctx := NewTypesContext(nil, nil, nil, "", nil, nil, false, OptionSet{}, nil).
		WithLoadScope(scope, pathIdentity).
		WithModulePath("example.com/m").
		WithImportPaths(nil).
		WithImportSources(nil).
		WithImportResolution(nil, nil).
		WithDeclarationFileSets(nil)
	if identity, listed := ctx.identifyImport("example.com/dep");
		ctx.loadScope != scope || !listed || identity != "example.com/dep" {
		t.Fatalf("scope %p, identity %v, %t", ctx.loadScope, identity, listed)
	}
}
