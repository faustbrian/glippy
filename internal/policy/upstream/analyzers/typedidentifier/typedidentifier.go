// Package typedidentifier reports domain identifiers declared with a bare
// primitive type instead of a named identifier type.
//
// Use New with the governed domain package trees. In those packages, outside
// _test.go files and allowed packages, the analyzer inspects the exported API:
// parameters and named results of exported functions, exported methods of
// exported types, and exported methods of exported interfaces; and exported
// fields of exported struct types, including fields of anonymous structs nested
// directly in them. A declaration is reported when the last camel-case or
// underscore word of its name is id, uuid or key, in any letter case, or an
// upper-case final word ends in ID or KEY after at least three letters, such
// as CustomerVATID, other than a credential key such as APIKey or SigningKey,
// and its type is string, int, int64, uint64, []byte, a UUID type of a uuid package,
// one pointer to any of those, or an alias of one. A named type such as
// type ShipmentID string is the remedy and is never reported.
//
// A reasoned //analysis:untyped-identifier marker on its own line immediately
// above the field, parameter, function or type declaration exempts the
// declarations under it. A marker without a reason is reported and exempts
// nothing.
//
// Analyzer descriptors and Rule metadata are exported mutable records. Configure
// before execution and do not mutate descriptors or shared metadata concurrently.
// Checks use supplied syntax/types; package loading and policy enforcement belong
// to the caller or driver, not this package.
package typedidentifier

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
	"golang.org/x/tools/go/analysis"
)

const (
	ruleID = "domain/typed-identifier"
	markerPrefix = "//analysis:untyped-identifier"
)

// Options configures the governed domain packages and their exempt subsets.
type Options struct {
	// Packages lists exact import paths or trailing /... package trees whose
	// exported API is governed; nil leaves the analyzer inactive.
	Packages []string
	// AllowedPackages lists exact import paths or trailing /... trees inside
	// Packages, such as wire DTO or generated packages, that are not inspected.
	AllowedPackages []string
}

// Rule is the stable metadata for typed domain identifier policy.
var Rule = shared.Rule{
	ID: ruleID,
	Category: shared.CategoryDomain,
	Severity: shared.SeverityWarning,
	DefaultStatus: shared.StatusAdvisory,
	Rationale: "Identifiers declared as bare strings or integers are interchangeable, " +
		"so a swapped shipment and order ID compiles and becomes a data bug.",
	Remediation: "Declare a named identifier type such as type ShipmentID string, or mark a " +
		"reviewed wire declaration with //analysis:untyped-identifier and a reason.",
	IntroducedVersion: "1.4.0",
	Configuration: shared.ConfigurationSchema{
		Properties: map[string]shared.ConfigurationProperty{
			"typed_identifier_packages": {
				Type: shared.ConfigurationArray,
				Description: "Exact packages or trailing /... trees of governed domain packages.",
			},
			"typed_identifier_allowed_packages": {
				Type: shared.ConfigurationArray,
				Description: "Exact packages or trailing /... trees inside the domain packages that are not inspected.",
			},
		},
	},
}

// Analyzer is inactive until domain packages are explicitly configured.
var Analyzer, _ = New(Options{})

type packagePattern struct {
	prefix string
	tree bool
}

// New validates package patterns and constructs an analyzer. Every allowed
// package must lie inside a governed package. Configuration collections are
// copied into the analyzer; pass syntax/type data is borrowed for each run. No
// caller collection is mutated.
func New(options Options) (*analysis.Analyzer, error) {
	governed, err := compilePatterns(options.Packages, "typed identifier package")
	if err != nil {
		return nil, err
	}
	allowed, err := compilePatterns(options.AllowedPackages, "typed identifier allowed package")
	if err != nil {
		return nil, err
	}
	for index, pattern := range allowed {
		if !containedBy(governed, pattern) {
			return nil, fmt.Errorf(
				"typed identifier allowed package %q is outside every typed identifier package",
				options.AllowedPackages[index],
			)
		}
	}

	return &analysis.Analyzer{
		Name: "typedidentifier",
		Doc: Rule.Rationale,
		Run: func(pass *analysis.Pass) (any, error) {
			if governs(governed, pass.Pkg.Path()) &&
				!governs(allowed, pass.Pkg.Path()) {
				run(pass)
			}
			return nil, nil
		},
	}, nil
}

func compilePatterns(values []string, label string) ([]packagePattern, error) {
	patterns := make([]packagePattern, 0, len(values))
	for _, value := range values {
		pattern, err := compilePattern(value)
		if err != nil {
			return nil, fmt.Errorf("%s %q: %w", label, value, err)
		}
		for _, existing := range patterns {
			if pattern.overlaps(existing) {
				return nil, fmt.Errorf("%s %q overlaps another entry", label, value)
			}
		}
		patterns = append(patterns, pattern)
	}
	return patterns, nil
}

type checker struct {
	pass *analysis.Pass
	markers map[int]struct{}
}

func run(pass *analysis.Pass) {
	for _, file := range pass.Files {
		if !strings.HasSuffix(pass.Fset.Position(file.Pos()).Filename, "_test.go") {
			checkFile(pass, file)
		}
	}
}

func checkFile(pass *analysis.Pass, file *ast.File) {
	check := checker{pass: pass, markers: markersByLine(pass, file)}
	for _, declaration := range file.Decls {
		switch declaration := declaration.(type) {
		case *ast.FuncDecl:
			if exportedFunction(declaration) {
				check.signature(declaration.Type, check.marked(declaration.Pos()))
			}
		case *ast.GenDecl:
			check.types(declaration)
		}
	}
}

// exportedFunction reports whether a function, or a method and its receiver's
// base type, are exported.
func exportedFunction(declaration *ast.FuncDecl) bool {
	if !declaration.Name.IsExported() {
		return false
	}
	if declaration.Recv == nil {
		return true
	}
	receiver := declaration.Recv.List[0].Type
	if star, ok := receiver.(*ast.StarExpr); ok {
		receiver = star.X
	}
	switch base := receiver.(type) {
	case *ast.IndexExpr:
		receiver = base.X
	case *ast.IndexListExpr:
		receiver = base.X
	}
	identifier, ok := receiver.(*ast.Ident)
	return ok && identifier.IsExported()
}

func (check checker) types(declaration *ast.GenDecl) {
	for _, spec := range declaration.Specs {
		typeSpec, ok := spec.(*ast.TypeSpec)
		if ok && typeSpec.Name.IsExported() {
			check.typeSpec(typeSpec)
		}
	}
}

func (check checker) typeSpec(typeSpec *ast.TypeSpec) {
	marked := check.marked(typeSpec.Pos())
	switch typeExpression := typeSpec.Type.(type) {
	case *ast.StructType:
		check.structFields(typeExpression, marked)
	case *ast.InterfaceType:
		for _, method := range typeExpression.Methods.List {
			signature, ok := method.Type.(*ast.FuncType)
			if ok && method.Names[0].IsExported() {
				check.signature(signature, marked || check.marked(method.Pos()))
			}
		}
	}
}

func (check checker) structFields(structType *ast.StructType, marked bool) {
	for _, field := range structType.Fields.List {
		fieldMarked := marked || check.marked(field.Pos())
		exported := false
		for _, name := range field.Names {
			if name.IsExported() {
				exported = true
				check.declaration(name, field.Type, "field", fieldMarked)
			}
		}
		// An anonymous struct is part of the exported API only through an
		// exported field.
		if nested, ok := field.Type.(*ast.StructType); ok && exported {
			check.structFields(nested, fieldMarked)
		}
	}
}

func (check checker) signature(signature *ast.FuncType, marked bool) {
	check.fields(signature.Params, "parameter", marked)
	check.fields(signature.Results, "result", marked)
}

func (check checker) fields(fields *ast.FieldList, kind string, marked bool) {
	if fields == nil {
		return
	}
	for _, field := range fields.List {
		fieldMarked := marked || check.marked(field.Pos())
		for _, name := range field.Names {
			check.declaration(name, field.Type, kind, fieldMarked)
		}
	}
}

// marked reports whether a reasoned marker stands on the line above position.
func (check checker) marked(position token.Pos) bool {
	_, ok := check.markers[check.pass.Fset.Position(position).Line - 1]
	return ok
}

func (check checker) declaration(name *ast.Ident, expression ast.Expr, kind string, marked bool) {
	if marked || !identifierName(name.Name) {
		return
	}
	declared := check.pass.TypesInfo.TypeOf(expression)
	if declared == nil || !bareType(declared) {
		return
	}
	check.pass.Reportf(
		name.Pos(),
		"%s: %s %s has bare type %s; declare a named identifier type",
		ruleID,
		kind,
		name.Name,
		types.TypeString(declared, types.RelativeTo(check.pass.Pkg)),
	)
}

// credentialQualifiers precede Key in names of secrets, such as APIKey or
// SigningKey, which are credentials rather than identifiers.
var credentialQualifiers = []string{
	"access",
	"aes",
	"api",
	"client",
	"encryption",
	"hmac",
	"jwt",
	"master",
	"private",
	"public",
	"secret",
	"session",
	"signing",
	"ssh",
}

// identifierName reports whether the last camel-case or underscore word of the
// name is id, uuid or key, in any letter case, and a key is not a credential.
func identifierName(name string) bool {
	head, last := splitUpperSuffix(splitLastWord(name))
	if strings.EqualFold(last, "id") || strings.EqualFold(last, "uuid") {
		return true
	}
	if !strings.EqualFold(last, "key") {
		return false
	}
	_, qualifier := splitLastWord(strings.TrimSuffix(head, "_"))
	for _, credential := range credentialQualifiers {
		if strings.EqualFold(qualifier, credential) {
			return false
		}
	}
	return true
}

// splitUpperSuffix splits a trailing ID or KEY off an upper-case final word
// with at least three letters before it, so CustomerVATID ends in ID and
// SKUKEY in KEY while PAID and VOID stay whole words. A final word with a
// lower-case letter never ends in upper case, so only upper-case runs split.
func splitUpperSuffix(head, last string) (string, string) {
	for _, suffix := range [...]string{"ID", "KEY"} {
		if cut, found := strings.CutSuffix(last, suffix); found && len(cut) >= 3 {
			return head + cut, suffix
		}
	}
	return head, last
}

// splitLastWord splits off the final camel-case or underscore word without
// allocating. An upper-case run is one word, so ShipmentID ends in ID and
// HTTPKey in Key.
func splitLastWord(name string) (string, string) {
	start := 0
	var previous rune
	for index, current := range name {
		if current == '_' {
			start = index + 1
		} else if unicode.IsUpper(current) {
			next, _ := utf8.DecodeRuneInString(name[index + utf8.RuneLen(current):])
			if !unicode.IsUpper(previous) || unicode.IsLower(next) {
				start = index
			}
		}
		previous = current
	}
	return name[:start], name[start:]
}

// bareType accepts the primitive identifier representations, one pointer to
// one, and aliases of either; named types are the remedy.
func bareType(declared types.Type) bool {
	declared = types.Unalias(declared)
	if pointer, ok := declared.(*types.Pointer); ok {
		declared = types.Unalias(pointer.Elem())
	}
	switch declared := declared.(type) {
	case *types.Basic:
		switch declared.Kind() {
		case types.String, types.Int, types.Int64, types.Uint64:
			return true
		}
	case *types.Slice:
		element, ok := types.Unalias(declared.Elem()).(*types.Basic)
		return ok && element.Kind() == types.Byte
	case *types.Named:
		return uuidType(declared.Obj())
	}
	return false
}

// uuidType matches a type named UUID declared by a uuid package at any module
// major version, such as github.com/google/uuid, github.com/gofrs/uuid/v5 or
// github.com/satori/go.uuid.
func uuidType(object *types.TypeName) bool {
	// Universe types have no package, and none of them is named UUID.
	if object.Name() != "UUID" {
		return false
	}
	packagePath := object.Pkg().Path()
	if majorVersion(path.Base(packagePath)) {
		packagePath = path.Dir(packagePath)
	}
	element := path.Base(packagePath)
	return element == "uuid" || element == "go.uuid"
}

func majorVersion(element string) bool {
	digits, ok := strings.CutPrefix(element, "v")
	return ok && digits != "" && strings.Trim(digits, "0123456789") == ""
}

// markersByLine indexes reasoned markers by their own line. Only a marker on a
// line without code counts, so a trailing comment never applies to the next
// declaration. A marker without a reason is reported and exempts nothing.
func markersByLine(pass *analysis.Pass, file *ast.File) map[int]struct{} {
	var markers map[int]struct{}
	var code map[int]struct{}
	for _, group := range file.Comments {
		for _, comment := range group.List {
			rest, ok := strings.CutPrefix(comment.Text, markerPrefix)
			if !ok || (rest != "" && rest[0] != ' ' && rest[0] != '\t') {
				continue
			}
			// Most files carry no marker, so code lines are indexed lazily.
			if code == nil {
				code = codeLines(pass.Fset, file)
				markers = make(map[int]struct{})
			}
			line := pass.Fset.Position(comment.Slash).Line
			if _, shared := code[line]; !shared {
				if strings.TrimSpace(rest) == "" {
					pass.Reportf(
						comment.Slash,
						"%s: %s marker without a reason",
						ruleID,
						markerPrefix,
					)
				} else {
					markers[line] = struct{}{}
				}
			}
		}
	}
	return markers
}

// codeLines records every line on which a syntax node starts or ends.
func codeLines(fset *token.FileSet, file *ast.File) map[int]struct{} {
	lines := make(map[int]struct{})
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch node.(type) {
			case nil, *ast.CommentGroup, *ast.Comment:
				return false
			}
			lines[fset.Position(node.Pos()).Line] = struct{}{}
			lines[fset.Position(node.End()).Line] = struct{}{}
			return true
		},
	)
	return lines
}

// containedBy reports whether a governed pattern covers every package the
// allowed pattern names; an allowed tree needs a governing tree.
func containedBy(governed []packagePattern, allowed packagePattern) bool {
	for _, pattern := range governed {
		if pattern.matches(allowed.prefix) && (pattern.tree || !allowed.tree) {
			return true
		}
	}
	return false
}

func governs(packages []packagePattern, packagePath string) bool {
	for _, pattern := range packages {
		if pattern.matches(packagePath) {
			return true
		}
	}
	return false
}

func compilePattern(value string) (packagePattern, error) {
	if value == "" || strings.Contains(value, "*") {
		return packagePattern{}, errors.New(
			"pattern must be exact or use a package-tree suffix",
		)
	}
	tree := strings.HasSuffix(value, "/...")
	prefix := strings.TrimSuffix(value, "/...")
	if strings.Contains(prefix, "...") ||
		path.Clean(prefix) != prefix ||
		strings.HasPrefix(prefix, "/") ||
		prefix == "." {
		return packagePattern{}, errors.New("pattern must be a clean import path")
	}

	return packagePattern{prefix: prefix, tree: tree}, nil
}

func (pattern packagePattern) matches(value string) bool {
	return value == pattern.prefix ||
		(pattern.tree && strings.HasPrefix(value, pattern.prefix + "/"))
}

func (pattern packagePattern) overlaps(other packagePattern) bool {
	return pattern.matches(other.prefix) || other.matches(pattern.prefix)
}
