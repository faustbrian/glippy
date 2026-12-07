package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ast/astutil"
)

const branchesSharingCodeID = "branches-sharing-code"

type branchesSharingCodeRule struct{}

// NewBranchesSharingCodeRule constructs the rule for if/else statements whose
// two branches start or end with the same statements.
func NewBranchesSharingCodeRule() Rule {
	return branchesSharingCodeRule{}
}

func (branchesSharingCodeRule) Metadata() Metadata {
	return Metadata{
		ID: branchesSharingCodeID,
		Summary: "detects if and else branches that start or end with the same statements",
		Documentation: "When both branches of an if/else start or end with the same statements, the code that really depends on the condition is hidden between copies that must be edited together. Moving the shared statements before or after the if leaves only the difference in the branches. Clippy reports the same shape as branches_sharing_code. Statements at the end are reported when moving them after the if keeps their meaning: they are not labeled, declare nothing, and use nothing declared inside the branches. Statements at the start are reported only when moving them before the if cannot change the condition: the if has no init statement, the condition reads only local variables of basic type that no function literal captures and no statement takes the address of, with constants, operators, conversions, and the len, cap, min, max, real, imag, and complex builtins, and the shared statements do not assign those variables or call their methods. Shared statements that declare a variable, return, or jump end the run at the start. An if/else whose branches are entirely the same is left to identical-branches.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeIfStmt},
		Categories: []Category{CategoryComplexity, CategoryMaintainability},
		KnownLimitations: []string{
			"Only an if with a plain else block is checked; else-if chains and switch statements are not.",
			"Statements are compared by their printed form, so statements that differ in spelling but do the same thing are not matched.",
			"Branches that contain a comment are not reported, because the comment may explain why the copies are kept.",
			"Moving a shared leading statement before a condition that can panic, such as n / d, changes the order of effects: the statement then runs before the panic instead of not at all. The rule does not check whether the condition can panic.",
			"No fix is offered: moving code out of the branches is left to the author, who may prefer to restructure the condition instead.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Move the shared statement after the if",
				Incorrect: "if ok {\n\tsave(a)\n\tlog.Print(\"done\")\n} else {\n\tsave(b)\n\tlog.Print(\"done\")\n}",
				Correct: "if ok {\n\tsave(a)\n} else {\n\tsave(b)\n}\nlog.Print(\"done\")",
			},
		},
	}
}

func (branchesSharingCodeRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.IfStmt)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires an if statement and type information",
			branchesSharingCodeID,
		)
	}
	alternative, ok := statement.Else.(*ast.BlockStmt)
	if !ok || len(statement.Body.List) == 0 || len(alternative.List) == 0 {
		return nil, nil
	}
	whole, err := ctx.Range(statement)
	if err != nil {
		return nil, err
	}
	if rangeContainsComment(ctx.File().Comments(), whole) {
		return nil, nil
	}
	first, err := statementFingerprints(statement.Body.List)
	if err != nil {
		return nil, err
	}
	second, err := statementFingerprints(alternative.List)
	if err != nil {
		return nil, err
	}
	if slices.Equal(first, second) {
		return nil, nil
	}
	shortest := min(len(first), len(second))
	leading := 0
	if hoistableCondition(ctx, statement) {
		for leading < shortest &&
			first[leading] == second[leading] &&
			hoistableStatement(ctx, statement, statement.Body.List[leading]) {
			leading++
		}
	}
	trailing := 0
	for trailing < shortest - leading &&
		first[len(first) - 1 - trailing] == second[len(second) - 1 - trailing] &&
		sinkableStatement(ctx, statement, statement.Body.List[len(first) - 1 - trailing]) {
		trailing++
	}
	var findings []Finding
	if leading > 0 {
		finding, err := sharedCodeFinding(
			ctx,
			"start",
			"branches-share-leading-code",
			statement.Body.List[:leading],
			alternative.List[:leading],
		)
		if err != nil {
			return nil, err
		}
		findings = append(findings, finding)
	}
	if trailing > 0 {
		finding, err := sharedCodeFinding(
			ctx,
			"end",
			"branches-share-trailing-code",
			statement.Body.List[len(first) - trailing:],
			alternative.List[len(second) - trailing:],
		)
		if err != nil {
			return nil, err
		}
		findings = append(findings, finding)
	}
	return findings, nil
}

func statementFingerprints(statements []ast.Stmt) ([]string, error) {
	fingerprints := make([]string, len(statements))
	for index, statement := range statements {
		fingerprint, err := branchFingerprint(&ast.BlockStmt{List: []ast.Stmt{statement}})
		if err != nil {
			return nil, err
		}
		fingerprints[index] = fingerprint
	}
	return fingerprints, nil
}

func sharedCodeFinding(
	ctx *TypesContext,
	place string,
	key string,
	primary []ast.Stmt,
	related []ast.Stmt,
) (Finding, error) {
	primaryRange, err := ctx.PositionRange(primary[0].Pos(), primary[len(primary) - 1].End())
	if err != nil {
		return Finding{}, err
	}
	relatedRange, err := ctx.PositionRange(related[0].Pos(), related[len(related) - 1].End())
	if err != nil {
		return Finding{}, err
	}
	help := "move the shared code before the if"
	if place == "end" {
		help = "move the shared code after the if"
	}
	return Finding{
		MessageKey: key,
		Message: "both branches of this if " + place + " with the same code",
		Range: primaryRange,
		Label: "also at the " + place + " of the else branch",
		Related: []Related{
			{
				Range: relatedRange,
				Message: "same code in the else branch",
				Label: "same code in the else branch",
			},
		},
		Help: help,
	}, nil
}

// hoistableCondition reports whether the if's condition can be evaluated
// after code moved before it without changing its value: it has no init
// statement and reads only constants and local variables of basic type that
// no function literal captures and nothing takes the address of.
func hoistableCondition(ctx *TypesContext, statement *ast.IfStmt) bool {
	if statement.Init != nil {
		return false
	}
	function := enclosingFunction(ctx.Syntax(), statement)
	info := ctx.Info()
	hoistable := true
	ast.Inspect(
		statement.Cond,
		func(node ast.Node) bool {
			if node == nil || !hoistable {
				return false
			}
			switch current := node.(type) {
			case *ast.Ident:
				hoistable = stableLocalOrConstant(info, function, current)
			case *ast.CallExpr:
				hoistable = info.Types[current.Fun].IsType() ||
					pureBuiltinCall(info, current)
			case *ast.BinaryExpr, *ast.ParenExpr, *ast.BasicLit:
			case *ast.UnaryExpr:
				hoistable = current.Op != token.ARROW && current.Op != token.AND
			default:
				hoistable = false
			}
			return hoistable
		},
	)
	return hoistable
}

// stableLocalOrConstant reports whether an identifier in a condition names a
// constant, nil, a type, a builtin, or a local variable of basic type that no
// function literal captures and whose address is never taken.
func stableLocalOrConstant(info *types.Info, function ast.Node, identifier *ast.Ident) bool {
	switch object := info.Uses[identifier].(type) {
	case *types.Const, *types.Nil, *types.TypeName, *types.Builtin:
		return true
	case *types.Var:
		if _, basic := object.Type().Underlying().(*types.Basic);
			!basic || object.Pos() < function.Pos() || object.Pos() >= function.End() {
			return false
		}
		return !variableEscapes(info, function, object)
	}
	return false
}

// variableEscapes reports whether a nested function literal refers to the
// variable or the function takes its address.
func variableEscapes(info *types.Info, function ast.Node, variable *types.Var) bool {
	escapes := false
	ast.Inspect(
		function,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.FuncLit:
				if current != function && mentionsObject(info, current, variable) {
					escapes = true
				}
			case *ast.UnaryExpr:
				if current.Op == token.AND &&
					mentionsObject(info, current.X, variable) {
					escapes = true
				}
			}
			return !escapes
		},
	)
	return escapes
}

// hoistableStatement reports whether a shared leading statement can move
// before the if: it declares nothing, does not leave the branch, and does not
// assign, step, or call a method of a variable the condition reads.
func hoistableStatement(ctx *TypesContext, statement *ast.IfStmt, shared ast.Stmt) bool {
	switch current := shared.(type) {
	case *ast.DeclStmt, *ast.ReturnStmt, *ast.BranchStmt, *ast.LabeledStmt:
		return false
	case *ast.AssignStmt:
		if current.Tok == token.DEFINE {
			return false
		}
	}
	info := ctx.Info()
	read := map[types.Object]bool{}
	ast.Inspect(
		statement.Cond,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident); ok {
				if variable, ok := info.Uses[identifier].(*types.Var); ok {
					read[variable] = true
				}
			}
			return true
		},
	)
	writes := false
	written := func(expression ast.Expr) {
		if identifier, ok := ast.Unparen(expression).(*ast.Ident);
			ok && read[info.Uses[identifier]] {
			writes = true
		}
	}
	ast.Inspect(
		shared,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.AssignStmt:
				for _, target := range current.Lhs {
					written(target)
				}
			case *ast.IncDecStmt:
				written(current.X)
			case *ast.RangeStmt:
				if current.Key != nil {
					written(current.Key)
				}
				if current.Value != nil {
					written(current.Value)
				}
			case *ast.SelectorExpr:
				written(current.X)
			}
			return !writes
		},
	)
	return !writes
}

// sinkableStatement reports whether a shared trailing statement can move
// after the if: it declares nothing and uses nothing declared inside either
// branch.
func sinkableStatement(ctx *TypesContext, statement *ast.IfStmt, shared ast.Stmt) bool {
	// A shared trailing declaration or label is not reachable here: a later
	// shared statement that uses the name stops the run first, and a name
	// nothing uses, or a label repeated in one function, does not compile.
	// Only a declaration of the blank identifier or of a type remains.
	if _, declaration := shared.(*ast.DeclStmt); declaration {
		return false
	}
	info := ctx.Info()
	local := false
	ast.Inspect(
		shared,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident); ok {
				object := info.Uses[identifier]
				local = local ||
					object != nil &&
						object.Pos() > statement.Body.Lbrace &&
						object.Pos() < statement.Else.End() &&
						(object.Pos() < shared.Pos() ||
							object.Pos() >= shared.End())
			}
			return !local
		},
	)
	return !local
}

// enclosingFunction returns the innermost function declaration or literal
// that contains node.
func enclosingFunction(file *ast.File, node ast.Node) ast.Node {
	path, _ := astutil.PathEnclosingInterval(file, node.Pos(), node.End())
	for _, candidate := range path {
		switch candidate.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			return candidate
		}
	}
	return nil
}
