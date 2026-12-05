package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

type uncheckedLastIndexRule struct{}

// NewUncheckedLastIndexRule constructs the rule for x[len(x)-k] without a
// length check.
func NewUncheckedLastIndexRule() Rule {
	return uncheckedLastIndexRule{}
}

func (uncheckedLastIndexRule) Metadata() Metadata {
	return Metadata{
		ID: "unchecked-last-index",
		Summary: "detects x[len(x)-k] on a slice or string whose length nothing checks first",
		Documentation: "items[len(items)-1] panics with index -1 when items is empty, as it is when a query, a carrier response or a filter returns nothing. The rule reports an index x[len(x)-k] with a constant k of at least 1 on a local slice or string unless the function, after x was last set and before the index, compares len(x), a conversion of it, or x with \"\" or nil, or, when x came from splitting or matching a variable, checks that input with strings or bytes Contains, Count, Index, HasPrefix, HasSuffix or Cut, compares it or its TrimSpace with \"\", or matches it with a regexp.Regexp MatchString or Match; the index is inside a range loop over x; or x was last set, in a statement whose block encloses the index with no loop, branch or function literal between them, to a value with at least k elements: an append of at least k values, a literal of at least k elements or bytes, or, for k of 1, a strings or bytes Split or SplitAfter result. An end index on a result that short-result-last-index reports is left to that rule.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a plain local variable or parameter is followed, within one top-level function, in source order; a field such as s.items is not reported.",
			"Any comparison of len(x), a conversion of it, or of x with \"\" or nil between the last assignment to x and the index counts as a check, whether or not it guards the index, and so does any check of a split or matched input between that input's last assignment and the index.",
			"Slice bounds such as s[:len(s)-1] and x[len(x)-1:] are not reported, although they panic on an empty value too.",
			"Most reports in existing code index stacks, heaps and buffers that are non-empty by construction, so the rule is in the opt-in restriction preset for code that wants every end index guarded locally.",
			"A length the caller guarantees, for example by documenting a non-empty argument, is not seen, so the index is reported; suppress it with a reason.",
			"No fix is offered, because what an empty input should do is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Check for an empty result",
				Incorrect: "last := rows[len(rows)-1]",
				Correct: "if len(rows) == 0 {\n\treturn ErrNoRows\n}\nlast := rows[len(rows)-1]",
			},
		},
	}
}

func (uncheckedLastIndexRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return lastIndexFindings(ctx, node, "unchecked-last-index", false)
}

// lastIndexFindings reports the unchecked end indexes in a file: those whose
// operand was last set from a short result when short is true, and the rest
// otherwise.
func lastIndexFindings(
	ctx *TypesContext,
	node ast.Node,
	ruleID string,
	short bool,
) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires type information", ruleID)
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("%s requires a file", ruleID)
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, declaration := range file.Decls {
		function, _ := declaration.(*ast.FuncDecl)
		if function == nil || function.Body == nil {
			continue
		}
		facts := collectFunctionFacts(info, function.Body)
		parents := make(map[ast.Node]ast.Node)
		nilComparisons := make(map[types.Object][]token.Pos)
		inputChecks := collectInputChecks(info, function.Body)
		var indexes []*ast.IndexExpr
		var stack []ast.Node
		ast.Inspect(
			function.Body,
			func(node ast.Node) bool {
				if node == nil {
					stack = stack[:len(stack) - 1]
					return true
				}
				if len(stack) > 0 {
					parents[node] = stack[len(stack) - 1]
				}
				stack = append(stack, node)
				switch node := node.(type) {
				case *ast.IndexExpr:
					indexes = append(indexes, node)
				case *ast.BinaryExpr:
					if node.Op == token.EQL || node.Op == token.NEQ {
						for _, pair := range
							[][2]ast.Expr{
								{node.X, node.Y},
								{node.Y, node.X},
							} {
							identifier, _ := ast.Unparen(
								pair[0],
							).(*ast.Ident)
							if identifier != nil &&
								info.
									Types[ast.Unparen(pair[1])].
									IsNil() {
								if object := info.ObjectOf(
									identifier,
								);
									object != nil {
									nilComparisons[object] = append(
										nilComparisons[object],
										node.Pos(),
									)
								}
							}
						}
					}
				}
				return true
			},
		)
		for _, index := range indexes {
			operand, _ := ast.Unparen(index.X).(*ast.Ident)
			if operand == nil {
				continue
			}
			variable, _ := info.ObjectOf(operand).(*types.Var)
			if variable == nil ||
				variable.IsField() ||
				!lastIndexOperand(variable.Type()) {
				continue
			}
			offset, _ := ast.Unparen(index.Index).(*ast.BinaryExpr)
			if offset == nil ||
				offset.Op != token.SUB ||
				lengthOf(info, offset.X) != types.Object(variable) {
				continue
			}
			k, ok := constantInteger(info, offset.Y)
			if !ok || k < 1 {
				continue
			}
			last, assigned := facts.lastAssignment(variable, index.Pos())
			since := token.NoPos
			if assigned {
				since = last.end
			}
			if checkedBetween(facts.lengthComparisons[variable], since, index.Pos()) ||
				checkedBetween(nilComparisons[variable], since, index.Pos()) ||
				facts.insideRangeOver(variable, index.Pos()) {
				continue
			}
			if assigned &&
				last.value != nil &&
				inputChecked(info, facts, inputChecks, last.value, index.Pos()) {
				continue
			}
			var source *ast.CallExpr
			if assigned &&
				last.value != nil &&
				enclosesIndex(parents, last.value, index) {
				if nonEmptyValue(info, last.value, k) {
					continue
				}
				source = shortResultCall(info, last.value, k)
			}
			if (source != nil) != short {
				continue
			}
			range_, err := ctx.Range(index)
			if err != nil {
				return nil, err
			}
			message := fmt.Sprintf(
				"%s panics when %s is empty, and nothing checks its length first",
				types.ExprString(index),
				operand.Name,
			)
			if short {
				message = fmt.Sprintf(
					"%s panics when %s returns fewer than %d elements, and nothing checks the length of %s first",
					types.ExprString(index),
					types.ExprString(source.Fun),
					k,
					operand.Name,
				)
			}
			findings = append(
				findings,
				Finding{
					MessageKey: ruleID,
					Message: message,
					Range: range_,
					Help: fmt.Sprintf(
						"check len(%s) before indexing from its end",
						operand.Name,
					),
				},
			)
		}
	}
	return findings, nil
}

// checkedBetween reports whether a check position lies after since and
// before position.
func checkedBetween(positions []token.Pos, since, position token.Pos) bool {
	for _, candidate := range positions {
		if candidate > since && candidate < position {
			return true
		}
	}
	return false
}

// lastIndexOperand reports whether indexing a value of type_ by a negative
// index can panic at run time: a slice or a string. The length of an array
// or array pointer is a constant, so a bad end index there fails to compile.
func lastIndexOperand(type_ types.Type) bool {
	switch underlying := type_.Underlying().(type) {
	case *types.Slice:
		return true
	case *types.Basic:
		return underlying.Info() & types.IsString != 0
	}
	return false
}

// enclosesIndex reports whether the statement assigning value sits directly
// in a block or case body that encloses index, with no loop body, branch,
// case or function literal between that block and index, so the assignment
// runs before the index every time the index runs.
func enclosesIndex(parents map[ast.Node]ast.Node, value ast.Expr, index *ast.IndexExpr) bool {
	var statement ast.Node = value
	for {
		statement = parents[statement]
		switch statement.(type) {
		case nil:
			return false
		case *ast.AssignStmt, *ast.DeclStmt:
		default:
			continue
		}
		break
	}
	container := parents[statement]
	switch container.(type) {
	case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause:
	default:
		return false
	}
	var child ast.Node = index
	for {
		parent := parents[child]
		if parent == nil {
			return false
		}
		if parent == container {
			return true
		}
		switch parent := parent.(type) {
		case *ast.FuncLit, *ast.CaseClause, *ast.CommClause, *ast.SelectStmt:
			return false
		case *ast.IfStmt:
			if child != parent.Init && child != parent.Cond {
				return false
			}
		case *ast.ForStmt:
			if child != parent.Init {
				return false
			}
		case *ast.RangeStmt:
			if child != parent.X {
				return false
			}
		case *ast.SwitchStmt:
			if child != parent.Init && child != parent.Tag {
				return false
			}
		case *ast.TypeSwitchStmt:
			if child != parent.Init && child != parent.Assign {
				return false
			}
		}
		child = parent
	}
}

// nonEmptyValue reports whether value has at least k elements: an append of
// at least k values, a composite literal of at least k elements, a string
// constant of at least k bytes, or, for k of 1, a strings or bytes Split or
// SplitAfter result, which is never empty.
func nonEmptyValue(info *types.Info, value ast.Expr, k int64) bool {
	value = ast.Unparen(value)
	if literal, _ := value.(*ast.CompositeLit); literal != nil {
		return int64(len(literal.Elts)) >= k
	}
	if constantValue := info.Types[value].Value; constantValue != nil {
		return constantValue.Kind() == constant.String &&
			int64(len(constant.StringVal(constantValue))) >= k
	}
	call, _ := value.(*ast.CallExpr)
	if call == nil {
		return false
	}
	if isBuiltinNamed(info, call, "append") {
		return int64(len(call.Args) - 1) >= k && !call.Ellipsis.IsValid()
	}
	if k != 1 {
		return false
	}
	object := restrictionCallObject(info, call)
	for _, packagePath := range []string{"strings", "bytes"} {
		for _, name := range []string{"Split", "SplitAfter"} {
			if exactPackageFunction(object, packagePath, name) {
				return true
			}
		}
	}
	return false
}

// shortResultCall returns value when it is a call whose result can have fewer
// than k elements on ordinary input: strings or bytes Fields or FieldsFunc,
// Split or SplitAfter when k is at least 2, filepath.SplitList, or a
// regexp.Regexp Find method returning a slice, which returns nil when nothing
// matches.
func shortResultCall(info *types.Info, value ast.Expr, k int64) *ast.CallExpr {
	call, _ := ast.Unparen(value).(*ast.CallExpr)
	if call == nil {
		return nil
	}
	object := restrictionCallObject(info, call)
	for _, packagePath := range []string{"strings", "bytes"} {
		for _, name := range []string{"Fields", "FieldsFunc"} {
			if exactPackageFunction(object, packagePath, name) {
				return call
			}
		}
		if k >= 2 {
			for _, name := range []string{"Split", "SplitAfter"} {
				if exactPackageFunction(object, packagePath, name) {
					return call
				}
			}
		}
	}
	if exactPackageFunction(object, "path/filepath", "SplitList") {
		return call
	}
	method, _ := object.(*types.Func)
	if method == nil || !strings.HasPrefix(method.Name(), "Find") {
		return nil
	}
	signature, _ := method.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil || signature.Results().Len() != 1 {
		return nil
	}
	if _, isSlice := signature.Results().At(0).Type().Underlying().(*types.Slice); !isSlice {
		return nil
	}
	receiver, _ := types.Unalias(signature.Recv().Type()).(*types.Pointer)
	if receiver == nil {
		return nil
	}
	named, _ := types.Unalias(receiver.Elem()).(*types.Named)
	if named == nil ||
		named.Obj().Pkg() == nil ||
		named.Obj().Pkg().Path() != "regexp" ||
		named.Obj().Name() != "Regexp" {
		return nil
	}
	return call
}

// splitInput returns the variable whose text value splits or matches when
// value is a strings or bytes Split, SplitAfter, Fields or FieldsFunc call,
// a filepath.SplitList call, or a regexp.Regexp Find method returning a
// slice, called on a plain variable, or nil.
func splitInput(info *types.Info, value ast.Expr) types.Object {
	call, _ := ast.Unparen(value).(*ast.CallExpr)
	if call == nil || len(call.Args) == 0 {
		return nil
	}
	object := restrictionCallObject(info, call)
	producer := shortResultCall(info, call, 2) != nil
	for _, packagePath := range []string{"strings", "bytes"} {
		for _, name := range []string{"Split", "SplitAfter"} {
			if exactPackageFunction(object, packagePath, name) {
				producer = true
			}
		}
	}
	if !producer || object == nil {
		return nil
	}
	identifier, _ := ast.Unparen(call.Args[0]).(*ast.Ident)
	if identifier == nil {
		return nil
	}
	variable, _ := info.ObjectOf(identifier).(*types.Var)
	if variable == nil {
		return nil
	}
	return variable
}

// inputChecked reports whether the function checks the input of the split or
// match call that value is, between that input's last assignment and
// position: a strings or bytes Contains, Count, Index, HasPrefix, HasSuffix
// or Cut call on it, a comparison of it, its length or its TrimSpace with an
// empty value, or a regexp.Regexp MatchString or Match call on it.
func inputChecked(
	info *types.Info,
	facts *functionFacts,
	checks map[types.Object][]token.Pos,
	value ast.Expr,
	position token.Pos,
) bool {
	input := splitInput(info, value)
	if input == nil {
		return false
	}
	since := token.NoPos
	if last, assigned := facts.lastAssignment(input, position); assigned {
		since = last.end
	}
	return checkedBetween(checks[input], since, position) ||
		checkedBetween(facts.lengthComparisons[input], since, position)
}

// inputCheckFunctions are the strings and bytes functions whose call on a
// text shows what it holds before it is split.
var inputCheckFunctions = []string{
	"Contains",
	"ContainsAny",
	"ContainsRune",
	"Count",
	"Index",
	"IndexAny",
	"IndexByte",
	"IndexRune",
	"HasPrefix",
	"HasSuffix",
	"Cut",
}

// collectInputChecks maps each variable to the positions of calls and
// comparisons in body that check its text: a strings or bytes check call on
// it, a TrimSpace of it compared with an empty value, or a regexp.Regexp
// MatchString or Match call on it.
func collectInputChecks(info *types.Info, body *ast.BlockStmt) map[types.Object][]token.Pos {
	checks := make(map[types.Object][]token.Pos)
	record := func(argument ast.Expr, position token.Pos) {
		identifier, _ := ast.Unparen(argument).(*ast.Ident)
		if identifier == nil {
			return
		}
		if object := info.ObjectOf(identifier); object != nil {
			checks[object] = append(checks[object], position)
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.CallExpr:
				if len(node.Args) == 0 {
					return true
				}
				object := restrictionCallObject(info, node)
				for _, packagePath := range []string{"strings", "bytes"} {
					for _, name := range inputCheckFunctions {
						if exactPackageFunction(object, packagePath, name) {
							record(node.Args[0], node.Pos())
						}
					}
				}
				if regexpMatch(object) {
					record(node.Args[0], node.Pos())
				}
			case *ast.BinaryExpr:
				if node.Op != token.EQL && node.Op != token.NEQ {
					return true
				}
				for _, pair := range
					[][2]ast.Expr{{node.X, node.Y}, {node.Y, node.X}} {
					if !emptyValue(info, pair[1]) {
						continue
					}
					call, _ := ast.Unparen(pair[0]).(*ast.CallExpr)
					if call == nil || len(call.Args) != 1 {
						continue
					}
					object := restrictionCallObject(info, call)
					if exactPackageFunction(object, "strings", "TrimSpace") ||
						exactPackageFunction(object, "bytes", "TrimSpace") {
						record(call.Args[0], node.Pos())
					}
				}
			}
			return true
		},
	)
	return checks
}

// emptyValue reports whether expression is the constant "" or nil.
func emptyValue(info *types.Info, expression ast.Expr) bool {
	value := info.Types[ast.Unparen(expression)]
	if value.IsNil() {
		return true
	}
	return value.Value != nil &&
		value.Value.Kind() == constant.String &&
		constant.StringVal(value.Value) == ""
}

// regexpMatch reports whether object is the MatchString or Match method of
// regexp.Regexp.
func regexpMatch(object types.Object) bool {
	method, _ := object.(*types.Func)
	if method == nil || (method.Name() != "MatchString" && method.Name() != "Match") {
		return false
	}
	signature, _ := method.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return false
	}
	receiver, _ := types.Unalias(signature.Recv().Type()).(*types.Pointer)
	if receiver == nil {
		return false
	}
	named, _ := types.Unalias(receiver.Elem()).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "regexp" &&
		named.Obj().Name() == "Regexp"
}
