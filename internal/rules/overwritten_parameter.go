package rules

import (
	"fmt"
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

type overwrittenParameterRule struct{}

// NewOverwrittenParameterRule constructs the rule for parameters whose
// incoming argument is overwritten before it is read.
func NewOverwrittenParameterRule() Rule {
	return overwrittenParameterRule{}
}

func (overwrittenParameterRule) Metadata() Metadata {
	return Metadata{
		ID: "overwritten-parameter",
		Summary: "detects parameters overwritten before their argument is used",
		Documentation: "A parameter that is assigned a new value before the incoming argument is ever read discards whatever the caller passed. Either the assignment was meant for another variable, or the parameter is not needed and callers are passing a value that has no effect. The rule uses SSA, so a read on any path, including through a closure or a later branch join, keeps the argument alive. This is the Glippy counterpart of Staticcheck's SA4009.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSSA,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only named parameters of functions and function literals with a body are checked; receivers and results are not.",
			"A parameter whose address is taken or that a closure captures is treated as used, because SSA keeps it in memory.",
			"The related location is the first assignment to the parameter in source order, which may be on a different path from the one that discards the argument.",
			"No fix is offered because the assignment may target the wrong variable or the parameter may be unnecessary.",
		},
		Examples: []Example{
			{
				Title: "Read the argument before replacing it",
				Incorrect: "func scale(value int) int {\n\tvalue = 10\n\treturn value * 2\n}",
				Correct: "func scale(value int) int {\n\treturn value * 2\n}",
			},
		},
	}
}

// RequiresSSADebug builds the debug form Staticcheck analyzes, in which a
// discarded evaluation such as _ = value is a use, whether or not another
// selected rule also asks for debug mappings.
func (overwrittenParameterRule) RequiresSSADebug() {}

func (overwrittenParameterRule) RunSSA(ctx *SSAContext) ([]Finding, error) {
	// The parameters of a range-over-func yield function are synthetic; the
	// loop's key and value are variables of the enclosing function.
	if _, yield := ctx.Syntax().(*ast.RangeStmt); yield {
		return nil, nil
	}
	parameters, body := functionParametersAndBody(ctx.Syntax())
	if ctx.Function() == nil || ctx.Info() == nil || body == nil {
		return nil, fmt.Errorf(
			"overwritten-parameter requires a complete SSA function context",
		)
	}
	info := ctx.Info()
	ssaParameters := make(map[types.Object]*ssa.Parameter, len(ctx.Function().Params))
	for _, parameter := range ctx.Function().Params {
		ssaParameters[parameter.Object()] = parameter
	}
	findings := make([]Finding, 0)
	for _, field := range parameters.List {
		for _, name := range field.Names {
			object, _ := info.Defs[name].(*types.Var)
			if object == nil || name.Name == "_" {
				continue
			}
			parameter := ssaParameters[object]
			if parameter == nil || len(*parameter.Referrers()) != 0 {
				continue
			}
			assignment := firstParameterAssignment(info, body, object)
			if assignment == nil {
				continue
			}
			nameRange, err := ctx.Range(name)
			if err != nil {
				return nil, err
			}
			assignmentRange, err := ctx.Range(assignment)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "overwritten-parameter",
					Message: fmt.Sprintf(
						"argument %s is overwritten before its first use",
						name.Name,
					),
					Range: nameRange,
					Related: []Related{
						{
							Range: assignmentRange,
							Message: fmt.Sprintf(
								"assignment to %s",
								name.Name,
							),
						},
					},
					Help: "read the argument before replacing it, or remove the parameter",
				},
			)
		}
	}
	return findings, nil
}

// functionParametersAndBody returns the parameter list and body of a function
// declaration or literal with a body, and nil for any other node.
func functionParametersAndBody(node ast.Node) (*ast.FieldList, *ast.BlockStmt) {
	switch function := node.(type) {
	case *ast.FuncDecl:
		return function.Type.Params, function.Body
	case *ast.FuncLit:
		return function.Type.Params, function.Body
	}
	return nil, nil
}

func firstParameterAssignment(
	info *types.Info,
	body *ast.BlockStmt,
	object *types.Var,
) *ast.AssignStmt {
	var found *ast.AssignStmt
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if found != nil {
				return false
			}
			assignment, ok := node.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for _, left := range assignment.Lhs {
				identifier, ok := left.(*ast.Ident)
				if ok && info.ObjectOf(identifier) == object {
					found = assignment
					return false
				}
			}
			return true
		},
	)
	return found
}
