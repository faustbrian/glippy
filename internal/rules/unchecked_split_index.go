package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

type uncheckedSplitIndexRule struct{}

// NewUncheckedSplitIndexRule constructs the rule for constant indexes into
// split results that are never length-checked.
func NewUncheckedSplitIndexRule() Rule {
	return uncheckedSplitIndexRule{}
}

func (uncheckedSplitIndexRule) Metadata() Metadata {
	return Metadata{
		ID: "unchecked-split-index",
		Summary: "detects constant indexes into split results without a length check",
		Documentation: "strings.Split returns a single element when the separator is missing, and strings.Fields returns none for blank input, so strings.Split(header, \" \")[1] or fields[0] panics with an index out of range on malformed input. Input that comes from a request, a file, or a carrier is exactly where the separator can be missing. Check the length first, or use strings.Cut, which reports whether the separator was found.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetNursery},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only strings and bytes Split, SplitN, SplitAfter, SplitAfterN, Fields, and FieldsFunc results are tracked, indexed with a constant directly or through a local variable assigned once from the call; indexes from 1 are reported for the split functions, which always return at least one element, and from 0 for the fields functions.",
			"Any len call on the variable, or a strings or bytes Contains, Count, Index, or LastIndex call on the same input and separator, earlier in the function counts as a check, whether or not it guards the index; a result passed to another function or reassigned is not followed, and calls with a constant string argument are not reported.",
			"No fix is offered because the right handling of malformed input is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Use strings.Cut",
				Incorrect: "token := strings.Split(header, \" \")[1]",
				Correct: "_, token, found := strings.Cut(header, \" \")\nif !found {\n\treturn errMalformedHeader\n}",
			},
		},
	}
}

func (uncheckedSplitIndexRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("unchecked-split-index requires type information")
	}
	var body *ast.BlockStmt
	switch function := node.(type) {
	case *ast.FuncDecl:
		body = function.Body
	case *ast.FuncLit:
		body = function.Body
	default:
		return nil, fmt.Errorf(
			"unchecked-split-index requires a function declaration or literal",
		)
	}
	if body == nil {
		return nil, nil
	}
	info := ctx.Info()
	// results maps a local variable to the split call it was assigned from.
	results := make(map[types.Object]string)
	// splitKeys maps a variable to the input and separator of its split call.
	splitKeys := make(map[types.Object]string)
	// searched holds the earliest position of a strings or bytes Contains,
	// Count, or Index call per input and separator.
	searched := make(map[string]token.Pos)
	assignments := make(map[types.Object]int)
	// checked holds the earliest position of a len call on each variable.
	checked := make(map[types.Object]token.Pos)
	escaped := make(map[types.Object]bool)
	inspectOwnBody(
		body,
		func(node ast.Node) {
			switch value := node.(type) {
			case *ast.AssignStmt:
				for index, left := range value.Lhs {
					identifier, _ := left.(*ast.Ident)
					if identifier == nil {
						continue
					}
					object := info.ObjectOf(identifier)
					if object == nil {
						continue
					}
					assignments[object]++
					if len(value.Lhs) == len(value.Rhs) {
						if name := splitFunction(info, value.Rhs[index]);
							name != "" {
							results[object] = name
							splitKeys[object] = splitKey(
								value.Rhs[index],
							)
						}
					}
				}
			case *ast.ValueSpec:
				for index, name := range value.Names {
					object := info.Defs[name]
					if object == nil {
						continue
					}
					assignments[object]++
					if len(value.Values) == len(value.Names) {
						if function := splitFunction(
							info,
							value.Values[index],
						);
							function != "" {
							results[object] = function
							splitKeys[object] = splitKey(
								value.Values[index],
							)
						}
					}
				}
			case *ast.CallExpr:
				if key := separatorSearchKey(info, value); key != "" {
					if previous, found := searched[key];
						!found || value.Pos() < previous {
						searched[key] = value.Pos()
					}
				}
				for _, argument := range value.Args {
					identifier, _ := ast.Unparen(argument).(*ast.Ident)
					if identifier == nil {
						continue
					}
					object := info.Uses[identifier]
					if isBuiltinNamed(info, value, "len") ||
						isBuiltinNamed(info, value, "cap") {
						if previous, found := checked[object];
							!found || value.Pos() < previous {
							checked[object] = value.Pos()
						}
					} else {
						escaped[object] = true
					}
				}
			}
		},
	)
	findings := make([]Finding, 0)
	var walkErr error
	inspectOwnBody(
		body,
		func(node ast.Node) {
			if walkErr != nil {
				return
			}
			index, ok := node.(*ast.IndexExpr)
			if !ok {
				return
			}
			position, ok := constantIndex(info, index.Index)
			if !ok {
				return
			}
			function := splitFunction(info, index.X)
			key := splitKey(index.X)
			if function == "" {
				identifier, _ := ast.Unparen(index.X).(*ast.Ident)
				if identifier == nil {
					return
				}
				object := info.Uses[identifier]
				function = results[object]
				if function == "" || assignments[object] != 1 || escaped[object] {
					return
				}
				if checkPosition, found := checked[object];
					found && checkPosition < index.Pos() {
					return
				}
				key = splitKeys[object]
			}
			if searchPosition, found := searched[key];
				found && key != "" && searchPosition < index.Pos() {
				return
			}
			if position < minimumUnsafeIndex(function) {
				return
			}
			range_, err := ctx.Range(index)
			if err != nil {
				walkErr = err
				return
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "unchecked-split-index",
					Message: fmt.Sprintf(
						"index %d of a %s result panics when the input has fewer parts",
						position,
						function,
					),
					Range: range_,
					Help: "check the length first, or use strings.Cut, which reports whether the separator was found",
				},
			)
		},
	)
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

// inspectOwnBody visits every node of the body outside nested function
// literals, which are functions of their own.
func inspectOwnBody(body *ast.BlockStmt, visit func(ast.Node)) {
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if node == nil {
				return false
			}
			if _, literal := node.(*ast.FuncLit); literal {
				return false
			}
			visit(node)
			return true
		},
	)
}

// splitFunction returns the qualified name of a strings or bytes split or
// fields call whose input is not a constant, and an empty string otherwise.
func splitFunction(info *types.Info, expression ast.Expr) string {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) == 0 {
		return ""
	}
	if info.Types[call.Args[0]].Value != nil {
		return ""
	}
	for _, packagePath := range []string{"strings", "bytes"} {
		function := directStandardFunction(info, call.Fun, packagePath)
		if function == nil {
			continue
		}
		switch function.Name() {
		case "Split", "SplitN", "SplitAfter", "SplitAfterN", "Fields", "FieldsFunc":
			return packagePath + "." + function.Name()
		}
	}
	return ""
}

// splitKey returns the input and separator of a split call as one string,
// or an empty string for other expressions and fields calls.
func splitKey(expression ast.Expr) string {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) < 2 {
		return ""
	}
	return types.ExprString(call.Args[0]) + "\x00" + types.ExprString(call.Args[1])
}

// separatorSearchKey returns the key of a strings or bytes Contains, Count,
// Index, or LastIndex call, which shows the code checked for the separator.
func separatorSearchKey(info *types.Info, call *ast.CallExpr) string {
	if len(call.Args) != 2 {
		return ""
	}
	for _, packagePath := range []string{"strings", "bytes"} {
		function := directStandardFunction(info, call.Fun, packagePath)
		if function == nil {
			continue
		}
		switch function.Name() {
		case "Contains", "Count", "Index", "LastIndex":
			return types.ExprString(call.Args[0]) +
				"\x00" +
				types.ExprString(call.Args[1])
		}
	}
	return ""
}

func minimumUnsafeIndex(function string) int64 {
	switch function {
	case "strings.Fields", "strings.FieldsFunc", "bytes.Fields", "bytes.FieldsFunc":
		return 0
	default:
		return 1
	}
}

func constantIndex(info *types.Info, expression ast.Expr) (int64, bool) {
	value := info.Types[ast.Unparen(expression)].Value
	if value == nil || value.Kind() != constant.Int {
		return 0, false
	}
	return constant.Int64Val(value)
}

func isBuiltinNamed(info *types.Info, call *ast.CallExpr, name string) bool {
	identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
	if identifier == nil {
		return false
	}
	builtin, _ := info.Uses[identifier].(*types.Builtin)
	return builtin != nil && builtin.Name() == name
}
