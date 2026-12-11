package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
	"unicode"
	"unicode/utf8"
)

const getPrefixedGetterID = "get-prefixed-getter"

type getPrefixedGetterRule struct{}

// NewGetPrefixedGetterRule constructs the restriction rule for exported
// getter methods named with a Get prefix.
func NewGetPrefixedGetterRule() Rule {
	return getPrefixedGetterRule{}
}

func (getPrefixedGetterRule) Metadata() Metadata {
	return Metadata{
		ID: getPrefixedGetterID,
		Summary: "detects exported getter methods named GetX instead of X",
		Documentation: "Effective Go says it is neither idiomatic nor necessary to put Get into a getter's name: a getter for an owner field is called Owner, not GetOwner, and the Google style guide agrees. This restriction rule reports an exported method with no parameters and exactly one result whose name is Get followed by an upper-case letter. Names that Get starts as an ordinary word, such as Getaway, and methods named Get alone are not reported, nor is a method whose name an interface requires: one declared in the package or a package it imports, which the receiver type implements. It is opt-in because generated clients, such as protobuf code, and interfaces from other projects often fix such names.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Only methods are reported; package-level functions named GetX usually fetch something rather than read a field.",
			"Only interfaces declared at package level in the package or a package it imports directly are consulted; a method that satisfies an interface further away is reported.",
			"Generated files, such as protobuf code with GetX accessors, are excluded.",
			"No fix is offered because renaming an exported method breaks its callers.",
		},
		Examples: []Example{
			{
				Title: "Name the getter after the field",
				Incorrect: "func (a *Account) GetOwner() string { return a.owner }",
				Correct: "func (a *Account) Owner() string { return a.owner }",
			},
		},
	}
}

func (getPrefixedGetterRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			getPrefixedGetterID,
		)
	}
	rest, prefixed := strings.CutPrefix(declaration.Name.Name, "Get")
	next, _ := utf8.DecodeRuneInString(rest)
	if declaration.Recv == nil ||
		!prefixed ||
		!unicode.IsUpper(next) ||
		declaration.Type.Params.NumFields() != 0 ||
		declaration.Type.Results.NumFields() != 1 ||
		interfaceRequiresMethod(ctx, declaration) {
		return nil, nil
	}
	range_, err := ctx.Range(declaration.Name)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: getPrefixedGetterID,
			Message: fmt.Sprintf(
				"getter %s should be named %s, without the Get prefix",
				declaration.Name.Name,
				rest,
			),
			Range: range_,
			Help: fmt.Sprintf("rename %s to %s", declaration.Name.Name, rest),
		},
	}, nil
}

// interfaceRequiresMethod reports whether the receiver type of method, or a
// pointer to it, implements a package-level interface of the package or of
// a package it imports that declares a method of the same name.
func interfaceRequiresMethod(ctx *TypesContext, method *ast.FuncDecl) bool {
	receiver := ctx.Info().Defs[method.Name].(*types.Func).Signature().Recv().Type()
	pointer, isPointer := receiver.(*types.Pointer)
	if !isPointer {
		pointer = types.NewPointer(receiver)
	}
	scopes := []*types.Scope{ctx.Package().Scope()}
	for _, imported := range ctx.Package().Imports() {
		scopes = append(scopes, imported.Scope())
	}
	for index, scope := range scopes {
		for _, name := range scope.Names() {
			// An import's unexported interfaces are not the importer's to
			// satisfy, and a package loaded from export data lacks them.
			if index > 0 && !token.IsExported(name) {
				continue
			}
			typeName, ok := scope.Lookup(name).(*types.TypeName)
			if !ok {
				continue
			}
			candidate, ok := typeName.Type().Underlying().(*types.Interface)
			if !ok || candidate.NumMethods() == 0 {
				continue
			}
			declares := false
			for index := range candidate.NumMethods() {
				declares = declares ||
					candidate.Method(index).Name() == method.Name.Name
			}
			if declares && types.Implements(pointer, candidate) {
				return true
			}
		}
	}
	return false
}
