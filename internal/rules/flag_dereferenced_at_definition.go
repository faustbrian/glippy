package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

const flagDereferencedAtDefinitionID = "flag-dereferenced-at-definition"

// flagValueDefinitions maps each flag definition function that returns a
// pointer to the Var form that binds the flag to an existing variable.
var flagValueDefinitions = map[string]string{
	"Bool": "BoolVar",
	"Duration": "DurationVar",
	"Float64": "Float64Var",
	"Int": "IntVar",
	"Int64": "Int64Var",
	"String": "StringVar",
	"Uint": "UintVar",
	"Uint64": "Uint64Var",
}

type flagDereferencedAtDefinitionRule struct{}

// NewFlagDereferencedAtDefinitionRule constructs the rule for flag values
// dereferenced in the expression that defines them.
func NewFlagDereferencedAtDefinitionRule() Rule {
	return flagDereferencedAtDefinitionRule{}
}

func (flagDereferencedAtDefinitionRule) Metadata() Metadata {
	return Metadata{
		ID: flagDereferencedAtDefinitionID,
		Summary: "detects flag values dereferenced where the flag is defined",
		Documentation: "flag.Bool, flag.String and the other value constructors define a flag and return a pointer that flag.Parse fills in later. Dereferencing that pointer in the defining expression, as in name := *flag.String(\"name\", \"x\", \"\"), reads the value before any command line is parsed, so the program always sees the default and the flag the user passes has no effect. Keep the pointer and dereference it after Parse, or bind the flag to a variable with the Var form such as flag.StringVar. This is gocritic's flagDeref.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeStarExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only the eight constructors gocritic checks are reported, called as package functions of flag or as methods of *flag.FlagSet; flag.Func, flag.TextVar and the Var forms return no pointer.",
			"A pointer stored first and dereferenced before Parse in a later statement is not reported.",
			"No fix is offered, because moving the dereference after Parse changes where the value is read.",
		},
		Examples: []Example{
			{
				Title: "Read the flag after parsing",
				Incorrect: "verbose := *flag.Bool(\"v\", false, \"verbose output\")\nflag.Parse()",
				Correct: "verbose := flag.Bool(\"v\", false, \"verbose output\")\nflag.Parse()\nif *verbose {\n\tenableTracing()\n}",
			},
		},
	}
}

func (flagDereferencedAtDefinitionRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	star, ok := node.(*ast.StarExpr)
	if !ok {
		return nil, fmt.Errorf(
			"%s requires a star expression",
			flagDereferencedAtDefinitionID,
		)
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires type information",
			flagDereferencedAtDefinitionID,
		)
	}
	call, isCall := ast.Unparen(star.X).(*ast.CallExpr)
	if !isCall {
		return nil, nil
	}
	name, found := flagValueDefinition(ctx.Info(), call)
	if !found {
		return nil, nil
	}
	range_, err := ctx.Range(star)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: flagDereferencedAtDefinitionID,
			Message: fmt.Sprintf(
				"dereferencing flag.%s where it is defined reads the default before flags are parsed",
				name,
			),
			Range: range_,
			Help: fmt.Sprintf(
				"keep the pointer and dereference it after Parse, or use flag.%s",
				flagValueDefinitions[name],
			),
		},
	}, nil
}

// flagValueDefinition returns the constructor name when call is one of the
// flag value constructors, as a package function or a *flag.FlagSet method.
func flagValueDefinition(info *types.Info, call *ast.CallExpr) (string, bool) {
	function := staticCalleeFunc(info, call)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != "flag" {
		return "", false
	}
	// Among package flag's functions and methods, only the package
	// functions and the *flag.FlagSet methods with these names return a
	// pointer, so a dereferenced call of one is always a constructor.
	_, known := flagValueDefinitions[function.Name()]
	return function.Name(), known
}
