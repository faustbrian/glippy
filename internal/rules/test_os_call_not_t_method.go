package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"strings"
)

const testOSCallNotTMethodID = "test-os-call-not-t-method"

// testOSReplacement describes a process-wide os call and the testing method
// that undoes it when the test ends.
type testOSReplacement struct {
	method string
	effect string
	undo string
	// parallelSafe reports whether the testing method may be called after
	// t.Parallel; Setenv and Chdir panic there.
	parallelSafe bool
	// parent reports whether the first argument is a parent directory, which
	// must be the empty string for the default location to be replaced.
	parent bool
	// help replaces the default "use t.Method()" help.
	help string
}

var testOSReplacements = map[string]testOSReplacement{
	"os.Setenv": {
		method: "Setenv",
		effect: "changes the environment for the rest of the process",
		undo: "restores it when the test ends",
	},
	"os.Chdir": {
		method: "Chdir",
		effect: "changes the working directory for the rest of the process",
		undo: "restores it when the test ends",
	},
	"os.MkdirTemp": {
		method: "TempDir",
		effect: "leaves the directory behind unless the test removes it",
		undo: "removes it when the test ends",
		parallelSafe: true,
		parent: true,
	},
	"io/ioutil.TempDir": {
		method: "TempDir",
		effect: "leaves the directory behind unless the test removes it",
		undo: "removes it when the test ends",
		parallelSafe: true,
		parent: true,
	},
	"os.CreateTemp": {
		method: "TempDir",
		effect: "leaves the file behind in the shared temporary directory unless the test removes it",
		undo: "gives it a directory that is removed when the test ends",
		parallelSafe: true,
		parent: true,
		help: "create the file with os.CreateTemp(%s.TempDir(), pattern)",
	},
	"io/ioutil.TempFile": {
		method: "TempDir",
		effect: "leaves the file behind in the shared temporary directory unless the test removes it",
		undo: "gives it a directory that is removed when the test ends",
		parallelSafe: true,
		parent: true,
		help: "create the file with os.CreateTemp(%s.TempDir(), pattern)",
	},
	"os.TempDir": {
		method: "TempDir",
		effect: "returns the temporary directory every test and process shares",
		undo: "gives the test its own directory and removes it when the test ends",
		parallelSafe: true,
	},
}

type testOSCallNotTMethodRule struct{}

// NewTestOSCallNotTMethodRule constructs the restriction rule for os calls
// in tests that a testing method replaces.
func NewTestOSCallNotTMethodRule() Rule {
	return testOSCallNotTMethodRule{}
}

func (testOSCallNotTMethodRule) Metadata() Metadata {
	return Metadata{
		ID: testOSCallNotTMethodID,
		Summary: "detects os.Setenv, os.Chdir, os.MkdirTemp, os.CreateTemp and os.TempDir in tests that can use t.Setenv, t.Chdir and t.TempDir",
		Documentation: "os.Setenv and os.Chdir change the whole process, os.MkdirTemp and os.CreateTemp create a directory or file that stays until something removes it, and os.TempDir returns the directory every test shares. A test that calls them has to restore the state or remove what it created itself, in every path out of the test, or the change leaks into later tests and the directory or file stays on disk; files written to os.TempDir stay in the shared directory. testing.T, B, F and TB provide Setenv, Chdir (Go 1.24) and TempDir, which undo the change when the test and its subtests end. go-skills' testing and Cobra references and the usetesting linter ask tests to use them. This restriction rule reports the os call, and ioutil.TempDir and ioutil.TempFile, in a _test.go file inside a function or function literal that can see a named testing parameter.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Only _test.go files are checked, and only calls that can see a named *testing.T, *testing.B, *testing.F or testing.TB parameter, as test-context-not-t-context finds it; TestMain and functions without one are not reported, nor are calls inside a cleanup callback or a fuzz target.",
			"os.Setenv and os.Chdir are not reported in a function, or a subtest of a function, that calls Parallel on its testing parameter, because t.Setenv and t.Chdir panic there; the suspicious rule parallel-test-mutates-process-state reports those calls.",
			"os.MkdirTemp, os.CreateTemp, ioutil.TempDir and ioutil.TempFile are reported only when the parent directory argument is the constant empty string, because t.TempDir always uses the default location; os.TempDir is always reported where a testing parameter is in scope.",
			"A test that needs the shared temporary directory itself, such as one computing where the code under test writes with os.TempDir, is reported too and needs a reasoned suppression.",
			"The name pattern of os.MkdirTemp is not considered: t.TempDir chooses its own names, so code that finds directories by their pattern needs a reasoned suppression.",
			"os.Unsetenv has no testing counterpart and is not reported.",
			"No fix is offered: the testing methods also undo the change, which tests that restore the state by hand would now do twice.",
		},
		Examples: []Example{
			{
				Title: "Let the test restore the environment",
				Incorrect: "func TestConfig(t *testing.T) {\n\tos.Setenv(\"MODE\", \"test\")\n\tdefer os.Unsetenv(\"MODE\")\n}",
				Correct: "func TestConfig(t *testing.T) {\n\tt.Setenv(\"MODE\", \"test\")\n}",
			},
		},
	}
}

func (testOSCallNotTMethodRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, _ := node.(*ast.File)
	if file == nil || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a file and type information",
			testOSCallNotTMethodID,
		)
	}
	if !strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	callbacks := func(function ast.Node) map[*ast.FuncLit]bool {
		return cleanupCallbacks(info, function)
	}
	findings := make([]Finding, 0)
	var stack []ast.Node
	var rangeErr error
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if rangeErr != nil {
				return false
			}
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			stack = append(stack, node)
			call, _ := node.(*ast.CallExpr)
			name, replacement, found := testOSCall(info, call)
			if !found {
				return true
			}
			testing, _ := enclosingTestingParameter(info, stack, callbacks)
			if testing == "" ||
				!replacement.parallelSafe && enclosingTestIsParallel(info, stack) {
				return true
			}
			range_, err := ctx.Range(call)
			if err != nil {
				rangeErr = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: testOSCallNotTMethodID,
					Message: fmt.Sprintf(
						"%s %s; %s.%s %s",
						name,
						replacement.effect,
						testing,
						replacement.method,
						replacement.undo,
					),
					Range: range_,
					Help: testOSHelp(replacement, testing),
				},
			)
			return true
		},
	)
	if rangeErr != nil {
		return nil, rangeErr
	}
	return findings, nil
}

// testOSCall returns the qualified name and replacement of a call the rule
// reports wherever a testing parameter is in scope.
func testOSCall(info *types.Info, call *ast.CallExpr) (string, testOSReplacement, bool) {
	if call == nil {
		return "", testOSReplacement{}, false
	}
	function, _ := restrictionCallObject(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return "", testOSReplacement{}, false
	}
	signature, _ := function.Type().(*types.Signature)
	key := function.Pkg().Path() + "." + function.Name()
	replacement, found := testOSReplacements[key]
	if !found || signature.Recv() != nil {
		return "", testOSReplacement{}, false
	}
	if replacement.parent {
		parent := info.Types[call.Args[0]].Value
		if parent == nil ||
			parent.Kind() != constant.String ||
			constant.StringVal(parent) != "" {
			return "", testOSReplacement{}, false
		}
	}
	return function.Pkg().Name() + "." + function.Name(), replacement, true
}

// enclosingTestIsParallel reports whether any function on the stack calls
// Parallel on its testing parameter: a subtest of a parallel test also runs
// beside other tests, and t.Setenv and t.Chdir panic there.
func enclosingTestIsParallel(info *types.Info, stack []ast.Node) bool {
	for _, node := range stack {
		var function *ast.FuncType
		switch value := node.(type) {
		case *ast.FuncDecl:
			function = value.Type
		case *ast.FuncLit:
			function = value.Type
		default:
			continue
		}
		name, _, found := testingContextParameter(info, function)
		if found && name != "" && callsTestingParallel(info, node, name) {
			return true
		}
	}
	return false
}

// callsTestingParallel reports whether the function calls Parallel on its testing
// parameter of the given name. Nested function literals, such as subtests,
// are skipped: a subtest's Parallel call does not make its parent parallel.
func callsTestingParallel(info *types.Info, function ast.Node, testing string) bool {
	parallel := false
	ast.Inspect(
		function,
		func(node ast.Node) bool {
			if literal, _ := node.(*ast.FuncLit); literal != nil && node != function {
				return false
			}
			call, _ := node.(*ast.CallExpr)
			if call == nil || parallel {
				return !parallel
			}
			selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if selector == nil || selector.Sel.Name != "Parallel" {
				return true
			}
			receiver, _ := ast.Unparen(selector.X).(*ast.Ident)
			parallel = receiver != nil &&
				receiver.Name == testing &&
				testingContextType(info.TypeOf(receiver)) != ""
			return !parallel
		},
	)
	return parallel
}

// testOSHelp tells how to replace the call with the testing method.
func testOSHelp(replacement testOSReplacement, testing string) string {
	if replacement.help != "" {
		return fmt.Sprintf(replacement.help, testing)
	}
	return fmt.Sprintf("use %s.%s()", testing, replacement.method)
}
