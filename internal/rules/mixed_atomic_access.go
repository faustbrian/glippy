package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

type mixedAtomicAccessRule struct{}

// NewMixedAtomicAccessRule constructs the rule for variables accessed both
// through sync/atomic functions and directly.
func NewMixedAtomicAccessRule() Rule {
	return mixedAtomicAccessRule{}
}

func (mixedAtomicAccessRule) Metadata() Metadata {
	return Metadata{
		ID: "mixed-atomic-access",
		Summary: "detects fields and variables accessed both atomically and directly",
		Documentation: "A variable updated with sync/atomic functions must be read and written only through sync/atomic. A plain read or write of the same field elsewhere is a data race: it can observe a torn or stale value, and the race detector reports it only when a test happens to run both accesses at once. Use the atomic functions for every access, or better, change the field to a sync/atomic type such as atomic.Int64, whose methods make a plain access impossible.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only struct fields and package-level variables whose address is passed directly, as &x.f or &v, to a sync/atomic function in the same package variant are tracked; values reached through pointers stored elsewhere or helpers are not, and an atomic use that only a _test.go file makes does not mark production accesses.",
			"Every other read or write of the same field or variable in the package is reported, including initialization before the value is shared, which needs the atomic functions too or a reasoned suppression. Not reported: the operand of an address-of expression, struct literal keys, unsafe.Offsetof, Sizeof, and Alignof arguments, and field reads through struct values only from a call result, composite literal, map element, or a local variable, parameter, or receiver that is not a pointer, which read a private copy; the copy itself, made by assignment or a by-value call, is not reported either.",
			"Reads rooted at a local variable, value parameter, or value receiver are not checked even when that local's address is shared with another goroutine, so a plain read of a field of a local that is also updated atomically through its address is missed.",
			"No fix is offered; converting the field to a sync/atomic type changes its API.",
		},
		Examples: []Example{
			{
				Title: "Read an atomically updated counter atomically",
				Incorrect: "atomic.AddInt64(&s.hits, 1)\nreturn s.hits",
				Correct: "atomic.AddInt64(&s.hits, 1)\nreturn atomic.LoadInt64(&s.hits)",
			},
		},
	}
}

func (mixedAtomicAccessRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("mixed-atomic-access requires package types")
	}
	info := ctx.Info()
	atomicOperands := make(map[ast.Node]bool)
	atomicObjects := make(map[types.Object]bool)
	for _, file := range ctx.Files() {
		ast.Inspect(
			file.Syntax(),
			func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok || !isSyncAtomicFunction(info, call) {
					return true
				}
				for _, argument := range call.Args {
					address, ok := ast.Unparen(argument).(*ast.UnaryExpr)
					if !ok || address.Op != token.AND {
						continue
					}
					operand := ast.Unparen(address.X)
					if object := atomicTrackedObject(info, operand);
						object != nil {
						atomicObjects[object] = true
						atomicOperands[operand] = true
					}
				}
				return true
			},
		)
	}
	if len(atomicObjects) == 0 {
		return nil, nil
	}
	findings := make([]PackageFinding, 0)
	for _, file := range ctx.Files() {
		if !ctx.OwnsTarget(file) {
			continue
		}
		var walkErr error
		// exempt holds operands whose address is taken: the address hands the
		// variable to code that may use atomic operations, so the operand
		// itself is not a plain access, but its subexpressions still are.
		exempt := make(map[ast.Expr]bool)
		var visit func(ast.Node) bool
		visit = func(node ast.Node) bool {
			if walkErr != nil {
				return false
			}
			switch value := node.(type) {
			case *ast.UnaryExpr:
				if value.Op == token.AND {
					exempt[ast.Unparen(value.X)] = true
				}
			case *ast.CallExpr:
				if isUnsafeLayoutCall(info, value) {
					return false
				}
			case *ast.SelectorExpr, *ast.Ident:
				expression := value.(ast.Expr)
				if exempt[expression] || atomicOperands[expression] {
					if selector, ok := expression.(*ast.SelectorExpr);
						ok && info.Selections[selector] != nil {
						ast.Inspect(selector.X, visit)
					}
					return false
				}
				object := atomicTrackedObject(info, expression)
				if object == nil || !atomicObjects[object] {
					return true
				}
				if unsharedCopy(info, expression) {
					// The copy's root, such as call arguments or a map key, can
					// still read shared memory.
					ast.Inspect(expression.(*ast.SelectorExpr).X, visit)
					return false
				}
				range_, err := file.Range(expression)
				if err != nil {
					walkErr = err
					return false
				}
				findings = append(
					findings,
					PackageFinding{
						File: file,
						Finding: Finding{
							MessageKey: "mixed-atomic-access",
							Message: fmt.Sprintf(
								"%s is updated with sync/atomic elsewhere but accessed directly here",
								object.Name(),
							),
							Range: range_,
							Help: "use sync/atomic for every access, or change the field to a sync/atomic type such as atomic.Int64",
						},
					},
				)
				return false
			}
			return true
		}
		ast.Inspect(file.Syntax(), visit)
		if walkErr != nil {
			return nil, walkErr
		}
	}
	return findings, nil
}

// atomicTrackedObject returns the struct field a selector expression reads,
// or the package-level variable an identifier or qualified identifier names.
func atomicTrackedObject(info *types.Info, expression ast.Expr) types.Object {
	switch value := expression.(type) {
	case *ast.SelectorExpr:
		if selection := info.Selections[value]; selection != nil {
			if selection.Kind() != types.FieldVal {
				return nil
			}
			return selection.Obj()
		}
		return packageLevelVariable(info.Uses[value.Sel])
	case *ast.Ident:
		return packageLevelVariable(info.Uses[value])
	default:
		return nil
	}
}

// unsharedCopy reports whether a field selector reaches its field through
// struct values only, starting at a local variable, parameter, or receiver
// that is not a pointer, or at a call result, composite literal, or map
// element, so it reads a private copy rather than memory the atomic
// operations touch. A local whose address is shared is still treated as a
// private copy.
func unsharedCopy(info *types.Info, expression ast.Expr) bool {
	selector, ok := expression.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	for {
		selection := info.Selections[selector]
		if selection == nil || selection.Kind() != types.FieldVal || selection.Indirect() {
			return false
		}
		switch operand := ast.Unparen(selector.X).(type) {
		case *ast.SelectorExpr:
			selector = operand
		case *ast.Ident:
			variable, _ := info.Uses[operand].(*types.Var)
			if variable == nil || packageLevelVariable(variable) != nil {
				return false
			}
			_, pointer := variable.Type().Underlying().(*types.Pointer)
			return !pointer
		case *ast.CallExpr, *ast.CompositeLit:
			return true
		case *ast.IndexExpr:
			_, isMap := info.TypeOf(operand.X).Underlying().(*types.Map)
			return isMap
		default:
			return false
		}
	}
}

func packageLevelVariable(object types.Object) types.Object {
	variable, _ := object.(*types.Var)
	if variable == nil ||
		variable.IsField() ||
		variable.Pkg() == nil ||
		variable.Parent() != variable.Pkg().Scope() {
		return nil
	}
	return variable
}

// isSyncAtomicFunction reports whether the call is a package-level function
// of sync/atomic, such as AddInt64 or LoadPointer, however it is imported.
func isSyncAtomicFunction(info *types.Info, call *ast.CallExpr) bool {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != "sync/atomic" {
		return false
	}
	signature, _ := function.Type().(*types.Signature)
	return signature != nil && signature.Recv() == nil
}

func isUnsafeLayoutCall(info *types.Info, call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	builtin, _ := info.Uses[selector.Sel].(*types.Builtin)
	return builtin != nil &&
		(builtin.Name() == "Offsetof" ||
			builtin.Name() == "Sizeof" ||
			builtin.Name() == "Alignof")
}
