package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"
)

const returnsInterfaceID = "returns-interface"

type returnsInterfaceRule struct{}

// NewReturnsInterfaceRule constructs the rule for functions that return a
// named interface instead of a concrete type.
func NewReturnsInterfaceRule() Rule {
	return returnsInterfaceRule{}
}

func (returnsInterfaceRule) Metadata() Metadata {
	return Metadata{
		ID: returnsInterfaceID,
		Summary: "detects functions that return a named interface instead of a concrete type",
		Documentation: "Go code review guidance is to accept interfaces and return concrete types: a constructor that returns an interface hides the methods the caller could use, forces every new method into the interface, and keeps the consumer from declaring the small interface it needs. The rule is adapted from golangci-lint's ireturn with its default allow list, and reports each named interface, or instance of a generic one, that a function declaration returns, other than error and interfaces from the standard library. any, interface{}, anonymous interfaces and type parameters are not reported; a named empty interface is.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"A package counts as standard library when the first element of its import path has no dot and differs from that of the package being checked, so a module without a dot in its path is treated as the standard library when imported from another module.",
			"Unlike ireturn, a result whose type is a type parameter is not reported, since each instantiation returns a concrete type.",
			"A method whose signature must return an interface to satisfy another interface is reported too; suppress it with the reason.",
			"ireturn's allow and reject lists have no counterpart. ireturn matches its default allow keywords as regular expressions against the qualified name, so it also allows any interface whose name contains error, empty, anon or stdlib; the rule does not.",
			"Types are resolved: an instance of a generic interface such as I[int] is reported, which ireturn never does, and an alias is followed to the type it names, so an alias to a standard-library or anonymous interface is not reported, while ireturn reports it under the alias name. The finding is on the result type rather than the function.",
		},
		Examples: []Example{
			{
				Title: "Return the concrete type",
				Incorrect: "func NewStore(db *sql.DB) Store { return &sqlStore{db: db} }",
				Correct: "func NewStore(db *sql.DB) *SQLStore { return &SQLStore{db: db} }",
			},
		},
	}
}

func (returnsInterfaceRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	function, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			returnsInterfaceID,
		)
	}
	if function.Type.Results == nil {
		return nil, nil
	}
	seen := make(map[string]bool)
	var findings []Finding
	for _, field := range function.Type.Results.List {
		named, ok := types.Unalias(ctx.Info().TypeOf(field.Type)).(*types.Named)
		if !ok ||
			!types.IsInterface(named) ||
			seen[types.TypeString(named, nil)] ||
			named.Obj().Pkg() == nil ||
			standardLibraryPackage(ctx.Package(), named.Obj().Pkg()) {
			continue
		}
		seen[types.TypeString(named, nil)] = true
		range_, err := ctx.Range(field.Type)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: returnsInterfaceID,
				Message: fmt.Sprintf(
					"%s returns interface %s instead of a concrete type",
					function.Name.Name,
					types.TypeString(named, types.RelativeTo(ctx.Package())),
				),
				Range: range_,
				Help: "return the concrete type, and let callers declare the interface they need",
			},
		)
	}
	return findings, nil
}

// standardLibraryPackage reports whether imported is in the standard
// library, judged from its import path: its first element has no dot and
// differs from the first element of current's path.
func standardLibraryPackage(current, imported *types.Package) bool {
	first, _, _ := strings.Cut(imported.Path(), "/")
	// An external test package of a module's root package has the root
	// path with a _test suffix.
	own, _, _ := strings.Cut(strings.TrimSuffix(current.Path(), "_test"), "/")
	return !strings.Contains(first, ".") && first != own
}
