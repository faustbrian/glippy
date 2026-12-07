package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

const flagOutsideMainID = "flag-outside-main"

type flagOutsideMainRule struct{}

// NewFlagOutsideMainRule constructs the restriction rule for uses of the
// process-wide flag set outside package main.
func NewFlagOutsideMainRule() Rule {
	return flagOutsideMainRule{}
}

func (flagOutsideMainRule) Metadata() Metadata {
	return Metadata{
		ID: flagOutsideMainID,
		Summary: "detects the process-wide flag set used outside package main",
		Documentation: "The flag package's top-level functions define and parse flags on flag.CommandLine, which belongs to the whole program. A library that defines a flag there adds an option to every binary that imports it, can collide with the program's own flag of the same name, which panics at start-up, and reads configuration its caller cannot pass explicitly. The Google Go Style Guide and Peter Bourgon keep flags in package main and pass the values to libraries as parameters or options. This restriction rule reports references to flag's top-level functions, flag.CommandLine and flag.Usage in non-test files of packages other than main. flag.NewFlagSet, which builds a separate set, and flag.UnquoteUsage are allowed.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeSelectorExpr},
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Test files are allowed, because go test passes its own flags through flag.CommandLine and test-only flags such as -update are the common way to steer golden files.",
			"A dot import of flag is not reported.",
			"No fix is offered because moving a flag to package main changes the library's API.",
		},
		Examples: []Example{
			{
				Title: "Take the value as a parameter",
				Incorrect: "package server\n\nvar addr = flag.String(\"addr\", \":8080\", \"listen address\")",
				Correct: "package server\n\nfunc New(addr string) *Server",
			},
		},
	}
}

func (flagOutsideMainRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	selector, _ := node.(*ast.SelectorExpr)
	if selector == nil || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a selector and type information",
			flagOutsideMainID,
		)
	}
	if !libraryFile(ctx) || !processFlagObject(packageQualifiedObject(ctx.Info(), selector)) {
		return nil, nil
	}
	range_, err := ctx.Range(selector)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: flagOutsideMainID,
			Message: fmt.Sprintf(
				"flag.%s uses the process-wide flag set from package %s; only package main should define and parse command-line flags",
				selector.Sel.Name,
				ctx.Package().Name(),
			),
			Range: range_,
			Help: "define the flag in package main and pass its value in, or use a flag.NewFlagSet the caller owns",
		},
	}, nil
}

// processFlagObject reports whether an object is one of flag's top-level
// functions or variables that act on flag.CommandLine.
func processFlagObject(object types.Object) bool {
	if object == nil || object.Pkg() == nil || object.Pkg().Path() != "flag" {
		return false
	}
	switch object := object.(type) {
	case *types.Func:
		return object.Name() != "NewFlagSet" && object.Name() != "UnquoteUsage"
	case *types.Var:
		return object.Name() == "CommandLine" || object.Name() == "Usage"
	default:
		return false
	}
}
