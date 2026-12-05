package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

type duplicatedSentinelErrorRule struct{}

// NewDuplicatedSentinelErrorRule constructs the rule for errors.New calls
// that recreate a package sentinel error's text.
func NewDuplicatedSentinelErrorRule() Rule {
	return duplicatedSentinelErrorRule{}
}

func (duplicatedSentinelErrorRule) Metadata() Metadata {
	return Metadata{
		ID: "duplicated-sentinel-error",
		Summary: "detects errors.New calls that recreate a package sentinel error",
		Documentation: "A sentinel error such as var ErrNotFound = errors.New(\"not found\") is matched by identity with errors.Is. Calling errors.New(\"not found\") again elsewhere in the package creates a different error with the same text, so callers that check errors.Is(err, ErrNotFound) silently miss it. Return the sentinel itself, or wrap it with fmt.Errorf and %w to add context.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategorySuspicious, CategoryMaintainability},
		KnownLimitations: []string{
			"Only package-level variables initialized directly with errors.New and a constant string count as sentinels, and only errors.New calls with exactly the same constant text in the same package are reported.",
			"Sentinels declared in other packages and errors built with fmt.Errorf are not compared.",
			"Two package-level variables initialized with the same text are both treated as sentinels and not reported.",
			"No fix is offered because returning the sentinel changes the error's identity for every caller.",
		},
		Examples: []Example{
			{
				Title: "Return the declared sentinel",
				Incorrect: "var ErrNotFound = errors.New(\"not found\")\n\nfunc find() error { return errors.New(\"not found\") }",
				Correct: "var ErrNotFound = errors.New(\"not found\")\n\nfunc find() error { return ErrNotFound }",
			},
		},
	}
}

// packageSentinels maps each sentinel text to its variable name and records
// the errors.New calls that declare sentinels.
type packageSentinels struct {
	names map[string]string
	testNames map[string]string
	declarations map[*ast.CallExpr]bool
}

func (duplicatedSentinelErrorRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"duplicated-sentinel-error requires type information and a source file",
		)
	}
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("duplicated-sentinel-error requires a call expression")
	}
	info := ctx.Info()
	text, ok := errorsNewText(info, call)
	if !ok {
		return nil, nil
	}
	sentinels := sentinelsOf(ctx)
	name, found := sentinels.names[text]
	if !found && isTestFilePath(ctx.File().Path()) {
		// Sentinels declared in test files are visible only to tests.
		name, found = sentinels.testNames[text]
	}
	if !found || sentinels.declarations[call] {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "duplicated-sentinel-error",
			Message: fmt.Sprintf(
				"errors.New(%s) recreates sentinel %s, so errors.Is(err, %s) does not match it",
				strconv.Quote(text),
				name,
				name,
			),
			Range: range_,
			Help: fmt.Sprintf(
				"return %s, or wrap it with fmt.Errorf and %%w to add context",
				name,
			),
		},
	}, nil
}

func sentinelsOf(ctx *TypesContext) packageSentinels {
	build := func() any {
		sentinels := packageSentinels{
			names: make(map[string]string),
			testNames: make(map[string]string),
			declarations: make(map[*ast.CallExpr]bool),
		}
		collect := func(file *ast.File) {
			if file == nil {
				return
			}
			names := sentinels.names
			if ctx.fileSet != nil &&
				isTestFilePath(
					ctx.fileSet.PositionFor(file.Package, false).Filename,
				) {
				names = sentinels.testNames
			}
			collectSentinels(ctx.Info(), file, names, sentinels.declarations)
		}
		syntax := ctx.PackageSyntax()
		for index := range syntax.Len() {
			collect(syntax.At(index))
		}
		if syntax.Len() == 0 {
			collect(ctx.Syntax())
		}
		return sentinels
	}
	if ctx.PackageSyntax() != nil {
		return ctx.PackageSyntax().memoized(
			"duplicated-sentinel-error",
			build,
		).(packageSentinels)
	}
	return ctx.memoized("duplicated-sentinel-error", build).(packageSentinels)
}

func collectSentinels(
	info *types.Info,
	file *ast.File,
	names map[string]string,
	declarations map[*ast.CallExpr]bool,
) {
	for _, declaration := range file.Decls {
		general, _ := declaration.(*ast.GenDecl)
		if general == nil || general.Tok != token.VAR {
			continue
		}
		for _, spec := range general.Specs {
			value := spec.(*ast.ValueSpec)
			if len(value.Names) != len(value.Values) {
				continue
			}
			for index, expression := range value.Values {
				call, _ := ast.Unparen(expression).(*ast.CallExpr)
				if call == nil || value.Names[index].Name == "_" {
					continue
				}
				text, ok := errorsNewText(info, call)
				if !ok {
					continue
				}
				declarations[call] = true
				if _, seen := names[text]; !seen {
					names[text] = value.Names[index].Name
				}
			}
		}
	}
}

// errorsNewText returns the constant text of an errors.New call.
func errorsNewText(info *types.Info, call *ast.CallExpr) (string, bool) {
	if len(call.Args) != 1 {
		return "", false
	}
	callee := typeutil.StaticCallee(info, call)
	if callee == nil || !exactPackageFunction(callee, "errors", "New") {
		return "", false
	}
	value := info.Types[call.Args[0]].Value
	if value == nil || value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(value), true
}

func isTestFilePath(path string) bool {
	return strings.HasSuffix(filepath.Base(path), "_test.go")
}
