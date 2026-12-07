package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

const (
	packageLevelCobraCommandID = "package-level-cobra-command"
	viperGlobalInstanceID = "viper-global-instance"
	cobraPackagePath = "github.com/spf13/cobra"
	viperPackagePath = "github.com/spf13/viper"
)

type packageLevelCobraCommandRule struct{}

// NewPackageLevelCobraCommandRule constructs the restriction rule for Cobra
// commands held in package-level variables.
func NewPackageLevelCobraCommandRule() Rule {
	return packageLevelCobraCommandRule{}
}

func (packageLevelCobraCommandRule) Metadata() Metadata {
	return Metadata{
		ID: packageLevelCobraCommandID,
		Summary: "detects Cobra commands held in package-level variables",
		Documentation: "Cobra's generator declares each command as a package-level variable and wires the tree together in init functions. The command then keeps its parsed flags, output writers and arguments between executions, so a test that runs it twice sees the first run's flag values, and tests of the same package cannot run in parallel. go-skills' Cobra and Viper reference asks for commands built by constructor functions that return a fresh *cobra.Command, with flags bound to that command's own variables. This restriction rule reports package-level variables whose type is cobra.Command or *cobra.Command.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeGenDecl},
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Blank package-level variables are not reported.",
			"Commands kept in package-level slices, maps or structs are not reported.",
			"No fix is offered because moving a command into a constructor changes how the tree is wired.",
		},
		Examples: []Example{
			{
				Title: "Build the command in a constructor",
				Incorrect: "var rootCmd = &cobra.Command{Use: \"app\"}",
				Correct: "func NewRootCommand() *cobra.Command {\n\treturn &cobra.Command{Use: \"app\"}\n}",
			},
		},
	}
}

func (packageLevelCobraCommandRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, _ := node.(*ast.GenDecl)
	if declaration == nil || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a declaration and type information",
			packageLevelCobraCommandID,
		)
	}
	if declaration.Tok != token.VAR {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for _, spec := range declaration.Specs {
		for _, name := range spec.(*ast.ValueSpec).Names {
			variable, _ := ctx.Info().Defs[name].(*types.Var)
			if name.Name == "_" ||
				variable == nil ||
				variable.Parent() != ctx.Package().Scope() ||
				!cobraCommandType(variable.Type()) {
				continue
			}
			range_, err := ctx.Range(name)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: packageLevelCobraCommandID,
					Message: fmt.Sprintf(
						"package-level cobra.Command %s is shared by every execution and test; build commands in a constructor function",
						name.Name,
					),
					Range: range_,
					Help: "return a new *cobra.Command from a function and bind its flags to that command's own variables",
				},
			)
		}
	}
	return findings, nil
}

// cobraCommandType reports whether a type is cobra.Command or a pointer to
// it.
func cobraCommandType(type_ types.Type) bool {
	if pointer, ok := types.Unalias(type_).(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == cobraPackagePath &&
		named.Obj().Name() == "Command"
}

type viperGlobalInstanceRule struct{}

// NewViperGlobalInstanceRule constructs the restriction rule for Viper's
// package-level functions that use its global instance.
func NewViperGlobalInstanceRule() Rule {
	return viperGlobalInstanceRule{}
}

func (viperGlobalInstanceRule) Metadata() Metadata {
	return Metadata{
		ID: viperGlobalInstanceID,
		Summary: "detects Viper's package-level functions that use its global instance",
		Documentation: "Viper's top-level functions, such as viper.GetString, viper.Set and viper.BindEnv, act on one global *viper.Viper. Configuration read through it is shared by everything in the process: tests that set values affect each other and cannot run in parallel, and a library that reads it depends on configuration its caller cannot pass in. go-skills' Cobra and Viper reference asks for an instance built with viper.New and passed to the code that needs it. This restriction rule reports references to viper's top-level functions that have a *viper.Viper method of the same name, which delegate to the global instance, to viper.GetViper, which returns it, and to viper.Reset, which replaces it.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeSelectorExpr},
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"viper.New, viper.NewWithOptions and option constructors such as viper.KeyDelimiter have no method twin and are allowed.",
			"Package main is reported too: go-skills asks every command to build its own instance.",
			"A dot import of viper is not reported.",
			"No fix is offered because the instance has to reach the code that reads it.",
		},
		Examples: []Example{
			{
				Title: "Read from an instance",
				Incorrect: "port := viper.GetInt(\"port\")",
				Correct: "config := viper.New()\nport := config.GetInt(\"port\")",
			},
		},
	}
}

func (viperGlobalInstanceRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	selector, _ := node.(*ast.SelectorExpr)
	if selector == nil || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a selector and type information",
			viperGlobalInstanceID,
		)
	}
	function, _ := packageQualifiedObject(ctx.Info(), selector).(*types.Func)
	if !viperGlobalFunction(function) {
		return nil, nil
	}
	range_, err := ctx.Range(selector)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: viperGlobalInstanceID,
			Message: fmt.Sprintf(
				"viper.%s uses Viper's global instance; pass a *viper.Viper built with viper.New",
				function.Name(),
			),
			Range: range_,
			Help: "build an instance with viper.New and pass it to the code that reads the configuration",
		},
	}, nil
}

// viperGlobalFunction reports whether a function is one of viper's
// top-level functions that act on or return the global instance.
func viperGlobalFunction(function *types.Func) bool {
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != viperPackagePath {
		return false
	}
	if function.Name() == "GetViper" || function.Name() == "Reset" {
		return true
	}
	instance, _ := function.Pkg().Scope().Lookup("Viper").(*types.TypeName)
	if instance == nil {
		return false
	}
	method, _, _ := types.LookupFieldOrMethod(
		types.NewPointer(instance.Type()),
		true,
		function.Pkg(),
		function.Name(),
	)
	_, isMethod := method.(*types.Func)
	return isMethod
}
