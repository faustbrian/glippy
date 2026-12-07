package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

const shadowedVariableID = "shadowed-variable"

type shadowedVariableRule struct{}

// NewShadowedVariableRule constructs the restriction rule for local
// variables that shadow a variable of the enclosing function.
func NewShadowedVariableRule() Rule {
	return shadowedVariableRule{}
}

func (shadowedVariableRule) Metadata() Metadata {
	return Metadata{
		ID: shadowedVariableID,
		Summary: "detects local variables that shadow a variable of an enclosing function scope still used later",
		Documentation: "A declaration in an inner block with the name of a variable from an enclosing scope of the same function hides that variable for the rest of the block. Code that means to update the outer variable, as in count, ok := strconv.Atoi(text) inside an if, assigns the inner one instead, and the outer value read later is stale. GHC's -Wname-shadowing and go vet's shadow analyzer report this; vet's shadow is left out of the usual vet run because it also reports deliberate shadowing, which is why this is an opt-in restriction rule. Like shadow without its strict mode, the rule reports a short variable declaration, a var declaration or a range clause inside a function that declares a variable of identical type to one declared in an enclosing scope of the same function, including its parameters and results, when the outer variable is still used after the inner declaration.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle, CategorySuspicious},
		KnownLimitations: []string{
			"Package-level variables are not counted as shadowed, because a local name for them is ordinary; predeclared names belong to shadowed-predeclared.",
			"Variables whose type implements error are left to shadowed-error, which reports the shadowing shapes that leave an error stale.",
			"Parameters of function literals, type switch bindings and declarations of a different type are not reported, as in go vet's shadow.",
			"A declaration that copies the outer variable, such as value := value, is not reported.",
			"The outer variable counts as used later when any use follows the inner declaration in the source, even on a path that cannot observe the inner one.",
			"No fix is offered because choosing a new name, or turning the declaration into an assignment, is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Assign to the outer variable",
				Incorrect: "count := 0\nif text != \"\" {\n\tcount, err := strconv.Atoi(text)\n\t_ = err\n}\nreturn count",
				Correct: "count := 0\nif text != \"\" {\n\tvar err error\n\tcount, err = strconv.Atoi(text)\n\t_ = err\n}\nreturn count",
			},
		},
	}
}

func (shadowedVariableRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf(
			"%s requires a file and type information",
			shadowedVariableID,
		)
	}
	lastUse := shadowedVariableLastUses(ctx)
	findings := []Finding{}
	var failure error
	check := func(identifier *ast.Ident, value ast.Expr) {
		if failure != nil {
			return
		}
		shadowed := shadowedLocal(ctx, identifier, value, lastUse)
		if shadowed == nil {
			return
		}
		finding, err := shadowedVariableFinding(ctx, identifier, shadowed)
		if err != nil {
			failure = err
			return
		}
		findings = append(findings, finding)
	}
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch statement := node.(type) {
			case *ast.AssignStmt:
				if statement.Tok == token.DEFINE {
					for index, target := range statement.Lhs {
						check(
							target.(*ast.Ident),
							pairedValue(
								statement.Lhs,
								statement.Rhs,
								index,
							),
						)
					}
				}
			case *ast.ValueSpec:
				for index, name := range statement.Names {
					var value ast.Expr
					if len(statement.Values) == len(statement.Names) {
						value = statement.Values[index]
					}
					check(name, value)
				}
			case *ast.RangeStmt:
				if statement.Tok == token.DEFINE {
					for _, target := range
						[]ast.Expr{statement.Key, statement.Value} {
						if identifier, ok := target.(*ast.Ident); ok {
							check(identifier, nil)
						}
					}
				}
			}
			return true
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// pairedValue returns the right-hand expression assigned to the index-th
// target when the two sides pair one to one.
func pairedValue(targets, values []ast.Expr, index int) ast.Expr {
	if len(targets) != len(values) {
		return nil
	}
	return values[index]
}

// shadowedLocal returns the variable of an enclosing function scope that the
// variable declared by identifier shadows, or nil when the rule's shape does
// not hold.
func shadowedLocal(
	ctx *TypesContext,
	identifier *ast.Ident,
	value ast.Expr,
	lastUse map[types.Object]token.Pos,
) *types.Var {
	info := ctx.Info()
	declared, ok := info.Defs[identifier].(*types.Var)
	if !ok || declared.Parent() == nil || declared.Parent() == ctx.Package().Scope() {
		return nil
	}
	_, found := declared.Parent().Parent().LookupParent(identifier.Name, identifier.Pos())
	if found == nil {
		return nil
	}
	shadowed, ok := found.(*types.Var)
	if !ok ||
		shadowed.Parent() == ctx.Package().Scope() ||
		shadowed.Parent() == types.Universe ||
		!types.Identical(declared.Type(), shadowed.Type()) ||
		types.Implements(
			declared.Type(),
			errorInterfaceType().Underlying().(*types.Interface),
		) ||
		lastUse[shadowed] <= identifier.Pos() {
		return nil
	}
	if copied, ok := ast.Unparen(value).(*ast.Ident); ok && info.Uses[copied] == shadowed {
		return nil
	}
	return shadowed
}

func shadowedVariableFinding(
	ctx *TypesContext,
	identifier *ast.Ident,
	shadowed *types.Var,
) (Finding, error) {
	range_, err := ctx.Range(identifier)
	if err != nil {
		return Finding{}, err
	}
	outer, err := ctx.PositionRange(
		shadowed.Pos(),
		shadowed.Pos() + token.Pos(len(shadowed.Name())),
	)
	if err != nil {
		return Finding{}, err
	}
	position, _ := ctx.File().Position(outer.Start)
	return Finding{
		MessageKey: shadowedVariableID,
		Message: fmt.Sprintf(
			"declaration of %q shadows the declaration at line %d",
			identifier.Name,
			position.Line,
		),
		Range: range_,
		Label: "shadows the outer variable",
		Related: []Related{
			{
				Range: outer,
				Message: "the shadowed variable is declared here",
				Label: "shadowed declaration",
			},
		},
		Help: "rename the inner variable, or assign to the outer one instead of declaring a new one",
	}, nil
}

// shadowedVariableLastUses maps every used object of the package to the
// position of its last use, computed once per package rather than once per
// file.
func shadowedVariableLastUses(ctx *TypesContext) map[types.Object]token.Pos {
	build := func() any {
		lastUse := map[types.Object]token.Pos{}
		for identifier, object := range ctx.Info().Uses {
			if identifier.Pos() > lastUse[object] {
				lastUse[object] = identifier.Pos()
			}
		}
		return lastUse
	}
	if syntax := ctx.PackageSyntax(); syntax != nil {
		// The key names the type information, so package variants that share
		// syntax never share each other's objects.
		key := fmt.Sprintf("%s-last-use-%p", shadowedVariableID, ctx.Info())
		return syntax.memoized(key, build).(map[types.Object]token.Pos)
	}
	return build().(map[types.Object]token.Pos)
}
