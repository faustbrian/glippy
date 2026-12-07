package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
)

const valueSignalChannelID = "value-signal-channel"

type valueSignalChannelRule struct{}

// NewValueSignalChannelRule constructs the rule for channels whose values
// carry no information because every send is a constant and every receive
// discards the value.
func NewValueSignalChannelRule() Rule {
	return valueSignalChannelRule{}
}

func (valueSignalChannelRule) Metadata() Metadata {
	return Metadata{
		ID: valueSignalChannelID,
		Summary: "detects bool or integer channels used only to signal, which should be chan struct{}",
		Documentation: "A channel whose sends are all constants such as true or 1, and whose receives all discard the value, carries no data: it only signals. Dave Cheney and 100 Go Mistakes recommend chan struct{} for that, because the empty struct takes no space and says to the reader that only the event matters, and close lets one signal reach every receiver. The rule reports a local channel variable made with make, or an unexported struct field, of a bidirectional channel type whose element is a boolean or integer type, when every use in the package is a send of a constant, a receive whose value is discarded, a range without a key, close, len, cap, an assignment of a make call, or a struct literal element, keyed or not, that is a make call, and there is at least one receive and at least one send or close. A channel whose values may matter to a later reader is correct code, which is why this is a restriction rule.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"Parameters, results, package variables and exported fields are not reported, because code outside the function or package may use their values.",
			"Any other use, such as passing the channel to a function, returning it or storing it, means its values may be read elsewhere and suppresses the report.",
			"No fix is offered because changing the element type changes every send and receive and, for a field, the struct's layout.",
		},
		Examples: []Example{
			{
				Title: "Signal with an empty struct",
				Incorrect: "done := make(chan bool)\ngo func() {\n\twork()\n\tdone <- true\n}()\n<-done",
				Correct: "done := make(chan struct{})\ngo func() {\n\tdefer close(done)\n\twork()\n}()\n<-done",
			},
		},
	}
}

type signalChannelUse struct {
	identifier *ast.Ident
	sends int
	receives int
	other bool
}

func (valueSignalChannelRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a file and type information",
			valueSignalChannelID,
		)
	}
	uses := signalChannelUses(ctx)
	findings := make([]Finding, 0)
	for variable, use := range uses {
		if use.identifier.Pos() < file.Pos() ||
			use.identifier.Pos() >= file.End() ||
			use.other ||
			use.sends == 0 ||
			use.receives == 0 {
			continue
		}
		range_, err := ctx.Range(use.identifier)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: valueSignalChannelID,
				Message: fmt.Sprintf(
					"%s carries only constant %s values that every receive discards, so it is a signal",
					variable.Name(),
					types.TypeString(
						variable.Type(),
						types.RelativeTo(ctx.Package()),
					),
				),
				Range: range_,
				Help: "make it a chan struct{} and close it or send struct{}{}",
			},
		)
	}
	sort.Slice(
		findings,
		func(left, right int) bool {
			return findings[left].Range.Start < findings[right].Range.Start
		},
	)
	return findings, nil
}

func signalChannelUses(ctx *TypesContext) map[*types.Var]*signalChannelUse {
	build := func() any {
		files := make([]*ast.File, 0)
		syntax := ctx.PackageSyntax()
		for index := range syntax.Len() {
			files = append(files, syntax.At(index))
		}
		if len(files) == 0 {
			files = append(files, ctx.Syntax())
		}
		return buildSignalChannelUses(ctx.Info(), files)
	}
	if ctx.PackageSyntax() != nil {
		return ctx.PackageSyntax().memoized(
			valueSignalChannelID,
			build,
		).(map[*types.Var]*signalChannelUse)
	}
	return ctx.memoized(valueSignalChannelID, build).(map[*types.Var]*signalChannelUse)
}

func buildSignalChannelUses(info *types.Info, files []*ast.File) map[*types.Var]*signalChannelUse {
	uses := make(map[*types.Var]*signalChannelUse)
	candidate := func(identifier *ast.Ident, value ast.Expr) {
		variable, ok := info.Defs[identifier].(*types.Var)
		if ok &&
			signalChannelType(variable.Type()) &&
			(value == nil || makeCall(info, value)) {
			uses[variable] = &signalChannelUse{identifier: identifier}
		}
	}
	for _, file := range files {
		ast.Inspect(
			file,
			func(current ast.Node) bool {
				switch current := current.(type) {
				case *ast.FuncDecl:
					if current.Body != nil {
						collectLocalChannels(current.Body, candidate)
					}
					return false
				case *ast.StructType:
					for _, field := range current.Fields.List {
						for _, name := range field.Names {
							if !name.IsExported() {
								candidate(name, nil)
							}
						}
					}
				}
				return true
			},
		)
	}
	for _, file := range files {
		ast.Inspect(
			file,
			func(current ast.Node) bool {
				if literal, ok := current.(*ast.CompositeLit); ok {
					markUnkeyedSignalFields(info, uses, literal)
				}
				return true
			},
		)
		inspectWithStack(
			file,
			func(current ast.Node, stack []ast.Node) {
				identifier, ok := current.(*ast.Ident)
				if !ok {
					return
				}
				variable, _ := info.Uses[identifier].(*types.Var)
				use := uses[variable]
				if use == nil {
					return
				}
				classifySignalChannelUse(info, use, identifier, stack)
			},
		)
	}
	return uses
}

// markUnkeyedSignalFields marks a tracked field as used otherwise when an
// unkeyed struct literal sets it to anything but a make call.
func markUnkeyedSignalFields(
	info *types.Info,
	uses map[*types.Var]*signalChannelUse,
	literal *ast.CompositeLit,
) {
	structure, ok := dereference(info.TypeOf(literal)).Underlying().(*types.Struct)
	if !ok || len(literal.Elts) == 0 {
		return
	}
	if _, keyed := literal.Elts[0].(*ast.KeyValueExpr); keyed {
		return
	}
	for index, element := range literal.Elts {
		if use := uses[structure.Field(index)]; use != nil && !makeCall(info, element) {
			use.other = true
		}
	}
}

// collectLocalChannels offers every variable a function body declares with
// := or var, with its initial value, including those of nested literals.
func collectLocalChannels(body *ast.BlockStmt, candidate func(*ast.Ident, ast.Expr)) {
	ast.Inspect(
		body,
		func(current ast.Node) bool {
			switch current := current.(type) {
			case *ast.AssignStmt:
				if current.Tok == token.DEFINE &&
					len(current.Lhs) == len(current.Rhs) {
					for index, left := range current.Lhs {
						if identifier, ok := left.(*ast.Ident); ok {
							candidate(identifier, current.Rhs[index])
						}
					}
				}
			case *ast.ValueSpec:
				for index, name := range current.Names {
					var value ast.Expr
					if index < len(current.Values) {
						value = current.Values[index]
					} else if len(current.Values) > 0 {
						continue
					}
					candidate(name, value)
				}
			}
			return true
		},
	)
}

func signalChannelType(typ types.Type) bool {
	channel, ok := typ.Underlying().(*types.Chan)
	if !ok || channel.Dir() != types.SendRecv {
		return false
	}
	basic, ok := channel.Elem().Underlying().(*types.Basic)
	return ok && basic.Info() & (types.IsBoolean | types.IsInteger) != 0
}

func makeCall(info *types.Info, expression ast.Expr) bool {
	call, ok := ast.Unparen(expression).(*ast.CallExpr)
	return ok && builtinName(info, call) == "make"
}

// classifySignalChannelUse counts one use of a tracked channel as a constant
// send, a discarding receive, or another use.
func classifySignalChannelUse(
	info *types.Info,
	use *signalChannelUse,
	identifier *ast.Ident,
	stack []ast.Node,
) {
	var expression ast.Node = identifier
	depth := len(stack) - 1
	if selector, ok := stack[depth].(*ast.SelectorExpr); ok && selector.Sel == identifier {
		expression = selector
		depth--
	}
	parent := stack[depth]
	switch parent := parent.(type) {
	case *ast.SendStmt:
		if parent.Chan == expression && info.Types[parent.Value].Value != nil {
			use.sends++
			return
		}
	case *ast.UnaryExpr:
		if _, discarded := stack[depth - 1].(*ast.ExprStmt);
			discarded && parent.Op == token.ARROW {
			use.receives++
			return
		}
	case *ast.RangeStmt:
		if parent.X == expression && parent.Key == nil {
			use.receives++
			return
		}
	case *ast.CallExpr:
		switch builtinName(info, parent) {
		case "close":
			use.sends++
			return
		case "len", "cap":
			return
		}
	case *ast.AssignStmt:
		for index, left := range parent.Lhs {
			if left == expression &&
				len(parent.Rhs) == len(parent.Lhs) &&
				makeCall(info, parent.Rhs[index]) {
				return
			}
		}
	case *ast.KeyValueExpr:
		if parent.Key == expression && makeCall(info, parent.Value) {
			return
		}
	}
	use.other = true
}
