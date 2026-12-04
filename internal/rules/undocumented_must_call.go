package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

type undocumentedMustCallRule struct{}

// NewUndocumentedMustCallRule constructs the restriction rule for runtime
// calls to panicking Must functions without a justification comment.
func NewUndocumentedMustCallRule() Rule {
	return undocumentedMustCallRule{}
}

func (undocumentedMustCallRule) Metadata() Metadata {
	includeTestsDefault := BooleanOption(false)
	return Metadata{
		ID: "undocumented-must-call",
		Summary: "detects runtime Must calls without a Panic: comment",
		Documentation: "By Go convention a function or method named Must or MustX panics instead of returning an error. At package initialization that is the intended way to reject a broken constant, but inside a function body the input usually comes from configuration, requests, or other runtime state, and a panic there takes down the goroutine or the process. This restriction rule requires each such call to carry a // Panic: comment, on the line above the call or its statement or at the end of the line where either starts, that says why the call cannot panic, so the reasoning is reviewed and kept next to the call.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategorySafety, CategoryMaintainability},
		Options: []OptionMetadata{
			{
				Name: "include-tests",
				Summary: "report Must calls in files whose base name ends in _test.go",
				Kind: OptionBoolean,
				Default: &includeTestsDefault,
			},
		},
		KnownLimitations: []string{
			"A callee counts as a Must function only by its name: Must, or Must followed by an uppercase letter, digit, or underscore. Functions that panic under other names are not covered.",
			"Package-level variable initializers, init function bodies, and function literals they call immediately run once at startup and are not reported; function literals there that escape, such as registered handlers, and goroutines they start are reported.",
			"Direct calls inside a function or method whose own name is a Must name are not reported, because that function passes the panic on to its callers by contract; escaping function literals and goroutines it starts are still reported.",
			"Callees whose first parameter is a testing package type, such as *testing.T or testing.TB, are not reported, because they fail the test instead of panicking.",
			"A function named for a must-use contract rather than a panic, such as MustUse, is still reported and needs a reasoned suppression.",
			"Package-level function calls whose arguments are all constants are not reported to avoid noise from fixed inputs such as literal patterns; such a callee that reads runtime state, such as an environment lookup by a constant key, is missed. Method calls are always reported because the receiver is runtime state.",
			"Test files are excluded by default because tests commonly use Must helpers to fail fast; include-tests enables the same policy for tests.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Say why the call cannot panic",
				Incorrect: "pattern := regexp.MustCompile(config.Pattern)",
				Correct: "// Panic: Config.Validate already compiled this pattern.\npattern := regexp.MustCompile(config.Pattern)",
			},
		},
	}
}

func (undocumentedMustCallRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.fileSet == nil {
		return nil, fmt.Errorf(
			"undocumented-must-call requires a file and type information",
		)
	}
	includeTests, found := ctx.BooleanOption("include-tests")
	if !found {
		return nil, fmt.Errorf("undocumented-must-call requires the include-tests option")
	}
	if !includeTests && strings.HasSuffix(filepath.Base(ctx.File().Path()), "_test.go") {
		return nil, nil
	}
	walker := mustCallWalker{
		ctx: ctx,
		documented: panicCommentLines(ctx, file),
		findings: make([]Finding, 0),
	}
	for _, declaration := range file.Decls {
		switch declaration := declaration.(type) {
		case *ast.FuncDecl:
			if declaration.Body == nil {
				continue
			}
			if declaration.Recv == nil && declaration.Name.Name == "init" ||
				mustFunctionName(declaration.Name.Name) {
				walker.walkInitializer(declaration.Body)
				continue
			}
			walker.walkRuntime(declaration.Body)
		case *ast.GenDecl:
			walker.walkInitializer(declaration)
		}
		if walker.err != nil {
			return nil, walker.err
		}
	}
	return walker.findings, nil
}

type mustCallWalker struct {
	ctx *TypesContext
	// documented holds the lines that a qualifying // Panic: comment
	// documents: the line after the comment ends and the line it starts on.
	documented map[int]bool
	findings []Finding
	err error
}

// walkInitializer visits code whose direct Must calls are exempt: package
// initializers and init bodies, which run once at startup, and Must function
// bodies, which pass the panic on to their callers. It reports only inside
// function literals that escape to run later and goroutines started there.
func (w *mustCallWalker) walkInitializer(root ast.Node) {
	ast.Inspect(
		root,
		func(current ast.Node) bool {
			if w.err != nil {
				return false
			}
			switch value := current.(type) {
			case *ast.GoStmt:
				if literal, immediate := ast.Unparen(value.Call.Fun).(*ast.FuncLit);
					immediate {
					w.walkRuntime(literal.Body)
					for _, argument := range value.Call.Args {
						w.walkInitializer(argument)
					}
					return false
				}
			case *ast.CallExpr:
				if literal, immediate := ast.Unparen(value.Fun).(*ast.FuncLit);
					immediate {
					w.walkInitializer(literal.Body)
					for _, argument := range value.Args {
						w.walkInitializer(argument)
					}
					return false
				}
			case *ast.FuncLit:
				w.walkRuntime(value.Body)
				return false
			}
			return true
		},
	)
}

// walkRuntime reports Must calls in code that runs after initialization.
func (w *mustCallWalker) walkRuntime(root ast.Node) {
	var statements []ast.Stmt
	var stack []ast.Node
	ast.Inspect(
		root,
		func(current ast.Node) bool {
			if w.err != nil {
				return false
			}
			if current == nil {
				if statement, isStatement := stack[len(stack) - 1].(ast.Stmt);
					isStatement &&
						len(statements) > 0 &&
						statements[len(statements) - 1] == statement {
					statements = statements[:len(statements) - 1]
				}
				stack = stack[:len(stack) - 1]
				return true
			}
			stack = append(stack, current)
			if statement, isStatement := current.(ast.Stmt); isStatement {
				statements = append(statements, statement)
			}
			call, isCall := current.(*ast.CallExpr)
			if !isCall {
				return true
			}
			var enclosing ast.Stmt
			if len(statements) > 0 {
				enclosing = statements[len(statements) - 1]
			}
			w.checkCall(call, enclosing)
			return true
		},
	)
}

func (w *mustCallWalker) checkCall(call *ast.CallExpr, enclosing ast.Stmt) {
	function := mustCallee(w.ctx.Info(), call)
	if function == nil {
		return
	}
	signature, _ := function.Type().(*types.Signature)
	if signature != nil && signature.Recv() == nil && constantArguments(w.ctx.Info(), call) ||
		testingHelperSignature(signature) {
		return
	}
	if w.documentedAt(call.Pos()) || enclosing != nil && w.documentedAt(enclosing.Pos()) {
		return
	}
	range_, err := w.ctx.Range(call.Fun)
	if err != nil {
		w.err = err
		return
	}
	w.findings = append(
		w.findings,
		Finding{
			MessageKey: "undocumented-must-call",
			Message: fmt.Sprintf(
				"call to %s can panic and has no // Panic: comment",
				mustCalleeName(function),
			),
			Range: range_,
			Help: "add a // Panic: comment that says why the call cannot panic, or call the variant that returns an error",
		},
	)
}

func (w *mustCallWalker) documentedAt(position token.Pos) bool {
	return w.documented[w.ctx.fileSet.PositionFor(position, false).Line]
}

// mustCallee returns the function or method a call invokes when its name is
// a Must name, and nil otherwise.
func mustCallee(info *types.Info, call *ast.CallExpr) *types.Func {
	callee := ast.Unparen(call.Fun)
	switch generic := callee.(type) {
	case *ast.IndexExpr:
		callee = generic.X
	case *ast.IndexListExpr:
		callee = generic.X
	}
	var object types.Object
	switch value := ast.Unparen(callee).(type) {
	case *ast.Ident:
		object = info.Uses[value]
	case *ast.SelectorExpr:
		object = info.Uses[value.Sel]
	}
	function, _ := object.(*types.Func)
	if function == nil || !mustFunctionName(function.Name()) {
		return nil
	}
	return function
}

// mustFunctionName reports whether a name follows the Must convention:
// Must alone, or Must followed by an uppercase letter, digit, or underscore.
func mustFunctionName(name string) bool {
	rest, found := strings.CutPrefix(name, "Must")
	if !found {
		return false
	}
	if rest == "" {
		return true
	}
	next, _ := utf8.DecodeRuneInString(rest)
	return unicode.IsUpper(next) || unicode.IsDigit(next) || next == '_'
}

// testingHelperSignature reports whether the first parameter is a type from
// the testing package, such as *testing.T or testing.TB. Such helpers fail
// the test through that value instead of panicking.
func testingHelperSignature(signature *types.Signature) bool {
	if signature == nil || signature.Params().Len() == 0 {
		return false
	}
	parameter := signature.Params().At(0).Type()
	if pointer, isPointer := parameter.(*types.Pointer); isPointer {
		parameter = pointer.Elem()
	}
	named, isNamed := types.Unalias(parameter).(*types.Named)
	return isNamed && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "testing"
}

func constantArguments(info *types.Info, call *ast.CallExpr) bool {
	if len(call.Args) == 0 {
		return false
	}
	for _, argument := range call.Args {
		if info.Types[argument].Value == nil {
			return false
		}
	}
	return true
}

func mustCalleeName(function *types.Func) string {
	signature, _ := function.Type().(*types.Signature)
	if signature != nil && signature.Recv() != nil {
		receiver := signature.Recv().Type()
		if pointer, isPointer := receiver.(*types.Pointer); isPointer {
			receiver = pointer.Elem()
		}
		if named, isNamed := types.Unalias(receiver).(*types.Named); isNamed {
			return named.Obj().Name() + "." + function.Name()
		}
		return function.Name()
	}
	if function.Pkg() == nil {
		return function.Name()
	}
	return function.Pkg().Name() + "." + function.Name()
}

// panicCommentLines returns the lines documented by comment groups that
// hold a "Panic:" line followed by an explanation.
func panicCommentLines(ctx *TypesContext, file *ast.File) map[int]bool {
	lines := make(map[int]bool)
	for _, group := range file.Comments {
		if !panicJustification(group.Text()) {
			continue
		}
		lines[ctx.fileSet.PositionFor(group.Pos(), false).Line] = true
		if startsOwnLine(ctx, group.Pos()) {
			lines[ctx.fileSet.PositionFor(group.End(), false).Line + 1] = true
		}
	}
	return lines
}

// startsOwnLine reports whether only spaces and tabs precede the position on
// its physical line, so a comment there documents the following line rather
// than trailing the code before it.
func startsOwnLine(ctx *TypesContext, position token.Pos) bool {
	offset := ctx.fileSet.PositionFor(position, false).Offset
	content := ctx.File().Bytes()
	if offset < 0 || offset > len(content) {
		return false
	}
	for index := offset - 1; index >= 0 && content[index] != '\n'; index-- {
		if content[index] != ' ' && content[index] != '\t' {
			return false
		}
	}
	return true
}

func panicJustification(text string) bool {
	offset := 0
	for line := range strings.Lines(text) {
		offset += len(line)
		rest, found := strings.CutPrefix(strings.TrimSpace(line), "Panic:")
		if !found {
			continue
		}
		return strings.TrimSpace(rest) != "" || strings.TrimSpace(text[offset:]) != ""
	}
	return false
}
