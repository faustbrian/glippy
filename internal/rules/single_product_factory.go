package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"
)

type singleProductFactoryRule struct{}

// NewSingleProductFactoryRule constructs the rule for functions whose
// interface result always holds the same concrete type.
func NewSingleProductFactoryRule() Rule {
	return singleProductFactoryRule{}
}

func (singleProductFactoryRule) Metadata() Metadata {
	return Metadata{
		ID: "single-product-factory",
		Summary: "detects functions that declare an interface result but always return the same concrete type",
		Documentation: "\"Accept interfaces, return structs\": a function that always builds the same concrete type and hands it back as an interface hides the methods and fields callers could use, forces a dynamic call on every use, and makes the caller decide nothing the interface lets it decide. The necessity ladder in spf13's go-skills playbook calls this a factory for one product. Return the concrete type and let callers store it in an interface where they need one. This restriction rule reports a function whose result of a non-empty interface type other than error receives a value of one and the same concrete type in every return statement that does not return nil.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Methods are not checked, because a method often has to return the interface to satisfy another interface.",
			"A function referenced as a value anywhere in its package, such as one assigned to a variable of function type or passed as a callback, is not reported, because the function type may require the interface result; a reference from another package is not seen.",
			"error results are not checked, because returning a concrete error type through an error result is the idiom, and returning a nil pointer of the concrete type would make a non-nil error. Empty interfaces and type parameters are not checked either.",
			"A function with a bare return, or a return that forwards a call with several results, is not reported, and neither is one whose returned value already has an interface type.",
			"Returns inside function literals do not count, and test files are not checked.",
			"No fix is offered because changing a result type changes the function's API.",
		},
		Examples: []Example{
			{
				Title: "Return the concrete type",
				Incorrect: "func NewStore(db *sql.DB) Store { return &postgresStore{db: db} }",
				Correct: "func NewStore(db *sql.DB) *PostgresStore { return &PostgresStore{db: db} }",
			},
		},
	}
}

func (singleProductFactoryRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf("single-product-factory requires type information")
	}
	info := ctx.Info()
	values := functionValueUses(ctx)
	findings := make([]PackageFinding, 0)
	for _, file := range ctx.Files() {
		if !file.Target() ||
			file.Syntax() == nil ||
			file.Source() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		for _, declaration := range file.Syntax().Decls {
			function, _ := declaration.(*ast.FuncDecl)
			if function == nil || function.Recv != nil || function.Body == nil {
				continue
			}
			object, _ := info.Defs[function.Name].(*types.Func)
			if object == nil || values[object] {
				continue
			}
			signature := object.Type().(*types.Signature)
			for index := range signature.Results().Len() {
				result := signature.Results().At(index).Type()
				product, returned := singleProduct(
					info,
					function.Body,
					index,
					signature.Results().Len(),
					result,
				)
				if product == nil {
					continue
				}
				name, err := file.Range(function.Name)
				if err != nil {
					return nil, err
				}
				related, err := file.Range(returned)
				if err != nil {
					return nil, err
				}
				qualifier := func(other *types.Package) string {
					if other == ctx.Package() {
						return ""
					}
					return other.Name()
				}
				findings = append(
					findings,
					PackageFinding{
						File: file,
						Finding: Finding{
							MessageKey: "single-product-factory",
							Message: fmt.Sprintf(
								"%s always returns %s as %s",
								function.Name.Name,
								types.TypeString(
									product,
									qualifier,
								),
								types.TypeString(result, qualifier),
							),
							Range: name,
							Related: []Related{
								{
									Range: related,
									Message: "the concrete type is returned here",
									Label: "the concrete type is returned here",
								},
							},
							Help: "return " +
								types.TypeString(
									product,
									qualifier,
								) +
								" and let callers store it in the interface",
						},
					},
				)
				break
			}
		}
	}
	return findings, nil
}

// singleProduct returns the one concrete type, and the first expression of
// it, that every non-nil return in the body gives the result at index, when
// the result is a non-empty interface other than error. A return without
// one expression per result, a bare return or a forwarded call, makes the
// products unknown.
func singleProduct(
	info *types.Info,
	body *ast.BlockStmt,
	index int,
	count int,
	result types.Type,
) (types.Type, ast.Expr) {
	interface_, ok := result.Underlying().(*types.Interface)
	if _, parameter := result.(*types.TypeParam);
		!ok ||
			parameter ||
			interface_.NumMethods() == 0 ||
			types.Identical(result, types.Universe.Lookup("error").Type()) {
		return nil, nil
	}
	var product types.Type
	var first ast.Expr
	known := true
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				if len(value.Results) != count {
					known = false
					return false
				}
				expression := value.Results[index]
				if info.Types[expression].IsNil() {
					return false
				}
				type_ := info.TypeOf(expression)
				if types.IsInterface(type_) ||
					product != nil && !types.Identical(product, type_) {
					known = false
					return false
				}
				if product == nil {
					product, first = type_, expression
				}
			}
			return known
		},
	)
	if !known {
		return nil, nil
	}
	return product, first
}

// functionValueUses returns the package functions that some file of the
// package refers to other than as the function of a call.
func functionValueUses(ctx *PackageContext) map[*types.Func]bool {
	called := make(map[*ast.Ident]bool)
	for _, file := range ctx.Files() {
		if syntax := file.Syntax(); syntax != nil {
			ast.Inspect(
				syntax,
				func(node ast.Node) bool {
					if call, ok := node.(*ast.CallExpr); ok {
						if identifier, ok := ast.Unparen(
							call.Fun,
						).(*ast.Ident);
							ok {
							called[identifier] = true
						}
					}
					return true
				},
			)
		}
	}
	values := make(map[*types.Func]bool)
	for identifier, object := range ctx.Info().Uses {
		function, ok := object.(*types.Func)
		if ok && function.Pkg() == ctx.Package() && !called[identifier] {
			values[function] = true
		}
	}
	return values
}
