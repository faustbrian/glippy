package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

const testNeverReachesPackageID = "test-never-reaches-package"

type testNeverReachesPackageRule struct{}

// NewTestNeverReachesPackageRule constructs the rule for tests that use
// nothing of the package they test.
func NewTestNeverReachesPackageRule() Rule {
	return testNeverReachesPackageRule{}
}

func (testNeverReachesPackageRule) Metadata() Metadata {
	return Metadata{
		ID: testNeverReachesPackageID,
		Summary: "detects tests that use nothing of the package under test",
		Documentation: "A test that never calls, references or builds anything declared in the non-test files of its package exercises only literals, test doubles and other packages, so it passes whatever the package does; it is often a test left behind after the code it covered moved, or a check of the standard library. The rule follows each Test function through its typed reference graph, which contains its call graph: every function, method, method value and generic function declared in the package's _test.go files that it names, directly or through other test helpers, every method of a test-file type it has a value of, since an interface call may run it, and the initializers of the test files' package-level variables it reads. The test reaches its package when anything it follows references a function, method, variable or type declared in the package's non-test files, or, from an external _test package, anything of the package it tests, when any expression it follows has a type that mentions a type declared there, or when it names anything of another package that imports the package under test, such as a shared test helper. Testing the standard library or a dependency is sometimes the point, so the rule is in the restriction preset.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategorySuspicious, CategoryMaintainability},
		KnownLimitations: []string{
			"Only Test functions in _test.go files of a package that has non-test files are checked; an external _test package that does not import its package is not checked.",
			"Using any type of the package, even only to build a value, counts as reaching it, since methods such as MarshalJSON may run through reflection.",
			"A package-level variable declared in a _test.go file is followed through its initializer only; a value an init function or another test stores in it later is not.",
			"Naming anything of another package counts as reaching the package under test when that package imports it, directly or indirectly, whatever the callee does.",
			"A value of a test-file type counts as running all of that type's methods, since an interface call may run any of them.",
			"A test that runs the package's command as a separate process, or reaches it only through reflection or a plugin, is reported; suppress it with the reason.",
			"No fix is offered, because what the test should exercise is a test decision.",
		},
		Examples: []Example{
			{
				Title: "Test the package, not the standard library",
				Incorrect: "func TestTrim(t *testing.T) {\n\tif strings.TrimSpace(\" a \") != \"a\" {\n\t\tt.Fatal(\"trim\")\n\t}\n}",
				Correct: "func TestNormalize(t *testing.T) {\n\tif Normalize(\" a \") != \"a\" {\n\t\tt.Fatal(\"normalize\")\n\t}\n}",
			},
		},
	}
}

func (testNeverReachesPackageRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, _ := node.(*ast.FuncDecl)
	if declaration == nil ||
		ctx == nil ||
		ctx.Info() == nil ||
		ctx.File() == nil ||
		ctx.Package() == nil ||
		ctx.PackageSyntax() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration, type information and package syntax",
			testNeverReachesPackageID,
		)
	}
	if !testFunction(ctx, declaration) ||
		unconditionalSkip(ctx.Info(), declaration.Body) != nil {
		return nil, nil
	}
	search, ok := newPackageReachSearch(ctx)
	if !ok || search.reaches(declaration) {
		return nil, nil
	}
	range_, err := ctx.Range(declaration.Name)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: testNeverReachesPackageID,
			Message: fmt.Sprintf(
				"%s uses nothing of package %s: no function, method, variable or type it reaches is declared outside the test files",
				declaration.Name.Name,
				search.underTest.Name(),
			),
			Range: range_,
			Help: "exercise the package's own code, move the test to the package it checks, or suppress the finding with the reason",
		},
	}, nil
}

// packageReachSearch decides whether a test reaches the package it tests
// by following its typed reference graph: every object an identifier in
// the test resolves to, and the type of every expression in it.
type packageReachSearch struct {
	info *types.Info
	fileSet *token.FileSet
	own *types.Package
	underTest *types.Package
	external bool
	functions map[*types.Func]*ast.FuncDecl
	initializers map[*types.Var]ast.Expr
	importers map[*types.Package]bool
	visited map[ast.Node]bool
	typesSeen map[*types.TypeName]bool
}

// newPackageReachSearch finds the package under test, which is the package
// itself or, for an external _test package, the package it imports under
// the path without the suffix. It reports false when there is nothing to
// reach: a package without non-test files, or an external test package
// that does not import its package.
func newPackageReachSearch(ctx *TypesContext) (*packageReachSearch, bool) {
	search := &packageReachSearch{
		info: ctx.Info(),
		fileSet: ctx.fileSet,
		own: ctx.Package(),
		underTest: ctx.Package(),
		importers: make(map[*types.Package]bool),
		visited: make(map[ast.Node]bool),
		typesSeen: make(map[*types.TypeName]bool),
	}
	index := ctx.PackageSyntax().memoized(
		"test-reach-index",
		func() any {
			return buildTestReachIndex(ctx)
		},
	).(testReachIndex)
	search.functions = index.functions
	search.initializers = index.initializers
	if path, external := strings.CutSuffix(search.own.Path(), "_test"); external {
		search.external = true
		search.underTest = nil
		for _, imported := range search.own.Imports() {
			if imported.Path() == path {
				search.underTest = imported
			}
		}
		return search, search.underTest != nil
	}
	return search, index.hasSource
}

// testReachIndex holds the declarations of a package's test files that a
// test follows, and whether the package has non-test files.
type testReachIndex struct {
	functions map[*types.Func]*ast.FuncDecl
	initializers map[*types.Var]ast.Expr
	hasSource bool
}

func buildTestReachIndex(ctx *TypesContext) testReachIndex {
	index := testReachIndex{
		functions: make(map[*types.Func]*ast.FuncDecl),
		initializers: make(map[*types.Var]ast.Expr),
	}
	syntax := ctx.PackageSyntax()
	for position := range syntax.Len() {
		file := syntax.At(position)
		if !isTestFilePath(ctx.fileSet.PositionFor(file.Package, false).Filename) {
			index.hasSource = true
			continue
		}
		index.add(ctx.Info(), file)
	}
	return index
}

// add records the functions and methods a test file declares,
// which a test follows when it names them, and the initializer of each
// package-level variable, which a test reading the variable runs.
func (index testReachIndex) add(info *types.Info, file *ast.File) {
	for _, declaration := range file.Decls {
		switch declaration := declaration.(type) {
		case *ast.FuncDecl:
			if function, ok := info.Defs[declaration.Name].(*types.Func); ok {
				index.functions[function] = declaration
			}
		case *ast.GenDecl:
			if declaration.Tok != token.VAR {
				continue
			}
			for _, spec := range declaration.Specs {
				value := spec.(*ast.ValueSpec)
				for position, name := range value.Names {
					variable, _ := info.Defs[name].(*types.Var)
					// One call may initialize several variables.
					values := value.Values
					if len(values) == len(value.Names) {
						values = values[position:position + 1]
					}
					if len(values) == 1 {
						index.initializers[variable] = values[0]
					}
				}
			}
		}
	}
}

// reaches reports whether a function declaration or expression of the
// test files uses the package under test: names something declared under
// test, uses a package that imports it, has an expression whose type
// mentions a type declared under test, or names a test-file function,
// method, variable or type that reaches it.
func (s *packageReachSearch) reaches(node ast.Node) bool {
	if node == nil || s.visited[node] {
		return false
	}
	s.visited[node] = true
	found := false
	ast.Inspect(
		node,
		func(node ast.Node) bool {
			if found {
				return false
			}
			if expression, ok := node.(ast.Expr);
				ok && s.reachesType(s.info.TypeOf(expression)) {
				found = true
				return false
			}
			identifier, _ := node.(*ast.Ident)
			if identifier != nil {
				found = s.reachesObject(s.info.Uses[identifier])
			}
			return !found
		},
	)
	return found
}

// reachesObject reports whether a used object belongs to the package under
// test, to a package that imports it, or is a test-file function, method
// or variable that reaches it.
func (s *packageReachSearch) reachesObject(object types.Object) bool {
	if object == nil || object.Pkg() == nil {
		return false
	}
	if function, ok := object.(*types.Func); ok {
		object = function.Origin()
	}
	if s.declaredUnderTest(object) {
		return true
	}
	if object.Pkg() != s.own {
		return s.importsUnderTest(object.Pkg())
	}
	switch object := object.(type) {
	case *types.Func:
		// A method of a test-file interface has no declaration to follow.
		declaration, ok := s.functions[object]
		return ok && s.reaches(declaration)
	case *types.Var:
		return s.reaches(s.initializers[object])
	}
	return false
}

// reachesType reports whether a type mentions a type declared under test,
// or a test-file type one of whose methods reaches the package, since a
// value of it may be called through an interface.
func (s *packageReachSearch) reachesType(type_ types.Type) bool {
	return s.mentions(type_, make(map[types.Type]bool))
}

func (s *packageReachSearch) mentions(type_ types.Type, seen map[types.Type]bool) bool {
	if type_ == nil || seen[type_] {
		return false
	}
	seen[type_] = true
	switch value := types.Unalias(type_).(type) {
	case *types.Named:
		object := value.Origin().Obj()
		if s.declaredUnderTest(object) || s.methodsReach(value.Origin()) {
			return true
		}
		for argument := range value.TypeArgs().Types() {
			if s.mentions(argument, seen) {
				return true
			}
		}
	case *types.Pointer:
		return s.mentions(value.Elem(), seen)
	case *types.Slice:
		return s.mentions(value.Elem(), seen)
	case *types.Array:
		return s.mentions(value.Elem(), seen)
	case *types.Chan:
		return s.mentions(value.Elem(), seen)
	case *types.Map:
		return s.mentions(value.Key(), seen) || s.mentions(value.Elem(), seen)
	case *types.Struct:
		for index := range value.NumFields() {
			if s.mentions(value.Field(index).Type(), seen) {
				return true
			}
		}
	case *types.Tuple:
		for variable := range value.Variables() {
			if s.mentions(variable.Type(), seen) {
				return true
			}
		}
	case *types.Signature:
		return s.mentions(value.Params(), seen) || s.mentions(value.Results(), seen)
	}
	return false
}

// methodsReach reports whether a method declared in the test files on a
// named type of the package reaches the package under test.
func (s *packageReachSearch) methodsReach(named *types.Named) bool {
	object := named.Obj()
	if object.Pkg() != s.own || s.typesSeen[object] {
		return false
	}
	s.typesSeen[object] = true
	for method := range named.Methods() {
		if s.reaches(s.functions[method]) {
			return true
		}
	}
	return false
}

// declaredUnderTest reports whether an object belongs to the package under
// test and, for an in-package test, is declared outside its test files.
func (s *packageReachSearch) declaredUnderTest(object types.Object) bool {
	if object.Pkg() != s.underTest {
		return false
	}
	if s.external {
		return true
	}
	position := s.fileSet.PositionFor(object.Pos(), false)
	return !isTestFilePath(position.Filename)
}

// importsUnderTest reports whether a package imports the package under
// test, directly or through other imports.
func (s *packageReachSearch) importsUnderTest(package_ *types.Package) bool {
	if package_.Path() == s.underTest.Path() {
		return true
	}
	if known, ok := s.importers[package_]; ok {
		return known
	}
	s.importers[package_] = false
	for _, imported := range package_.Imports() {
		if s.importsUnderTest(imported) {
			s.importers[package_] = true
			return true
		}
	}
	return false
}
