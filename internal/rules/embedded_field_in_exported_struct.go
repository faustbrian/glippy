package rules

import (
	"fmt"
	"go/ast"
)

const embeddedFieldInExportedStructID = "embedded-field-in-exported-struct"

type embeddedFieldInExportedStructRule struct{}

// NewEmbeddedFieldInExportedStructRule constructs the rule for exported
// struct types that embed another type.
func NewEmbeddedFieldInExportedStructRule() Rule {
	return embeddedFieldInExportedStructRule{}
}

func (embeddedFieldInExportedStructRule) Metadata() Metadata {
	return Metadata{
		ID: embeddedFieldInExportedStructID,
		Summary: "detects exported struct types that embed another type",
		Documentation: "Embedding promotes every exported field and method of the embedded type into the outer struct's API, and, when the embedded type is exported, adds an exported field named after it. The outer type can then never stop embedding it, nor add a method the embedded type later gains, without breaking callers, and readers cannot see the struct's API in its own declaration. The Uber style guide says to avoid embedding types in public structs and to write delegating methods instead; 100 Go Mistakes #10 describes the same leak. Embedding is also the idiomatic way to compose behaviour, so this is a restriction rule. It reports each embedded field of an exported, package-level struct type in a package other than main, outside test files.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeTypeSpec},
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Struct types declared inside functions, alias declarations and unexported types are not checked; nor are package main and _test.go files, whose types are not importable.",
			"An embedded mutex is also reported by the pedantic rule embedded-mutex, which explains the locking hazard.",
			"No fix is offered because replacing an embedded field with a named one changes every promoted selector.",
		},
		Examples: []Example{
			{
				Title: "Hold the implementation in a named field",
				Incorrect: "type Client struct {\n\t*transport\n}",
				Correct: "type Client struct {\n\ttransport *transport\n}\n\nfunc (c *Client) Send(m Message) error { return c.transport.Send(m) }",
			},
		},
	}
}

func (embeddedFieldInExportedStructRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	spec, ok := node.(*ast.TypeSpec)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.Package() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a type declaration and type information",
			embeddedFieldInExportedStructID,
		)
	}
	structure, ok := spec.Type.(*ast.StructType)
	object := ctx.Info().Defs[spec.Name]
	if !ok ||
		spec.Assign.IsValid() ||
		!spec.Name.IsExported() ||
		object == nil ||
		object.Parent() != ctx.Package().Scope() ||
		ctx.Package().Name() == "main" ||
		isTestFilePath(ctx.File().Path()) {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for _, field := range structure.Fields.List {
		if len(field.Names) != 0 {
			continue
		}
		range_, err := ctx.Range(field.Type)
		if err != nil {
			return nil, err
		}
		embedded := string(ctx.File().Bytes()[range_.Start:range_.End])
		findings = append(
			findings,
			Finding{
				MessageKey: embeddedFieldInExportedStructID,
				Message: fmt.Sprintf(
					"exported struct %s embeds %s, which promotes its fields and methods into %s's API",
					spec.Name.Name,
					embedded,
					spec.Name.Name,
				),
				Range: range_,
				Help: "hold the value in a named field and write the methods the struct should expose",
			},
		)
	}
	return findings, nil
}
