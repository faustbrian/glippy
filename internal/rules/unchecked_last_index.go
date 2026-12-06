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
		Documentation: "items[len(items)-1] panics with index -1 when items is empty, as it is when a query, a carrier response or a filter returns nothing. The rule reports an index x[len(x)-k] with a constant k of at least 1 on a local slice or string unless the function, after x was last set and before the index, compares len(x), a conversion of it, or x with \"\" or nil, or, when x came from splitting or matching a variable, checks that input in the way short-result-last-index describes for its producer; the index is inside a range loop over x; or x was last set, in a statement whose block encloses the index with no loop, branch or function literal between them, to a value with at least k elements: an append of at least k values, a literal of at least k elements or bytes, or, for k of 1, a strings or bytes Split or SplitAfter result. An end index on a result that short-result-last-index reports is left to that rule.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a plain local variable or parameter is followed, within one top-level function, in source order; a field such as s.items is not reported.",
			"Any comparison of len(x), a conversion of it, or of x with \"\" or nil between the last assignment to x and the index counts as a check, whether or not it guards the index; a check of a split or matched input counts only as short-result-last-index describes, on the branch where it holds.",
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
		atoms := collectCheckAtoms(info, function.Body)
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
				producerChecked(info, facts, parents, atoms, last.value, k, index) {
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

// checkKind names what a check atom shows about a text when it holds.
type checkKind int

const (
	// checkHasSeparator holds when the input contains the separator: a
	// strings or bytes Contains, ContainsRune, HasPrefix or HasSuffix call,
	// or the ok result of Cut.
	checkHasSeparator checkKind = iota
	// checkIndexFound compares an Index-family result with a constant.
	checkIndexFound
	// checkCount compares a Count result with a constant.
	checkCount
	// checkTrimmedEmpty compares TrimSpace of the input with an empty value.
	checkTrimmedEmpty
	// checkInputEmpty compares the input with an empty value.
	checkInputEmpty
	// checkInputLength compares len of the input with a constant.
	checkInputLength
	// checkRegexpMatch is a regexp.Regexp MatchString or Match call.
	checkRegexpMatch
)

// checkAtom is one condition operand that can show what a text holds.
type checkAtom struct {
	kind checkKind
	// node is the expression whose truth the condition decides.
	node ast.Expr
	// input is the checked text variable.
	input types.Object
	// needle is the separator or searched text, when the check has one.
	needle ast.Expr
	// receiver is the regexp a match call runs on.
	receiver string
	// operator and value describe a comparison with a constant, written
	// with the checked call on the left.
	operator token.Token
	value int64
}

// separatorChecks are the strings and bytes functions that hold only when
// the input contains the searched text.
var separatorChecks = []string{"Contains", "ContainsRune", "HasPrefix", "HasSuffix"}

// indexSearches are the strings and bytes functions that return -1 only
// when the input lacks the searched text.
var indexSearches = []string{"Index", "IndexByte", "IndexRune", "LastIndex", "LastIndexByte"}

// collectCheckAtoms returns the condition operands in body that can show
// what a text variable holds.
func collectCheckAtoms(info *types.Info, body *ast.BlockStmt) []checkAtom {
	var atoms []checkAtom
	cuts := make(map[types.Object]*ast.CallExpr)
	variableOf := func(expression ast.Expr) types.Object {
		identifier, _ := ast.Unparen(expression).(*ast.Ident)
		if identifier == nil {
			return nil
		}
		variable, _ := info.ObjectOf(identifier).(*types.Var)
		if variable == nil {
			return nil
		}
		return variable
	}
	textCall := func(expression ast.Expr, names []string) *ast.CallExpr {
		call, _ := ast.Unparen(expression).(*ast.CallExpr)
		if call == nil || len(call.Args) == 0 {
			return nil
		}
		object := restrictionCallObject(info, call)
		for _, packagePath := range []string{"strings", "bytes"} {
			for _, name := range names {
				if exactPackageFunction(object, packagePath, name) {
					return call
				}
			}
		}
		return nil
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				if len(node.Lhs) == 3 && len(node.Rhs) == 1 {
					if call := textCall(node.Rhs[0], []string{"Cut"});
						call != nil {
						if ok := variableOf(node.Lhs[2]); ok != nil {
							cuts[ok] = call
						}
					}
				}
			case *ast.Ident:
				call := cuts[info.Uses[node]]
				if call == nil || len(call.Args) != 2 {
					return true
				}
				if input := variableOf(call.Args[0]); input != nil {
					atoms = append(
						atoms,
						checkAtom{
							kind: checkHasSeparator,
							node: node,
							input: input,
							needle: call.Args[1],
						},
					)
				}
			case *ast.CallExpr:
				if call := textCall(node, separatorChecks);
					call != nil && len(call.Args) == 2 {
					if input := variableOf(call.Args[0]); input != nil {
						atoms = append(
							atoms,
							checkAtom{
								kind: checkHasSeparator,
								node: call,
								input: input,
								needle: call.Args[1],
							},
						)
					}
				}
				object := restrictionCallObject(info, node)
				if regexpMatch(object) && len(node.Args) == 1 {
					selector, _ := ast.Unparen(node.Fun).(*ast.SelectorExpr)
					if input := variableOf(node.Args[0]);
						input != nil && selector != nil {
						atoms = append(
							atoms,
							checkAtom{
								kind: checkRegexpMatch,
								node: node,
								input: input,
								receiver: types.ExprString(
									selector.X,
								),
							},
						)
					}
				}
			case *ast.BinaryExpr:
				switch node.Op {
				case token.EQL,
					token.NEQ,
					token.LSS,
					token.LEQ,
					token.GTR,
					token.GEQ:
				default:
					return true
				}
				for _, pair := range
					[][2]ast.Expr{{node.X, node.Y}, {node.Y, node.X}} {
					operator := node.Op
					if pair[0] == node.Y {
						operator = mirroredComparison(operator)
					}
					if emptyValue(info, pair[1]) &&
						(operator == token.EQL || operator == token.NEQ) {
						if call := textCall(pair[0], []string{"TrimSpace"});
							call != nil && len(call.Args) == 1 {
							if input := variableOf(call.Args[0]);
								input != nil {
								atoms = append(
									atoms,
									checkAtom{
										kind: checkTrimmedEmpty,
										node: node,
										input: input,
										operator: operator,
									},
								)
							}
						}
						if input := variableOf(pair[0]); input != nil {
							atoms = append(
								atoms,
								checkAtom{
									kind: checkInputEmpty,
									node: node,
									input: input,
									operator: operator,
								},
							)
						}
						continue
					}
					value, constant := constantInteger(info, pair[1])
					if !constant {
						continue
					}
					if call := textCall(pair[0], indexSearches);
						call != nil && len(call.Args) == 2 {
						if input := variableOf(call.Args[0]); input != nil {
							atoms = append(
								atoms,
								checkAtom{
									kind: checkIndexFound,
									node: node,
									input: input,
									needle: call.Args[1],
									operator: operator,
									value: value,
								},
							)
						}
					}
					if call := textCall(pair[0], []string{"Count"});
						call != nil && len(call.Args) == 2 {
						if input := variableOf(call.Args[0]); input != nil {
							atoms = append(
								atoms,
								checkAtom{
									kind: checkCount,
									node: node,
									input: input,
									needle: call.Args[1],
									operator: operator,
									value: value,
								},
							)
						}
					}
					if object := lengthOf(info, pair[0]); object != nil {
						atoms = append(
							atoms,
							checkAtom{
								kind: checkInputLength,
								node: node,
								input: object,
								operator: operator,
								value: value,
							},
						)
					}
				}
			}
			return true
		},
	)
	return atoms
}

// comparisonLowerBound returns the least value the left operand can have
// when left operator value evaluates to holds, and whether there is one.
func comparisonLowerBound(operator token.Token, value int64, holds bool) (int64, bool) {
	if !holds {
		switch operator {
		case token.LSS:
			operator = token.GEQ
		case token.LEQ:
			operator = token.GTR
		case token.GTR:
			operator = token.LEQ
		case token.GEQ:
			operator = token.LSS
		case token.EQL:
			operator = token.NEQ
		case token.NEQ:
			operator = token.EQL
		}
	}
	switch operator {
	case token.GEQ, token.EQL:
		return value, true
	case token.GTR:
		return value + 1, true
	}
	return 0, false
}

// producerChecked reports whether the function shows, before index and on
// the branch index runs in, that the split or match call value is long
// enough for an index k from its end:
//   - Split or SplitAfter with k of 2: a Contains, ContainsRune, HasPrefix,
//     HasSuffix, Cut or Index-family check for the same separator text;
//   - Split or SplitAfter with any k of at least 2: a Count of the same
//     separator text of at least k-1;
//   - Fields with k of 1: TrimSpace of the input differs from "";
//   - filepath.SplitList with k of 1: the input or its length is non-empty;
//   - a regexp.Regexp Find method: MatchString or Match on the same
//     regexp and input, for k of 1 on a FindAll method.
//
// The check must see the value the input had when it was split: no
// assignment to the input lies between the check and the split.
func producerChecked(
	info *types.Info,
	facts *functionFacts,
	parents map[ast.Node]ast.Node,
	atoms []checkAtom,
	value ast.Expr,
	k int64,
	index *ast.IndexExpr,
) bool {
	call, _ := ast.Unparen(value).(*ast.CallExpr)
	input := splitInput(info, value)
	if call == nil || input == nil {
		return false
	}
	object := restrictionCallObject(info, call)
	producer := ""
	for _, packagePath := range []string{"strings", "bytes"} {
		for _, name := range []string{"Split", "SplitAfter", "Fields"} {
			if exactPackageFunction(object, packagePath, name) {
				producer = name
			}
		}
	}
	if exactPackageFunction(object, "path/filepath", "SplitList") {
		producer = "SplitList"
	}
	var receiver string
	if producer == "" {
		method, _ := object.(*types.Func)
		selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if method == nil || selector == nil || shortResultCall(info, call, k) == nil {
			return false
		}
		if strings.HasPrefix(method.Name(), "FindAll") && k != 1 {
			return false
		}
		producer = "Find"
		receiver = types.ExprString(selector.X)
	}
	splitAssignment, splitAssigned := facts.lastAssignment(input, call.Pos())
	for _, atom := range atoms {
		if atom.input != input || atom.node.Pos() >= index.Pos() {
			continue
		}
		checkAssignment, checkAssigned := facts.lastAssignment(input, atom.node.Pos())
		if checkAssigned != splitAssigned ||
			(checkAssigned && checkAssignment.end != splitAssignment.end) {
			continue
		}
		if assignedBetweenFacts(facts, input, atom.node.Pos(), call.Pos()) {
			continue
		}
		holds, decided := atomTruthAt(parents, atom.node, index)
		if !decided {
			continue
		}
		if atomProves(info, atom, holds, producer, call, receiver, k) {
			return true
		}
	}
	return false
}

// assignedBetweenFacts reports whether variable is assigned between two
// positions, in either order.
func assignedBetweenFacts(
	facts *functionFacts,
	variable types.Object,
	first, second token.Pos,
) bool {
	if first > second {
		first, second = second, first
	}
	for _, assignment := range facts.assignments[variable] {
		if assignment.end > first && assignment.end < second {
			return true
		}
	}
	return false
}

// atomProves reports whether atom, evaluating to holds, shows that the
// producer call returns enough elements for an index k from its end.
func atomProves(
	info *types.Info,
	atom checkAtom,
	holds bool,
	producer string,
	call *ast.CallExpr,
	receiver string,
	k int64,
) bool {
	switch producer {
	case "Split", "SplitAfter":
		if len(call.Args) != 2 {
			return false
		}
		separator := call.Args[1]
		switch atom.kind {
		case checkHasSeparator:
			return k == 2 && holds && sameText(info, atom.needle, separator)
		case checkIndexFound:
			if k != 2 || !sameText(info, atom.needle, separator) {
				return false
			}
			if atom.value == -1 &&
				((atom.operator == token.NEQ && holds) ||
					(atom.operator == token.EQL && !holds)) {
				return true
			}
			bound, bounded := comparisonLowerBound(atom.operator, atom.value, holds)
			return bounded && bound >= 0
		case checkCount:
			if !sameText(info, atom.needle, separator) {
				return false
			}
			bound, bounded := comparisonLowerBound(atom.operator, atom.value, holds)
			return bounded && bound >= k - 1
		}
	case "Fields":
		return k == 1 &&
			atom.kind == checkTrimmedEmpty &&
			((atom.operator == token.NEQ) == holds)
	case "SplitList":
		if k != 1 {
			return false
		}
		switch atom.kind {
		case checkInputEmpty:
			return (atom.operator == token.NEQ) == holds
		case checkInputLength:
			// A length is never negative, so differing from 0 means at
			// least 1.
			if atom.value == 0 &&
				((atom.operator == token.NEQ && holds) ||
					(atom.operator == token.EQL && !holds)) {
				return true
			}
			bound, bounded := comparisonLowerBound(atom.operator, atom.value, holds)
			return bounded && bound >= 1
		}
	case "Find":
		return atom.kind == checkRegexpMatch &&
			holds &&
			atom.receiver == receiver &&
			len(call.Args) > 0 &&
			splitInput(info, call) == atom.input
	}
	return false
}

// sameText reports whether two text arguments are written the same way or
// are constants naming the same text, such as "," and ','.
func sameText(info *types.Info, left, right ast.Expr) bool {
	if types.ExprString(left) == types.ExprString(right) {
		return true
	}
	leftText, leftKnown := constantTextOf(info, left)
	rightText, rightKnown := constantTextOf(info, right)
	return leftKnown && rightKnown && leftText == rightText
}

// constantTextOf returns the text a constant string, rune or byte stands
// for.
func constantTextOf(info *types.Info, expression ast.Expr) (string, bool) {
	value := info.Types[ast.Unparen(expression)].Value
	if value == nil {
		return "", false
	}
	switch value.Kind() {
	case constant.String:
		return constant.StringVal(value), true
	case constant.Int:
		code, exact := constant.Int64Val(value)
		if !exact || code < 0 || code > 0x10FFFF {
			return "", false
		}
		// A byte stands for that one byte, not the rune with its code:
		// 0xC3 is "\xc3", while 'Ã' is "\xc3\x83".
		if basic, _ := types.Unalias(info.TypeOf(expression)).(*types.Basic);
			basic != nil && basic.Kind() == types.Uint8 {
			return string([]byte{byte(code)}), true
		}
		return string(rune(code)), true
	}
	return "", false
}

// atomTruthAt returns the value atom must have whenever index runs, when an
// if statement's condition decides it: index in the body of an if whose
// condition holds only with the atom at that value, or in its else branch
// or after an if whose body always leaves, with the condition false. The
// single expression of a tagless switch case decides it the same way for
// an index in that case's body.
func atomTruthAt(parents map[ast.Node]ast.Node, atom ast.Expr, index *ast.IndexExpr) (bool, bool) {
	// whenTrue and whenFalse give the atom's value when the current node
	// is true or false, when known.
	whenTrue, knownTrue := true, true
	whenFalse, knownFalse := false, true
	var node ast.Node = atom
	for {
		parent := parents[node]
		switch parent := parent.(type) {
		case *ast.ParenExpr:
		case *ast.UnaryExpr:
			if parent.Op != token.NOT {
				return false, false
			}
			whenTrue, whenFalse = whenFalse, whenTrue
			knownTrue, knownFalse = knownFalse, knownTrue
		case *ast.BinaryExpr:
			switch parent.Op {
			case token.LAND:
				knownFalse = false
			case token.LOR:
				knownTrue = false
			default:
				return false, false
			}
		case *ast.IfStmt:
			if node != parent.Cond {
				return false, false
			}
			if knownTrue && within(parent.Body, index) {
				return whenTrue, true
			}
			if !knownFalse {
				return false, false
			}
			if parent.Else != nil && within(parent.Else, index) {
				return whenFalse, true
			}
			if alwaysLeaves(parent.Body) &&
				index.Pos() > parent.End() &&
				within(parents[parent], index) {
				return whenFalse, true
			}
			return false, false
		case *ast.CaseClause:
			if knownTrue && taglessCaseRuns(parents, parent, index) {
				return whenTrue, true
			}
			return false, false
		default:
			return false, false
		}
		if !knownTrue && !knownFalse {
			return false, false
		}
		node = parent
	}
}

// taglessCaseRuns reports whether index is in clause, a case of a switch
// without a tag that lists one expression, so the body runs only when that
// expression is true. The index may also follow the atom inside the
// expression, which evaluates it only after the atom. A fallthrough from the
// clause before would run the body without the expression. A case clause
// holding an atom always sits in a switch statement's block, since a type
// switch lists types.
func taglessCaseRuns(
	parents map[ast.Node]ast.Node,
	clause *ast.CaseClause,
	index *ast.IndexExpr,
) bool {
	if len(clause.List) != 1 || !within(clause, index) {
		return false
	}
	block := parents[clause].(*ast.BlockStmt)
	if parents[block].(*ast.SwitchStmt).Tag != nil {
		return false
	}
	for position, other := range block.List {
		if other != clause || position == 0 {
			continue
		}
		return !endsInFallthrough(block.List[position - 1].(*ast.CaseClause))
	}
	return true
}

// endsInFallthrough reports whether the last non-empty statement of clause,
// unwrapped from any labels, is a fallthrough.
func endsInFallthrough(clause *ast.CaseClause) bool {
	for index := len(clause.Body) - 1; index >= 0; index-- {
		statement := clause.Body[index]
		if _, empty := statement.(*ast.EmptyStmt); empty {
			continue
		}
		for {
			labeled, ok := statement.(*ast.LabeledStmt)
			if !ok {
				break
			}
			statement = labeled.Stmt
		}
		branch, _ := statement.(*ast.BranchStmt)
		return branch != nil && branch.Tok == token.FALLTHROUGH
	}
	return false
}

// within reports whether node contains index.
func within(node ast.Node, index *ast.IndexExpr) bool {
	return node != nil && node.Pos() <= index.Pos() && index.End() <= node.End()
}

// alwaysLeaves reports whether a block ends in a statement that leaves it:
// a return, break, continue or goto, or a panic, os.Exit or log Fatal or
// Panic call.
func alwaysLeaves(block *ast.BlockStmt) bool {
	if block == nil || len(block.List) == 0 {
		return false
	}
	switch last := block.List[len(block.List) - 1].(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		return last.Tok != token.FALLTHROUGH
	case *ast.ExprStmt:
		call, _ := last.X.(*ast.CallExpr)
		if call == nil {
			return false
		}
		if identifier, _ := ast.Unparen(call.Fun).(*ast.Ident); identifier != nil {
			return identifier.Name == "panic"
		}
		selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if selector == nil {
			return false
		}
		pkg, _ := ast.Unparen(selector.X).(*ast.Ident)
		if pkg == nil {
			return false
		}
		switch pkg.Name {
		case "os":
			return selector.Sel.Name == "Exit"
		case "log":
			return strings.HasPrefix(selector.Sel.Name, "Fatal") ||
				strings.HasPrefix(selector.Sel.Name, "Panic")
		}
	}
	return false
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
