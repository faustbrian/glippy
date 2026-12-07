package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"

	"github.com/faustbrian/glippy/internal/source"
)

const removeRedundantTypeFix = "remove-redundant-type"

const removeZeroValueInitializerFix = "remove-zero-value-initializer"

type emptyBranchRule struct{}

type manualMinMaxRule struct{}

type redundantTypeDeclarationRule struct{}

// NewEmptyBranchRule constructs the empty conditional branch rule.
func NewEmptyBranchRule() Rule {
	return emptyBranchRule{}
}

// NewManualMinMaxRule constructs the manual integer min/max rule.
func NewManualMinMaxRule() Rule {
	return manualMinMaxRule{}
}

// NewRedundantTypeDeclarationRule constructs the redundant explicit type rule.
func NewRedundantTypeDeclarationRule() Rule {
	return redundantTypeDeclarationRule{}
}

func (emptyBranchRule) Metadata() Metadata {
	return Metadata{
		ID: "empty-branch",
		Summary: "detects uncommented empty if and else branches, loop bodies, switch bodies, and plain blocks",
		Documentation: "An empty block is easy to overlook and often survives after logic is removed or moved. Glippy reports if and else blocks, for and range loop bodies, switch and type switch bodies without cases, and plain { } blocks that hold no statements or comments, so deliberate placeholders can remain documented without noise. This covers revive's empty-block rule.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{
			NodeIfStmt,
			NodeForStmt,
			NodeRangeStmt,
			NodeSwitchStmt,
			NodeTypeSwitchStmt,
			NodeBlockStmt,
			NodeCaseClause,
			NodeCommClause,
		},
		Categories: []Category{CategoryStyle, CategoryMaintainability, CategorySuspicious},
		KnownLimitations: []string{
			"A comment anywhere inside an otherwise empty block is treated as evidence of deliberate intent; revive's empty-block reports such blocks too.",
			"Function bodies and function literal bodies are not reported, because an empty function is a deliberate no-op, as in revive.",
			"Select bodies and the bodies of case clauses are not reported: select {} blocks forever on purpose, and an empty case selects a value to ignore.",
			"A for loop with neither an init nor a post statement, such as for {} or for ready() {}, is left to empty-spin-loop, and a range loop without variables, such as for range ch {}, drains a channel or iterator on purpose, as in revive.",
			"No fix is offered because removing a block may also remove condition evaluation, a loop's side effects, or change the surrounding alternative.",
		},
		Examples: []Example{
			{
				Title: "Remove or explain an empty branch",
				Incorrect: "if ready {}",
				Correct: "if ready { run() }",
			},
			{
				Title: "Remove or explain an empty loop body",
				Incorrect: "for index := 0; index < n; index++ {}",
				Correct: "for index := 0; index < n; index++ { visit(index) }",
			},
		},
	}
}

func (emptyBranchRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf("empty-branch requires a block statement and source file")
	}
	var blocks []*ast.BlockStmt
	messageKey, message := "empty-block", "block is empty and has no explanatory comment"
	help := "remove the block, implement it, or document why it is intentionally empty"
	switch statement := node.(type) {
	case *ast.IfStmt:
		messageKey, message = "empty-if-branch", "conditional branch is empty and has no explanatory comment"
		help = "remove the branch, implement it, or document why it is intentionally empty"
		blocks = append(blocks, statement.Body)
		if alternative, directBlock := statement.Else.(*ast.BlockStmt); directBlock {
			blocks = append(blocks, alternative)
		}
	case *ast.ForStmt:
		messageKey, message = "empty-loop-body", "loop body is empty and has no explanatory comment"
		// A loop with only a condition, or none, is empty-spin-loop's.
		if statement.Init != nil || statement.Post != nil {
			blocks = append(blocks, statement.Body)
		}
	case *ast.RangeStmt:
		messageKey, message = "empty-loop-body", "loop body is empty and has no explanatory comment"
		// for range ch {} drains a channel or iterator on purpose.
		if statement.Key != nil || statement.Value != nil {
			blocks = append(blocks, statement.Body)
		}
	case *ast.SwitchStmt:
		messageKey, message = "empty-switch-body", "switch statement has no cases and no explanatory comment"
		blocks = append(blocks, statement.Body)
	case *ast.TypeSwitchStmt:
		messageKey, message = "empty-switch-body", "switch statement has no cases and no explanatory comment"
		blocks = append(blocks, statement.Body)
	case *ast.BlockStmt:
		blocks = plainBlocks(statement.List)
	case *ast.CaseClause:
		blocks = plainBlocks(statement.Body)
	case *ast.CommClause:
		blocks = plainBlocks(statement.Body)
	default:
		return nil, fmt.Errorf("empty-branch requires a block statement and source file")
	}
	findings := make([]Finding, 0, len(blocks))
	for _, block := range blocks {
		finding, found, err := emptyBlockFinding(ctx, block, messageKey, message, help)
		if err != nil {
			return nil, err
		}
		if found {
			findings = append(findings, finding)
		}
	}
	return findings, nil
}

// plainBlocks returns the { } blocks that stand as statements in a list,
// including labeled ones.
func plainBlocks(statements []ast.Stmt) []*ast.BlockStmt {
	var blocks []*ast.BlockStmt
	for _, statement := range statements {
		for {
			labeled, ok := statement.(*ast.LabeledStmt)
			if !ok {
				break
			}
			statement = labeled.Stmt
		}
		if block, ok := statement.(*ast.BlockStmt); ok {
			blocks = append(blocks, block)
		}
	}
	return blocks
}

func emptyBlockFinding(
	ctx *Context,
	block *ast.BlockStmt,
	messageKey, message, help string,
) (Finding, bool, error) {
	if !effectivelyEmptyBlock(block) {
		return Finding{}, false, nil
	}
	range_, err := ctx.Range(block)
	if err != nil {
		return Finding{}, false, err
	}
	if rangeContainsComment(ctx.File().Comments(), range_) {
		return Finding{}, false, nil
	}
	return Finding{
		MessageKey: messageKey,
		Message: message,
		Range: range_,
		Help: help,
	}, true, nil
}

func effectivelyEmptyBlock(block *ast.BlockStmt) bool {
	if block == nil {
		return false
	}
	for _, statement := range block.List {
		if _, empty := statement.(*ast.EmptyStmt); !empty {
			return false
		}
	}
	return true
}

func (manualMinMaxRule) Metadata() Metadata {
	return Metadata{
		ID: "manual-min-max",
		Summary: "detects integer assignments that manually implement min or max",
		Documentation: "Go's min and max built-ins express an integer bound update directly. A one-statement conditional assignment over the same two integer variables can use the built-in operation instead of repeating comparison and assignment structure.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeIfStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity, CategoryMaintainability},
		KnownLimitations: []string{
			"The rule requires two distinct plain identifiers of one identical integer type and one direct assignment with no initializer, else branch, or additional statement.",
			"Floating-point forms are excluded because NaN behavior differs between comparisons and the min and max built-ins.",
			"No fix is offered because preserving comments and choosing the preferred assignment spelling remains a readability decision.",
		},
		Examples: []Example{
			{
				Title: "Use the max built-in",
				Incorrect: "if current < candidate { current = candidate }",
				Correct: "current = max(current, candidate)",
			},
		},
	}
}

func (manualMinMaxRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.IfStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"manual-min-max requires an if statement and type information",
		)
	}
	operation, condition, found := manualIntegerMinMax(ctx.Info(), statement)
	if !found {
		return nil, nil
	}
	range_, err := ctx.Range(condition)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "manual-min-max",
			Message: fmt.Sprintf(
				"conditional assignment manually implements %s",
				operation,
			),
			Range: range_,
			Help: fmt.Sprintf(
				"assign the result of the %s built-in directly",
				operation,
			),
		},
	}, nil
}

func manualIntegerMinMax(info *types.Info, statement *ast.IfStmt) (string, *ast.BinaryExpr, bool) {
	if statement == nil ||
		statement.Init != nil ||
		statement.Else != nil ||
		statement.Body == nil ||
		len(statement.Body.List) != 1 {
		return "", nil, false
	}
	condition, _ := ast.Unparen(statement.Cond).(*ast.BinaryExpr)
	if condition == nil || (condition.Op != token.LSS && condition.Op != token.GTR) {
		return "", nil, false
	}
	left, _ := ast.Unparen(condition.X).(*ast.Ident)
	right, _ := ast.Unparen(condition.Y).(*ast.Ident)
	if left == nil || right == nil {
		return "", nil, false
	}
	leftObject := info.ObjectOf(left)
	rightObject := info.ObjectOf(right)
	if leftObject == nil ||
		rightObject == nil ||
		leftObject == rightObject ||
		!types.Identical(leftObject.Type(), rightObject.Type()) ||
		!isIntegerType(leftObject.Type()) {
		return "", nil, false
	}
	assignment, _ := statement.Body.List[0].(*ast.AssignStmt)
	if assignment == nil ||
		assignment.Tok != token.ASSIGN ||
		len(assignment.Lhs) != 1 ||
		len(assignment.Rhs) != 1 {
		return "", nil, false
	}
	target := directObject(info, assignment.Lhs[0])
	value := directObject(info, assignment.Rhs[0])
	if target == leftObject && value == rightObject {
		if condition.Op == token.LSS {
			return "max", condition, true
		}
		return "min", condition, true
	}
	if target == rightObject && value == leftObject {
		if condition.Op == token.LSS {
			return "min", condition, true
		}
		return "max", condition, true
	}
	return "", nil, false
}

func (redundantTypeDeclarationRule) Metadata() Metadata {
	return Metadata{
		ID: "redundant-type-declaration",
		Summary: "detects variable types already inferred from their initializer, and initializers that only set the zero value",
		Documentation: "A variable declaration does not need an explicit type when Go infers the identical static type from its initializer. Removing that duplicate spelling keeps the initializer as the single source of type information without changing the variable's type. This covers Staticcheck's ST1023 and also reports declarations ST1023 leaves alone: package-level variables, blank identifiers, unqualified named untyped constants, untyped comparison and shift results such as var ok bool = a == b, the default type spelled through an alias or as int32, and packages that import syscall or unsafe. A declaration with an explicit type whose initializer is a literal, false, or nil equal to the type's zero value, such as var count int = 0, is reported instead as an initializer to drop, since var count int means the same; revive's var-declaration rule reports both cases.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeValueSpec},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		Fixes: []FixMetadata{
			{
				Name: removeRedundantTypeFix,
				Description: "remove the explicit type already inferred from the initializer",
				Safety: FixSafe,
			},
			{
				Name: removeZeroValueInitializerFix,
				Description: "remove an initializer that only sets the zero value",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"The rule requires exactly one variable and one initializer in a spec, so tuple-producing calls and specs with several names, such as var a, b int = 1, 2, are not reported, although Staticcheck's ST1023 reports the latter. Each spec inside var ( ... ) is checked on its own.",
			"Untyped nil and initializers whose default type differs from the declared type are excluded.",
			"The safe fix is withheld when the removed type region contains a comment.",
			"A constant initializer is used only when it is a literal, an unqualified constant name, or a conversion, so typed constant expressions such as time.Second, 5 * time.Second, X + 1 for a typed constant X, or len(\"abc\") are not reported, although ST1023 reports them.",
			"A zero-value initializer is reported only for a literal, false, or nil, so a named constant equal to zero, a conversion such as int64(0), and -0 are kept as written. A literal or false assigned to an interface variable, or a literal assigned to a type parameter, is not a zero value and is not reported.",
			"var count = 0, without an explicit type, is not reported, because dropping the initializer would need the type spelled out; revive leaves it alone too.",
		},
		Examples: []Example{
			{
				Title: "Infer the initializer type",
				Incorrect: "var retries int = configuredRetries()",
				Correct: "var retries = configuredRetries()",
			},
		},
	}
}

func (redundantTypeDeclarationRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	specification, ok := node.(*ast.ValueSpec)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"redundant-type-declaration requires a value specification and type information",
		)
	}
	if specification.Type == nil ||
		len(specification.Names) != 1 ||
		len(specification.Values) != 1 {
		return nil, nil
	}
	declared, variable := ctx.Info().Defs[specification.Names[0]].(*types.Var)
	if variable &&
		specification.Names[0].Name != "_" &&
		zeroValueInitializer(ctx.Info(), specification.Values[0], declared.Type()) {
		return zeroValueInitializerFinding(ctx, specification)
	}
	inferred := inferredInitializerType(ctx.Info(), specification.Values[0])
	if !variable || inferred == nil || !types.Identical(declared.Type(), inferred) {
		return nil, nil
	}
	range_, err := ctx.Range(specification)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "redundant-type",
		Message: "explicit variable type is identical to the type inferred from its initializer",
		Range: range_,
		Help: "omit the explicit type and retain the initializer",
	}
	editRange, err := ctx.PositionRange(
		specification.Names[0].End(),
		specification.Values[0].Pos(),
	)
	if err != nil {
		return nil, err
	}
	if !rangeContainsComment(ctx.File().Comments(), editRange) {
		finding.Fixes = []Fix{
			{
				Name: removeRedundantTypeFix,
				Safety: FixSafe,
				Edits: []Edit{{Range: editRange, NewText: " = "}},
			},
		}
	} else {
		finding.WithheldFixes = commentWithheldFix(
			removeRedundantTypeFix,
			"removing this explicit type would remove comments",
		)
	}
	return []Finding{finding}, nil
}

func inferredInitializerType(info *types.Info, expression ast.Expr) types.Type {
	if info == nil || expression == nil {
		return nil
	}
	typeAndValue, found := info.Types[expression]
	if !found || typeAndValue.Type == nil {
		return nil
	}
	if typeAndValue.Value == nil {
		return typeAndValue.Type
	}
	current := ast.Unparen(expression)
	if call, ok := current.(*ast.CallExpr); ok && info.Types[call.Fun].IsType() {
		return typeAndValue.Type
	}
	if identifier, ok := current.(*ast.Ident); ok {
		constant_, _ := info.ObjectOf(identifier).(*types.Const)
		if constant_ == nil {
			return nil
		}
		return types.Default(constant_.Type())
	}
	literal, ok := current.(*ast.BasicLit)
	if !ok {
		basic, _ := types.Unalias(typeAndValue.Type).(*types.Basic)
		if basic == nil || basic.Info() & types.IsUntyped == 0 {
			return nil
		}
		return types.Default(basic)
	}
	switch literal.Kind {
	case token.INT:
		return types.Typ[types.Int]
	case token.FLOAT:
		return types.Typ[types.Float64]
	case token.IMAG:
		return types.Typ[types.Complex128]
	case token.CHAR:
		return types.Typ[types.Rune]
	case token.STRING:
		return types.Typ[types.String]
	default:
		return nil
	}
}

// zeroValueInitializer reports whether an initializer is a literal, false,
// or nil that gives the declared type its zero value, so the declaration
// needs no initializer. An interface variable is zero only when nil, since
// a literal stores a value in it.
func zeroValueInitializer(info *types.Info, expression ast.Expr, declared types.Type) bool {
	value := ast.Unparen(expression)
	typeAndValue := info.Types[value]
	if _, typeParameter := types.Unalias(declared).(*types.TypeParam); typeParameter {
		return false
	}
	if identifier, ok := value.(*ast.Ident); ok {
		object := info.Uses[identifier]
		switch {
		case object == types.Universe.Lookup("nil"):
			return true
		case object == types.Universe.Lookup("false"):
			return !types.IsInterface(declared)
		}
		return false
	}
	if _, literal := value.(*ast.BasicLit);
		!literal || typeAndValue.Value == nil || types.IsInterface(declared) {
		return false
	}
	switch typeAndValue.Value.Kind() {
	case constant.String:
		return constant.StringVal(typeAndValue.Value) == ""
	default:
		return constant.Sign(typeAndValue.Value) == 0
	}
}

func zeroValueInitializerFinding(
	ctx *TypesContext,
	specification *ast.ValueSpec,
) ([]Finding, error) {
	value := specification.Values[0]
	editRange, err := ctx.PositionRange(specification.Type.End(), value.End())
	if err != nil {
		return nil, err
	}
	// Physical offsets within one file differ as token positions do, so the
	// initializer is the end of the edit.
	valueRange := source.Range{
		Start: editRange.End - int(value.End() - value.Pos()),
		End: editRange.End,
	}
	text, _ := ctx.File().Slice(valueRange)
	finding := Finding{
		MessageKey: "zero-value-initializer",
		Message: fmt.Sprintf(
			"should drop = %s from declaration of var %s; it is the zero value",
			text,
			specification.Names[0].Name,
		),
		Range: valueRange,
		Help: "omit the initializer and keep the explicit type",
	}
	if rangeContainsComment(ctx.File().Comments(), editRange) {
		finding.WithheldFixes = commentWithheldFix(
			removeZeroValueInitializerFix,
			"removing this initializer would remove comments",
		)
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: removeZeroValueInitializerFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: editRange, NewText: ""}},
		},
	}
	return []Finding{finding}, nil
}
