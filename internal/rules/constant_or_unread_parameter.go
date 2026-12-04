package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

type constantOrUnreadParameterRule struct{}

// NewConstantOrUnreadParameterRule constructs the rule for parameters of
// unexported functions that are never read or always receive one constant,
// and results that no caller uses.
func NewConstantOrUnreadParameterRule() Rule {
	return constantOrUnreadParameterRule{}
}

func (constantOrUnreadParameterRule) Metadata() Metadata {
	return Metadata{
		ID: "constant-or-unread-parameter",
		Summary: "detects parameters of unexported functions that are never read or always receive one constant, and results no caller uses",
		Documentation: "An unexported function is called only from its own package and its tests, so those call sites are all the callers it will ever have. A parameter the body never reads, a parameter every call passes the same constant to, or a result every caller ignores is dead weight in the signature: callers must still supply or receive it, and readers assume it matters. This is the Go form of the unparam linter, limited to package-level functions whose every reference is a direct call.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Only unexported package-level functions are checked; methods may need their signature to satisfy an interface.",
			"A function used as a value, such as a callback or a variable's initializer, keeps its signature and is not checked.",
			"A constant parameter needs at least two call sites that all pass the same constant value; a single caller is not evidence of a fixed value.",
			"A parameter passed only to the function's own recursive call counts as read.",
			"Calls in files the current build tags exclude are not seen, so a parameter or result used only there is reported.",
			"No fix is offered because changing a signature changes every call site and may be part of a larger design.",
		},
		Examples: []Example{
			{
				Title: "Drop a parameter every caller sets to the same value",
				Incorrect: "func render(name string, pretty bool) string { ... }\nrender(\"a\", true)\nrender(\"b\", true)",
				Correct: "func render(name string) string { ... }\nrender(\"a\")\nrender(\"b\")",
			},
		},
	}
}

func (constantOrUnreadParameterRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf("constant-or-unread-parameter requires type information")
	}
	fileSet, info, files := ctx.FileSet(), ctx.Info(), ctx.Files()
	// The in-package test variant also sees the calls made from tests.
	if variant, found := ctx.TestVariant(); found {
		if variant.IllTyped() || variant.Info() == nil {
			return []PackageFinding{}, nil
		}
		fileSet, info, files = variant.FileSet(), variant.Info(), variant.Files()
	}
	targets := make(map[string]PackageFile)
	for _, file := range ctx.Files() {
		if file.Target() && file.Source() != nil {
			targets[file.Source().Path()] = file
		}
	}
	analysis := newParameterAnalysis(info, files)
	findings := make([]PackageFinding, 0)
	for _, candidate := range analysis.candidates {
		usage := analysis.usage[candidate.object]
		if usage == nil || usage.escapes || len(usage.calls) == 0 {
			continue
		}
		position := fileSet.PositionFor(candidate.declaration.Pos(), false)
		file, found := targets[position.Filename]
		if !found {
			continue
		}
		report := func(node ast.Node, message, help string) error {
			start := fileSet.PositionFor(node.Pos(), false)
			end := fileSet.PositionFor(node.End(), false)
			tokenFile := ctx.FileSet().File(file.Syntax().Pos())
			if tokenFile == nil {
				return fmt.Errorf(
					"constant-or-unread-parameter target file has no position mapping",
				)
			}
			range_, err := file.PositionRange(
				tokenFile.Pos(start.Offset),
				tokenFile.Pos(end.Offset),
			)
			if err != nil {
				return err
			}
			findings = append(
				findings,
				PackageFinding{
					File: file,
					Finding: Finding{
						MessageKey: "constant-or-unread-parameter",
						Message: message,
						Range: range_,
						Help: help,
					},
				},
			)
			return nil
		}
		if err := analysis.reportParameters(candidate, usage, report); err != nil {
			return nil, err
		}
		if err := analysis.reportResults(candidate, usage, report); err != nil {
			return nil, err
		}
	}
	return findings, nil
}

type parameterCandidate struct {
	object *types.Func
	declaration *ast.FuncDecl
}

type parameterCall struct {
	call *ast.CallExpr
	// usedResults records, per result index, whether this call site uses it.
	usedResults []bool
}

type parameterUsage struct {
	escapes bool
	calls []parameterCall
}

type parameterAnalysis struct {
	info *types.Info
	candidates []parameterCandidate
	usage map[*types.Func]*parameterUsage
}

func newParameterAnalysis(info *types.Info, files []PackageFile) *parameterAnalysis {
	analysis := &parameterAnalysis{info: info, usage: make(map[*types.Func]*parameterUsage)}
	for _, file := range files {
		syntax := file.Syntax()
		if syntax == nil {
			continue
		}
		for _, declaration := range syntax.Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function == nil ||
				function.Recv != nil ||
				function.Body == nil ||
				function.Name.IsExported() ||
				function.Name.Name == "init" ||
				function.Name.Name == "main" ||
				function.Name.Name == "_" ||
				exportedByDirective(function) {
				continue
			}
			object, _ := info.Defs[function.Name].(*types.Func)
			if object == nil {
				continue
			}
			analysis.candidates = append(
				analysis.candidates,
				parameterCandidate{object, function},
			)
			analysis.usage[object] = &parameterUsage{}
		}
	}
	for _, file := range files {
		if file.Syntax() != nil {
			analysis.collectCalls(file.Syntax())
		}
	}
	return analysis
}

// exportedByDirective reports whether a doc comment exports or links the
// function, which fixes its signature for code outside Go.
func exportedByDirective(function *ast.FuncDecl) bool {
	if function.Doc == nil {
		return false
	}
	for _, comment := range function.Doc.List {
		if strings.HasPrefix(comment.Text, "//export ") ||
			strings.HasPrefix(comment.Text, "//go:linkname ") ||
			strings.HasPrefix(comment.Text, "//go:cgo_export_") {
			return true
		}
	}
	return false
}

// collectCalls records every reference to a candidate: a direct call with
// the results its context uses, or an escape when the function is used as a
// value.
func (a *parameterAnalysis) collectCalls(file *ast.File) {
	stack := make([]ast.Node, 0, 32)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			stack = append(stack, node)
			identifier, ok := node.(*ast.Ident)
			if !ok {
				return true
			}
			object, _ := a.info.Uses[identifier].(*types.Func)
			if object == nil {
				return true
			}
			usage := a.usage[object.Origin()]
			if usage == nil {
				return true
			}
			call, outer := directCall(stack)
			if call == nil {
				usage.escapes = true
				return true
			}
			results := object.Type().(*types.Signature).Results().Len()
			usage.calls = append(
				usage.calls,
				parameterCall{call, usedResults(outer, call, results)},
			)
			return true
		},
	)
}

// directCall returns the call whose callee is the identifier on top of the
// stack, allowing parentheses and explicit instantiation, and the node that
// contains that call.
func directCall(stack []ast.Node) (*ast.CallExpr, ast.Node) {
	child := stack[len(stack) - 1]
	for index := len(stack) - 2; index >= 0; index-- {
		switch parent := stack[index].(type) {
		case *ast.ParenExpr:
			child = parent
			continue
		case *ast.IndexExpr:
			if parent.X == child {
				child = parent
				continue
			}
		case *ast.IndexListExpr:
			if parent.X == child {
				child = parent
				continue
			}
		case *ast.CallExpr:
			if parent.Fun == child {
				var outer ast.Node
				for up := index - 1; up >= 0; up-- {
					if _, paren := stack[up].(*ast.ParenExpr); !paren {
						outer = stack[up]
						break
					}
				}
				return parent, outer
			}
		}
		return nil, nil
	}
	return nil, nil
}

// usedResults reports, per result, whether the call's context uses it.
func usedResults(outer ast.Node, call *ast.CallExpr, count int) []bool {
	used := make([]bool, count)
	switch statement := outer.(type) {
	case *ast.ExprStmt, *ast.GoStmt, *ast.DeferStmt:
		return used
	case *ast.AssignStmt:
		if len(statement.Rhs) == 1 && len(statement.Lhs) == count && count > 1 {
			for index, target := range statement.Lhs {
				used[index] = !isBlank(target)
			}
			return used
		}
		if len(statement.Rhs) == len(statement.Lhs) && count == 1 {
			for index, value := range statement.Rhs {
				if ast.Unparen(value) == call {
					used[0] = !isBlank(statement.Lhs[index])
					return used
				}
			}
		}
	case *ast.ValueSpec:
		if len(statement.Values) == 1 && len(statement.Names) == count && count > 1 {
			for index, name := range statement.Names {
				used[index] = name.Name != "_"
			}
			return used
		}
		if len(statement.Values) == len(statement.Names) && count == 1 {
			for index, value := range statement.Values {
				if ast.Unparen(value) == call {
					used[0] = statement.Names[index].Name != "_"
					return used
				}
			}
		}
	}
	for index := range used {
		used[index] = true
	}
	return used
}

func isBlank(expression ast.Expr) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	return ok && identifier.Name == "_"
}

func (a *parameterAnalysis) reportParameters(
	candidate parameterCandidate,
	usage *parameterUsage,
	report func(ast.Node, string, string) error,
) error {
	signature := candidate.object.Type().(*types.Signature)
	read := make(map[types.Object]bool)
	ast.Inspect(
		candidate.declaration.Body,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident); ok {
				if object := a.info.Uses[identifier]; object != nil {
					read[object] = true
				}
			}
			return true
		},
	)
	index := 0
	for _, field := range candidate.declaration.Type.Params.List {
		names := field.Names
		if len(names) == 0 {
			index++
			continue
		}
		for _, name := range names {
			parameterIndex := index
			index++
			object := a.info.Defs[name]
			if object == nil || name.Name == "_" {
				continue
			}
			if !read[object] {
				if err := report(
					name,
					fmt.Sprintf(
						"parameter %s of %s is never read",
						name.Name,
						candidate.object.Name(),
					),
					"remove the parameter, or rename it to _ when the signature must stay",
				);
					err != nil {
					return err
				}
				continue
			}
			if signature.Variadic() && parameterIndex == signature.Params().Len() - 1 {
				continue
			}
			if value, constant_ := a.constantArgument(usage, parameterIndex);
				constant_ {
				if err := report(
					name,
					fmt.Sprintf(
						"parameter %s of %s always receives %s",
						name.Name,
						candidate.object.Name(),
						value,
					),
					"remove the parameter and use the value directly in the function",
				);
					err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// constantArgument returns the constant every call passes at the index, when
// there are at least two calls and none spreads a multi-value call or slice.
func (a *parameterAnalysis) constantArgument(usage *parameterUsage, index int) (string, bool) {
	if len(usage.calls) < 2 {
		return "", false
	}
	var first constant.Value
	for _, call := range usage.calls {
		if call.call.Ellipsis.IsValid() || index >= len(call.call.Args) {
			return "", false
		}
		value := a.info.Types[call.call.Args[index]].Value
		if value == nil {
			return "", false
		}
		if first == nil {
			first = value
		} else if first.Kind() != value.Kind() ||
			!constant.Compare(first, token.EQL, value) {
			return "", false
		}
	}
	return first.ExactString(), true
}

func (a *parameterAnalysis) reportResults(
	candidate parameterCandidate,
	usage *parameterUsage,
	report func(ast.Node, string, string) error,
) error {
	results := candidate.declaration.Type.Results
	if results == nil {
		return nil
	}
	index := 0
	for _, field := range results.List {
		count := max(len(field.Names), 1)
		for offset := range count {
			resultIndex := index + offset
			used := false
			for _, call := range usage.calls {
				if resultIndex < len(call.usedResults) &&
					call.usedResults[resultIndex] {
					used = true
					break
				}
			}
			if used {
				continue
			}
			var node ast.Node = field.Type
			if len(field.Names) != 0 {
				node = field.Names[offset]
			}
			if err := report(
				node,
				fmt.Sprintf(
					"result %d of %s is never used by its callers",
					resultIndex,
					candidate.object.Name(),
				),
				"remove the result, or use it at the call sites",
			);
				err != nil {
				return err
			}
		}
		index += count
	}
	return nil
}
