package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"sort"

	"golang.org/x/tools/go/cfg"
)

type ignoredAppendResultRule struct{}

type nilMapWriteRule struct{}

type ineffectiveValueReceiverAssignmentRule struct{}

type nanComparisonRule struct{}

type integerDivisionBeforeConversionRule struct{}

type ineffectiveURLQueryMutationRule struct{}

type deferredLockRule struct{}

type deferBeforeErrorCheckRule struct{}

type infiniteRecursionRule struct{}

type impossibleInterfaceNilComparisonRule struct{}

func NewIgnoredAppendResultRule() Rule {
	return ignoredAppendResultRule{}
}

func NewNilMapWriteRule() Rule {
	return nilMapWriteRule{}
}

func NewIneffectiveValueReceiverAssignmentRule() Rule {
	return ineffectiveValueReceiverAssignmentRule{}
}

func NewNaNComparisonRule() Rule {
	return nanComparisonRule{}
}

func NewIntegerDivisionBeforeConversionRule() Rule {
	return integerDivisionBeforeConversionRule{}
}

func NewIneffectiveURLQueryMutationRule() Rule {
	return ineffectiveURLQueryMutationRule{}
}

func NewDeferredLockRule() Rule {
	return deferredLockRule{}
}

func NewDeferBeforeErrorCheckRule() Rule {
	return deferBeforeErrorCheckRule{}
}

func NewInfiniteRecursionRule() Rule {
	return infiniteRecursionRule{}
}

func NewImpossibleInterfaceNilComparisonRule() Rule {
	return impossibleInterfaceNilComparisonRule{}
}

func (ignoredAppendResultRule) Metadata() Metadata {
	metadata := semanticMetadata(
		"ignored-append-result",
		"detects append results that are discarded",
		"append may allocate a new backing array and always returns the slice header that owns the updated length. Discarding that result leaves the caller's slice length unchanged and may lose the appended values entirely.",
		PresetSuspicious,
		NodeAssignStmt,
		"_ = append(items, value)",
		"items = append(items, value)",
	)
	metadata.KnownLimitations = []string{
		"Only an explicit blank-identifier assignment is reported; a bare append call is already rejected by the Go type checker as an unused value.",
		"Generated files and packages with type errors are excluded.",
	}
	return metadata
}

func (ignoredAppendResultRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.AssignStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"ignored-append-result requires an assignment and type information",
		)
	}
	if len(statement.Lhs) != 1 || len(statement.Rhs) != 1 {
		return nil, nil
	}
	blank, _ := ast.Unparen(statement.Lhs[0]).(*ast.Ident)
	if blank == nil || blank.Name != "_" {
		return nil, nil
	}
	call, _ := ast.Unparen(statement.Rhs[0]).(*ast.CallExpr)
	identifier, _ := ast.Unparen(callFun(call)).(*ast.Ident)
	if identifier == nil {
		return nil, nil
	}
	builtin, _ := ctx.Info().ObjectOf(identifier).(*types.Builtin)
	if builtin == nil || builtin.Name() != "append" {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "ignored-append-result",
			Message: "append result is discarded, so the updated slice header is lost",
			Range: range_,
			Help: "assign the result back to the destination slice",
		},
	}, nil
}

func (nilMapWriteRule) Metadata() Metadata {
	metadata := semanticMetadata(
		"nil-map-write",
		"detects writes to maps proven to remain nil",
		"A declared map has a nil value until it is initialized. Assigning an entry through that nil map panics at runtime. This rule follows local declarations and assignments through straight-line code, if branches, the bodies of loops, switches and selects, and function literals, which start from their own state, and reports only writes whose map is still proven nil.",
		PresetCorrectness,
		NodeFile,
		"var entries map[string]int\nentries[\"key\"] = 1",
		"entries := make(map[string]int)\nentries[\"key\"] = 1",
	)
	metadata.KnownLimitations = []string{
		"Generated files and packages with type errors are excluded.",
		"A copy of a nil map, such as n := m followed by n[key] = 1, is not followed, so a write through the copy is not reported.",
		"A named result is not treated as nil, so a write to it before any assignment is not reported.",
		"A map that a switch tag or case expression mentions is not reported anywhere in that switch, because a case such as m == nil decides which clause runs.",
		"A function literal does not know that the maps it captures are nil.",
	}
	return metadata
}

func (nilMapWriteRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("nil-map-write requires a file and type information")
	}
	// Every function body, including each function literal, starts from a
	// fresh state: a literal may run at any time, so the maps it captures
	// are not known to be nil inside it.
	bodies := make([]*ast.BlockStmt, 0)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncDecl:
				if node.Body != nil {
					bodies = append(bodies, node.Body)
				}
			case *ast.FuncLit:
				bodies = append(bodies, node.Body)
			}
			return true
		},
	)
	findings := make([]Finding, 0)
	for _, body := range bodies {
		produced, err := nilMapWritesInBlock(ctx, body, make(map[*types.Var]bool))
		if err != nil {
			return nil, err
		}
		findings = append(findings, produced...)
	}
	return findings, nil
}

// nilMapIndexWrite returns a finding when target writes an entry of a map
// that nilMaps proves nil.
func nilMapIndexWrite(
	ctx *TypesContext,
	target ast.Expr,
	nilMaps map[*types.Var]bool,
) (*Finding, error) {
	index, _ := ast.Unparen(target).(*ast.IndexExpr)
	if index == nil {
		return nil, nil
	}
	identifier, _ := ast.Unparen(index.X).(*ast.Ident)
	variable, _ := ctx.Info().ObjectOf(identifier).(*types.Var)
	if variable == nil || !nilMaps[variable] {
		return nil, nil
	}
	range_, err := ctx.Range(index)
	if err != nil {
		return nil, err
	}
	return &Finding{
		MessageKey: "nil-map-write",
		Message: "assignment to this nil map will panic",
		Range: range_,
		Help: "initialize the map with make or a map literal before writing entries",
	}, nil
}

func nilMapWritesInBlock(
	ctx *TypesContext,
	block *ast.BlockStmt,
	nilMaps map[*types.Var]bool,
) ([]Finding, error) {
	findings := make([]Finding, 0)
	for _, statement := range block.List {
		switch statement := statement.(type) {
		case *ast.DeclStmt:
			invalidateNilMapFactsForStatement(ctx.Info(), statement, nilMaps)
			declaration, _ := statement.Decl.(*ast.GenDecl)
			if declaration == nil || declaration.Tok != token.VAR {
				continue
			}
			for _, specification := range declaration.Specs {
				values, _ := specification.(*ast.ValueSpec)
				if values == nil {
					continue
				}
				for index, name := range values.Names {
					variable, _ := ctx.Info().Defs[name].(*types.Var)
					if variable == nil || !isMapType(variable.Type()) {
						continue
					}
					nilMaps[variable] = index >= len(values.Values) ||
						isNilExpression(ctx.Info(), values.Values[index])
				}
			}
		case *ast.AssignStmt:
			invalidateNilMapFactsForStatement(ctx.Info(), statement, nilMaps)
			for _, target := range statement.Lhs {
				finding, err := nilMapIndexWrite(ctx, target, nilMaps)
				if err != nil {
					return nil, err
				}
				if finding != nil {
					findings = append(findings, *finding)
				}
			}
			for index, target := range statement.Lhs {
				identifier, _ := ast.Unparen(target).(*ast.Ident)
				if identifier == nil {
					continue
				}
				variable, _ := ctx.Info().ObjectOf(identifier).(*types.Var)
				if statement.Tok == token.DEFINE {
					variable, _ = ctx.Info().Defs[identifier].(*types.Var)
				}
				if variable == nil || !isMapType(variable.Type()) {
					continue
				}
				nilMaps[variable] = index < len(statement.Rhs) &&
					isNilExpression(ctx.Info(), statement.Rhs[index])
			}
		case *ast.BlockStmt:
			produced, err := nilMapWritesInBlock(ctx, statement, nilMaps)
			if err != nil {
				return nil, err
			}
			findings = append(findings, produced...)
		case *ast.IfStmt:
			if statement.Init != nil {
				produced, err := nilMapWritesInBlock(
					ctx,
					&ast.BlockStmt{List: []ast.Stmt{statement.Init}},
					nilMaps,
				)
				if err != nil {
					return nil, err
				}
				findings = append(findings, produced...)
			}
			// A condition such as json.Unmarshal(body, &m) != nil fills the map
			// through its address before either branch runs.
			invalidateNilMapFactsForStatement(
				ctx.Info(),
				&ast.ExprStmt{X: statement.Cond},
				nilMaps,
			)
			thenState := cloneNilMapState(nilMaps)
			produced, err := nilMapWritesInBlock(ctx, statement.Body, thenState)
			if err != nil {
				return nil, err
			}
			findings = append(findings, produced...)
			// The condition is false on the else path, so every map it compares
			// with nil in a top-level || chain is non-nil there.
			elseState := cloneNilMapState(nilMaps)
			nilChecked := nilCheckedMaps(ctx.Info(), statement.Cond)
			for _, variable := range nilChecked {
				elseState[variable] = false
			}
			if statement.Else != nil {
				produced, err = nilMapWritesInBlock(
					ctx,
					&ast.BlockStmt{List: []ast.Stmt{statement.Else}},
					elseState,
				)
				if err != nil {
					return nil, err
				}
				findings = append(findings, produced...)
			}
			if nilMapBlockTerminates(ctx.Info(), statement.Body) {
				// Only the else path reaches the following statements.
				thenState = elseState
			} else {
				// A map known to be nil never takes the else path, so that path
				// does not weaken what the then path leaves.
				for _, variable := range nilChecked {
					if nilMaps[variable] {
						elseState[variable] = thenState[variable]
					}
				}
			}
			mergeNilMapStates(nilMaps, thenState, elseState)
		case *ast.IncDecStmt:
			invalidateNilMapFactsForStatement(ctx.Info(), statement, nilMaps)
			finding, err := nilMapIndexWrite(ctx, statement.X, nilMaps)
			if err != nil {
				return nil, err
			}
			if finding != nil {
				findings = append(findings, *finding)
			}
		case *ast.LabeledStmt:
			if nilMapGotoTarget(block, statement.Label.Name) {
				// A goto may reach the label after any statement of this
				// block has run, so a map assigned anywhere in it may be
				// non-nil there.
				invalidateNilMapFactsForStatement(ctx.Info(), block, nilMaps)
			}
			produced, err := nilMapWritesInBlock(
				ctx,
				&ast.BlockStmt{List: []ast.Stmt{statement.Stmt}},
				nilMaps,
			)
			if err != nil {
				return nil, err
			}
			findings = append(findings, produced...)
		case *ast.ForStmt,
			*ast.RangeStmt,
			*ast.SwitchStmt,
			*ast.TypeSwitchStmt,
			*ast.SelectStmt:
			produced, err := nilMapWritesInCompound(ctx, statement, nilMaps)
			if err != nil {
				return nil, err
			}
			findings = append(findings, produced...)
		default:
			invalidateNilMapFactsForStatement(ctx.Info(), statement, nilMaps)
		}
	}
	return findings, nil
}

// nilMapWritesInCompound checks the bodies of a loop, switch or select. A map
// assigned anywhere in the statement may be non-nil when any of its bodies
// runs, so each body starts from the entry state without those maps. The
// statement's own init runs first, and after the statement only the maps it
// never assigns keep their entry state.
func nilMapWritesInCompound(
	ctx *TypesContext,
	statement ast.Stmt,
	nilMaps map[*types.Var]bool,
) ([]Finding, error) {
	findings := make([]Finding, 0)
	var init ast.Stmt
	var bodies [][]ast.Stmt
	// guards holds the expressions every body may depend on, such as a
	// switch tag or case expressions; a map they mention is not reported,
	// because a case such as m == nil decides which body runs.
	var guards []ast.Expr
	switch statement := statement.(type) {
	case *ast.ForStmt:
		init = statement.Init
		bodies = [][]ast.Stmt{statement.Body.List}
	case *ast.RangeStmt:
		bodies = [][]ast.Stmt{statement.Body.List}
	case *ast.SwitchStmt:
		init = statement.Init
		if statement.Tag != nil {
			guards = append(guards, statement.Tag)
		}
		for _, clause := range statement.Body.List {
			clause := clause.(*ast.CaseClause)
			guards = append(guards, clause.List...)
			bodies = append(bodies, clause.Body)
		}
	case *ast.TypeSwitchStmt:
		init = statement.Init
		for _, clause := range statement.Body.List {
			bodies = append(bodies, clause.(*ast.CaseClause).Body)
		}
	case *ast.SelectStmt:
		for _, clause := range statement.Body.List {
			clause := clause.(*ast.CommClause)
			body := clause.Body
			if clause.Comm != nil {
				body = append([]ast.Stmt{clause.Comm}, body...)
			}
			bodies = append(bodies, body)
		}
	}
	if init != nil {
		produced, err := nilMapWritesInBlock(
			ctx,
			&ast.BlockStmt{List: []ast.Stmt{init}},
			nilMaps,
		)
		if err != nil {
			return nil, err
		}
		findings = append(findings, produced...)
	}
	bodyState := cloneNilMapState(nilMaps)
	invalidateNilMapFactsForStatement(ctx.Info(), statement, bodyState)
	for _, guard := range guards {
		ast.Inspect(
			guard,
			func(node ast.Node) bool {
				identifier, _ := node.(*ast.Ident)
				variable, _ := ctx.Info().ObjectOf(identifier).(*types.Var)
				if variable != nil {
					bodyState[variable] = false
				}
				return true
			},
		)
	}
	for _, body := range bodies {
		produced, err := nilMapWritesInBlock(
			ctx,
			&ast.BlockStmt{List: body},
			cloneNilMapState(bodyState),
		)
		if err != nil {
			return nil, err
		}
		findings = append(findings, produced...)
	}
	invalidateNilMapFactsForStatement(ctx.Info(), statement, nilMaps)
	return findings, nil
}

func invalidateNilMapFactsForStatement(
	info *types.Info,
	statement ast.Stmt,
	nilMaps map[*types.Var]bool,
) {
	invalidate := func(expression ast.Expr) {
		identifier, _ := ast.Unparen(expression).(*ast.Ident)
		variable, _ := info.ObjectOf(identifier).(*types.Var)
		if variable != nil && nilMaps[variable] {
			nilMaps[variable] = false
		}
	}
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					invalidate(target)
				}
			case *ast.RangeStmt:
				invalidate(node.Key)
				invalidate(node.Value)
			case *ast.UnaryExpr:
				if node.Op != token.AND {
					return true
				}
				invalidate(node.X)
			case *ast.SelectorExpr:
				// A call or method value with a pointer receiver on an
				// addressable map takes its address, as &m does.
				selection := info.Selections[node]
				if selection == nil || selection.Kind() != types.MethodVal {
					return true
				}
				// A method value's object is always a method, whose signature
				// has a receiver.
				receiver := selection.Obj().(*types.Func).Signature().Recv()
				_, pointerReceiver := receiver.Type().(*types.Pointer)
				if pointerReceiver && isMapType(info.TypeOf(node.X)) {
					invalidate(node.X)
				}
			}
			return true
		},
	)
}

// nilMapGotoTarget reports whether a goto in block jumps to label. A goto
// can reach only a label in its own or an enclosing block, so block holds
// every goto that targets a label in its statement list.
func nilMapGotoTarget(block *ast.BlockStmt, label string) bool {
	found := false
	ast.Inspect(
		block,
		func(node ast.Node) bool {
			branch, _ := node.(*ast.BranchStmt)
			if branch != nil &&
				branch.Tok == token.GOTO &&
				branch.Label != nil &&
				branch.Label.Name == label {
				found = true
			}
			return !found
		},
	)
	return found
}

// nilMapBlockTerminates reports whether a block never falls through to the
// statements after it: its last statement returns, panics, breaks or
// continues. A goto may land later in the same statement list, so it does
// not count.
func nilMapBlockTerminates(info *types.Info, block *ast.BlockStmt) bool {
	if block == nil || len(block.List) == 0 {
		return false
	}
	switch last := block.List[len(block.List) - 1].(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		return last.Tok == token.BREAK || last.Tok == token.CONTINUE
	case *ast.ExprStmt:
		call, _ := ast.Unparen(last.X).(*ast.CallExpr)
		if call == nil {
			return false
		}
		identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
		builtin, _ := info.Uses[identifier].(*types.Builtin)
		return builtin != nil && builtin.Name() == "panic"
	}
	return false
}

// nilCheckedMaps returns the variables a condition compares with nil as one
// operand of a top-level || chain, which are non-nil when it is false.
func nilCheckedMaps(info *types.Info, condition ast.Expr) []*types.Var {
	binary, _ := ast.Unparen(condition).(*ast.BinaryExpr)
	if binary == nil {
		return nil
	}
	switch binary.Op {
	case token.LOR:
		return append(nilCheckedMaps(info, binary.X), nilCheckedMaps(info, binary.Y)...)
	case token.EQL:
		for _, pair := range [][2]ast.Expr{{binary.X, binary.Y}, {binary.Y, binary.X}} {
			identifier, _ := ast.Unparen(pair[0]).(*ast.Ident)
			variable, _ := info.ObjectOf(identifier).(*types.Var)
			if variable != nil && isNilExpression(info, pair[1]) {
				return []*types.Var{variable}
			}
		}
	}
	return nil
}

func mergeNilMapStates(target, left, right map[*types.Var]bool) {
	for variable := range target {
		target[variable] = left[variable] && right[variable]
	}
}

func cloneNilMapState(input map[*types.Var]bool) map[*types.Var]bool {
	result := make(map[*types.Var]bool, len(input))
	for variable, nil_ := range input {
		result[variable] = nil_
	}
	return result
}

func isMapType(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	_, ok := types.Unalias(type_).Underlying().(*types.Map)
	return ok
}

func (ineffectiveValueReceiverAssignmentRule) Metadata() Metadata {
	metadata := semanticMetadata(
		"ineffective-value-receiver-assignment",
		"detects field assignments that are lost on value receivers",
		"A method with a value receiver operates on a copy. Assigning one of that receiver's fields cannot update the caller's value and is commonly an unintended pointer-receiver omission.",
		PresetSuspicious,
		NodeFuncDecl,
		"func (value counter) set() { value.count = 1 }",
		"func (value *counter) set() { value.count = 1 }",
	)
	metadata.KnownLimitations = []string{
		"Only direct, non-promoted receiver fields in result-less methods are considered.",
		"A mutation is excluded when the receiver is referenced later, captured by a function literal, or has its address taken, because the copied value may still be intentionally observed within the method.",
		"Generated files and packages with type errors are excluded.",
	}
	return metadata
}

func (ineffectiveValueReceiverAssignmentRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	function, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"ineffective-value-receiver-assignment requires a function and type information",
		)
	}
	if function.Recv == nil ||
		len(function.Recv.List) != 1 ||
		len(function.Recv.List[0].Names) != 1 ||
		function.Body == nil {
		return nil, nil
	}
	if function.Type.Results != nil && len(function.Type.Results.List) != 0 {
		return nil, nil
	}
	if _, pointer := ast.Unparen(function.Recv.List[0].Type).(*ast.StarExpr); pointer {
		return nil, nil
	}
	receiver := ctx.Info().Defs[function.Recv.List[0].Names[0]]
	receiverUses, receiverCaptured, receiverAddressed := receiverUsePositions(
		ctx.Info(),
		function.Body,
		receiver,
	)
	mutationTargets := make([]ast.Expr, 0)
	ast.Inspect(
		function.Body,
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			assignment, assignmentFound := node.(*ast.AssignStmt)
			increment, incrementFound := node.(*ast.IncDecStmt)
			var candidateTargets []ast.Expr
			if assignmentFound {
				candidateTargets = assignment.Lhs
			} else if incrementFound {
				candidateTargets = []ast.Expr{increment.X}
			} else {
				return true
			}
			for _, target := range candidateTargets {
				selector, _ := ast.Unparen(target).(*ast.SelectorExpr)
				identifier, _ := ast.Unparen(
					selectorExpression(selector),
				).(*ast.Ident)
				selection := ctx.Info().Selections[selector]
				if identifier == nil ||
					ctx.Info().ObjectOf(identifier) != receiver ||
					selection == nil ||
					selection.Kind() != types.FieldVal ||
					len(selection.Index()) != 1 ||
					selection.Indirect() ||
					receiverCaptured ||
					receiverAddressed ||
					receiverReferencedAtOrAfter(receiverUses, target.End()) {
					continue
				}
				mutationTargets = append(mutationTargets, target)
			}
			return false
		},
	)
	findings := make([]Finding, 0, len(mutationTargets))
	for _, target := range mutationTargets {
		range_, err := ctx.Range(target)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "ineffective-value-receiver-assignment",
				Message: "assignment mutates only the method's value-receiver copy",
				Range: range_,
				Help: "use a pointer receiver when the mutation must persist",
			},
		)
	}
	return findings, nil
}

func selectorExpression(selector *ast.SelectorExpr) ast.Expr {
	if selector == nil {
		return nil
	}
	return selector.X
}

func receiverUsePositions(
	info *types.Info,
	body *ast.BlockStmt,
	receiver types.Object,
) ([]token.Pos, bool, bool) {
	positions := make([]token.Pos, 0)
	captured := false
	addressed := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if node == nil {
				return false
			}
			if literal, ok := node.(*ast.FuncLit);
				ok && objectReferenced(info, literal.Body, receiver) {
				captured = true
				return false
			}
			if unary, ok := node.(*ast.UnaryExpr);
				ok &&
					unary.Op == token.AND &&
					objectReferenced(info, unary.X, receiver) {
				addressed = true
			}
			identifier, ok := node.(*ast.Ident)
			if ok && info.ObjectOf(identifier) == receiver {
				positions = append(positions, identifier.Pos())
			}
			return true
		},
	)
	sort.Slice(
		positions,
		func(left, right int) bool {
			return positions[left] < positions[right]
		},
	)
	return positions, captured, addressed
}

func receiverReferencedAtOrAfter(positions []token.Pos, position token.Pos) bool {
	index := sort.Search(
		len(positions),
		func(index int) bool {
			return positions[index] >= position
		},
	)
	return index < len(positions)
}

func objectReferenced(info *types.Info, node ast.Node, object types.Object) bool {
	referenced := false
	ast.Inspect(
		node,
		func(node ast.Node) bool {
			if referenced || node == nil {
				return false
			}
			identifier, ok := node.(*ast.Ident)
			if ok && info.ObjectOf(identifier) == object {
				referenced = true
				return false
			}
			return true
		},
	)
	return referenced
}

func (nanComparisonRule) Metadata() Metadata {
	return semanticMetadata(
		"nan-comparison",
		"detects comparisons involving NaN",
		"IEEE floating-point NaN is unequal to every value, including itself, and every ordered comparison with it is false. Comparing against math.NaN(), or a local variable initialized from it and never changed, therefore produces a constant result instead of testing whether a value is NaN. Staticcheck reports the same defect as SA4012.",
		PresetCorrectness,
		NodeBinaryExpr,
		"value == math.NaN()",
		"math.IsNaN(value)",
	)
}

func (nanComparisonRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	comparison, ok := node.(*ast.BinaryExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"nan-comparison requires a binary expression and type information",
		)
	}
	switch comparison.Op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
	default:
		return nil, nil
	}
	if !nanOperand(ctx, comparison.X) && !nanOperand(ctx, comparison.Y) {
		return nil, nil
	}
	range_, err := ctx.Range(comparison)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "nan-comparison",
			Message: "NaN comparison has a constant result",
			Range: range_,
			Help: "use math.IsNaN to test for NaN",
		},
	}, nil
}

// nanOperand reports whether expression is math.NaN() or a local variable
// initialized from it that is never assigned again or has its address taken.
func nanOperand(ctx *TypesContext, expression ast.Expr) bool {
	info := ctx.Info()
	if isMathNaNCall(info, expression) {
		return true
	}
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	if identifier == nil {
		return false
	}
	variable, _ := info.Uses[identifier].(*types.Var)
	if variable == nil ||
		!isFloatType(variable.Type()) ||
		variable.Pkg() != ctx.Package() ||
		variable.Parent() == nil ||
		variable.Parent() == ctx.Package().Scope() {
		return false
	}
	return singleNaNDefinition(info, ctx.Syntax(), variable)
}

// singleNaNDefinition reports whether file defines variable once, with
// math.NaN(), and never writes it or takes its address afterwards.
func singleNaNDefinition(info *types.Info, file *ast.File, variable *types.Var) bool {
	initialized := false
	written := false
	names := func(identifiers []*ast.Ident, values []ast.Expr, defining bool) {
		for index, name := range identifiers {
			if info.ObjectOf(name) != variable {
				continue
			}
			if defining &&
				len(values) == len(identifiers) &&
				isMathNaNCall(info, values[index]) &&
				!initialized {
				initialized = true
				continue
			}
			written = true
		}
	}
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.ValueSpec:
				names(node.Names, node.Values, true)
			case *ast.AssignStmt:
				identifiers := make([]*ast.Ident, len(node.Lhs))
				for index, target := range node.Lhs {
					identifiers[index], _ = ast.Unparen(target).(*ast.Ident)
				}
				names(identifiers, node.Rhs, node.Tok == token.DEFINE)
			case *ast.IncDecStmt:
				target, _ := ast.Unparen(node.X).(*ast.Ident)
				names([]*ast.Ident{target}, nil, false)
			case *ast.RangeStmt:
				key, _ := ast.Unparen(node.Key).(*ast.Ident)
				value, _ := ast.Unparen(node.Value).(*ast.Ident)
				names([]*ast.Ident{key, value}, nil, false)
			case *ast.UnaryExpr:
				if node.Op == token.AND {
					target, _ := ast.Unparen(node.X).(*ast.Ident)
					names([]*ast.Ident{target}, nil, false)
				}
			}
			return !written
		},
	)
	return initialized && !written
}

func isMathNaNCall(info *types.Info, expression ast.Expr) bool {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) != 0 {
		return false
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	identifier := selectorIdent(selector)
	if identifier == nil {
		return false
	}
	function, _ := info.ObjectOf(identifier).(*types.Func)
	return function != nil &&
		function.Pkg() != nil &&
		function.Pkg().Path() == "math" &&
		function.Name() == "NaN"
}

func selectorIdent(selector *ast.SelectorExpr) *ast.Ident {
	if selector == nil {
		return nil
	}
	return selector.Sel
}

func (integerDivisionBeforeConversionRule) Metadata() Metadata {
	metadata := semanticMetadata(
		"integer-division-before-conversion",
		"detects integer division converted to floating point afterward",
		"Integer division truncates before its result is converted to a floating-point type. When a fractional result is intended, at least one operand must be converted before the division.",
		PresetSuspicious,
		NodeCallExpr,
		"float64(total / count)",
		"float64(total) / float64(count)",
	)
	metadata.KnownLimitations = []string{
		"Exact constant integer divisions are excluded because conversion cannot recover a missing fraction.",
		"Nonconstant integer ratios deliberately converted after truncation require suppression.",
		"Generated files and packages with type errors are excluded.",
	}
	return metadata
}

func (integerDivisionBeforeConversionRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"integer-division-before-conversion requires a call and type information",
		)
	}
	if len(call.Args) != 1 ||
		!ctx.Info().Types[call.Fun].IsType() ||
		!isFloatType(ctx.Info().TypeOf(call)) {
		return nil, nil
	}
	division, _ := ast.Unparen(call.Args[0]).(*ast.BinaryExpr)
	if division == nil ||
		division.Op != token.QUO ||
		!isIntegerBasicType(ctx.Info().TypeOf(division.X)) ||
		!isIntegerBasicType(ctx.Info().TypeOf(division.Y)) ||
		exactConstantIntegerDivision(ctx.Info(), division) {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "integer-division-before-conversion",
			Message: "integer division truncates before this floating-point conversion",
			Range: range_,
			Help: "convert an operand before division when a fractional result is intended",
		},
	}, nil
}

func exactConstantIntegerDivision(info *types.Info, division *ast.BinaryExpr) bool {
	if info == nil || division == nil {
		return false
	}
	left := info.Types[division.X].Value
	right := info.Types[division.Y].Value
	if left == nil ||
		right == nil ||
		constant.Sign(right) == 0 ||
		left.Kind() != constant.Int ||
		right.Kind() != constant.Int {
		return false
	}
	return constant.Sign(constant.BinaryOp(left, token.REM, right)) == 0
}

func isIntegerBasicType(type_ types.Type) bool {
	basic, _ := types.Unalias(type_).Underlying().(*types.Basic)
	return basic != nil && basic.Info() & types.IsInteger != 0
}

func isFloatType(type_ types.Type) bool {
	basic, _ := types.Unalias(type_).Underlying().(*types.Basic)
	return basic != nil && basic.Info() & types.IsFloat != 0
}

func (ineffectiveURLQueryMutationRule) Metadata() Metadata {
	metadata := semanticMetadata(
		"ineffective-url-query-mutation",
		"detects mutations of temporary URL query values",
		"URL.Query returns a newly parsed url.Values map. Mutating that temporary map does not update URL.RawQuery, so the request URL remains unchanged unless the encoded values are assigned back.",
		PresetCorrectness,
		NodeExprStmt,
		"request.URL.Query().Set(\"page\", \"2\")",
		"query := request.URL.Query()\nquery.Set(\"page\", \"2\")\nrequest.URL.RawQuery = query.Encode()",
	)
	metadata.NodeInterests = []NodeKind{NodeExprStmt, NodeAssignStmt}
	metadata.KnownLimitations = []string{
		"Direct Set, Add, Del, delete, clear, and index assignments on a temporary URL.Query result are reported.",
		"Mutations routed through helper functions or aliases require value-flow analysis and are excluded.",
		"Generated files and packages with type errors are excluded.",
	}
	return metadata
}

func (ineffectiveURLQueryMutationRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"ineffective-url-query-mutation requires a mutation and type information",
		)
	}
	mutation := temporaryQueryMutation(ctx.Info(), node)
	if mutation == nil {
		return nil, nil
	}
	range_, err := ctx.Range(mutation)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "ineffective-url-query-mutation",
			Message: "mutation affects only the temporary result of URL.Query",
			Range: range_,
			Help: "store the query values and assign query.Encode() to URL.RawQuery",
		},
	}, nil
}

func temporaryQueryMutation(info *types.Info, node ast.Node) ast.Node {
	switch node := node.(type) {
	case *ast.AssignStmt:
		for _, target := range node.Lhs {
			index, _ := ast.Unparen(target).(*ast.IndexExpr)
			if index != nil && isURLQueryCall(info, index.X) {
				return index
			}
		}
		return nil
	case *ast.ExprStmt:
		call, _ := ast.Unparen(node.X).(*ast.CallExpr)
		if call == nil {
			return nil
		}
		if isURLQueryMethodMutation(info, call) || isURLQueryBuiltinMutation(info, call) {
			return call
		}
		return nil
	default:
		return nil
	}
}

func isURLQueryMethodMutation(info *types.Info, mutation *ast.CallExpr) bool {
	selector, _ := ast.Unparen(callFun(mutation)).(*ast.SelectorExpr)
	if selector == nil ||
		(selector.Sel.Name != "Set" &&
			selector.Sel.Name != "Add" &&
			selector.Sel.Name != "Del") {
		return false
	}
	return isURLQueryCall(info, selector.X)
}

func isURLQueryBuiltinMutation(info *types.Info, mutation *ast.CallExpr) bool {
	identifier, _ := ast.Unparen(mutation.Fun).(*ast.Ident)
	builtin, _ := info.ObjectOf(identifier).(*types.Builtin)
	if builtin == nil ||
		(builtin.Name() != "delete" && builtin.Name() != "clear") ||
		len(mutation.Args) == 0 {
		return false
	}
	return isURLQueryCall(info, mutation.Args[0])
}

func isURLQueryCall(info *types.Info, expression ast.Expr) bool {
	query, _ := ast.Unparen(expression).(*ast.CallExpr)
	querySelector, _ := ast.Unparen(callFun(query)).(*ast.SelectorExpr)
	selection := info.Selections[querySelector]
	function, _ := selectionObject(selection).(*types.Func)
	return function != nil &&
		function.Pkg() != nil &&
		function.Pkg().Path() == "net/url" &&
		function.Name() == "Query"
}

func selectionObject(selection *types.Selection) types.Object {
	if selection == nil {
		return nil
	}
	return selection.Obj()
}

func (deferredLockRule) Metadata() Metadata {
	metadata := semanticMetadata(
		"deferred-lock",
		"detects a deferred Lock immediately after locking",
		"Calling Mutex.Lock or RWMutex.RLock and immediately deferring the same lock operation on the same receiver is highly likely to be a transposition of the corresponding deferred unlock.",
		PresetCorrectness,
		NodeBlockStmt,
		"lock.Lock()\ndefer lock.Lock()",
		"lock.Lock()\ndefer lock.Unlock()",
	)
	metadata.KnownLimitations = []string{
		"Only adjacent calls on the same simple identifier or selector receiver are reported; standalone deferred locks may intentionally restore a caller-owned lock before return.",
		"Generated files and packages with type errors are excluded.",
	}
	return metadata
}

func (deferredLockRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	block, ok := node.(*ast.BlockStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("deferred-lock requires a block and type information")
	}
	findings := make([]Finding, 0)
	for index := 1; index < len(block.List); index++ {
		previous, _ := block.List[index - 1].(*ast.ExprStmt)
		deferred, _ := block.List[index].(*ast.DeferStmt)
		previousCall, _ := ast.Unparen(expressionStatement(previous)).(*ast.CallExpr)
		if previousCall == nil || deferred == nil {
			continue
		}
		previousReceiver, previousName, previousOK := syncLockCall(ctx.Info(), previousCall)
		deferredReceiver, deferredName, deferredOK := syncLockCall(
			ctx.Info(),
			deferred.Call,
		)
		if !previousOK ||
			!deferredOK ||
			previousName != deferredName ||
			!sameSimpleExpression(ctx.Info(), previousReceiver, deferredReceiver) {
			continue
		}
		range_, err := ctx.Range(deferred.Call)
		if err != nil {
			return nil, err
		}
		unlock := "Unlock"
		if deferredName == "RLock" {
			unlock = "RUnlock"
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "deferred-lock",
				Message: "the same lock operation is deferred immediately after locking",
				Range: range_,
				Help: "defer " + unlock + " on the same receiver instead",
			},
		)
	}
	return findings, nil
}

func expressionStatement(statement *ast.ExprStmt) ast.Expr {
	if statement == nil {
		return nil
	}
	return statement.X
}

func syncLockCall(info *types.Info, call *ast.CallExpr) (ast.Expr, string, bool) {
	if info == nil || call == nil || len(call.Args) != 0 {
		return nil, "", false
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	selection := info.Selections[selector]
	function, _ := selectionObject(selection).(*types.Func)
	if selector == nil ||
		function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != "sync" ||
		(function.Name() != "Lock" && function.Name() != "RLock") {
		return nil, "", false
	}
	return selector.X, function.Name(), true
}

func (deferBeforeErrorCheckRule) Metadata() Metadata {
	metadata := semanticMetadata(
		"defer-before-error-check",
		"detects cleanup deferred before acquisition errors are checked",
		"Resource acquisition commonly returns a resource and an error. Deferring a method on that resource before checking the paired error can dereference an invalid resource and hide the original failure.",
		PresetSuspicious,
		NodeBlockStmt,
		"resource, err := acquire()\ndefer resource.Close()\nif err != nil { return err }",
		"resource, err := acquire()\nif err != nil { return err }\ndefer resource.Close()",
	)
	metadata.KnownLimitations = []string{
		"Only a direct acquisition assignment, deferred Close call, and later err != nil comparison in the same block are reported.",
		"Generated files and packages with type errors are excluded.",
	}
	return metadata
}

func (deferBeforeErrorCheckRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	block, ok := node.(*ast.BlockStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"defer-before-error-check requires a block and type information",
		)
	}
	findings := make([]Finding, 0)
	for index, raw := range block.List {
		assignment, _ := raw.(*ast.AssignStmt)
		if assignment == nil || len(assignment.Lhs) < 2 || len(assignment.Rhs) != 1 {
			continue
		}
		call, _ := ast.Unparen(assignment.Rhs[0]).(*ast.CallExpr)
		tuple, _ := ctx.Info().TypeOf(call).(*types.Tuple)
		if call == nil ||
			tuple == nil ||
			tuple.Len() != len(assignment.Lhs) ||
			tuple.Len() < 2 ||
			!isErrorType(tuple.At(tuple.Len() - 1).Type()) {
			continue
		}
		resourceIdent, _ := ast.Unparen(assignment.Lhs[0]).(*ast.Ident)
		errorIdent, _ := ast.Unparen(assignment.Lhs[tuple.Len() - 1]).(*ast.Ident)
		resource := assignedObject(ctx.Info(), assignment, resourceIdent)
		errorObject := assignedObject(ctx.Info(), assignment, errorIdent)
		if resource == nil || errorObject == nil || !typeHasCloseMethod(resource.Type()) {
			continue
		}
		var deferred *ast.DeferStmt
		for _, following := range block.List[index + 1:] {
			if statementAssignsObject(ctx.Info(), following, resource) ||
				statementAssignsObject(ctx.Info(), following, errorObject) {
				break
			}
			if branch, isIf := following.(*ast.IfStmt);
				isIf &&
					expressionComparesObjectNotEqualNil(
						ctx.Info(),
						branch.Cond,
						errorObject,
					) {
				if deferred != nil {
					range_, err := ctx.Range(deferred.Call)
					if err != nil {
						return nil, err
					}
					findings = append(
						findings,
						Finding{
							MessageKey: "defer-before-error-check",
							Message: "cleanup is deferred before the acquisition error is checked",
							Range: range_,
							Help: "check the error before using or deferring cleanup of the resource",
						},
					)
				}
				break
			}
			candidate, _ := following.(*ast.DeferStmt)
			if candidate != nil &&
				deferredCloseReceiverObject(ctx.Info(), candidate.Call) ==
					resource {
				deferred = candidate
			}
		}
	}
	return findings, nil
}

func statementAssignsObject(info *types.Info, statement ast.Stmt, object types.Object) bool {
	assigned := false
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			if assigned || node == nil {
				return false
			}
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			assignment, ok := node.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for _, target := range assignment.Lhs {
				identifier, _ := ast.Unparen(target).(*ast.Ident)
				if identifier != nil && info.ObjectOf(identifier) == object {
					assigned = true
					return false
				}
			}
			return false
		},
	)
	return assigned
}

func assignedObject(
	info *types.Info,
	assignment *ast.AssignStmt,
	identifier *ast.Ident,
) types.Object {
	if info == nil || assignment == nil || identifier == nil {
		return nil
	}
	if assignment.Tok == token.DEFINE && info.Defs[identifier] != nil {
		return info.Defs[identifier]
	}
	return info.ObjectOf(identifier)
}

func typeHasCloseMethod(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	method, _, _ := types.LookupFieldOrMethod(type_, true, nil, "Close")
	function, _ := method.(*types.Func)
	if function == nil {
		return false
	}
	signature, _ := function.Type().(*types.Signature)
	return signature != nil && signature.Params().Len() == 0
}

func expressionComparesObjectNotEqualNil(
	info *types.Info,
	expression ast.Expr,
	object types.Object,
) bool {
	comparison, _ := ast.Unparen(expression).(*ast.BinaryExpr)
	if comparison == nil || comparison.Op != token.NEQ {
		return false
	}
	return objectAndNil(info, comparison.X, comparison.Y, object) ||
		objectAndNil(info, comparison.Y, comparison.X, object)
}

func objectAndNil(
	info *types.Info,
	objectExpression, nilExpression ast.Expr,
	object types.Object,
) bool {
	identifier, _ := ast.Unparen(objectExpression).(*ast.Ident)
	return identifier != nil &&
		info.ObjectOf(identifier) == object &&
		isNilExpression(info, nilExpression)
}

func callReceiverObject(info *types.Info, call *ast.CallExpr) types.Object {
	if info == nil || call == nil {
		return nil
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	identifier, _ := ast.Unparen(selectorExpression(selector)).(*ast.Ident)
	if identifier == nil {
		return nil
	}
	return info.ObjectOf(identifier)
}

func deferredCloseReceiverObject(info *types.Info, call *ast.CallExpr) types.Object {
	if call == nil {
		return nil
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "Close" {
		return nil
	}
	return callReceiverObject(info, call)
}

func (infiniteRecursionRule) Metadata() Metadata {
	return Metadata{
		ID: "infinite-recursion",
		Summary: "detects functions that call themselves before any way out",
		Documentation: "A function that calls itself on every path before it can return, branch, loop or stop has no terminating path. Every invocation recurses until stack exhaustion without producing a result. This rule reports such a self-call in a top-level statement of a function declaration, including one inside an expression such as return \"{\" + s.String() + \"}\". Staticcheck reports the same defect as SA5007.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"The self-call must be evaluated unconditionally by a top-level statement of a function declaration: in an expression, an assignment, a declaration, a return value, a deferred call, or the init, condition or tag of an if, switch or for statement. A self-call in a branch, loop or select body, after && or ||, in a go statement, in a function literal, or through an interface method is not reported.",
			"An earlier return or goto, anywhere in the statement or in an earlier one, ends the search, as does any call proven never to return, such as panic, os.Exit or a helper the shared no-return analysis proves always exits, even inside a branch or loop. Unknown and dynamic calls are assumed to return. A loop that may never end does not end the search: a function stuck in it does not terminate either.",
			"A deferred self-call is reported only when the function can reach a normal return, because a deferred call runs only then. A function whose every return is preceded by a conditional os.Exit, or that reaches a return only on some paths, is still reported when any normal return is reachable.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Preserve the intended behavior",
				Incorrect: "func recurse(value int) int { return recurse(value) }",
				Correct: "func recurse(value int) int { if value == 0 { return 0 }; return recurse(value - 1) }",
			},
		},
	}
}

func (infiniteRecursionRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Body() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"infinite-recursion requires a complete control-flow context",
		)
	}
	function, declared := ctx.Function().(*ast.FuncDecl)
	if !declared {
		return nil, nil
	}
	call, deferred := unconditionalRecursiveCall(ctx, function)
	if call == nil || deferred && !normalReturnReachable(ctx.Graph()) {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "infinite-recursion",
			Message: "this function can only recurse and has no terminating path",
			Range: range_,
			Help: "add a terminating path or call the intended function",
		},
	}, nil
}

// unconditionalRecursiveCall returns the first self-call that a top-level
// statement of function evaluates unconditionally, when nothing before it
// can leave the function or stop the program.
func unconditionalRecursiveCall(
	ctx *ControlFlowContext,
	function *ast.FuncDecl,
) (*ast.CallExpr, bool) {
	search := recursionSearch{ctx: ctx, self: ctx.Info().Defs[function.Name]}
	for _, statement := range ctx.Body().List {
		search.visit(statement, false)
		if search.found != nil || search.leaves {
			deferStatement, _ := statement.(*ast.DeferStmt)
			return search.found, deferStatement != nil &&
				deferStatement.Call == search.found
		}
	}
	return nil, false
}

// normalReturnReachable reports whether some live block of graph returns
// normally. A deferred call runs only when the function returns, so a
// deferred self-call recurses only when a normal return is reachable.
func normalReturnReachable(graph *cfg.CFG) bool {
	if graph == nil {
		return false
	}
	for _, block := range graph.Blocks {
		if block.Live && block.Return() != nil {
			return true
		}
	}
	return false
}

// recursionSearch walks statements in evaluation order. conditional marks
// code that may not run, such as a branch body: a self-call there does not
// count, but a way out there still ends the search.
type recursionSearch struct {
	ctx *ControlFlowContext
	self types.Object
	found *ast.CallExpr
	leaves bool
}

func (search *recursionSearch) visit(node ast.Node, conditional bool) {
	if node == nil || search.found != nil || search.leaves {
		return
	}
	switch node := node.(type) {
	case *ast.FuncLit, *ast.GoStmt:
		return
	case *ast.ReturnStmt:
		for _, result := range node.Results {
			search.visit(result, conditional)
		}
		search.leaves = search.found == nil
		return
	case *ast.BranchStmt:
		// break, continue and fallthrough stay inside the top-level
		// statement that holds them; only goto can jump past the self-call.
		search.leaves = node.Tok == token.GOTO
		return
	case *ast.ForStmt:
		search.visit(node.Init, conditional)
		search.visit(node.Cond, conditional)
		search.visit(node.Body, true)
		search.visit(node.Post, true)
		return
	case *ast.RangeStmt:
		search.visit(node.X, conditional)
		search.visit(node.Body, true)
		return
	case *ast.SelectStmt:
		search.visit(node.Body, true)
		return
	case *ast.IfStmt:
		search.visit(node.Init, conditional)
		search.visit(node.Cond, conditional)
		search.visit(node.Body, true)
		search.visit(node.Else, true)
		return
	case *ast.SwitchStmt:
		search.visit(node.Init, conditional)
		search.visit(node.Tag, conditional)
		search.visit(node.Body, true)
		return
	case *ast.TypeSwitchStmt:
		search.visit(node.Init, conditional)
		search.visit(node.Assign, conditional)
		search.visit(node.Body, true)
		return
	case *ast.BinaryExpr:
		search.visit(node.X, conditional)
		search.visit(node.Y, conditional || node.Op == token.LAND || node.Op == token.LOR)
		return
	case *ast.CallExpr:
		search.visit(node.Fun, conditional)
		for _, argument := range node.Args {
			search.visit(argument, conditional)
		}
		if search.found != nil || search.leaves {
			return
		}
		switch {
		case !conditional && calledFunctionObject(search.ctx.Info(), node) == search.self:
			search.found = node
		case terminatingCall(search.ctx.Info(), node) || !search.ctx.CallMayReturn(node):
			search.leaves = true
		}
		return
	}
	ast.Inspect(
		node,
		func(child ast.Node) bool {
			if child == node {
				return true
			}
			search.visit(child, conditional)
			return false
		},
	)
}

func calledFunctionObject(info *types.Info, call *ast.CallExpr) types.Object {
	if info == nil || call == nil {
		return nil
	}
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		return info.ObjectOf(function)
	case *ast.SelectorExpr:
		return selectionObject(info.Selections[function])
	default:
		return nil
	}
}

func (impossibleInterfaceNilComparisonRule) Metadata() Metadata {
	metadata := semanticMetadata(
		"impossible-interface-nil-comparison",
		"detects nil comparisons against interfaces holding concrete values",
		"Converting a concrete value to an interface produces a non-nil interface because its dynamic type is present, even when the concrete value is a typed nil pointer, map, slice, function, or channel. Comparing that conversion to nil therefore has a constant result.",
		PresetCorrectness,
		NodeBinaryExpr,
		"any(42) == nil",
		"value == nil",
	)
	metadata.KnownLimitations = []string{
		"Direct conversions are reported; interface-valued operands and type parameters are excluded because their dynamic value may be nil.",
		"Generated files and packages with type errors are excluded.",
	}
	return metadata
}

func (impossibleInterfaceNilComparisonRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	comparison, ok := node.(*ast.BinaryExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"impossible-interface-nil-comparison requires a comparison and type information",
		)
	}
	if comparison.Op != token.EQL && comparison.Op != token.NEQ {
		return nil, nil
	}
	conversion := interfaceConversionComparedToNil(ctx.Info(), comparison.X, comparison.Y)
	if conversion == nil {
		conversion = interfaceConversionComparedToNil(
			ctx.Info(),
			comparison.Y,
			comparison.X,
		)
	}
	if conversion == nil {
		return nil, nil
	}
	range_, err := ctx.Range(comparison)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "impossible-interface-nil-comparison",
			Message: "interface conversion of this concrete value cannot be nil",
			Range: range_,
			Help: "compare the concrete value directly or remove the constant condition",
		},
	}, nil
}

func interfaceConversionComparedToNil(info *types.Info, value, nil_ ast.Expr) *ast.CallExpr {
	if !isNilExpression(info, nil_) {
		return nil
	}
	call, _ := ast.Unparen(value).(*ast.CallExpr)
	if call == nil || len(call.Args) != 1 || !info.Types[call.Fun].IsType() {
		return nil
	}
	convertedType := info.TypeOf(call)
	if convertedType == nil {
		return nil
	}
	if _, ok := types.Unalias(convertedType).Underlying().(*types.Interface); !ok {
		return nil
	}
	if isNilExpression(info, call.Args[0]) || typeMayBeNilInterface(info.TypeOf(call.Args[0])) {
		return nil
	}
	return call
}

func typeMayBeNilInterface(type_ types.Type) bool {
	if type_ == nil {
		return true
	}
	_, interface_ := types.Unalias(type_).Underlying().(*types.Interface)
	return interface_
}

func semanticMetadata(
	id string,
	summary string,
	documentation string,
	preset Preset,
	interest NodeKind,
	incorrect string,
	correct string,
) Metadata {
	categories := []Category{CategoryCorrectness}
	if preset == PresetSuspicious {
		categories = append(categories, CategorySuspicious)
	}
	return Metadata{
		ID: id,
		Summary: summary,
		Documentation: documentation,
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{preset},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{interest},
		Categories: categories,
		KnownLimitations: []string{
			"The rule reports only the directly proven syntax and type pattern documented above.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Preserve the intended behavior",
				Incorrect: incorrect,
				Correct: correct,
			},
		},
	}
}

func callFun(call *ast.CallExpr) ast.Expr {
	if call == nil {
		return nil
	}
	return call.Fun
}
