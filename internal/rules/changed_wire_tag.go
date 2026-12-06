package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"github.com/faustbrian/glippy/internal/contracts"
)

// WireDirective marks a struct type whose encoded shape belongs in the wire
// contract.
const WireDirective = "//glippy:wire"

type changedWireTagRule struct{}

// NewChangedWireTagRule constructs the rule that compares struct types with
// their recorded wire contract.
func NewChangedWireTagRule() Rule {
	return changedWireTagRule{}
}

func (changedWireTagRule) Metadata() Metadata {
	packages := StringsOption([]string{})
	return Metadata{
		ID: "changed-wire-tag",
		Summary: "detects encoded struct fields that differ from the committed wire contract",
		Documentation: "Renaming json:\"order_id\" to json:\"orderId\", dropping omitempty, changing a field's type or removing a tagged field breaks every client and stored document that still uses the old shape, and nothing fails to compile. A wire contract records the encoded shape of the types a project marks with //glippy:wire or lists in the packages option: for each exported field and each json, xml, yaml, toml, db, bson or msgpack tag, the encoded name, the tag options and the field's type. glippy wire prints it, and the project selects the file in analysis.contract-files. This rule compares the loaded types with that contract and reports a removed type or field, a renamed field, changed options and a changed type. A tagged field the contract does not record, and a marked type it does not list, are reported as a stale contract, so every change to the encoded shape shows up as a reviewed change to the contract file. Regenerating the contract is how a deliberate break is accepted.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryCorrectness},
		Options: []OptionMetadata{
			{
				Name: "packages",
				Summary: "exact import paths or trailing /... trees whose exported struct types with an encoding tag belong in the wire contract, in addition to types marked //glippy:wire",
				Kind: OptionStrings,
				Default: &packages,
			},
		},
		KnownLimitations: []string{
			"The rule does nothing until a contract file selected in analysis.contract-files records wire types, or a type is marked //glippy:wire or matched by the packages option.",
			"Only exported fields with a json, xml, yaml, toml, db, bson or msgpack tag other than \"-\" are recorded. Untagged exported fields, which encoding/json writes under the field name, and fields promoted from an embedded struct are not, and nor are custom marshalers.",
			"A field's type is compared as types.TypeString writes it with package paths, so moving a named type to another package counts as a change even when its encoding is the same.",
			"A contract type is compared only when its package is loaded and type-checks; a type the contract lists in a package outside the load is not checked.",
			"Generic types and types declared inside functions are not recorded.",
			"No fix is offered: whether to restore the old shape or accept the break by regenerating the contract is a decision.",
		},
		Examples: []Example{
			{
				Title: "Keep the recorded encoded name",
				Incorrect: "//glippy:wire\ntype Order struct {\n\tID string `json:\"orderId\"` // the contract records \"order_id\"\n}",
				Correct: "//glippy:wire\ntype Order struct {\n\tID string `json:\"order_id\"`\n}",
			},
		},
	}
}

func (changedWireTagRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf("changed-wire-tag requires type information")
	}
	packages, _ := ctx.StringsOption("packages")
	contracted := make(map[string]contracts.WireType)
	prefix := ctx.Package().Path() + "."
	for _, wire := range ctx.WireTypes() {
		if name, ok := strings.CutPrefix(wire.Symbol, prefix);
			ok && token.IsIdentifier(name) {
			contracted[name] = wire
		}
	}
	checker := wireChecker{ctx: ctx, findings: make([]PackageFinding, 0)}
	declared := make(map[string]bool)
	var first *PackageFile
	typeSpecs := make(map[string]typeSpecInFile)
	for _, file := range ctx.Files() {
		if !file.Target() ||
			file.Syntax() == nil ||
			file.Source() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		if first == nil {
			first = &file
		}
		for _, declaration := range file.Syntax().Decls {
			if general, ok := declaration.(*ast.GenDecl);
				ok && general.Tok == token.TYPE {
				for _, spec := range general.Specs {
					typeSpec := spec.(*ast.TypeSpec)
					typeSpecs[typeSpec.Name.Name] = typeSpecInFile{
						file,
						typeSpec,
					}
				}
			}
		}
		for _, spec := range
			WireTypeSpecs(ctx.Info(), file.Syntax(), ctx.Package().Path(), packages) {
			declared[spec.Name.Name] = true
			wire, recorded := contracted[spec.Name.Name]
			if !recorded {
				checker.report(
					file,
					spec.Name,
					"unrecorded-wire-type",
					fmt.Sprintf(
						"type %s belongs in the wire contract, but the contract does not record it",
						spec.Name.Name,
					),
					"regenerate the wire contract with glippy wire",
				)
				continue
			}
			checker.compare(file, spec, wire)
		}
	}
	names := make([]string, 0, len(contracted))
	for name := range contracted {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if declared[name] || first == nil {
			continue
		}
		if found, ok := typeSpecs[name]; ok {
			checker.report(
				found.file,
				found.spec.Name,
				"removed-wire-type",
				fmt.Sprintf(
					"type %s is recorded in the wire contract but is no longer an exported, non-generic struct marked %s or matched by the packages option",
					name,
					WireDirective,
				),
				"restore the type's encoded shape and marker, or regenerate the wire contract to accept the break",
			)
			continue
		}
		checker.report(
			*first,
			first.Syntax().Name,
			"removed-wire-type",
			fmt.Sprintf(
				"type %s, recorded in the wire contract, no longer exists",
				name,
			),
			"restore the type, or regenerate the wire contract to accept the break",
		)
	}
	if checker.failure != nil {
		return nil, checker.failure
	}
	return checker.findings, nil
}

// WireTypeSpecs returns the struct type declarations of a file that belong
// in the wire contract: package-level, non-generic, and marked with
// //glippy:wire or declared in a package the patterns match.
func WireTypeSpecs(
	info *types.Info,
	file *ast.File,
	packagePath string,
	patterns []string,
) []*ast.TypeSpec {
	matched := slices.ContainsFunc(
		patterns,
		func(pattern string) bool {
			tree, isTree := strings.CutSuffix(pattern, "/...")
			return packagePath == pattern ||
				isTree &&
					(packagePath == tree ||
						strings.HasPrefix(packagePath, tree + "/"))
		},
	)
	specs := make([]*ast.TypeSpec, 0)
	for _, declaration := range file.Decls {
		general, ok := declaration.(*ast.GenDecl)
		if !ok || general.Tok != token.TYPE {
			continue
		}
		for _, spec := range general.Specs {
			typeSpec := spec.(*ast.TypeSpec)
			if typeSpec.TypeParams != nil || typeSpec.Assign.IsValid() {
				continue
			}
			object, ok := info.Defs[typeSpec.Name].(*types.TypeName)
			if !ok || !object.Exported() {
				continue
			}
			structure, ok := object.Type().Underlying().(*types.Struct)
			if !ok {
				continue
			}
			marked := hasWireDirective(typeSpec.Doc) ||
				len(general.Specs) == 1 && hasWireDirective(general.Doc)
			if marked || matched && len(contracts.WireShape(structure)) > 0 {
				specs = append(specs, typeSpec)
			}
		}
	}
	return specs
}

func hasWireDirective(group *ast.CommentGroup) bool {
	if group == nil {
		return false
	}
	for _, comment := range group.List {
		rest, found := strings.CutPrefix(comment.Text, WireDirective)
		if found && (rest == "" || rest[0] == ' ' || rest[0] == '\t') {
			return true
		}
	}
	return false
}

type typeSpecInFile struct {
	file PackageFile
	spec *ast.TypeSpec
}

type wireChecker struct {
	ctx *PackageContext
	findings []PackageFinding
	failure error
}

// compare reports every difference between a type's current encoded shape
// and its recorded contract.
func (c *wireChecker) compare(file PackageFile, spec *ast.TypeSpec, wire contracts.WireType) {
	object := c.ctx.Info().Defs[spec.Name].(*types.TypeName)
	structure := object.Type().Underlying().(*types.Struct)
	current := make(map[[2]string]contracts.WireField)
	for _, field := range contracts.WireShape(structure) {
		current[[2]string{field.Field, field.Key}] = field
	}
	fields := make(map[string]*types.Var)
	for index := range structure.NumFields() {
		fields[structure.Field(index).Name()] = structure.Field(index)
	}
	recorded := make(map[[2]string]bool)
	for _, want := range wire.Fields {
		identity := [2]string{want.Field, want.Key}
		recorded[identity] = true
		got, present := current[identity]
		field := fields[want.Field]
		switch {
		case field == nil:
			c.report(
				file,
				spec.Name,
				"removed-wire-field",
				fmt.Sprintf(
					"field %s, encoded under its %s tag as %q in the wire contract, was removed from %s",
					want.Field,
					want.Key,
					want.Name,
					spec.Name.Name,
				),
				"restore the field, or regenerate the wire contract to accept the break",
			)
		case !present:
			c.reportField(
				file,
				field,
				"removed-wire-field",
				fmt.Sprintf(
					"field %s is no longer encoded under its %s tag as %q, as the wire contract records",
					want.Field,
					want.Key,
					want.Name,
				),
			)
		case got.Name != want.Name:
			c.reportField(
				file,
				field,
				"renamed-wire-field",
				fmt.Sprintf(
					"field %s is encoded under its %s tag as %q, but the wire contract records %q",
					want.Field,
					want.Key,
					got.Name,
					want.Name,
				),
			)
		case !slices.Equal(got.Options, want.Options):
			c.reportField(
				file,
				field,
				"changed-wire-options",
				fmt.Sprintf(
					"field %s has %s tag options [%s], but the wire contract records [%s]",
					want.Field,
					want.Key,
					strings.Join(got.Options, ","),
					strings.Join(want.Options, ","),
				),
			)
		case got.Type != want.Type:
			c.reportField(
				file,
				field,
				"changed-wire-type",
				fmt.Sprintf(
					"field %s has type %s, but the wire contract records %s",
					want.Field,
					got.Type,
					want.Type,
				),
			)
		}
	}
	for _, field := range contracts.WireShape(structure) {
		if recorded[[2]string{field.Field, field.Key}] {
			continue
		}
		c.reportField(
			file,
			fields[field.Field],
			"unrecorded-wire-field",
			fmt.Sprintf(
				"field %s is encoded under its %s tag as %q, but the wire contract does not record it",
				field.Field,
				field.Key,
				field.Name,
			),
		)
	}
}

func (c *wireChecker) reportField(file PackageFile, field *types.Var, key, message string) {
	if c.failure != nil {
		return
	}
	range_, err := file.PositionRange(field.Pos(), field.Pos() + token.Pos(len(field.Name())))
	if err != nil {
		c.failure = err
		return
	}
	c.findings = append(
		c.findings,
		PackageFinding{
			File: file,
			Finding: Finding{
				MessageKey: key,
				Message: message,
				Range: range_,
				Help: "restore the recorded shape, or regenerate the wire contract with glippy wire to accept the change",
			},
		},
	)
}

func (c *wireChecker) report(file PackageFile, node ast.Node, key, message, help string) {
	if c.failure != nil {
		return
	}
	range_, err := file.Range(node)
	if err != nil {
		c.failure = err
		return
	}
	c.findings = append(
		c.findings,
		PackageFinding{
			File: file,
			Finding: Finding{
				MessageKey: key,
				Message: message,
				Range: range_,
				Help: help,
			},
		},
	)
}
