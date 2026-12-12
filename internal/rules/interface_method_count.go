package rules

import (
	"fmt"
	"go/ast"
	"go/token"
)

const interfaceMethodCountID = "interface-method-count"

type interfaceMethodCountRule struct{}

// NewInterfaceMethodCountRule constructs the rule for interfaces that
// declare too many methods.
func NewInterfaceMethodCountRule() Rule {
	return interfaceMethodCountRule{}
}

func (interfaceMethodCountRule) Metadata() Metadata {
	return Metadata{
		ID: interfaceMethodCountID,
		Summary: "detects interfaces that declare too many methods",
		Documentation: "An interface with many methods is hard to implement and to fake in tests, and it usually serves several consumers that each need only a few of its methods. The rule is adapted from golangci-lint's interfacebloat, and reports an interface type that declares more methods than the maximum, 10 by default as in interfacebloat. Embedded interfaces and type-set terms are not counted, since composing small interfaces is the remedy.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetComplexity},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeInterfaceType},
		Categories: []Category{CategoryComplexity, CategoryMaintainability},
		Options: complexityOptions(
			10,
			1000,
			"maximum permitted methods declared in one interface",
		),
		KnownLimitations: []string{
			"Unlike interfacebloat, which counts every element of the interface body, embedded interfaces and type-set terms are not counted, and an embedded interface's methods are not added.",
			"Each interface type is measured where it is written, including anonymous interfaces in signatures and type parameter constraints.",
		},
		Examples: []Example{
			{
				Title: "Split a large interface by consumer",
				Incorrect: "type Store interface {\n\tGet(id string) (Item, error)\n\tPut(item Item) error\n\t/* nine more methods */\n}",
				Correct: "type Getter interface{ Get(id string) (Item, error) }\ntype Putter interface{ Put(item Item) error }",
			},
		},
	}
}

func (interfaceMethodCountRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	eligible, err := complexityFileEligible(ctx)
	if err != nil || !eligible {
		return nil, err
	}
	interfaceType, ok := node.(*ast.InterfaceType)
	if !ok || interfaceType.Methods == nil {
		return nil, fmt.Errorf("%s requires an interface type", interfaceMethodCountID)
	}
	maximum, found := ctx.IntegerOption(complexityMaximumOption)
	if !found {
		return nil, fmt.Errorf("%s requires the maximum option", interfaceMethodCountID)
	}
	methods := 0
	for _, field := range interfaceType.Methods.List {
		// Only a method has a name; embedded interfaces and type-set
		// terms, a function type among them, do not.
		if len(field.Names) > 0 {
			methods++
		}
	}
	if int64(methods) <= maximum {
		return nil, nil
	}
	range_, err := ctx.PositionRange(
		interfaceType.Interface,
		interfaceType.Interface + token.Pos(len("interface")),
	)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: interfaceMethodCountID,
			Message: fmt.Sprintf(
				"interface declares too many methods (%d/%d)",
				methods,
				maximum,
			),
			Range: range_,
			Help: "split the interface into smaller ones that each consumer needs",
		},
	}, nil
}
