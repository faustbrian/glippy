package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/cfg"
)

const staleElementPointerID = "stale-element-pointer"

type staleElementPointerRule struct{}

// NewStaleElementPointerRule constructs the rule for element pointers used
// after an append that may have moved the slice to a new array.
func NewStaleElementPointerRule() Rule {
	return staleElementPointerRule{}
}

func (staleElementPointerRule) Metadata() Metadata {
	return Metadata{
		ID: staleElementPointerID,
		Summary: "detects pointers to slice elements used after an append to that slice",
		Documentation: "p := &s[i] points into the array behind s. When s = append(s, v) runs out of capacity it copies the elements to a new, larger array and s refers to that array from then on, while p still points into the old one: writes through p no longer reach s and reads miss later updates. Whether the append reallocates depends on the capacity at run time, so the code works until a slice grows past it. The rule follows the control-flow graph from a local variable assigned the address of an element of a local slice variable, or of a field reached from the element without a pointer indirection, through an append that assigns back to the same slice variable, and reports the first use of the pointer on a path after that append, unless the pointer or the slice is assigned in between.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a slice held in a local variable or parameter and a pointer held in a local variable are tracked; slices in fields, pointers stored in other values, and pointers passed to functions before the append are not.",
			"Only an assignment s = append(s, ...) to the same variable counts as the append; append(s[:n], ...) and appends inside called functions do not.",
			"A slice whose capacity provably covers the append is still reported, because the rule does not track capacity; reserve the capacity and take the pointer after the append, or keep an index instead of a pointer.",
			"A use reached only around a loop back edge after the append counts, but a pointer assigned inside a closure is not seen.",
			"No fix is offered: an index or a fresh address after the append both change the code's structure.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Take the address after the append",
				Incorrect: "last := &items[len(items)-1]\nitems = append(items, next)\nlast.count++",
				Correct: "items = append(items, next)\nlast := &items[len(items)-2]\nlast.count++",
			},
		},
	}
}

type elementPointer struct {
	pointer *types.Var
	slice *types.Var
	address ast.Node
	block *cfg.Block
	index int
}

type stalePointerUse struct {
	use *ast.Ident
	append_ ast.Node
}

func (staleElementPointerRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Graph() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a complete control-flow context",
			staleElementPointerID,
		)
	}
	info := ctx.Info()
	var findings []Finding
	for _, block := range ctx.Graph().Blocks {
		if !block.Live {
			continue
		}
		for index, node := range block.Nodes {
			for _, definition := range elementPointerDefinitions(info, node) {
				definition.block, definition.index = block, index
				stale := firstStalePointerUse(info, definition)
				if stale == nil {
					continue
				}
				finding, err := staleElementPointerFinding(ctx, definition, stale)
				if err != nil {
					return nil, err
				}
				findings = append(findings, finding)
			}
		}
	}
	return findings, nil
}

func staleElementPointerFinding(
	ctx *ControlFlowContext,
	definition elementPointer,
	stale *stalePointerUse,
) (Finding, error) {
	useRange, err := ctx.Range(stale.use)
	if err != nil {
		return Finding{}, err
	}
	addressRange, err := ctx.Range(definition.address)
	if err != nil {
		return Finding{}, err
	}
	appendRange, err := ctx.Range(stale.append_)
	if err != nil {
		return Finding{}, err
	}
	pointer, slice := definition.pointer.Name(), definition.slice.Name()
	return Finding{
		MessageKey: staleElementPointerID,
		Message: fmt.Sprintf(
			"%s points into the array %s had before the append, which may have moved %s to a new array",
			pointer,
			slice,
			slice,
		),
		Range: useRange,
		Related: []Related{
			{
				Range: addressRange,
				Message: "element address taken here",
				Label: "element address taken here",
			},
			{
				Range: appendRange,
				Message: fmt.Sprintf("append may reallocate %s here", slice),
				Label: fmt.Sprintf("append may reallocate %s here", slice),
			},
		},
		Help: fmt.Sprintf(
			"take the address after the append, or keep an index into %s",
			slice,
		),
	}, nil
}

// elementPointerDefinitions returns the local pointers a statement assigns
// the address of an element of a local slice variable.
func elementPointerDefinitions(info *types.Info, node ast.Node) []elementPointer {
	var names []*ast.Ident
	var values []ast.Expr
	switch typed := node.(type) {
	case *ast.AssignStmt:
		if typed.Tok != token.DEFINE && typed.Tok != token.ASSIGN ||
			len(typed.Lhs) != len(typed.Rhs) {
			return nil
		}
		for index, target := range typed.Lhs {
			if name, ok := target.(*ast.Ident); ok {
				names = append(names, name)
				values = append(values, typed.Rhs[index])
			}
		}
	case *ast.ValueSpec:
		if len(typed.Names) == len(typed.Values) {
			names, values = typed.Names, typed.Values
		}
	}
	var definitions []elementPointer
	for index, name := range names {
		pointer, _ := info.ObjectOf(name).(*types.Var)
		slice := addressedSliceElement(info, values[index])
		if pointer != nil && slice != nil && stalePointerLocal(pointer) {
			definitions = append(
				definitions,
				elementPointer{
					pointer: pointer,
					slice: slice,
					address: values[index],
				},
			)
		}
	}
	return definitions
}

// addressedSliceElement returns s for &s[i] or &s[i].f..., when s is a local
// slice variable and no selection follows a pointer.
func addressedSliceElement(info *types.Info, expression ast.Expr) *types.Var {
	address, ok := ast.Unparen(expression).(*ast.UnaryExpr)
	if !ok || address.Op != token.AND {
		return nil
	}
	operand := ast.Unparen(address.X)
	for {
		selector, ok := operand.(*ast.SelectorExpr)
		if !ok {
			break
		}
		selection := info.Selections[selector]
		if selection == nil || selection.Kind() != types.FieldVal || selection.Indirect() {
			return nil
		}
		operand = ast.Unparen(selector.X)
	}
	element, ok := operand.(*ast.IndexExpr)
	if !ok {
		return nil
	}
	name, ok := ast.Unparen(element.X).(*ast.Ident)
	if !ok {
		return nil
	}
	slice, _ := info.Uses[name].(*types.Var)
	if slice == nil || !stalePointerLocal(slice) {
		return nil
	}
	if _, isSlice := slice.Type().Underlying().(*types.Slice); !isSlice {
		return nil
	}
	return slice
}

func stalePointerLocal(variable *types.Var) bool {
	return !variable.IsField() &&
		variable.Pkg() != nil &&
		variable.Parent() != nil &&
		variable.Parent() != variable.Pkg().Scope()
}

// firstStalePointerUse searches the paths from a pointer's definition for a
// use after an append to its slice, stopping where either is reassigned.
func firstStalePointerUse(info *types.Info, definition elementPointer) *stalePointerUse {
	type visit struct {
		block *cfg.Block
		stale bool
	}
	seen := make(map[visit]bool)
	var found *stalePointerUse
	var walk func(*cfg.Block, []ast.Node, ast.Node)
	walk = func(block *cfg.Block, nodes []ast.Node, appended ast.Node) {
		for _, node := range nodes {
			if appended != nil {
				if use := pointerUse(info, node, definition.pointer); use != nil {
					if found == nil || use.Pos() < found.use.Pos() {
						found = &stalePointerUse{
							use: use,
							append_: appended,
						}
					}
					return
				}
			}
			if stalePointerAssigns(info, node, definition.pointer) {
				return
			}
			if appended == nil && appendsToItself(info, node, definition.slice) {
				appended = node
				continue
			}
			if appended == nil && stalePointerAssigns(info, node, definition.slice) {
				return
			}
		}
		for _, successor := range block.Succs {
			key := visit{block: successor, stale: appended != nil}
			if seen[key] {
				continue
			}
			seen[key] = true
			walk(successor, successor.Nodes, appended)
		}
	}
	walk(definition.block, definition.block.Nodes[definition.index + 1:], nil)
	return found
}

// pointerUse returns the first reference to the pointer in a node other than
// as the target of a plain assignment or as a bare identifier node.
func pointerUse(info *types.Info, node ast.Node, pointer *types.Var) *ast.Ident {
	if _, bare := node.(*ast.Ident); bare {
		return nil
	}
	targets := make(map[*ast.Ident]bool)
	if assignment, ok := node.(*ast.AssignStmt); ok {
		for _, target := range assignment.Lhs {
			if name, ok := target.(*ast.Ident); ok {
				targets[name] = true
			}
		}
	}
	var use *ast.Ident
	ast.Inspect(
		node,
		func(child ast.Node) bool {
			name, ok := child.(*ast.Ident)
			if ok && use == nil && !targets[name] && info.Uses[name] == pointer {
				use = name
			}
			return use == nil
		},
	)
	return use
}

// stalePointerAssigns reports whether a control-flow node assigns the
// variable. A bare identifier node is a range key or value, which the graph
// lists on its own, or a switch tag; both are treated as assignments.
func stalePointerAssigns(info *types.Info, node ast.Node, variable *types.Var) bool {
	switch typed := node.(type) {
	case *ast.Ident:
		return info.ObjectOf(typed) == variable
	case *ast.AssignStmt:
		for _, target := range typed.Lhs {
			if name, ok := ast.Unparen(target).(*ast.Ident);
				ok && info.ObjectOf(name) == variable {
				return true
			}
		}
	}
	return false
}

// appendsToItself reports whether a node is s = append(s, ...).
func appendsToItself(info *types.Info, node ast.Node, slice *types.Var) bool {
	assignment, ok := node.(*ast.AssignStmt)
	if !ok ||
		assignment.Tok != token.ASSIGN ||
		len(assignment.Lhs) != 1 ||
		len(assignment.Rhs) != 1 {
		return false
	}
	target, ok := ast.Unparen(assignment.Lhs[0]).(*ast.Ident)
	if !ok || info.Uses[target] != slice {
		return false
	}
	call, ok := ast.Unparen(assignment.Rhs[0]).(*ast.CallExpr)
	if !ok || len(call.Args) == 0 {
		return false
	}
	function, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if _, builtin := info.Uses[function].(*types.Builtin);
		!ok || !builtin || function.Name != "append" {
		return false
	}
	base, ok := ast.Unparen(call.Args[0]).(*ast.Ident)
	return ok && info.Uses[base] == slice
}
