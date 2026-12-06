package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/tools/go/callgraph/rta"
	"golang.org/x/tools/go/ssa"
)

type missingTZDataRule struct{}

// NewMissingTZDataRule constructs the rule for programs that load time zones
// without embedding the time zone database.
func NewMissingTZDataRule() Rule {
	return missingTZDataRule{}
}

func (missingTZDataRule) Metadata() Metadata {
	return Metadata{
		ID: "missing-tzdata",
		Summary: "detects main programs that reach time.LoadLocation without embedding time/tzdata",
		Documentation: "time.LoadLocation reads the zoneinfo database from the host: ZONEINFO, the system zoneinfo directories, or $GOROOT/lib/time/zoneinfo.zip. Images built FROM scratch, and other minimal images without a tzdata package, have none of them, so the call fails with unknown time zone and code that falls back to UTC silently uses the wrong zone. Importing time/tzdata, or building with -tags timetzdata, embeds the database in the binary. The rule builds the whole program, runs rapid type analysis from each main package's init and main functions, and reports a main package whose program reaches a time.LoadLocation call, other than one for UTC, Local or the empty name, when the package does not import time/tzdata directly or through its dependencies.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresDependencySyntax: true,
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"A -tags timetzdata passed only to go build cannot be seen; list the tag in the analysis targets so the load includes it, or import time/tzdata in the main package.",
			"An image that ships a zoneinfo database, such as distroless or an Alpine image with the tzdata package, or one that sets ZONEINFO, does not need the embedded copy; the rule cannot see the image, which is why it is opt-in.",
			"A time.LoadLocation call in a package-level variable initializer runs at startup and counts as reached; a call inside a function counts when the innermost function or closure around it is reached; a function value such as loader := time.LoadLocation counts only when time.LoadLocation itself is reached through a call other than a direct time.LoadLocation call, such as a dynamic call or a call of the local alias. A call reached only through reflection or go:linkname is not seen.",
			"A call whose name is not a constant is reported even when the name is always UTC or Local at run time, and so is a call through a function value, such as load(\"UTC\") after load := time.LoadLocation.",
			"Only time.LoadLocation is checked: time.Local, which the runtime loads from the TZ environment variable and /etc/localtime, falls back to UTC silently and is out of scope.",
			"As in rapid type analysis generally, a function value that is created but never called counts as reached when the program makes any dynamic call with the same signature, or when the program imports reflect.Value.Call, as any program using fmt does.",
			"The whole program, including the standard library, is loaded from source, and each main package whose imports have a candidate call inside a function is converted to SSA on its own, which costs seconds per program on a large application.",
			"Packages with type errors anywhere in the program disable the rule for the load.",
		},
		Examples: []Example{
			{
				Title: "Embed the time zone database in the program",
				Incorrect: "package main\n\nimport \"time\"\n\nfunc main() {\n\thelsinki, err := time.LoadLocation(\"Europe/Helsinki\")\n\t...\n}",
				Correct: "package main\n\nimport (\n\t\"time\"\n\t_ \"time/tzdata\"\n)\n\nfunc main() {\n\thelsinki, err := time.LoadLocation(\"Europe/Helsinki\")\n\t...\n}",
			},
		},
	}
}

func (missingTZDataRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf("missing-tzdata requires type information")
	}
	mainFile, mainFunction := programMainFunction(ctx)
	if mainFunction == nil {
		return []PackageFinding{}, nil
	}
	value, err := ctx.ProgramValue(
		"missing-tzdata",
		func() (any, error) {
			// ProgramValue fails without a program, so the packages exist.
			views, _ := ctx.ProgramPackages()
			return analyzeTZDataPrograms(views)
		},
	)
	if err != nil {
		return nil, err
	}
	call, found := value.(map[string]string)[ctx.Package().Path()]
	if !found {
		return []PackageFinding{}, nil
	}
	range_, err := mainFile.Range(mainFunction.Name)
	if err != nil {
		return nil, err
	}
	return []PackageFinding{
		{
			File: mainFile,
			Finding: Finding{
				MessageKey: "missing-tzdata",
				Message: fmt.Sprintf(
					"this program reaches time.LoadLocation at %s without embedding time/tzdata, so it fails where the host has no zoneinfo database",
					call,
				),
				Range: range_,
				Help: "add import _ \"time/tzdata\" to this main package, or build with -tags timetzdata",
			},
		},
	}, nil
}

// tzdataCandidate is a time.LoadLocation use that may need the database.
type tzdataCandidate struct {
	position token.Pos
	packagePath string
	// call marks a use as the callee of a call; any other use passes
	// time.LoadLocation as a function value.
	call bool
	// enclosing is the innermost function declaration or literal around
	// the use, or nil for a use in a package-level initializer.
	enclosing ast.Node
}

// analyzeTZDataPrograms maps the import path of each main package whose
// program reaches a time.LoadLocation use without importing time/tzdata to
// the position of the first such use.
func analyzeTZDataPrograms(views []PackageDependency) (map[string]string, error) {
	selected, byTypes, err := selectProgramPackages(views)
	if err != nil || selected == nil {
		return map[string]string{}, err
	}
	result := make(map[string]string)
	fileSet := selected[0].FileSet()
	for _, view := range selected {
		if view.Package().Name() != "main" || view.Package().Scope().Lookup("main") == nil {
			continue
		}
		closure := importClosure(view.Package())
		if slices.ContainsFunc(
			closure,
			func(package_ *types.Package) bool {
				return package_.Path() == "time/tzdata"
			},
		) {
			continue
		}
		var candidates []tzdataCandidate
		directSites := make(map[token.Pos]bool)
		for _, package_ := range closure {
			if dependency, found := byTypes[package_]; found {
				candidates = append(
					candidates,
					loadLocationCandidates(dependency, directSites)...,
				)
			}
		}
		if len(candidates) == 0 {
			continue
		}
		reached, found := firstReachedCandidate(
			fileSet,
			byTypes,
			view,
			candidates,
			directSites,
		)
		if !found {
			continue
		}
		position := fileSet.PositionFor(reached.position, false)
		result[view.Package().Path()] = fmt.Sprintf(
			"%s/%s:%d",
			reached.packagePath,
			filepath.Base(position.Filename),
			position.Line,
		)
	}
	return result, nil
}

// programMainFunction returns the main function of a main package and the
// file that declares it, outside test files, or nil.
func programMainFunction(ctx *PackageContext) (PackageFile, *ast.FuncDecl) {
	var mainFile PackageFile
	var mainFunction *ast.FuncDecl
	if ctx.Package().Name() != "main" {
		return mainFile, nil
	}
	for _, file := range ctx.Files() {
		if !file.Target() ||
			file.Syntax() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		for _, declaration := range file.Syntax().Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function != nil && function.Recv == nil && function.Name.Name == "main" {
				mainFile, mainFunction = file, function
			}
		}
	}
	return mainFile, mainFunction
}

// selectProgramPackages returns the non-test program packages indexed by
// their types, or nil when any of them has type errors. It fails when a
// package lacks type information or the packages do not share a file set.
// The rules that call it run only for a loaded main package, so the
// selection is never empty.
func selectProgramPackages(
	views []PackageDependency,
) ([]PackageDependency, map[*types.Package]PackageDependency, error) {
	selected := make([]PackageDependency, 0, len(views))
	for _, view := range views {
		if view.Package() == nil || view.Info() == nil || view.FileSet() == nil {
			return nil, nil, fmt.Errorf(
				"program package %q is missing type information",
				view.PackageID(),
			)
		}
		if testPackageID(view.PackageID()) {
			continue
		}
		if view.IllTyped() {
			return nil, nil, nil
		}
		selected = append(selected, view)
	}
	fileSet := selected[0].FileSet()
	byTypes := make(map[*types.Package]PackageDependency, len(selected))
	for _, view := range selected {
		if view.FileSet() != fileSet {
			return nil, nil, fmt.Errorf("program packages do not share one file set")
		}
		byTypes[view.Package()] = view
	}
	return selected, byTypes, nil
}

// importClosure returns a package and every package it imports.
func importClosure(root *types.Package) []*types.Package {
	seen := map[*types.Package]bool{root: true}
	closure := []*types.Package{root}
	for index := 0; index < len(closure); index++ {
		for _, imported := range closure[index].Imports() {
			if !seen[imported] {
				seen[imported] = true
				closure = append(closure, imported)
			}
		}
	}
	return closure
}

// loadLocationCandidates returns the uses of time.LoadLocation in a package,
// except calls with a constant UTC, Local or empty name, which need no
// database. It adds the positions SSA gives every direct call of
// time.LoadLocation, exempt or not, to directSites: the Lparen of the call,
// and the go or defer keyword of a statement that makes it.
func loadLocationCandidates(
	view PackageDependency,
	directSites map[token.Pos]bool,
) []tzdataCandidate {
	info := view.Info()
	var candidates []tzdataCandidate
	for _, file := range viewSyntax(view) {
		exempt := make(map[*ast.Ident]bool)
		callees := make(map[*ast.Ident]bool)
		ast.PreorderStack(
			file,
			nil,
			func(node ast.Node, stack []ast.Node) bool {
				switch typed := node.(type) {
				case *ast.CallExpr:
					identifier := loadLocationCallee(typed.Fun)
					if identifier == nil ||
						!isLoadLocation(info.Uses[identifier]) {
						return true
					}
					callees[identifier] = true
					directSites[typed.Lparen] = true
					switch statement := stack[len(stack) - 1].(type) {
					case *ast.GoStmt:
						directSites[statement.Go] = true
					case *ast.DeferStmt:
						directSites[statement.Defer] = true
					}
					value := info.Types[typed.Args[0]].Value
					if value != nil &&
						value.Kind() == constant.String &&
						slices.Contains(
							[]string{"", "UTC", "Local"},
							constant.StringVal(value),
						) {
						exempt[identifier] = true
					}
				case *ast.Ident:
					if exempt[typed] || !isLoadLocation(info.Uses[typed]) {
						return true
					}
					var enclosing ast.Node
					for index := len(stack) - 1;
						index >= 0 && enclosing == nil;
						index-- {
						switch stack[index].(type) {
						case *ast.FuncDecl, *ast.FuncLit:
							enclosing = stack[index]
						}
					}
					candidates = append(
						candidates,
						tzdataCandidate{
							position: typed.Pos(),
							packagePath: view.Package().Path(),
							call: callees[typed],
							enclosing: enclosing,
						},
					)
				}
				return true
			},
		)
	}
	return candidates
}

func loadLocationCallee(function ast.Expr) *ast.Ident {
	switch typed := ast.Unparen(function).(type) {
	case *ast.Ident:
		return typed
	case *ast.SelectorExpr:
		return typed.Sel
	}
	return nil
}

func isLoadLocation(object types.Object) bool {
	function, ok := object.(*types.Func)
	return ok &&
		function.Pkg() != nil &&
		function.Pkg().Path() == "time" &&
		function.Name() == "LoadLocation"
}

// mainProgramAnalysis runs rapid type analysis from a main package's init
// and main functions. Each program gets its own SSA, built from the main
// package and its imports only: rapid type analysis treats every
// address-taken function as called once reflect.Value.Call is part of the
// SSA program, so a shared program would make one binary's result depend on
// the others in the load.
func mainProgramAnalysis(
	fileSet *token.FileSet,
	byTypes map[*types.Package]PackageDependency,
	view PackageDependency,
) *rta.Result {
	_, created := buildProgramSSA(fileSet, []PackageDependency{view}, byTypes)
	main := created[view.Package()]
	roots := make([]*ssa.Function, 0, 2)
	for _, name := range []string{"init", "main"} {
		if function := main.Func(name); function != nil {
			roots = append(roots, function)
		}
	}
	return rta.Analyze(roots, true)
}

// firstReachedCandidate returns the first candidate that the main
// package's program reaches. A call in a package-level initializer runs at
// startup. A call inside a function is reached when rapid type analysis
// from the package's init and main functions reaches the innermost
// function around it. A function value is reached when the analysis
// reaches time.LoadLocation through any call that is not one of the direct
// calls in directSites: a dynamic call, reflection, or a call through a
// local alias that SSA has turned into a static call.
func firstReachedCandidate(
	fileSet *token.FileSet,
	byTypes map[*types.Package]PackageDependency,
	view PackageDependency,
	candidates []tzdataCandidate,
	directSites map[token.Pos]bool,
) (tzdataCandidate, bool) {
	for _, candidate := range candidates {
		if candidate.call && candidate.enclosing == nil {
			return candidate, true
		}
	}
	analysis := mainProgramAnalysis(fileSet, byTypes, view)
	reachedSyntax := make(map[ast.Node]bool, len(analysis.Reachable))
	calledAsValue := false
	for function := range analysis.Reachable {
		if syntax := function.Syntax(); syntax != nil {
			reachedSyntax[syntax] = true
		}
		if function.Pkg == nil ||
			function.Pkg.Pkg.Path() != "time" ||
			function.Name() != "LoadLocation" {
			continue
		}
		// A direct call is judged at its own call site. Any other call
		// reaches a function value: SSA lifts load := time.LoadLocation, so
		// load(name) becomes a static call at a site that is not direct.
		for _, edge := range analysis.CallGraph.Nodes[function].In {
			if edge.Site == nil || !directSites[edge.Site.Pos()] {
				calledAsValue = true
			}
		}
	}
	for _, candidate := range candidates {
		if candidate.call && reachedSyntax[candidate.enclosing] ||
			!candidate.call && calledAsValue {
			return candidate, true
		}
	}
	return tzdataCandidate{}, false
}
