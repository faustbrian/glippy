package rules

import (
	"fmt"
	"strings"
	"go/ast"
	"go/token"
	"go/types"
)

const (
	channelParameterDirectionID = "channel-parameter-direction"
	declareChannelDirectionFix = "declare-channel-direction"
)

type channelParameterDirectionRule struct{}

// NewChannelParameterDirectionRule constructs the rule for bidirectional
// channel parameters that a function only sends on or only receives from.
func NewChannelParameterDirectionRule() Rule {
	return channelParameterDirectionRule{}
}

func (channelParameterDirectionRule) Metadata() Metadata {
	return Metadata{
		ID: channelParameterDirectionID,
		Summary: "detects bidirectional channel parameters that the function only sends on or only receives from",
		Documentation: "A channel parameter declared chan<- T or <-chan T tells the reader which side of the conversation the function is on, and the compiler then rejects a receive in a producer or a send or close in a consumer. The Google style guide recommends declaring the direction; a bidirectional parameter compiles either way, which is why this is an opt-in restriction rule. It reports a parameter of an unnamed chan T type of a function declaration, not a method, when every use in the body, including in function literals, either sends on it or closes it, or receives from it or ranges over it, apart from len, cap and comparisons with nil, and the function is only ever called by name.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresPackageBuild: true,
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: declareChannelDirectionFix,
				Description: "declare the direction the function uses",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"Methods, function literals, and functions the package uses as values are not reported, because an interface, a function type, or the value's destination may fix their signature; a function used as a value only from another package is still reported.",
			"A parameter that is passed on, assigned, returned, stored, or compared with anything but nil is not reported, even when the receiving code uses it in one direction.",
			"A named channel type is not reported, because its direction belongs to the type.",
			"Test files count only when the load includes the package's test variant, and files the build excludes are never read, so a function used as a value only there is reported; the fix is withheld when the load has no test variant, when a test file beside the package was not type-checked, or when the build excludes any of the package's .go files.",
			"The fix is a suggestion: callers that pass a bidirectional channel keep compiling, but code in other packages that uses the function as a value of a func(chan T) type does not. It is withheld when the parameter shares its type with another name.",
		},
		Examples: []Example{
			{
				Title: "Declare the producer's side",
				Incorrect: "func produce(out chan int) {\n\tout <- 1\n\tclose(out)\n}",
				Correct: "func produce(out chan<- int) {\n\tout <- 1\n\tclose(out)\n}",
			},
		},
	}
}

func (channelParameterDirectionRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf(
			"%s requires package type information",
			channelParameterDirectionID,
		)
	}
	fileSet, info, files := ctx.FileSet(), ctx.Info(), ctx.Files()
	// The in-package test variant also sees the package's test files, which
	// may use a function as a value.
	if variant, found := ctx.TestVariant(); found {
		if variant.IllTyped() || variant.Info() == nil {
			return []PackageFinding{}, nil
		}
		fileSet, info, files = variant.FileSet(), variant.Info(), variant.Files()
	}
	values := channelFunctionValues(fileSet, info, files)
	// A fix is offered only when every test file beside the package was
	// type-checked here, since an unseen one may use the function as a value.
	seen := make(map[string]bool, len(files))
	for _, file := range files {
		seen[file.Source().Path()] = true
	}
	tests := ctx.Tests()
	fixable := tests.Loaded
	for _, path := range tests.Files {
		fixable = fixable && seen[path]
	}
	// A non-test file the build excludes may also use it as a value.
	for _, path := range ctx.Build().IgnoredFiles {
		fixable = fixable && (seen[path] || strings.HasSuffix(path, "_test.go"))
	}
	findings := make([]PackageFinding, 0)
	for _, file := range ctx.Files() {
		if !file.Target() || !ctx.OwnsTarget(file) {
			continue
		}
		for _, declaration := range file.Syntax().Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok ||
				function.Recv != nil ||
				function.Body == nil ||
				values[declarationPositionKey(ctx.FileSet(), function.Name.Pos())] {
				continue
			}
			found, err := channelDirectionFindings(ctx, file, function, fixable)
			if err != nil {
				return nil, err
			}
			for _, finding := range found {
				findings = append(
					findings,
					PackageFinding{File: file, Finding: finding},
				)
			}
		}
	}
	return findings, nil
}

// channelDirectionFindings reports the one-way channel parameters of a
// function declaration.
func channelDirectionFindings(
	ctx *PackageContext,
	file PackageFile,
	declaration *ast.FuncDecl,
	fixable bool,
) ([]Finding, error) {
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, field := range declaration.Type.Params.List {
		channel, ok := field.Type.(*ast.ChanType)
		if !ok || channel.Dir != ast.SEND | ast.RECV {
			continue
		}
		for _, name := range field.Names {
			sends, receives := channelParameterUses(
				info,
				declaration.Body,
				info.Defs[name],
			)
			if sends == receives {
				continue
			}
			direction, edit := "chan<- ", channel.Begin + token.Pos(len("chan"))
			verb := "sent on"
			if receives {
				direction, edit, verb = "<-chan ", channel.Begin, "received from"
			}
			range_, err := file.Range(field)
			if err != nil {
				return nil, err
			}
			element := types.TypeString(
				info.TypeOf(channel.Value),
				types.RelativeTo(ctx.Package()),
			)
			finding := Finding{
				MessageKey: channelParameterDirectionID,
				Message: fmt.Sprintf(
					"parameter %s is only %s, so declare it %s%s",
					name.Name,
					verb,
					direction,
					element,
				),
				Range: range_,
				Help: "declare the channel's direction so the compiler enforces it",
			}
			if fixable && len(field.Names) == 1 {
				insert, err := file.PositionRange(edit, edit)
				if err != nil {
					return nil, err
				}
				finding.Fixes = []Fix{
					{
						Name: declareChannelDirectionFix,
						Safety: FixSuggestion,
						Edits: []Edit{{Range: insert, NewText: "<-"}},
					},
				}
			}
			findings = append(findings, finding)
		}
	}
	return findings, nil
}

// channelParameterUses reports whether the body sends on or closes the
// parameter and whether it receives from it; any other use except len, cap
// and a comparison with nil reports both, so the parameter is left alone.
func channelParameterUses(
	info *types.Info,
	body *ast.BlockStmt,
	object types.Object,
) (sends, receives bool) {
	parameter := func(expression ast.Expr) *ast.Ident {
		identifier, _ := ast.Unparen(expression).(*ast.Ident)
		if identifier == nil || info.Uses[identifier] != object {
			return nil
		}
		return identifier
	}
	classified := make(map[*ast.Ident]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.SendStmt:
				if identifier := parameter(value.Chan); identifier != nil {
					classified[identifier], sends = true, true
				}
			case *ast.UnaryExpr:
				if identifier := parameter(value.X);
					identifier != nil && value.Op == token.ARROW {
					classified[identifier], receives = true, true
				}
			case *ast.RangeStmt:
				if identifier := parameter(value.X); identifier != nil {
					classified[identifier], receives = true, true
				}
			case *ast.CallExpr:
				function, _ := ast.Unparen(value.Fun).(*ast.Ident)
				builtin, _ := info.Uses[function].(*types.Builtin)
				if builtin == nil || len(value.Args) != 1 {
					return true
				}
				if identifier := parameter(value.Args[0]); identifier != nil {
					switch builtin.Name() {
					case "close":
						classified[identifier], sends = true, true
					case "len", "cap":
						classified[identifier] = true
					}
				}
			case *ast.BinaryExpr:
				if value.Op != token.EQL && value.Op != token.NEQ {
					return true
				}
				if identifier := parameter(value.X);
					identifier != nil && info.Types[value.Y].IsNil() {
					classified[identifier] = true
				}
				if identifier := parameter(value.Y);
					identifier != nil && info.Types[value.X].IsNil() {
					classified[identifier] = true
				}
			}
			return true
		},
	)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident);
				ok && info.Uses[identifier] == object && !classified[identifier] {
				sends, receives = true, true
			}
			return true
		},
	)
	return sends, receives
}

// channelFunctionValues returns the declaration positions of the package's
// functions that some code uses other than by calling them, such as
// assigning or passing them.
func channelFunctionValues(
	fileSet *token.FileSet,
	info *types.Info,
	files []PackageFile,
) map[string]bool {
	values := make(map[string]bool)
	for _, file := range files {
		called := make(map[*ast.Ident]bool)
		ast.Inspect(
			file.Syntax(),
			func(node ast.Node) bool {
				if call, ok := node.(*ast.CallExpr); ok {
					function := ast.Unparen(call.Fun)
					switch index := function.(type) {
					case *ast.IndexExpr:
						function = ast.Unparen(index.X)
					case *ast.IndexListExpr:
						function = ast.Unparen(index.X)
					}
					if identifier, ok := function.(*ast.Ident); ok {
						called[identifier] = true
					}
				}
				return true
			},
		)
		ast.Inspect(
			file.Syntax(),
			func(node ast.Node) bool {
				identifier, ok := node.(*ast.Ident)
				if !ok || called[identifier] {
					return true
				}
				if function, ok := info.Uses[identifier].(*types.Func); ok {
					values[declarationPositionKey(
						fileSet,
						function.Origin().Pos(),
					)] = true
				}
				return true
			},
		)
	}
	return values
}

// declarationPositionKey names a declaration by file and offset, which the
// package and its test variant, with different objects, agree on.
func declarationPositionKey(fileSet *token.FileSet, position token.Pos) string {
	resolved := fileSet.PositionFor(position, false)
	return fmt.Sprintf("%s:%d", resolved.Filename, resolved.Offset)
}
