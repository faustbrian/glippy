package rules

import (
	"fmt"
	"go/ast"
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
		Documentation: "Effective Go says it is neither idiomatic nor necessary to put Get into a getter's name: a getter for an owner field is called Owner, not GetOwner, and the Google style guide agrees. This restriction rule reports an exported method with no parameters and exactly one result whose name is Get followed by an upper-case letter. Names that Get starts as an ordinary word, such as Getaway, and methods named Get alone are not reported. It is opt-in because generated clients, such as protobuf code, and interfaces from other projects often fix such names.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Only methods are reported; package-level functions named GetX usually fetch something rather than read a field.",
			"A method that implements an interface declared elsewhere is reported too, because the syntax does not show it.",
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

func (getPrefixedGetterRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and source context",
			getPrefixedGetterID,
		)
	}
	rest, prefixed := strings.CutPrefix(declaration.Name.Name, "Get")
	next, _ := utf8.DecodeRuneInString(rest)
	if declaration.Recv == nil ||
		!prefixed ||
		!unicode.IsUpper(next) ||
		declaration.Type.Params.NumFields() != 0 ||
		declaration.Type.Results.NumFields() != 1 {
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
