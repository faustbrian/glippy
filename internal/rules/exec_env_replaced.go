package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type execEnvReplacedRule struct{}

// NewExecEnvReplacedRule constructs the opt-in rule that reports exec.Cmd
// environments built from scratch instead of from the current environment.
func NewExecEnvReplacedRule() Rule {
	return execEnvReplacedRule{}
}

func (execEnvReplacedRule) Metadata() Metadata {
	return Metadata{
		ID: "exec-env-replaced",
		Summary: "detects Cmd.Env set to a slice not built from the current environment",
		Documentation: "A nil Cmd.Env runs the command with the current process's environment, but any other value replaces that environment entirely. Setting Env to a new list such as []string{\"LANG=C\"} drops PATH, HOME, TMPDIR, proxy settings and credentials, so programs the command starts in turn are not found and configuration silently disappears; the failure typically shows up in a container but not on a developer's machine. Building the slice from os.Environ() or Cmd.Environ(), for example with append(os.Environ(), \"LANG=C\"), keeps the inherited variables. This opt-in rule reports Env assignments and exec.Cmd literal Env fields whose value is a non-empty slice literal, or an append onto a slice literal, nil slice or make call. An empty slice literal is accepted as a deliberate empty environment; any other deliberate minimal environment needs a suppression with its reason.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeAssignStmt, NodeCompositeLit},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only a slice literal, or an append onto a slice literal, a nil slice or a make call, written directly as the Env value counts; a slice built in a variable, a helper or another package is not followed.",
			"An append that spreads another slice with ... counts only when the spread slice is itself a literal, a nil slice or a make call, because spreading os.Environ(), Cmd.Environ() or a helper's result may copy the inherited environment.",
			"A literal that copies selected variables, such as \"PATH=\" + os.Getenv(\"PATH\"), is still reported, because it drops every other variable; suppress it with its reason when the minimal environment is deliberate.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Extend the current environment",
				Incorrect: "command := exec.Command(\"make\")\ncommand.Env = []string{\"GOFLAGS=-mod=mod\"}",
				Correct: "command := exec.Command(\"make\")\ncommand.Env = append(os.Environ(), \"GOFLAGS=-mod=mod\")",
			},
		},
	}
}

func (execEnvReplacedRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("exec-env-replaced requires type information")
	}
	info := ctx.Info()
	values := make([]ast.Expr, 0)
	switch node := node.(type) {
	case *ast.AssignStmt:
		if len(node.Lhs) != len(node.Rhs) {
			return nil, nil
		}
		for index, target := range node.Lhs {
			selector, _ := ast.Unparen(target).(*ast.SelectorExpr)
			if selector != nil && execEnvField(info, selector) {
				values = append(values, node.Rhs[index])
			}
		}
	case *ast.CompositeLit:
		if !execCommandType(info.TypeOf(node)) {
			return nil, nil
		}
		for _, element := range node.Elts {
			pair, _ := element.(*ast.KeyValueExpr)
			key, _ := pair.Key.(*ast.Ident)
			if key.Name == "Env" {
				values = append(values, pair.Value)
			}
		}
	default:
		return nil, fmt.Errorf(
			"exec-env-replaced requires an assignment or composite literal",
		)
	}
	findings := make([]Finding, 0)
	for _, value := range values {
		if !execFreshEnvironment(info, value) {
			continue
		}
		range_, err := ctx.Range(value)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "env-replaced",
				Message: "Cmd.Env replaces the whole environment, dropping PATH, HOME and every other inherited variable",
				Range: range_,
				Help: "build the slice with append(os.Environ(), ...) or cmd.Environ(), or suppress with the reason when a minimal environment is deliberate",
			},
		)
	}
	return findings, nil
}

// execEnvField reports whether selector is the Env field of an exec.Cmd.
func execEnvField(info *types.Info, selector *ast.SelectorExpr) bool {
	field, _ := info.ObjectOf(selector.Sel).(*types.Var)
	return field != nil &&
		field.IsField() &&
		field.Name() == "Env" &&
		execCommandType(info.TypeOf(selector.X))
}

// execFreshEnvironment reports whether value is a non-empty environment
// built without the inherited variables: a non-empty slice literal, or an
// append of at least one element onto a slice literal, a nil slice or a
// make call.
func execFreshEnvironment(info *types.Info, value ast.Expr) bool {
	switch value := ast.Unparen(value).(type) {
	case *ast.CompositeLit:
		return len(value.Elts) > 0
	case *ast.CallExpr:
		builtin, _ := info.Uses[execCallIdentifier(value.Fun)].(*types.Builtin)
		if builtin == nil || builtin.Name() != "append" || len(value.Args) < 2 {
			return false
		}
		if value.Ellipsis.IsValid() {
			// append(base, values...) copies values, which may be the
			// inherited environment, so only a spread of a literal counts.
			spread := value.Args[1]
			if !execFreshEnvironment(info, spread) &&
				!execEmptyEnvironment(info, spread) {
				return false
			}
			// The base must not carry the inherited environment, and an
			// empty base with an empty spread leaves a nil slice, which
			// inherits it.
			base := value.Args[0]
			return (execFreshEnvironment(info, base) ||
				execEmptyEnvironment(info, base)) &&
				(execFreshEnvironment(info, spread) ||
					execFreshEnvironment(info, base))
		}
		return execFreshEnvironment(info, value.Args[0]) ||
			execEmptyEnvironment(info, value.Args[0])
	}
	return false
}

// execEmptyEnvironment reports whether value is an empty slice literal, a
// nil slice or a make call.
func execEmptyEnvironment(info *types.Info, value ast.Expr) bool {
	switch value := ast.Unparen(value).(type) {
	case *ast.CompositeLit:
		return len(value.Elts) == 0
	case *ast.CallExpr:
		if builtin, _ := info.Uses[execCallIdentifier(value.Fun)].(*types.Builtin);
			builtin != nil {
			return builtin.Name() == "make"
		}
		// A conversion such as []string(nil).
		return info.Types[value.Fun].IsType() &&
			len(value.Args) == 1 &&
			execEmptyEnvironment(info, value.Args[0])
	case *ast.Ident:
		return info.Types[value].IsNil()
	}
	return false
}

func execCallIdentifier(function ast.Expr) *ast.Ident {
	identifier, _ := ast.Unparen(function).(*ast.Ident)
	return identifier
}
