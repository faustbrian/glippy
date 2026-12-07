package rules

import (
	"fmt"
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
		Documentation: "A channel parameter declared chan<- T or <-chan T tells the reader which side of the conversation the function is on, and the compiler then rejects a receive in a producer or a send or close in a consumer. Effective Go, the Google style guide and 100 Go Mistakes recommend declaring the direction; a bidirectional parameter compiles either way, which is why this is an opt-in restriction rule. It reports a parameter of an unnamed chan T type of a function declaration, not a method, when every use in the body, including in function literals, either sends on it or closes it, or receives from it or ranges over it, apart from len, cap and comparisons with nil, and the function is only ever called by name.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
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

func (channelParameterDirectionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			channelParameterDirectionID,
		)
	}
	info := ctx.Info()
	if declaration.Recv != nil || declaration.Body == nil {
		return nil, nil
	}
	if channelFunctionValues(ctx.PackageSyntax(), info)[info.Defs[declaration.Name]] {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for _, field := range declaration.Type.Params.List {
		channel, ok := field.Type.(*ast.ChanType)
		if !ok || channel.Dir != ast.SEND | ast.RECV {
			continue
		}
		for _, name := range field.Names {
			object := info.Defs[name]
			if object == nil {
				continue
			}
			sends, receives := channelParameterUses(info, declaration.Body, object)
			if sends == receives {
				continue
			}
			direction, edit := "chan<- ", channel.Begin + token.Pos(len("chan"))
			verb := "sent on"
			if receives {
				direction, edit, verb = "<-chan ", channel.Begin, "received from"
			}
			range_, err := ctx.Range(field)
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
			if len(field.Names) == 1 {
				insert, err := ctx.PositionRange(edit, edit)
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

// channelFunctionValues returns the package's functions that some code uses
// other than by calling them, such as assigning or passing them.
func channelFunctionValues(syntax *PackageSyntax, info *types.Info) map[types.Object]bool {
	build := func() any {
		values := make(map[types.Object]bool)
		for index := range syntax.Len() {
			called := make(map[*ast.Ident]bool)
			ast.Inspect(
				syntax.At(index),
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
				syntax.At(index),
				func(node ast.Node) bool {
					identifier, ok := node.(*ast.Ident)
					if !ok || called[identifier] {
						return true
					}
					if function, ok := info.Uses[identifier].(*types.Func); ok {
						values[function.Origin()] = true
					}
					return true
				},
			)
		}
		return values
	}
	return syntax.memoized(
		channelParameterDirectionID + "/values",
		build,
	).(map[types.Object]bool)
}
