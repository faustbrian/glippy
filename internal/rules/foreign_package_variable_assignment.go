package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"regexp"
	"strings"
)

type foreignPackageVariableAssignmentRule struct{}

// defaultForeignVariablePattern matches sentinel errors and io.EOF, the
// default of the reassign linter.
const defaultForeignVariablePattern = `^(Err.*|EOF)$`

// NewForeignPackageVariableAssignmentRule constructs the rule for
// assignments to another package's sentinel variables.
func NewForeignPackageVariableAssignmentRule() Rule {
	return foreignPackageVariableAssignmentRule{}
}

func (foreignPackageVariableAssignmentRule) Metadata() Metadata {
	pattern := StringOption(defaultForeignVariablePattern)
	return Metadata{
		ID: "foreign-package-variable-assignment",
		Summary: "detects assignments to another package's sentinel variables, such as io.EOF = nil",
		Documentation: "A package-level variable such as io.EOF or a sentinel error is shared by every package in the program. Assigning to it from another package changes what every caller compares against: errors.Is(err, io.EOF) stops matching the error io.Reader implementations return, and a sentinel set to nil makes failures look like success. This rule reports an assignment whose target is another package's variable, reached through its package name or a dot import, when the variable's name or its package-qualified name matches pattern. The default pattern, ^(Err.*|EOF)$, is the reassign linter's default; while pattern is the default pattern text, only variables whose type implements error are reported, so logger settings such as an ErrorFieldName string are left alone. Any other pattern applies to variables of any type.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeAssignStmt},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		Options: []OptionMetadata{
			{
				Name: "pattern",
				Summary: "regular expression matched against the variable's name and against its import path and name joined with a dot, such as net/http.DefaultClient",
				Kind: OptionString,
				Default: &pattern,
			},
		},
		KnownLimitations: []string{
			"Only plain and compound assignments are checked; ++ and --, taking the variable's address, and writes to its fields or elements, such as pkg.Config.Timeout = 0, are not reported.",
			"A variable reached through a local alias or a pointer is not followed.",
			"A variable reached through a dot import is matched by its name and by its import path and name, as through its package name; the reassign linter matches only the name there.",
			"Test files are not checked: a test may replace another package's sentinel on purpose to exercise a documented replacement contract and restore it afterwards. The reassign linter checks them.",
		},
		Examples: []Example{
			{
				Title: "Wrap the sentinel instead of replacing it",
				Incorrect: "io.EOF = errors.New(\"stream ended\")",
				Correct: "var errStreamEnded = fmt.Errorf(\"stream ended: %w\", io.EOF)",
			},
		},
	}
}

func (foreignPackageVariableAssignmentRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	assignment, ok := node.(*ast.AssignStmt)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.Package() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"foreign-package-variable-assignment requires an assignment and type information",
		)
	}
	// A test may replace a sentinel deliberately to exercise a documented
	// replacement contract, restoring it afterwards.
	if assignment.Tok == token.DEFINE ||
		strings.HasSuffix(filepath.Base(ctx.File().Path()), "_test.go") {
		return nil, nil
	}
	pattern, errorsOnly, err := foreignVariablePattern(ctx)
	if err != nil {
		return nil, err
	}
	findings := make([]Finding, 0)
	for _, target := range assignment.Lhs {
		variable, qualifier, found := foreignPackageVariable(ctx, target)
		if !found ||
			!pattern.MatchString(variable.Name()) &&
				!pattern.MatchString(
					variable.Pkg().Path() + "." + variable.Name(),
				) {
			continue
		}
		// The default pattern targets sentinel errors; a name such as
		// ErrorFieldName on a logger's string setting is configuration.
		if errorsOnly && !types.Implements(variable.Type(), foreignErrorInterface) {
			continue
		}
		range_, err := ctx.Range(target)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "foreign-package-variable-assignment",
				Message: fmt.Sprintf(
					"assignment to %s%s changes it for every package that uses %s",
					qualifier,
					variable.Name(),
					variable.Pkg().Path(),
				),
				Range: range_,
				Help: "declare a variable in this package, wrapping the original with %w where callers must still match it",
			},
		)
	}
	return findings, nil
}

// foreignErrorInterface is the predeclared error interface.
var foreignErrorInterface = types.Universe.Lookup("error").Type().Underlying().(*types.Interface)

// foreignVariablePattern compiles the configured pattern once per context
// and reports whether it is the default pattern text, which only applies to
// variables whose type implements error. The engine fills in the declared
// default, so an unset option and the default text cannot be told apart.
func foreignVariablePattern(ctx *TypesContext) (*regexp.Regexp, bool, error) {
	type compiled struct {
		pattern *regexp.Regexp
		errorsOnly bool
		err error
	}
	result := ctx.memoized(
		"foreign-package-variable-assignment/pattern",
		func() any {
			text, found := ctx.StringOption("pattern")
			if !found {
				text = defaultForeignVariablePattern
			}
			pattern, err := regexp.Compile(text)
			if err != nil {
				err = fmt.Errorf(
					"foreign-package-variable-assignment pattern %q: %w",
					text,
					err,
				)
			}
			return compiled{
				pattern: pattern,
				errorsOnly: text == defaultForeignVariablePattern,
				err: err,
			}
		},
	).(compiled)
	return result.pattern, result.errorsOnly, result.err
}

// foreignPackageVariable returns the package-level variable of another
// package that target names directly, with the qualifier written before it.
func foreignPackageVariable(ctx *TypesContext, target ast.Expr) (*types.Var, string, bool) {
	var name *ast.Ident
	qualifier := ""
	switch expression := ast.Unparen(target).(type) {
	case *ast.Ident:
		name = expression
	case *ast.SelectorExpr:
		packageName, ok := ast.Unparen(expression.X).(*ast.Ident)
		if !ok {
			return nil, "", false
		}
		imported, ok := ctx.Info().Uses[packageName].(*types.PkgName)
		if !ok {
			return nil, "", false
		}
		name = expression.Sel
		qualifier = imported.Name() + "."
	default:
		return nil, "", false
	}
	variable, ok := ctx.Info().Uses[name].(*types.Var)
	if !ok ||
		variable.Pkg() == nil ||
		variable.Pkg() == ctx.Package() ||
		variable.Parent() != variable.Pkg().Scope() {
		return nil, "", false
	}
	return variable, qualifier, true
}
