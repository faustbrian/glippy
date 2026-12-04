package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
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
			"Only struct fields and package-level variables whose address is passed directly, as &x.f or &v, to a sync/atomic function in the same package are tracked; values reached through pointers stored elsewhere or helpers are not.",
			"Every other read or write of the same field or variable in the package is reported, including initialization before the value is shared, which needs the atomic functions too or a reasoned suppression; struct literal keys, which name a field without reading it, other address-of expressions, and unsafe.Offsetof or Sizeof arguments are not reported.",
			"Fields of types declared in other packages are compared only within the analyzed package.",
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
		ast.Inspect(
			file.Syntax(),
			func(node ast.Node) bool {
				if walkErr != nil {
					return false
				}
				switch value := node.(type) {
				case *ast.UnaryExpr:
					// Any other address-of hands the variable to code that may
					// use atomic operations; it is not a plain access here.
					return value.Op != token.AND
				case *ast.CallExpr:
					if isUnsafeLayoutCall(info, value) {
						return false
					}
				case *ast.SelectorExpr, *ast.Ident:
					expression := value.(ast.Expr)
					if atomicOperands[expression] {
						return false
					}
					object := atomicTrackedObject(info, expression)
					if object == nil || !atomicObjects[object] {
						return true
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
			},
		)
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
// of sync/atomic, such as AddInt64 or LoadPointer.
func isSyncAtomicFunction(info *types.Info, call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	function, _ := info.Uses[selector.Sel].(*types.Func)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != "sync/atomic" {
		return false
	}
	signature, _ := function.Type().(*types.Signature)
	return signature != nil &&
		signature.Recv() == nil &&
		!strings.HasPrefix(function.Name(), "_")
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
