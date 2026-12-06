package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/cfg"
)

type parallelTestMutatesProcessStateRule struct{}

type parallelTestAssignsPackageVariableRule struct{}

// NewParallelTestMutatesProcessStateRule constructs the rule for a parallel
// test that changes the environment or the working directory.
func NewParallelTestMutatesProcessStateRule() Rule {
	return parallelTestMutatesProcessStateRule{}
}

// NewParallelTestAssignsPackageVariableRule constructs the opt-in rule for a
// parallel test that assigns a package-level variable.
func NewParallelTestAssignsPackageVariableRule() Rule {
	return parallelTestAssignsPackageVariableRule{}
}

func (parallelTestMutatesProcessStateRule) Metadata() Metadata {
	return Metadata{
		ID: "parallel-test-mutates-process-state",
		Summary: "detects a parallel test that changes the environment or working directory",
		Documentation: "The environment and the working directory belong to the whole process. A test that calls t.Parallel runs at the same time as every other parallel test in the package, so os.Setenv, os.Unsetenv, os.Clearenv, or os.Chdir after t.Parallel changes what those tests read: a relative testdata path opens the wrong file, a configuration test sees another test's variable, and the failures depend on scheduling. The testing package treats this as an error itself: t.Setenv and t.Chdir panic in a test that has called t.Parallel. Set the state before t.Parallel with t.Setenv or t.Chdir, or pass it to the code under test instead of reading it from the process.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only _test.go files are checked. A call is reported when the control-flow graph of the enclosing function can reach it from a call of Parallel on the function's own *testing.T parameter, including inside function literals and sequential subtests in the reached statements, which run while other parallel tests do. Every call is assumed to return. The Parallel call itself must be outside nested function literals.",
			"Only direct calls of os.Setenv, os.Unsetenv, os.Clearenv, os.Chdir, (*os.File).Chdir, syscall.Setenv, syscall.Unsetenv, syscall.Clearenv, syscall.Chdir, and syscall.Fchdir are reported; helpers called from the test are not followed, because a helper usually takes the testing value and then uses t.Setenv or t.Chdir, which panic on their own, and following plain helpers would need the whole call graph.",
			"Calls that cannot run after t.Parallel, such as those in a branch that returns after calling it, are not reported, nor are calls in a test that never calls t.Parallel, even when one of its subtests does.",
			"No fix is offered.",
		},
		Examples: []Example{
			{
				Title: "Set the environment before going parallel, or not at all",
				Incorrect: "func TestConfig(t *testing.T) {\n\tt.Parallel()\n\tos.Setenv(\"APP_MODE\", \"test\")\n}",
				Correct: "func TestConfig(t *testing.T) {\n\tcfg := load(map[string]string{\"APP_MODE\": \"test\"})\n\tt.Parallel()\n\tcheck(t, cfg)\n}",
			},
		},
	}
}

func (parallelTestAssignsPackageVariableRule) Metadata() Metadata {
	return Metadata{
		ID: "parallel-test-assigns-package-variable",
		Summary: "detects a parallel test that assigns a package-level variable",
		Documentation: "A package-level variable is shared by every test in the package. Assigning it after t.Parallel races with every other parallel test that reads it, and with the other cases of the same table when each subtest is parallel, so results depend on scheduling and go test -race reports a data race. Swap the dependency through a parameter or a field of the value under test, or keep the test sequential. The rule is opt-in because an assignment guarded by a mutex, or a variable only this test touches, is correct.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only _test.go files are checked, and only assignments, compound assignments, increments, and range assignments that the control-flow graph can reach from a call of Parallel on the enclosing function's own *testing.T parameter.",
			"The target is reported when its root is a package-level variable of any package, through fields, indexes, and dereferences, as in config.Timeout = d, cache[k] = v, or http.DefaultClient = c. Locks and atomic operations are not recognized, so guarded writes are reported too.",
			"Helpers called from the test are not followed.",
			"No fix is offered.",
		},
		Examples: []Example{
			{
				Title: "Inject the dependency instead of replacing a global",
				Incorrect: "func TestFetch(t *testing.T) {\n\tt.Parallel()\n\thttpClient = fakeClient\n}",
				Correct: "func TestFetch(t *testing.T) {\n\tt.Parallel()\n\tfetcher := Fetcher{Client: fakeClient}\n}",
			},
		},
	}
}

func (parallelTestMutatesProcessStateRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	return runParallelStateRule(ctx, node, "parallel-test-mutates-process-state", true)
}

func (parallelTestAssignsPackageVariableRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	return runParallelStateRule(ctx, node, "parallel-test-assigns-package-variable", false)
}

type parallelMutation struct {
	node ast.Node
	what string
	process bool
}

func runParallelStateRule(
	ctx *TypesContext,
	node ast.Node,
	key string,
	process bool,
) ([]Finding, error) {
	file, _ := node.(*ast.File)
	if ctx == nil || ctx.Info() == nil || file == nil {
		return nil, fmt.Errorf("%s requires type information and a file", key)
	}
	if !strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for _, mutation := range parallelMutations(ctx.Info(), file) {
		if mutation.process != process {
			continue
		}
		range_, err := ctx.Range(mutation.node)
		if err != nil {
			return nil, err
		}
		message := "parallel test " + mutation.what
		help := "pass the value to the code under test, or keep the test sequential"
		if process {
			message += ", which every other parallel test shares"
			help = "use t.Setenv or t.Chdir before t.Parallel, or pass the value to the code under test"
		} else {
			message += ", racing with other parallel tests"
		}
		findings = append(
			findings,
			Finding{MessageKey: key, Message: message, Range: range_, Help: help},
		)
	}
	return findings, nil
}

// parallelMutations returns, once each and in source order, the process
// state changes and package variable writes that follow a Parallel call on
// the enclosing function's own testing parameter.
func parallelMutations(info *types.Info, file *ast.File) []parallelMutation {
	var mutations []parallelMutation
	seen := make(map[token.Pos]bool)
	add := func(mutation parallelMutation) {
		if !seen[mutation.node.Pos()] {
			seen[mutation.node.Pos()] = true
			mutations = append(mutations, mutation)
		}
	}
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			var function *ast.FuncType
			var body *ast.BlockStmt
			switch typed := node.(type) {
			case *ast.FuncDecl:
				function, body = typed.Type, typed.Body
			case *ast.FuncLit:
				function, body = typed.Type, typed.Body
			default:
				return true
			}
			own := functionTestingParameter(info, function)
			if body == nil || own == nil || testingContextType(own.Type()) != "T" {
				return true
			}
			parallel := firstParallelCall(info, body, own)
			if parallel == nil {
				return true
			}
			rangeTargets := make(map[ast.Node]bool)
			ast.Inspect(
				body,
				func(inner ast.Node) bool {
					if loop, ok := inner.(*ast.RangeStmt);
						ok && loop.Tok == token.ASSIGN {
						rangeTargets[loop.Key] = true
						rangeTargets[loop.Value] = true
					}
					return true
				},
			)
			for _, reached := range nodesReachedFrom(body, parallel) {
				if rangeTargets[reached] {
					for _, mutation := range
						packageVariableTargets(
							info,
							[]ast.Expr{reached.(ast.Expr)},
						) {
						add(mutation)
					}
					continue
				}
				ast.Inspect(
					reached,
					func(inner ast.Node) bool {
						for _, mutation := range
							stateMutations(info, inner) {
							add(mutation)
						}
						return true
					},
				)
			}
			return true
		},
	)
	return mutations
}

// nodesReachedFrom returns the control-flow nodes of a body that can run
// after the statement holding the given call: the rest of its block and
// every node of the blocks reachable from it. Every call is assumed to
// return.
func nodesReachedFrom(body *ast.BlockStmt, call *ast.CallExpr) []ast.Node {
	graph := cfg.New(
		body,
		func(*ast.CallExpr) bool {
			return true
		},
	)
	var reached []ast.Node
	visited := make(map[*cfg.Block]bool)
	var work []*cfg.Block
	for _, block := range graph.Blocks {
		for index, node := range block.Nodes {
			if node.Pos() <= call.Pos() && call.End() <= node.End() {
				reached = append(reached, block.Nodes[index + 1:]...)
				work = append(work, block.Succs...)
			}
		}
	}
	for len(work) > 0 {
		block := work[len(work) - 1]
		work = work[:len(work) - 1]
		if visited[block] {
			continue
		}
		visited[block] = true
		reached = append(reached, block.Nodes...)
		work = append(work, block.Succs...)
	}
	return reached
}

var processStateFunctions = map[string][]string{
	"os": {"Setenv", "Unsetenv", "Clearenv", "Chdir"},
	"syscall": {"Setenv", "Unsetenv", "Clearenv", "Chdir", "Fchdir"},
}

func stateMutations(info *types.Info, node ast.Node) []parallelMutation {
	switch typed := node.(type) {
	case *ast.CallExpr:
		object := restrictionCallObject(info, typed)
		if fileChdir(object) {
			return []parallelMutation{
				{node: typed, what: "calls (*os.File).Chdir", process: true},
			}
		}
		for path, names := range processStateFunctions {
			for _, name := range names {
				if exactPackageFunction(object, path, name) {
					return []parallelMutation{
						{
							node: typed,
							what: "calls " + path + "." + name,
							process: true,
						},
					}
				}
			}
		}
	case *ast.RangeStmt:
		if typed.Tok == token.ASSIGN {
			return packageVariableTargets(info, []ast.Expr{typed.Key, typed.Value})
		}
	case *ast.AssignStmt:
		if typed.Tok == token.DEFINE {
			return nil
		}
		return packageVariableTargets(info, typed.Lhs)
	case *ast.IncDecStmt:
		if variable := packageVariableRoot(info, typed.X); variable != nil {
			return []parallelMutation{
				{
					node: typed.X,
					what: "assigns package variable " + variable.Name(),
				},
			}
		}
	}
	return nil
}

// packageVariableTargets returns a mutation for each target whose root is a
// package-level variable.
func packageVariableTargets(info *types.Info, targets []ast.Expr) []parallelMutation {
	var mutations []parallelMutation
	for _, target := range targets {
		if target == nil {
			continue
		}
		if variable := packageVariableRoot(info, target); variable != nil {
			mutations = append(
				mutations,
				parallelMutation{
					node: target,
					what: "assigns package variable " + variable.Name(),
				},
			)
		}
	}
	return mutations
}

// fileChdir reports whether a function is the Chdir method of *os.File.
func fileChdir(object types.Object) bool {
	method, _ := object.(*types.Func)
	if method == nil ||
		method.Name() != "Chdir" ||
		method.Pkg() == nil ||
		method.Pkg().Path() != "os" {
		return false
	}
	return method.Type().(*types.Signature).Recv() != nil
}

// packageVariableRoot returns the package-level variable at the root of an
// assignment target, through fields, indexes, and dereferences.
func packageVariableRoot(info *types.Info, target ast.Expr) *types.Var {
	for {
		switch typed := ast.Unparen(target).(type) {
		case *ast.Ident:
			return packageVariable(info.Uses[typed])
		case *ast.SelectorExpr:
			if identifier, ok := ast.Unparen(typed.X).(*ast.Ident); ok {
				if _, isPackage := info.Uses[identifier].(*types.PkgName);
					isPackage {
					return packageVariable(info.Uses[typed.Sel])
				}
			}
			target = typed.X
		case *ast.IndexExpr:
			target = typed.X
		case *ast.StarExpr:
			target = typed.X
		default:
			return nil
		}
	}
}

func packageVariable(object types.Object) *types.Var {
	variable, _ := object.(*types.Var)
	if variable == nil || variable.Pkg() == nil || variable.Parent() != variable.Pkg().Scope() {
		return nil
	}
	return variable
}
