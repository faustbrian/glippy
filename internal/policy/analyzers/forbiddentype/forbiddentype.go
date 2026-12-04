// Package forbiddentype reports configured named types used in the packages
// that match a structural package pattern, such as sync.Mutex in model
// packages.
package forbiddentype

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"strings"
	"unicode"

	"golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/policy"
	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
)

const ruleID = "architecture/forbidden-type-in-package"

// maxEntries bounds the configured entries and each entry's lists.
const maxEntries = 1024

// Rule is the stable metadata for forbidden types in matching packages.
var Rule = shared.Rule{
	ID: ruleID,
	Category: shared.CategoryArchitecture,
	Severity: shared.SeverityError,
	DefaultStatus: shared.StatusAdvisory,
	Rationale: "Configured types used in matching packages break the agreed package responsibilities.",
	Remediation: "Move the state or behavior that needs the type into a package where it is allowed.",
	IntroducedVersion: "1.2.0",
}

type typeKey struct {
	packagePath string
	name string
}

func (k typeKey) String() string {
	return k.packagePath + "." + k.name
}

type compiledEntry struct {
	patterns []policy.PackagePattern
	types []typeKey
	reason string
}

// New validates the forbidden-types policy and constructs an analyzer.
func New(entries []policy.ForbiddenTypePolicy) (*analysis.Analyzer, error) {
	if len(entries) > maxEntries {
		return nil, fmt.Errorf("forbidden-types accepts at most %d entries", maxEntries)
	}
	compiled := make([]compiledEntry, 0, len(entries))
	for index, entry := range entries {
		current, err := compileEntry(entry)
		if err != nil {
			return nil, fmt.Errorf("forbidden-types entry %d: %w", index, err)
		}
		compiled = append(compiled, current)
	}
	return &analysis.Analyzer{
		Name: "forbiddentype",
		Doc: Rule.Rationale,
		Run: func(pass *analysis.Pass) (any, error) {
			forbidden := forbiddenIn(compiled, pass.Pkg.Path())
			if len(forbidden) != 0 {
				for _, file := range pass.Files {
					inspectFile(pass, file, forbidden)
				}
			}
			return nil, nil
		},
	}, nil
}

func compileEntry(entry policy.ForbiddenTypePolicy) (compiledEntry, error) {
	if len(entry.Packages) == 0 || len(entry.Packages) > maxEntries {
		return compiledEntry{}, fmt.Errorf(
			"packages must list 1 to %d patterns",
			maxEntries,
		)
	}
	if len(entry.Types) == 0 || len(entry.Types) > maxEntries {
		return compiledEntry{}, fmt.Errorf("types must list 1 to %d types", maxEntries)
	}
	reason := strings.TrimSpace(entry.Reason)
	if reason == "" {
		return compiledEntry{}, errors.New("reason is required")
	}
	compiled := compiledEntry{reason: reason}
	for _, pattern := range entry.Packages {
		parsed, err := policy.ParsePackagePattern(pattern)
		if err != nil {
			return compiledEntry{}, fmt.Errorf("%q: %w", pattern, err)
		}
		compiled.patterns = append(compiled.patterns, parsed)
	}
	seen := make(map[typeKey]struct{}, len(entry.Types))
	for _, name := range entry.Types {
		key, err := parseType(name)
		if err != nil {
			return compiledEntry{}, err
		}
		if _, duplicate := seen[key]; duplicate {
			return compiledEntry{}, fmt.Errorf("type %q is listed twice", name)
		}
		seen[key] = struct{}{}
		compiled.types = append(compiled.types, key)
	}
	return compiled, nil
}

func parseType(name string) (typeKey, error) {
	dot := strings.LastIndex(name, ".")
	if dot <= 0 || dot < strings.LastIndex(name, "/") {
		return typeKey{}, fmt.Errorf("type %q must be written as import/path.Name", name)
	}
	key := typeKey{packagePath: name[:dot], name: name[dot + 1:]}
	if key == (typeKey{packagePath: "unsafe", name: "Pointer"}) {
		return typeKey{}, errors.New(
			"type \"unsafe.Pointer\" is not a named type; use security/no-unsafe",
		)
	}
	if !token.IsIdentifier(key.name) ||
		strings.ContainsFunc(key.packagePath, invalidPathRune) ||
		path.Clean(key.packagePath) != key.packagePath ||
		strings.HasPrefix(key.packagePath, "/") ||
		strings.ContainsAny(key.packagePath, "*{}") ||
		strings.Contains(key.packagePath, "...") {
		return typeKey{}, fmt.Errorf("type %q must be written as import/path.Name", name)
	}
	return key, nil
}

// forbiddenIn returns the types forbidden in packagePath, each with the reason
// of the first matching entry in configuration order.
func forbiddenIn(entries []compiledEntry, packagePath string) map[typeKey]string {
	forbidden := make(map[typeKey]string)
	for _, entry := range entries {
		matched := false
		for _, pattern := range entry.patterns {
			if _, ok := pattern.Match(packagePath); ok {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		for _, key := range entry.types {
			if _, found := forbidden[key]; !found {
				forbidden[key] = entry.reason
			}
		}
	}
	return forbidden
}

func inspectFile(pass *analysis.Pass, file *ast.File, forbidden map[typeKey]string) {
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.SelectorExpr:
				if key, found := referencedType(
					pass.TypesInfo,
					node.Sel,
					forbidden,
				);
					found {
					reportReference(pass, node, key, forbidden[key])
					return false
				}
			case *ast.Ident:
				if key, found := referencedType(pass.TypesInfo, node, forbidden);
					found {
					reportReference(pass, node, key, forbidden[key])
				}
			case *ast.AssignStmt:
				if node.Tok == token.DEFINE {
					reportInferred(pass, node.Lhs, node.Rhs, forbidden)
				}
			case *ast.ValueSpec:
				if node.Type == nil {
					reportInferred(
						pass,
						identifiers(node.Names),
						node.Values,
						forbidden,
					)
				}
			case *ast.RangeStmt:
				if node.Tok == token.DEFINE {
					reportInferred(
						pass,
						[]ast.Expr{node.Key, node.Value},
						[]ast.Expr{node.X},
						forbidden,
					)
				}
			}
			return true
		},
	)
}

// referencedType reports the forbidden type an identifier names, directly or
// through an alias, including an alias of a composite or instantiated type.
func referencedType(
	info *types.Info,
	identifier *ast.Ident,
	forbidden map[typeKey]string,
) (typeKey, bool) {
	name, ok := info.Uses[identifier].(*types.TypeName)
	if !ok {
		return typeKey{}, false
	}
	return mentionedType(
		name.Type(),
		func(key typeKey) bool {
			_, found := forbidden[key]
			return found
		},
	)
}

func namedKey(named *types.Named) (typeKey, bool) {
	object := named.Origin().Obj()
	if object.Pkg() == nil {
		return typeKey{}, false
	}
	return typeKey{packagePath: object.Pkg().Path(), name: object.Name()}, true
}

func reportReference(pass *analysis.Pass, node ast.Node, key typeKey, reason string) {
	pass.Report(
		analysis.Diagnostic{
			Pos: node.Pos(),
			End: node.End(),
			Message: fmt.Sprintf(
				"%s: %s is forbidden in package %s: %s",
				ruleID,
				key,
				pass.Pkg.Path(),
				reason,
			),
		},
	)
}

// reportInferred reports variables declared without a type expression whose
// inferred type uses a forbidden type that the initializer does not name; a
// named reference is already reported.
func reportInferred(
	pass *analysis.Pass,
	names []ast.Expr,
	values []ast.Expr,
	forbidden map[typeKey]string,
) {
	for _, expression := range names {
		identifier, ok := expression.(*ast.Ident)
		if !ok || identifier.Name == "_" {
			continue
		}
		variable, ok := pass.TypesInfo.Defs[identifier].(*types.Var)
		if !ok {
			continue
		}
		key, found := mentionedType(
			variable.Type(),
			func(key typeKey) bool {
				_, forbiddenType := forbidden[key]
				return forbiddenType &&
					!referencesType(pass.TypesInfo, values, key, forbidden)
			},
		)
		if !found {
			continue
		}
		pass.Report(
			analysis.Diagnostic{
				Pos: identifier.Pos(),
				End: identifier.End(),
				Message: fmt.Sprintf(
					"%s: %s has inferred type %s, which uses %s, forbidden in package %s: %s",
					ruleID,
					identifier.Name,
					types.TypeString(
						variable.Type(),
						types.RelativeTo(pass.Pkg),
					),
					key,
					pass.Pkg.Path(),
					forbidden[key],
				),
			},
		)
	}
}

// mentionedType finds the first named type in typ that accept accepts,
// searching typ, its element and key types, its type arguments, function
// parameters and results, and the fields of an anonymous struct. The underlying types of other named types are not
// searched.
func mentionedType(typ types.Type, accept func(typeKey) bool) (typeKey, bool) {
	switch typ := types.Unalias(typ).(type) {
	case *types.Named:
		if key, ok := namedKey(typ); ok && accept(key) {
			return key, true
		}
		for argument := range typ.TypeArgs().Types() {
			if key, found := mentionedType(argument, accept); found {
				return key, true
			}
		}
	case *types.Pointer:
		return mentionedType(typ.Elem(), accept)
	case *types.Slice:
		return mentionedType(typ.Elem(), accept)
	case *types.Array:
		return mentionedType(typ.Elem(), accept)
	case *types.Chan:
		return mentionedType(typ.Elem(), accept)
	case *types.Map:
		if key, found := mentionedType(typ.Key(), accept); found {
			return key, true
		}
		return mentionedType(typ.Elem(), accept)
	case *types.Signature:
		for _, tuple := range []*types.Tuple{typ.Params(), typ.Results()} {
			for variable := range tuple.Variables() {
				if key, found := mentionedType(variable.Type(), accept); found {
					return key, true
				}
			}
		}
	case *types.Struct:
		for field := range typ.Fields() {
			if key, found := mentionedType(field.Type(), accept); found {
				return key, true
			}
		}
	}
	return typeKey{}, false
}

// referencesType reports whether any expression names the forbidden type key.
func referencesType(
	info *types.Info,
	expressions []ast.Expr,
	key typeKey,
	forbidden map[typeKey]string,
) bool {
	found := false
	for _, expression := range expressions {
		ast.Inspect(
			expression,
			func(node ast.Node) bool {
				identifier, ok := node.(*ast.Ident)
				if ok {
					referenced, hit := referencedType(
						info,
						identifier,
						forbidden,
					)
					found = found || (hit && referenced == key)
				}
				return !found
			},
		)
	}
	return found
}

// invalidPathRune rejects runes that no import path contains but a typo can,
// so a configured value that could never match fails validation.
func invalidPathRune(character rune) bool {
	return unicode.IsSpace(character) || character == '\\'
}

func identifiers(names []*ast.Ident) []ast.Expr {
	expressions := make([]ast.Expr, len(names))
	for index, name := range names {
		expressions[index] = name
	}
	return expressions
}
