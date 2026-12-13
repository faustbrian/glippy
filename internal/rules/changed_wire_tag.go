package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"slices"
	"strings"

	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/source"
)

// WireDirective marks a struct type whose encoded shape belongs in the wire
// contract.
const WireDirective = "//glippy:wire"

// wireRuleMode selects which differences from the wire contract a rule
// reports.
type wireRuleMode uint8

const (
	// wireBreaks reports removed types and fields, renamed encoded names
	// and changed options.
	wireBreaks wireRuleMode = iota
	// wireTypes reports changed field types.
	wireTypes
	// wireStale reports encoded shapes the contract does not record.
	wireStale
)

type wireContractRule struct {
	mode wireRuleMode
}

// NewChangedWireTagRule constructs the rule for encoded fields that break
// the committed wire contract.
func NewChangedWireTagRule() Rule {
	return wireContractRule{mode: wireBreaks}
}

// NewChangedWireTypeRule constructs the rule for encoded fields whose type
// differs from the committed wire contract.
func NewChangedWireTypeRule() Rule {
	return wireContractRule{mode: wireTypes}
}

// NewWireContractOutOfDateRule constructs the rule for encoded shapes that
// the committed wire contract does not record.
func NewWireContractOutOfDateRule() Rule {
	return wireContractRule{mode: wireStale}
}

// wireCommonLimitations are the limitations the wire rules share.
var wireCommonLimitations = []string{
	"The rules do nothing until a contract file selected in analysis.contract-files records wire types, and wire-contract-out-of-date also reports types marked //glippy:wire or matched by its packages option.",
	"Under json the recorded fields follow encoding/json: exported fields under their tag name, or their Go name when the tag gives none or an invalid one, fields promoted from untagged embedded structs by their path such as Base.ID, an embedded struct with a tag name as a named field even when its type is unexported, and the shallowest or only tagged field of a name. Under xml, yaml, toml, db, bson and msgpack the struct's own exported fields with a tag for the key are recorded, and a field tagged \",inline\" contributes its struct's fields by path instead of a key of its own. Custom marshalers, and xml's attribute and nesting rules, are not modeled.",
	"A recorded type that becomes generic is compared by encoded name, which every instantiation shares; in a generic type only, the type and options of a field whose type holds a type parameter anywhere, and fields under a key where a type parameter is inlined, are not compared, and wire-contract-out-of-date reports that the type is now generic and the contract records only non-generic types.",
	"A type with another declaration in a file the build selection excludes is defined per target, so its fields are not compared.",
	"A field's type is compared by name with package paths, after resolving an alias at the top level and writing interface{} as any. A named type nested inside it, such as the element of []pkg.Item, has its own shape compared only when the contract records it too, so mark such types //glippy:wire; moving one to another package is reported as a type change.",
	"A contract type is compared only when its package is loaded and type-checks; a type the contract lists in a package outside the load is not checked, and a type declared only in a file the build selection excludes is not reported as removed. glippy wire records the union of every analysis target. Types in generated files are compared and reported there, and findings go only to the files the lint run targets; a field declared outside the type's own declaration, as in type Order api.Order, is reported at the type's name.",
	"Generic types and types declared inside functions are not recorded.",
	"No fix is offered: whether to restore the old shape or accept the change by regenerating the contract with glippy wire is a decision.",
}

func (rule wireContractRule) Metadata() Metadata {
	switch rule.mode {
	case wireTypes:
		return Metadata{
			ID: "changed-wire-type",
			Summary: "detects encoded struct fields whose type, tag options or non-json encoding differ from the committed wire contract",
			Documentation: "Changing an encoded field from int32 to int64 or from one struct to another, dropping omitempty, adding json's string option, or renaming or removing a field under an xml, yaml, toml, db, bson or msgpack tag can change what clients and stored documents see. This rule compares each field the wire contract records, matched by encoded name, with the current code and reports a changed type, changed options, and a renamed or removed field under a key other than json. Options are compared after dropping those that have no effect: unknown json and xml options, omitempty on a struct that is not a pointer, and json's string on anything but a bool, number or string. Some of these changes keep the encoded form, such as an int widened within its range, and encoders other than encoding/json read tags in their own ways, so the rule is in the suspicious preset; changed-wire-tag reports removed and renamed json fields and removed types, and wire-contract-out-of-date reports a stale contract.",
			DefaultSeverity: SeverityWarn,
			Presets: []Preset{PresetSuspicious},
			MinimumGoVersion: "1.25",
			Requirement: RequireTypes,
			RunOnGenerated: true,
			Categories: []Category{CategoryCorrectness, CategorySuspicious},
			KnownLimitations: wireCommonLimitations,
			Examples: []Example{
				{
					Title: "Keep the recorded type",
					Incorrect: "//glippy:wire\ntype Order struct {\n\tTotal int32 `json:\"total\"` // the contract records int64\n}",
					Correct: "//glippy:wire\ntype Order struct {\n\tTotal int64 `json:\"total\"`\n}",
				},
			},
		}
	case wireStale:
		packages := StringsOption([]string{})
		return Metadata{
			ID: "wire-contract-out-of-date",
			Summary: "detects encoded struct fields and types that the committed wire contract does not record",
			Documentation: "A wire contract only protects the shape it records. This rule reports an encoded field of a recorded type that the contract does not list, a type marked //glippy:wire or matched by the packages option that it does not list, and a recorded type that is no longer marked or matched, so every change to an encoded shape shows up as a reviewed change to the contract file. Run glippy wire to regenerate it. Additions do not break clients, so the rule is in the opt-in restriction preset; changed-wire-tag and changed-wire-type report breaking differences.",
			DefaultSeverity: SeverityWarn,
			Presets: []Preset{PresetRestriction},
			MinimumGoVersion: "1.25",
			Requirement: RequireTypes,
			RunOnGenerated: true,
			Categories: []Category{CategoryMaintainability},
			Options: []OptionMetadata{
				{
					Name: "packages",
					Summary: "exact import paths or trailing /... trees whose exported, non-generic struct types with at least one json, xml, yaml, toml, db, bson or msgpack tag belong in the wire contract, in addition to types marked //glippy:wire; glippy wire reads the same option",
					Kind: OptionStrings,
					Default: &packages,
				},
			},
			KnownLimitations: wireCommonLimitations,
			Examples: []Example{
				{
					Title: "Regenerate the contract after adding a field",
					Incorrect: "//glippy:wire\ntype Order struct {\n\tID   string `json:\"id\"`\n\tNote string `json:\"note\"` // not in the contract yet\n}",
					Correct: "glippy wire > wire.toml",
				},
			},
		}
	default:
		return Metadata{
			ID: "changed-wire-tag",
			Summary: "detects removed wire types and removed or renamed json fields against the committed wire contract",
			Documentation: "Renaming json:\"order_id\" to json:\"orderId\", dropping omitempty, or removing an encoded field or type breaks every client and stored document that still uses the old shape, and nothing fails to compile. A wire contract, printed by glippy wire and selected in analysis.contract-files, records for each struct type and each json, xml, yaml, toml, db, bson or msgpack key the encoded name, tag options and type of every field. This rule compares the loaded types with it and reports only exact breaks: a removed or no longer struct type, and a json field that was removed, is no longer encoded or encodes under another name. Entries are matched by encoded name first, so renaming only the Go field keeps the wire shape and is not reported. A type missing only because the build selection excludes its file is not reported. Regenerating the contract accepts a deliberate break. changed-wire-type reports changed types and options and changes under other keys, and wire-contract-out-of-date reports a stale contract.",
			DefaultSeverity: SeverityWarn,
			Presets: []Preset{PresetCorrectness},
			MinimumGoVersion: "1.25",
			Requirement: RequireTypes,
			RunOnGenerated: true,
			Categories: []Category{CategoryCorrectness},
			KnownLimitations: wireCommonLimitations,
			Examples: []Example{
				{
					Title: "Keep the recorded encoded name",
					Incorrect: "//glippy:wire\ntype Order struct {\n\tID string `json:\"orderId\"` // the contract records \"order_id\"\n}",
					Correct: "//glippy:wire\ntype Order struct {\n\tID string `json:\"order_id\"`\n}",
				},
			},
		}
	}
}

// wireSpec is one package-level type declaration and the file it is in.
type wireSpec struct {
	file PackageFile
	spec *ast.TypeSpec
	object *types.TypeName
}

func (rule wireContractRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf("%s requires type information", rule.Metadata().ID)
	}
	prefix := ctx.Package().Path() + "."
	contracted := make(map[string]contracts.WireType)
	for _, wire := range ctx.WireTypes() {
		if name, ok := strings.CutPrefix(wire.Symbol, prefix);
			ok && token.IsIdentifier(name) {
			contracted[name] = wire
		}
	}
	packages, _ := ctx.StringsOption("packages")
	// Every file of the package declares types, including generated ones
	// that glippy wire records; findings go only to target files.
	specs := make(map[string]wireSpec)
	selected := make(map[string]bool)
	var first *PackageFile
	for _, file := range ctx.Files() {
		if file.Syntax() == nil ||
			file.Source() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		// A removed type is reported in the first hand-written target,
		// or a generated one when the package has no other.
		if file.Target() &&
			(first == nil ||
				first.Source().Metadata().Generated &&
					!file.Source().Metadata().Generated) {
			first = &file
		}
		for _, declaration := range file.Syntax().Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.TYPE {
				continue
			}
			for _, spec := range general.Specs {
				typeSpec := spec.(*ast.TypeSpec)
				object, _ := ctx.Info().Defs[typeSpec.Name].(*types.TypeName)
				specs[typeSpec.Name.Name] = wireSpec{
					file: file,
					spec: typeSpec,
					object: object,
				}
			}
		}
		if rule.mode == wireStale {
			for _, spec := range
				WireTypeSpecs(
					ctx.Info(),
					file.Syntax(),
					ctx.Package().Path(),
					packages,
				) {
				selected[spec.Name.Name] = true
			}
		}
	}
	reporter := wireReporter{info: ctx.Info(), findings: make([]PackageFinding, 0)}
	names := make([]string, 0, len(specs))
	for name := range specs {
		names = append(names, name)
	}
	slices.Sort(names)
	if rule.mode == wireStale {
		for _, name := range names {
			if selected[name] && !hasKey(contracted, name) {
				reporter.at(
					specs[name].file,
					specs[name].spec.Name,
					"unrecorded-wire-type",
					fmt.Sprintf(
						"type %s belongs in the wire contract, but the contract does not record it",
						name,
					),
				)
			}
		}
	}
	contractedNames := make([]string, 0, len(contracted))
	for name := range contracted {
		contractedNames = append(contractedNames, name)
	}
	slices.Sort(contractedNames)
	for _, name := range contractedNames {
		found, declared := specs[name]
		structure, isStruct := (*types.Struct)(nil), false
		if declared && found.object != nil {
			structure, isStruct = found.object.Type().Underlying().(*types.Struct)
		}
		generic := declared && found.spec.TypeParams != nil
		switch {
		case !declared:
			// A type another build target compiles is not gone.
			if rule.mode == wireBreaks &&
				first != nil &&
				!ctx.ConstrainedTypeName(name) {
				reporter.at(
					*first,
					first.Syntax().Name,
					"removed-wire-type",
					fmt.Sprintf(
						"type %s, recorded in the wire contract, no longer exists",
						name,
					),
				)
			}
		case !isStruct:
			if rule.mode == wireBreaks {
				reporter.at(
					found.file,
					found.spec.Name,
					"removed-wire-type",
					fmt.Sprintf(
						"type %s, recorded in the wire contract, is no longer a struct",
						name,
					),
				)
			}
		default:
			if rule.mode == wireStale && !selected[name] {
				reason := fmt.Sprintf(
					"is no longer marked %s or in a package the packages option matches",
					WireDirective,
				)
				switch {
				case generic:
					reason = "is now generic, and the contract records only non-generic types"
				case found.spec.Assign.IsValid():
					reason = "is now an alias, whose shape the contract records under the type it names"
				case wirePackageMatched(ctx.Package().Path(), packages):
					reason = fmt.Sprintf(
						"is not marked %s and has no json, xml, yaml, toml, db, bson or msgpack tag left on its own fields, so the packages option no longer selects it",
						WireDirective,
					)
				}
				reporter.at(
					found.file,
					found.spec.Name,
					"unselected-wire-type",
					fmt.Sprintf(
						"type %s is recorded in the wire contract but %s",
						name,
						reason,
					),
				)
			}
			// A type with another declaration in a file the build
			// excludes is defined per target; the contract records one
			// target's shape, so comparing this one would be a guess. A
			// generic type is compared where every instantiation encodes
			// alike, and its fields are not stale, since regenerating the
			// contract drops it.
			if !ctx.ConstrainedTypeName(name) && !(generic && rule.mode == wireStale) {
				compareWireType(
					rule.mode,
					&reporter,
					found,
					structure,
					contracted[name],
					generic,
				)
			}
		}
	}
	if reporter.failure != nil {
		return nil, reporter.failure
	}
	return reporter.findings, nil
}

func hasKey(contracted map[string]contracts.WireType, name string) bool {
	_, found := contracted[name]
	return found
}

// compareWireType reports the differences between a struct's encoded shape
// and its recorded contract that the mode owns. A recorded entry matches the
// current entry with the same key and encoded name, or else the one with the
// same key and Go field path.
func compareWireType(
	mode wireRuleMode,
	reporter *wireReporter,
	found wireSpec,
	structure *types.Struct,
	wire contracts.WireType,
	generic bool,
) {
	current := contracts.WireEntries(structure)
	used := make([]bool, len(current))
	// variable lists the keys under which a field of a generic type
	// tagged ",inline" holds a type parameter, so the encoded names depend
	// on the instantiation.
	variable := make([]string, 0)
	for index := range structure.NumFields() {
		if !generic || !variesByInstantiation(structure.Field(index).Type()) {
			continue
		}
		tag := reflect.StructTag(structure.Tag(index))
		for _, key := range contracts.WireKeys[1:] {
			value, _ := tag.Lookup(key)
			_, options, _ := strings.Cut(value, ",")
			if slices.Contains(strings.Split(options, ","), "inline") {
				variable = append(variable, key)
			}
		}
	}
	match := func(want contracts.WireField, sameName bool) int {
		for index, entry := range current {
			if used[index] || entry.Key != want.Key {
				continue
			}
			if sameName && entry.Name == want.Name ||
				!sameName && entry.Field == want.Field {
				return index
			}
		}
		return -1
	}
	for _, want := range wire.Fields {
		// A json key change breaks clients exactly; a change under another
		// key, whose encoders differ in how they read tags, is suspicious.
		owner := wireTypes
		if want.Key == "json" {
			owner = wireBreaks
		}
		index := match(want, true)
		renamed := false
		if index < 0 {
			index, renamed = match(want, false), true
		}
		if index < 0 {
			// A type parameter inlined under the key adds fields that
			// depend on the instantiation.
			if mode == owner && !slices.Contains(variable, want.Key) {
				reportRemovedWireField(reporter, found, structure, want)
			}
			continue
		}
		used[index] = true
		got := current[index]
		if renamed && mode == owner {
			reporter.atField(
				found,
				got.Anchor,
				"renamed-wire-field",
				fmt.Sprintf(
					"field %s is encoded under its %s key as %q, but the wire contract records %q",
					got.Field,
					want.Key,
					got.Name,
					want.Name,
				),
			)
		}
		// The type and options of a generic type's field that holds a type
		// parameter depend on the instantiation.
		if mode != wireTypes || generic && variesByInstantiation(got.Var.Type()) {
			continue
		}
		recorded := contracts.NormalizeWireOptions(want.Key, want.Options, got.Var.Type())
		if !slices.Equal(got.Options, recorded) {
			reporter.atField(
				found,
				got.Anchor,
				"changed-wire-options",
				fmt.Sprintf(
					"field %s has %s tag options [%s], but the wire contract records [%s]",
					got.Field,
					want.Key,
					strings.Join(got.Options, ","),
					strings.Join(recorded, ","),
				),
			)
		}
		if got.Type != contracts.NormalizeWireType(want.Type) {
			reporter.atField(
				found,
				got.Anchor,
				"changed-wire-type",
				fmt.Sprintf(
					"field %s has type %s, but the wire contract records %s",
					got.Field,
					got.Type,
					want.Type,
				),
			)
		}
	}
	if mode != wireStale {
		return
	}
	for index, entry := range current {
		if used[index] {
			continue
		}
		reporter.atField(
			found,
			entry.Anchor,
			"unrecorded-wire-field",
			fmt.Sprintf(
				"field %s is encoded under its %s key as %q, but the wire contract does not record it",
				entry.Field,
				entry.Key,
				entry.Name,
			),
		)
	}
}

// variesByInstantiation reports whether a field type of a generic struct
// holds a type parameter anywhere, so its encoding depends on the
// instantiation. Aliases are resolved at every level, and named types are
// followed through their type arguments only.
func variesByInstantiation(type_ types.Type) bool {
	var parts []types.Type
	switch value := types.Unalias(type_).(type) {
	case *types.TypeParam:
		return true
	case *types.Named:
		for index := range value.TypeArgs().Len() {
			parts = append(parts, value.TypeArgs().At(index))
		}
	case *types.Map:
		parts = []types.Type{value.Key(), value.Elem()}
	case interface {
		Elem() types.Type
	}:
		parts = []types.Type{value.Elem()}
	case *types.Struct:
		for field := range value.Fields() {
			parts = append(parts, field.Type())
		}
	case *types.Signature:
		for _, tuple := range []*types.Tuple{value.Params(), value.Results()} {
			for variable := range tuple.Variables() {
				parts = append(parts, variable.Type())
			}
		}
	case *types.Interface:
		for method := range value.Methods() {
			parts = append(parts, method.Type())
		}
		parts = slices.AppendSeq(parts, value.EmbeddedTypes())
	case *types.Union:
		for index := range value.Len() {
			parts = append(parts, value.Term(index).Type())
		}
	}
	return slices.ContainsFunc(parts, variesByInstantiation)
}

// reportRemovedWireField reports a recorded entry that no current field
// matches: at the field when it still exists but is no longer encoded under
// the key, and at the type when it is gone.
func reportRemovedWireField(
	reporter *wireReporter,
	found wireSpec,
	structure *types.Struct,
	want contracts.WireField,
) {
	for index := range structure.NumFields() {
		field := structure.Field(index)
		if field.Name() != want.Field {
			continue
		}
		reporter.atField(
			found,
			field,
			"removed-wire-field",
			fmt.Sprintf(
				"field %s is no longer encoded under its %s key as %q, as the wire contract records",
				want.Field,
				want.Key,
				want.Name,
			),
		)
		return
	}
	reporter.at(
		found.file,
		found.spec.Name,
		"removed-wire-field",
		fmt.Sprintf(
			"field %s, encoded under its %s key as %q in the wire contract, was removed from %s",
			want.Field,
			want.Key,
			want.Name,
			found.spec.Name.Name,
		),
	)
}

// WireTypeSpecs returns the struct type declarations of a file that belong
// in the wire contract: package-level, exported, non-generic, and marked
// with //glippy:wire, or declared in a package the patterns match with at
// least one wire tag on their own fields.
func WireTypeSpecs(
	info *types.Info,
	file *ast.File,
	packagePath string,
	patterns []string,
) []*ast.TypeSpec {
	matched := wirePackageMatched(packagePath, patterns)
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
			if marked || matched && hasWireTag(structure) {
				specs = append(specs, typeSpec)
			}
		}
	}
	return specs
}

// wirePackageMatched reports whether a packages option pattern, an exact
// import path or a trailing /... tree, matches the package.
func wirePackageMatched(packagePath string, patterns []string) bool {
	return slices.ContainsFunc(
		patterns,
		func(pattern string) bool {
			tree, isTree := strings.CutSuffix(pattern, "/...")
			return packagePath == pattern ||
				isTree &&
					(packagePath == tree ||
						strings.HasPrefix(packagePath, tree + "/"))
		},
	)
}

// hasWireTag reports whether one of a struct's own fields has a tag for a
// wire key.
func hasWireTag(structure *types.Struct) bool {
	for index := range structure.NumFields() {
		tag := reflect.StructTag(structure.Tag(index))
		for _, key := range contracts.WireKeys {
			if _, present := tag.Lookup(key); present {
				return true
			}
		}
	}
	return false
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

// wireReporter collects findings in target files.
type wireReporter struct {
	info *types.Info
	findings []PackageFinding
	failure error
}

// atField reports at a field of the type's own declaration, or at the
// type's name when the field is declared elsewhere: in another file, or in
// the package of a type the declaration names, as in type Order api.Order.
func (r *wireReporter) atField(found wireSpec, field *types.Var, key, message string) {
	if r.failure != nil || !found.file.Target() {
		return
	}
	if !ownStructField(r.info, found.spec, field) {
		r.at(found.file, found.spec.Name, key, message)
		return
	}
	range_, err := found.file.PositionRange(
		field.Pos(),
		field.Pos() + token.Pos(len(field.Name())),
	)
	r.add(found.file, range_, err, key, message)
}

// ownStructField reports whether a field is declared in the struct type of
// the declaration itself, rather than in a type the declaration names.
func ownStructField(info *types.Info, spec *ast.TypeSpec, field *types.Var) bool {
	structure, ok := spec.Type.(*ast.StructType)
	if !ok {
		return false
	}
	return slices.ContainsFunc(
		structure.Fields.List,
		func(declared *ast.Field) bool {
			names := declared.Names
			if len(names) == 0 {
				names = []*ast.Ident{embeddedFieldName(declared.Type)}
			}
			return slices.ContainsFunc(
				names,
				func(name *ast.Ident) bool {
					return info.Defs[name] == field
				},
			)
		},
	)
}

// embeddedFieldName returns the identifier that names an embedded field:
// the type name, without a pointer, package qualifier or type arguments.
func embeddedFieldName(expression ast.Expr) *ast.Ident {
	for {
		switch current := expression.(type) {
		case *ast.StarExpr:
			expression = current.X
		case *ast.IndexExpr:
			expression = current.X
		case *ast.IndexListExpr:
			expression = current.X
		case *ast.SelectorExpr:
			return current.Sel
		default:
			identifier, _ := expression.(*ast.Ident)
			return identifier
		}
	}
}

func (r *wireReporter) at(file PackageFile, node ast.Node, key, message string) {
	if r.failure != nil || !file.Target() {
		return
	}
	range_, err := file.Range(node)
	r.add(file, range_, err, key, message)
}

func (r *wireReporter) add(file PackageFile, range_ source.Range, err error, key, message string) {
	if err != nil {
		r.failure = err
		return
	}
	r.findings = append(
		r.findings,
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
