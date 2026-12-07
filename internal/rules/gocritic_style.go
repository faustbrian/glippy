package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
	"golang.org/x/tools/go/ast/astutil"
)

const (
	verboseAssignmentID = "verbose-assignment"
	verboseAssignmentFix = "use-assignment-operator"
	nestedElseIfID = "nested-else-if"
	ifElseChainID = "if-else-chain"
	singleCaseSwitchID = "single-case-switch"
	switchTrueID = "switch-true"
	switchTrueFix = "remove-true-tag"
	dereferencedNewID = "dereferenced-new"
	dereferencedNewFix = "use-zero-value"
	redundantDereferenceID = "redundant-dereference"
	redundantDereferenceFix = "remove-dereference"
)

type verboseAssignmentRule struct{}

// NewVerboseAssignmentRule constructs the rule for x = x op y assignments
// that an assignment operator states directly.
func NewVerboseAssignmentRule() Rule {
	return verboseAssignmentRule{}
}

func (verboseAssignmentRule) Metadata() Metadata {
	return Metadata{
		ID: verboseAssignmentID,
		Summary: "detects x = x op y, which is x op= y",
		Documentation: "An assignment whose right side applies an arithmetic, bitwise or shift operator to the assigned operand itself, as in x = x * 2, says the same as the assignment operator form x *= 2, and x = x + 1 and x = x - 1 are x++ and x--. The longer form repeats the operand, so a later edit can change one copy and not the other. The rule reports such an assignment when the operand has no side effects, and its fix rewrites it to the operator form. This is gocritic's assignOp check.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeAssignStmt},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: verboseAssignmentFix,
				Description: "rewrite the assignment with an assignment operator",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"The operand must be spelled with the same source text on both sides and contain no call other than a conversion, and no channel receive; gocritic compares the syntax trees, so operands that differ only in spacing are reported there and not here. x = (x + y), with the right side in parentheses, is not reported, as in gocritic.",
			"Only the left operand of the right side is compared, so x = y + x is not reported.",
			"A diagnostic has no automatic fix when the assignment contains a comment.",
		},
		Examples: []Example{
			{
				Title: "Use the assignment operator",
				Incorrect: "total = total + price",
				Correct: "total += price",
			},
		},
	}
}

func (verboseAssignmentRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.AssignStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires an assignment and type information",
			verboseAssignmentID,
		)
	}
	if statement.Tok != token.ASSIGN || len(statement.Lhs) != 1 || len(statement.Rhs) != 1 {
		return nil, nil
	}
	binary, isBinary := statement.Rhs[0].(*ast.BinaryExpr)
	if !isBinary ||
		!assignableOperator(binary.Op) ||
		!pureOperand(ctx.Info(), statement.Lhs[0]) {
		return nil, nil
	}
	ranges, err := typedNodeRanges(ctx, statement, statement.Lhs[0], binary.X, binary.Y)
	if err != nil {
		return nil, err
	}
	statementRange := ranges[0]
	content := ctx.File().Bytes()
	targetText := string(content[ranges[1].Start:ranges[1].End])
	if targetText != string(content[ranges[2].Start:ranges[2].End]) {
		return nil, nil
	}
	valueText := string(content[ranges[3].Start:ranges[3].End])
	replacement := targetText + " " + binary.Op.String() + "= " + valueText
	if literal, isLiteral := binary.Y.(*ast.BasicLit); isLiteral && literal.Value == "1" {
		switch binary.Op {
		case token.ADD:
			replacement = targetText + "++"
		case token.SUB:
			replacement = targetText + "--"
		}
	}
	original := string(content[statementRange.Start:statementRange.End])
	finding := Finding{
		MessageKey: verboseAssignmentID,
		Message: fmt.Sprintf("replace `%s` with `%s`", original, replacement),
		Range: statementRange,
		Help: "use the assignment operator, which names the operand once",
	}
	if rangeContainsComment(ctx.File().Comments(), statementRange) {
		finding.WithheldFixes = commentWithheldFix(
			verboseAssignmentFix,
			"rewriting the assignment would remove comments",
		)
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: verboseAssignmentFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: statementRange, NewText: replacement}},
		},
	}
	return []Finding{finding}, nil
}

func assignableOperator(operator token.Token) bool {
	switch operator {
	case token.ADD,
		token.SUB,
		token.MUL,
		token.QUO,
		token.REM,
		token.AND,
		token.OR,
		token.XOR,
		token.SHL,
		token.SHR,
		token.AND_NOT:
		return true
	}
	return false
}

// typedNodeRanges maps each node to its physical source range.
func typedNodeRanges(ctx *TypesContext, nodes ...ast.Node) ([]source.Range, error) {
	ranges := make([]source.Range, len(nodes))
	for index, node := range nodes {
		range_, err := ctx.Range(node)
		if err != nil {
			return nil, err
		}
		ranges[index] = range_
	}
	return ranges, nil
}

// pureOperand reports whether evaluating expression has no side effects,
// following go-ruleguard's Pure filter: calls are allowed only as
// conversions, and channel receives never.
func pureOperand(info *types.Info, expression ast.Expr) bool {
	switch current := expression.(type) {
	case *ast.StarExpr:
		return pureOperand(info, current.X)
	case *ast.BinaryExpr:
		return pureOperand(info, current.X) && pureOperand(info, current.Y)
	case *ast.UnaryExpr:
		return current.Op != token.ARROW && pureOperand(info, current.X)
	case *ast.BasicLit, *ast.Ident:
		return true
	case *ast.IndexExpr:
		return pureOperand(info, current.X) && pureOperand(info, current.Index)
	case *ast.SelectorExpr:
		return pureOperand(info, current.X)
	case *ast.ParenExpr:
		return pureOperand(info, current.X)
	case *ast.CompositeLit:
		return pureOperands(info, current.Elts)
	case *ast.CallExpr:
		return info.Types[current.Fun].IsType() && pureOperands(info, current.Args)
	}
	return false
}

func pureOperands(info *types.Info, expressions []ast.Expr) bool {
	for _, expression := range expressions {
		if !pureOperand(info, expression) {
			return false
		}
	}
	return true
}

type nestedElseIfRule struct{}

// NewNestedElseIfRule constructs the rule for an else block that holds only
// an if statement.
func NewNestedElseIfRule() Rule {
	return nestedElseIfRule{}
}

func (nestedElseIfRule) Metadata() Metadata {
	return Metadata{
		ID: nestedElseIfID,
		Summary: "detects else { if cond { ... } }, which is else if cond { ... }",
		Documentation: "An else block whose only statement is an if statement without its own else or initializer adds a level of nesting that else if expresses directly. The rule reports such an else block. It skips the balanced shape where the if branch also holds only an if statement, because there the nesting mirrors the other branch. This is gocritic's elseif check with its default skipBalanced setting.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeIfStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		KnownLimitations: []string{
			"An inner if with an else branch or an initializer is not reported, as in gocritic, because folding it changes how the chain reads.",
			"No fix is offered because removing the braces must keep comments and statement ownership.",
		},
		Examples: []Example{
			{
				Title: "Write else if",
				Incorrect: "if ready {\n\tstart()\n} else {\n\tif retry {\n\t\twait()\n\t}\n}",
				Correct: "if ready {\n\tstart()\n} else if retry {\n\twait()\n}",
			},
		},
	}
}

func (nestedElseIfRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.IfStmt)
	if !ok {
		return nil, fmt.Errorf("%s requires an if statement", nestedElseIfID)
	}
	alternative, isBlock := statement.Else.(*ast.BlockStmt)
	if !isBlock || len(alternative.List) != 1 {
		return nil, nil
	}
	inner, isIf := alternative.List[0].(*ast.IfStmt)
	if !isIf || inner.Else != nil || inner.Init != nil {
		return nil, nil
	}
	if len(statement.Body.List) == 1 {
		if _, balanced := statement.Body.List[0].(*ast.IfStmt); balanced {
			return nil, nil
		}
	}
	range_, err := elseKeywordRange(ctx, statement.Body, alternative)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: nestedElseIfID,
			Message: "can replace 'else {if cond {}}' with 'else if cond {}'",
			Range: range_,
			Help: "merge the else block and its if statement into else if",
		},
	}, nil
}

type ifElseChainRule struct{}

// NewIfElseChainRule constructs the rule for if-else chains that a switch
// statement states more directly.
func NewIfElseChainRule() Rule {
	return ifElseChainRule{}
}

func (ifElseChainRule) Metadata() Metadata {
	return Metadata{
		ID: ifElseChainID,
		Summary: "detects if-else chains with two or more else branches",
		Documentation: "An if statement followed by two or more else branches, such as if a {} else if b {} else {}, reads as a list of cases, which a tagless switch statement writes with less nesting and one keyword per case. The rule reports the start of such a chain, walking it as gocritic does: the walk stops at an if with an initializer, and an else if after one starts a walk of its own. A single else or a single else if is not reported. This is gocritic's ifElseChain check with its default minThreshold of 2.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeIfStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		KnownLimitations: []string{
			"As in gocritic, the walk down a chain stops at an if with an initializer, because a switch has one initializer for all cases; an else if after it starts a walk of its own.",
			"No fix is offered because rewriting to a switch must move comments and keep the branch bodies' scopes.",
		},
		Examples: []Example{
			{
				Title: "Use a tagless switch",
				Incorrect: "if x == 0 {\n\treturn \"zero\"\n} else if x < 0 {\n\treturn \"negative\"\n} else {\n\treturn \"positive\"\n}",
				Correct: "switch {\ncase x == 0:\n\treturn \"zero\"\ncase x < 0:\n\treturn \"negative\"\ndefault:\n\treturn \"positive\"\n}",
			},
		},
	}
}

func (ifElseChainRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.IfStmt)
	if !ok {
		return nil, fmt.Errorf("%s requires an if statement", ifElseChainID)
	}
	if previous, found := ctx.PreviousSignificantToken(statement.If);
		found && previous.Kind == token.ELSE {
		return nil, nil
	}
	var findings []Finding
	for _, start := range ifElseChainStarts(statement) {
		range_, err := ctx.PositionRange(start.If, start.If + token.Pos(len("if")))
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: ifElseChainID,
				Message: "rewrite if-else to switch statement",
				Range: range_,
				Help: "write the branches as cases of a tagless switch",
			},
		)
	}
	return findings, nil
}

// ifElseChainStarts returns the if statements of the chain headed by head
// that gocritic's ifElseChain reports. It walks from each if the walk has
// not already passed and stops at the first if with an initializer, so an
// else if after one with an initializer starts a chain of its own.
func ifElseChainStarts(head *ast.IfStmt) []*ast.IfStmt {
	var chain []*ast.IfStmt
	for current := head; current != nil; {
		chain = append(chain, current)
		current, _ = current.Else.(*ast.IfStmt)
	}
	var starts []*ast.IfStmt
	passed := make([]bool, len(chain))
	for index, start := range chain {
		if !passed[index] && ifElseChainLength(chain[index:], passed[index:]) >= 2 {
			starts = append(starts, start)
		}
	}
	return starts
}

// ifElseChainLength counts the else branches from the first if of chain,
// marking each else if it reaches as passed, and returns 0 when it reaches
// an if with an initializer.
func ifElseChainLength(chain []*ast.IfStmt, passed []bool) int {
	for index, statement := range chain {
		if statement.Init != nil {
			return 0
		}
		if _, isBlock := statement.Else.(*ast.BlockStmt); isBlock {
			return index + 1
		}
		if index + 1 < len(chain) {
			passed[index + 1] = true
		}
	}
	return len(chain) - 1
}

type singleCaseSwitchRule struct{}

// NewSingleCaseSwitchRule constructs the rule for switch statements with
// a single clause.
func NewSingleCaseSwitchRule() Rule {
	return singleCaseSwitchRule{}
}

func (singleCaseSwitchRule) Metadata() Metadata {
	return Metadata{
		ID: singleCaseSwitchID,
		Summary: "detects switch statements with a single clause",
		Documentation: "A switch or type switch with one case that lists one value is an if statement, or an if with a two-value type assertion, written with more structure than it needs; a switch with only a default clause is an unconditional block. The rule reports both, as gocritic's singleCaseSwitch check does. A switch whose clause breaks out of it is skipped, because an if statement cannot be the target of that break.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeSwitchStmt, NodeTypeSwitchStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		KnownLimitations: []string{
			"A clause that lists several values is not reported, as in gocritic.",
			"Any labeled break in the clause skips the switch, even one that targets an inner statement.",
			"No fix is offered because the rewrite to an if statement depends on the switch form.",
		},
		Examples: []Example{
			{
				Title: "Use an if statement",
				Incorrect: "switch v := value.(type) {\ncase int:\n\treturn v\n}",
				Correct: "if v, ok := value.(int); ok {\n\treturn v\n}",
			},
		},
	}
}

func (singleCaseSwitchRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	var body *ast.BlockStmt
	var keyword token.Pos
	switch statement := node.(type) {
	case *ast.SwitchStmt:
		body, keyword = statement.Body, statement.Switch
	case *ast.TypeSwitchStmt:
		body, keyword = statement.Body, statement.Switch
	default:
		return nil, fmt.Errorf("%s requires a switch statement", singleCaseSwitchID)
	}
	if len(body.List) != 1 {
		return nil, nil
	}
	clause := body.List[0].(*ast.CaseClause)
	if clauseBreaksSwitch(clause) {
		return nil, nil
	}
	messageKey, message := "", ""
	switch len(clause.List) {
	case 0:
		messageKey, message = "default-only-switch", "found switch with default case only"
	case 1:
		messageKey, message = singleCaseSwitchID, "should rewrite switch statement to if statement"
	default:
		return nil, nil
	}
	range_, err := ctx.PositionRange(keyword, keyword + token.Pos(len("switch")))
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: messageKey,
			Message: message,
			Range: range_,
			Help: "write the single clause as an if statement or a plain block",
		},
	}, nil
}

// clauseBreaksSwitch reports whether clause holds a break that leaves the
// enclosing switch: an unlabeled break outside nested breakable statements
// and function literals, or any labeled break.
func clauseBreaksSwitch(clause *ast.CaseClause) bool {
	return containsSwitchBreak(clause, false)
}

func containsSwitchBreak(root ast.Node, nested bool) bool {
	found := false
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			if found || node == nil {
				return false
			}
			switch current := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.BranchStmt:
				found = current.Tok == token.BREAK &&
					(current.Label != nil || !nested)
				return false
			case *ast.ForStmt,
				*ast.RangeStmt,
				*ast.SelectStmt,
				*ast.SwitchStmt,
				*ast.TypeSwitchStmt:
				if current != root {
					found = containsSwitchBreak(current, true)
					return false
				}
			}
			return true
		},
	)
	return found
}

type switchTrueRule struct{}

// NewSwitchTrueRule constructs the rule for switch true statements.
func NewSwitchTrueRule() Rule {
	return switchTrueRule{}
}

func (switchTrueRule) Metadata() Metadata {
	return Metadata{
		ID: switchTrueID,
		Summary: "detects switch true, which is a tagless switch",
		Documentation: "A switch statement without a tag compares each case against true, so switch true { ... } spells out the default. The rule reports a switch whose tag is the predeclared true constant, and its fix removes the tag. This is gocritic's switchTrue check.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeSwitchStmt},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{Name: switchTrueFix, Description: "remove the true tag", Safety: FixSafe},
		},
		KnownLimitations: []string{
			"Only the predeclared true is reported; unlike gocritic, a tag naming a variable called true that shadows it is not, because removing that tag changes the switch.",
			"A parenthesized tag such as switch (true) is not reported, as in gocritic.",
		},
		Examples: []Example{
			{
				Title: "Leave out the true tag",
				Incorrect: "switch true {\ncase x < 0:\n}",
				Correct: "switch {\ncase x < 0:\n}",
			},
		},
	}
}

func (switchTrueRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.SwitchStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a switch statement and type information",
			switchTrueID,
		)
	}
	tag, isIdentifier := statement.Tag.(*ast.Ident)
	if !isIdentifier || ctx.Info().Uses[tag] != types.Universe.Lookup("true") {
		return nil, nil
	}
	tagRange, err := ctx.Range(tag)
	if err != nil {
		return nil, err
	}
	content := ctx.File().Bytes()
	start := tagRange.Start
	for start > 0 && (content[start - 1] == ' ' || content[start - 1] == '\t') {
		start--
	}
	return []Finding{
		{
			MessageKey: switchTrueID,
			Message: "replace 'switch true {}' with 'switch {}'",
			Range: tagRange,
			Help: "remove the true tag; a tagless switch compares cases against true",
			Fixes: []Fix{
				{
					Name: switchTrueFix,
					Safety: FixSafe,
					Edits: []Edit{
						{
							Range: source.Range{
								Start: start,
								End: tagRange.End,
							},
							NewText: "",
						},
					},
				},
			},
		},
	}, nil
}

type dereferencedNewRule struct{}

// NewDereferencedNewRule constructs the rule for *new(T) expressions.
func NewDereferencedNewRule() Rule {
	return dereferencedNewRule{}
}

func (dereferencedNewRule) Metadata() Metadata {
	return Metadata{
		ID: dereferencedNewID,
		Summary: "detects *new(T), which is the zero value of T",
		Documentation: "Dereferencing the result of new(T) at once yields the zero value of T, which a literal such as 0, \"\", false, T(nil) or T{} writes directly without the allocation. The rule reports *new(T) for basic, pointer, slice, map, interface, array and struct types, and its message names the zero value the way gocritic's newDeref check suggests it. The fix is offered only for struct and array types, whose T{} is not a constant: replacing *new(T) with a constant zero such as 0 can change a constant expression's value, overflow, or make it fail to compile. A type parameter is not reported, because no literal names its zero value.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeStarExpr},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: dereferencedNewFix,
				Description: "replace *new(T) with T{} for a struct or array type T",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Channel and function types are not reported, as in gocritic.",
			"Unlike gocritic, complex types and unsafe.Pointer are reported, as T(0) and T(nil).",
			"Only struct and array types get a fix. Basic, pointer, slice, map and interface types are reported without one, because their zero value is a constant or a nil conversion that can change how the surrounding expression is evaluated.",
			"A diagnostic has no fix where the expression must be addressable: taken by address, assigned, incremented, ranged into, sliced, or the receiver of a pointer-receiver method, directly or through fields and array elements, because T{} is not addressable. It also has no fix inside the argument of len or cap, where T{} would make the result a constant, or when the expression contains a comment.",
			"In the header of an if, for or switch statement, the fix writes T{} as (T{}), which gofmt keeps and the parser needs.",
		},
		Examples: []Example{
			{
				Title: "Write the zero value",
				Incorrect: "var done = *new(bool)",
				Correct: "var done = false",
			},
		},
	}
}

func (dereferencedNewRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	expression, ok := node.(*ast.StarExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a star expression and type information",
			dereferencedNewID,
		)
	}
	info := ctx.Info()
	call, isCall := expression.X.(*ast.CallExpr)
	if !isCall || len(call.Args) != 1 {
		return nil, nil
	}
	function, isIdentifier := call.Fun.(*ast.Ident)
	if !isIdentifier {
		return nil, nil
	}
	if builtin, isBuiltin := info.Uses[function].(*types.Builtin);
		!isBuiltin || builtin.Name() != "new" {
		return nil, nil
	}
	argument := info.Types[call.Args[0]]
	if !argument.IsType() {
		return nil, nil
	}
	if _, isTypeParameter := argument.Type.(*types.TypeParam); isTypeParameter {
		return nil, nil
	}
	typeExpression := ast.Unparen(call.Args[0])
	ranges, err := typedNodeRanges(ctx, typeExpression, expression)
	if err != nil {
		return nil, err
	}
	typeRange, expressionRange := ranges[0], ranges[1]
	typeText := string(ctx.File().Bytes()[typeRange.Start:typeRange.End])
	zero, found := zeroValueText(typeExpression, typeText, argument.Type)
	if !found {
		return nil, nil
	}
	path, _ := astutil.PathEnclosingInterval(ctx.Syntax(), expression.Pos(), expression.End())
	composite := strings.HasSuffix(zero, "{}")
	if composite && inControlClauseHeader(path) {
		zero = "(" + zero + ")"
	}
	original := string(ctx.File().Bytes()[expressionRange.Start:expressionRange.End])
	finding := Finding{
		MessageKey: dereferencedNewID,
		Message: fmt.Sprintf("replace `%s` with `%s`", original, zero),
		Range: expressionRange,
		Help: "write the zero value directly instead of allocating it",
	}
	if !composite || requiresAddressableOperand(info, path) || insideLengthCall(info, path) {
		return []Finding{finding}, nil
	}
	if rangeContainsComment(ctx.File().Comments(), expressionRange) {
		finding.WithheldFixes = commentWithheldFix(
			dereferencedNewFix,
			"replacing the expression would remove comments",
		)
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: dereferencedNewFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: expressionRange, NewText: zero}},
		},
	}
	return []Finding{finding}, nil
}

// zeroValueText returns the source text of the zero value of value, whose
// type expression is written as typeText, following gocritic's
// lintutil.ZeroValueOf.
func zeroValueText(typeExpression ast.Expr, typeText string, value types.Type) (string, bool) {
	conversion := typeText
	switch typeExpression.(type) {
	case *ast.StarExpr, *ast.FuncType, *ast.ChanType:
		conversion = "(" + typeText + ")"
	}
	switch underlying := value.Underlying().(type) {
	case *types.Basic:
		if underlying.Kind() == types.UnsafePointer {
			return conversion + "(nil)", true
		}
		literal := "false"
		information := underlying.Info()
		switch {
		case information & types.IsInteger != 0, information & types.IsComplex != 0:
			literal = "0"
		case information & types.IsFloat != 0:
			literal = "0.0"
		case information & types.IsString != 0:
			literal = `""`
		}
		if basic, isBasic := value.(*types.Basic); isBasic {
			switch basic.Kind() {
			case types.Bool, types.Int, types.Float64, types.String:
				return literal, true
			}
		}
		return conversion + "(" + literal + ")", true
	case *types.Slice, *types.Map, *types.Pointer, *types.Interface:
		return conversion + "(nil)", true
	case *types.Array, *types.Struct:
		return typeText + "{}", true
	}
	return "", false
}

// inControlClauseHeader reports whether the innermost node of path sits in
// the header of an if, for, range or switch statement of the same function,
// where a composite literal needs parentheses.
func inControlClauseHeader(path []ast.Node) bool {
	position := path[0].Pos()
	for _, ancestor := range path[1:] {
		var body *ast.BlockStmt
		switch statement := ancestor.(type) {
		case *ast.FuncLit:
			return false
		case *ast.IfStmt:
			body = statement.Body
		case *ast.ForStmt:
			body = statement.Body
		case *ast.RangeStmt:
			body = statement.Body
		case *ast.SwitchStmt:
			body = statement.Body
		case *ast.TypeSwitchStmt:
			body = statement.Body
		}
		if body != nil && position < body.Lbrace {
			return true
		}
	}
	return false
}

// insideLengthCall reports whether the innermost node of path is inside the
// argument of the builtin len or cap. len and cap of an array value without
// calls are constants, so replacing *new(T) with T{} there turns a
// non-constant expression into a constant one.
func insideLengthCall(info *types.Info, path []ast.Node) bool {
	for _, ancestor := range path[1:] {
		call, isCall := ancestor.(*ast.CallExpr)
		if !isCall {
			continue
		}
		identifier, isIdentifier := ast.Unparen(call.Fun).(*ast.Ident)
		if !isIdentifier {
			continue
		}
		if builtin, isBuiltin := info.Uses[identifier].(*types.Builtin);
			isBuiltin && (builtin.Name() == "len" || builtin.Name() == "cap") {
			return true
		}
	}
	return false
}

// requiresAddressableOperand reports whether the innermost node of path is
// used where Go needs an addressable operand: taken by address, assigned,
// incremented, ranged into, or the receiver of a pointer-receiver method,
// directly or through fields and array elements. A composite literal is not
// addressable, so the fix cannot replace the expression there.
func requiresAddressableOperand(info *types.Info, path []ast.Node) bool {
	child := path[0]
	for index := 1; ; index++ {
		switch parent := path[index].(type) {
		case *ast.ParenExpr:
			child = parent
			continue
		case *ast.SelectorExpr:
			if method, isMethod := info.Uses[parent.Sel].(*types.Func); isMethod {
				_, pointer := method.Type().(*types.Signature).Recv().Type().(*types.Pointer)
				return pointer
			}
			child = parent
			continue
		case *ast.IndexExpr:
			if parent.X != child {
				return false
			}
			child = parent
			continue
		case *ast.SliceExpr:
			return parent.X == child
		case *ast.UnaryExpr:
			return parent.Op == token.AND
		case *ast.AssignStmt:
			return slices.Contains(parent.Lhs, child.(ast.Expr))
		case *ast.IncDecStmt:
			return true
		case *ast.RangeStmt:
			return parent.Key == child || parent.Value == child
		}
		return false
	}
}

type redundantDereferenceRule struct{}

// NewRedundantDereferenceRule constructs the rule for explicit pointer
// dereferences that selectors and array indexing perform themselves.
func NewRedundantDereferenceRule() Rule {
	return redundantDereferenceRule{}
}

func (redundantDereferenceRule) Metadata() Metadata {
	return Metadata{
		ID: redundantDereferenceID,
		Summary: "detects (*p).f and (*p)[i], which Go dereferences itself",
		Documentation: "Selecting a field of a struct pointer and indexing a pointer to an array dereference the pointer automatically, so (*p).f is p.f and (*p)[i] is p[i]. The rule reports the explicit dereference and its fix removes it, or removes one level of a double dereference. Calls of pointer-receiver methods through the dereference are skipped, as in gocritic's underef check with its default skipRecvDeref setting, and so are pointers to pointers and to interfaces, which the shorthand does not cover.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeSelectorExpr, NodeIndexExpr},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: redundantDereferenceFix,
				Description: "remove the explicit dereference",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Indexing is reported only for a pointer to an array type written without a defined pointer type, as in gocritic.",
			"A method selected through a defined pointer type is not reported, because the shorthand covers only fields there.",
			"Only the innermost dereference of a selector chain is reported, as in gocritic.",
			"A diagnostic has no automatic fix when the dereference contains a comment.",
		},
		Examples: []Example{
			{
				Title: "Let the selector dereference",
				Incorrect: "(*config).Timeout = time.Second",
				Correct: "config.Timeout = time.Second",
			},
		},
	}
}

func (redundantDereferenceRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires type information", redundantDereferenceID)
	}
	info := ctx.Info()
	var operand ast.Expr
	switch expression := node.(type) {
	case *ast.SelectorExpr:
		operand = expression.X
		paren, star, found := parenthesizedDereference(operand)
		if !found ||
			!dereferenceIsImplicit(info, star) ||
			pointerMethodSelection(info, expression, star) {
			return nil, nil
		}
		return redundantDereferenceFinding(ctx, node, paren, star)
	case *ast.IndexExpr:
		operand = expression.X
		paren, star, found := parenthesizedDereference(operand)
		if !found || !dereferenceIsImplicit(info, star) || !pointerToArray(info, star) {
			return nil, nil
		}
		return redundantDereferenceFinding(ctx, node, paren, star)
	}
	return nil, fmt.Errorf("%s requires a selector or index expression", redundantDereferenceID)
}

func parenthesizedDereference(operand ast.Expr) (*ast.ParenExpr, *ast.StarExpr, bool) {
	paren, isParen := operand.(*ast.ParenExpr)
	if !isParen {
		return nil, nil, false
	}
	star, isStar := paren.X.(*ast.StarExpr)
	return paren, star, isStar
}

// dereferenceIsImplicit reports whether the dereferenced pointer points to
// a value that a selector or index reaches through the pointer itself.
func dereferenceIsImplicit(info *types.Info, star *ast.StarExpr) bool {
	pointer, isPointer := types.Unalias(info.TypeOf(star.X)).Underlying().(*types.Pointer)
	if !isPointer {
		return false
	}
	switch pointer.Elem().Underlying().(type) {
	case *types.Pointer, *types.Interface:
		return false
	}
	return true
}

// pointerMethodSelection reports whether selector names a method that the
// shorthand would select differently or not at all: a pointer-receiver
// method, or any method reached through a defined pointer type.
func pointerMethodSelection(info *types.Info, selector *ast.SelectorExpr, star *ast.StarExpr) bool {
	method, isMethod := info.Uses[selector.Sel].(*types.Func)
	if !isMethod {
		return false
	}
	if _, defined := types.Unalias(info.TypeOf(star.X)).(*types.Named); defined {
		return true
	}
	_, pointerReceiver := method.Type().(*types.Signature).Recv().Type().(*types.Pointer)
	return pointerReceiver
}

func pointerToArray(info *types.Info, star *ast.StarExpr) bool {
	pointer, isPointer := types.Unalias(info.TypeOf(star.X)).(*types.Pointer)
	if !isPointer {
		return false
	}
	_, isArray := types.Unalias(pointer.Elem()).(*types.Array)
	return isArray
}

func redundantDereferenceFinding(
	ctx *TypesContext,
	node ast.Node,
	paren *ast.ParenExpr,
	star *ast.StarExpr,
) ([]Finding, error) {
	ranges, err := typedNodeRanges(ctx, node, paren, star, star.X)
	if err != nil {
		return nil, err
	}
	nodeRange, parenRange, starRange, operandRange := ranges[0], ranges[1], ranges[2], ranges[3]
	content := ctx.File().Bytes()
	edit := Edit{Range: source.Range{Start: starRange.Start, End: starRange.Start + 1}}
	if _, double := star.X.(*ast.StarExpr); !double {
		text := string(content[operandRange.Start:operandRange.End])
		if !primaryExpression(star.X) {
			text = "(" + text + ")"
		}
		edit = Edit{Range: parenRange, NewText: text}
	}
	simplified := string(content[nodeRange.Start:edit.Range.Start]) +
		edit.NewText +
		string(content[edit.Range.End:nodeRange.End])
	original := string(content[nodeRange.Start:nodeRange.End])
	finding := Finding{
		MessageKey: redundantDereferenceID,
		Message: fmt.Sprintf("could simplify %s to %s", original, simplified),
		Range: nodeRange,
		Help: "remove the dereference; selectors and array indexing dereference pointers themselves",
	}
	if rangeContainsComment(ctx.File().Comments(), parenRange) {
		finding.WithheldFixes = commentWithheldFix(
			redundantDereferenceFix,
			"removing the dereference would remove comments",
		)
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{{Name: redundantDereferenceFix, Safety: FixSafe, Edits: []Edit{edit}}}
	return []Finding{finding}, nil
}

// primaryExpression reports whether expression can be the operand of a
// selector or index without parentheses.
func primaryExpression(expression ast.Expr) bool {
	switch expression.(type) {
	case *ast.Ident,
		*ast.SelectorExpr,
		*ast.IndexExpr,
		*ast.IndexListExpr,
		*ast.SliceExpr,
		*ast.CallExpr,
		*ast.ParenExpr,
		*ast.TypeAssertExpr,
		*ast.CompositeLit,
		*ast.BasicLit:
		return true
	}
	return false
}
