package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Enum exhaustiveness follows nishanths/exhaustive v0.13.0: an enum is a
// defined type with an integer, float, or string underlying type and at least
// one constant of that type declared in the type's own scope.

type enumMember struct {
	name string
	value string
	position token.Position
}

type enumDirective uint8

const (
	enumIgnore enumDirective = 1 << iota
	enumEnforce
	enumIgnoreDefaultRequired
	enumEnforceDefaultRequired
)

type enumDirectiveError struct {
	group *ast.CommentGroup
	message string
}

// packageEnums holds the members of enums declared in one package's syntax,
// the declaration directive errors found while collecting them, and the
// package-scope names an //exhaustive:ignore doc comment excludes.
type packageEnums struct {
	members map[*types.TypeName][]enumMember
	errors []enumDirectiveError
	ignores enumIgnoresFact
}

// enumPass is one package's view for the enum rules: its syntax and types,
// and the //exhaustive:ignore declarations each imported package exports.
type enumPass struct {
	fileSet *token.FileSet
	package_ *types.Package
	info *types.Info
	files []*ast.File
	importedIgnores func(*types.Package) enumIgnoresFact
	local *packageEnums
	imported map[*types.Package]map[*types.TypeName][]enumMember
}

func (p *enumPass) Info() *types.Info {
	return p.info
}

func (p *enumPass) Package() *types.Package {
	return p.package_
}

// parseEnumDirectives reads //exhaustive: directives from comment groups.
func parseEnumDirectives(groups []*ast.CommentGroup) (enumDirective, error) {
	var result enumDirective
	for _, group := range groups {
		if group == nil {
			continue
		}
		for _, comment := range group.List {
			name, found := strings.CutPrefix(comment.Text, "//exhaustive:")
			if !found {
				continue
			}
			if index := strings.IndexAny(name, " \t"); index >= 0 {
				name = name[:index]
			}
			switch name {
			case "ignore":
				result |= enumIgnore
			case "enforce":
				result |= enumEnforce
			case "ignore-default-case-required":
				result |= enumIgnoreDefaultRequired
			case "enforce-default-case-required":
				result |= enumEnforceDefaultRequired
			default:
				return result, fmt.Errorf("invalid directive %q", name)
			}
		}
	}
	if result & (enumIgnore | enumEnforce) == enumIgnore | enumEnforce {
		return result, fmt.Errorf("conflicting directives %q and %q", "ignore", "enforce")
	}
	conflict := enumIgnoreDefaultRequired | enumEnforceDefaultRequired
	if result & conflict == conflict {
		return result, fmt.Errorf(
			"conflicting directives %q and %q",
			"ignore-default-case-required",
			"enforce-default-case-required",
		)
	}
	return result, nil
}

func invalidEnumDirectiveMessage(err error) string {
	return "failed to parse directives: " + err.Error()
}

// enumsOfPackage collects enum members from every file of the current
// package once.
func enumsOfPackage(ctx *enumPass) *packageEnums {
	if ctx.local == nil {
		ctx.local = collectPackageEnums(ctx)
	}
	return ctx.local
}

func collectPackageEnums(ctx *enumPass) *packageEnums {
	result := &packageEnums{members: make(map[*types.TypeName][]enumMember)}
	scope := ctx.package_.Scope()
	ignored := func(group *ast.CommentGroup) bool {
		directives, err := parseEnumDirectives([]*ast.CommentGroup{group})
		if err != nil {
			result.errors = append(
				result.errors,
				enumDirectiveError{
					group: group,
					message: invalidEnumDirectiveMessage(err),
				},
			)
			return false
		}
		return directives & enumIgnore != 0
	}
	ignoredTypes := make(map[types.Type]struct{})
	var constants []*ast.GenDecl
	for _, file := range ctx.files {
		ast.Inspect(
			file,
			func(node ast.Node) bool {
				declaration, ok := node.(*ast.GenDecl)
				if !ok {
					return true
				}
				switch declaration.Tok {
				case token.TYPE:
					ignoreAll := ignored(declaration.Doc)
					for _, spec := range declaration.Specs {
						typeSpec := spec.(*ast.TypeSpec)
						if ignoreAll || ignored(typeSpec.Doc) {
							if object := ctx.Info().Defs[typeSpec.Name];
								object != nil {
								ignoredTypes[object.Type()] = struct{}{}
								if object.Parent() == scope {
									result.ignores.Types = append(
										result.
											ignores.
											Types,
										object.Name(),
									)
								}
							}
						}
					}
				case token.CONST:
					constants = append(constants, declaration)
				}
				return true
			},
		)
	}
	for _, declaration := range constants {
		ignoreAll := ignored(declaration.Doc)
		for _, spec := range declaration.Specs {
			valueSpec := spec.(*ast.ValueSpec)
			ignoreSpec := ignoreAll || ignored(valueSpec.Doc)
			for _, name := range valueSpec.Names {
				constant, ok := ctx.Info().Defs[name].(*types.Const)
				if !ok {
					continue
				}
				_, ignoredType := ignoredTypes[constant.Type()]
				if ignoreSpec || ignoredType {
					// A constant of an ignored alias names the aliased
					// type, so importers learn it by name.
					if constant.Parent() == scope {
						result.ignores.Members = append(
							result.ignores.Members,
							constant.Name(),
						)
					}
					continue
				}
				typeName, member, ok := enumMemberOf(ctx.fileSet, constant)
				if ok {
					result.members[typeName] = append(
						result.members[typeName],
						member,
					)
				}
			}
		}
	}
	return result
}

// enumMemberOf reports the enum type a constant belongs to, if any.
func enumMemberOf(
	fileSet *token.FileSet,
	constant *types.Const,
) (*types.TypeName, enumMember, bool) {
	if constant.Name() == "_" {
		return nil, enumMember{}, false
	}
	named, ok := types.Unalias(constant.Type()).(*types.Named)
	if !ok {
		return nil, enumMember{}, false
	}
	basic, ok := named.Underlying().(*types.Basic)
	if !ok || basic.Info() & (types.IsInteger | types.IsFloat | types.IsString) == 0 {
		return nil, enumMember{}, false
	}
	if named.Obj().Parent() != constant.Parent() {
		return nil, enumMember{}, false
	}
	return named.Obj(), enumMember{
		name: constant.Name(),
		value: constant.Val().ExactString(),
		position: fileSet.Position(constant.Pos()),
	}, true
}

// enumMembersOf returns the members of one enum type. Members of an enum
// declared in another package come from its type-checked scope, which holds
// every exported package-level constant.
func enumMembersOf(ctx *enumPass, typeName *types.TypeName) ([]enumMember, bool) {
	if typeName.Pkg() == nil {
		return nil, false
	}
	if typeName.Pkg() == ctx.Package() {
		members, found := enumsOfPackage(ctx).members[typeName]
		return members, found
	}
	members, found := importedEnums(ctx, typeName.Pkg())[typeName]
	return members, found
}

// importedEnums collects the enums of one imported package once per
// analyzed package, leaving out the types and members its exported fact
// says an //exhaustive:ignore doc comment excludes.
func importedEnums(ctx *enumPass, imported *types.Package) map[*types.TypeName][]enumMember {
	if result, found := ctx.imported[imported]; found {
		return result
	}
	ignores := ctx.importedIgnores(imported)
	result := make(map[*types.TypeName][]enumMember)
	scope := imported.Scope()
	for _, name := range scope.Names() {
		constant, ok := scope.Lookup(name).(*types.Const)
		if !ok || slices.Contains(ignores.Members, name) {
			continue
		}
		owner, member, ok := enumMemberOf(ctx.fileSet, constant)
		if ok && !slices.Contains(ignores.Types, owner.Name()) {
			result[owner] = append(result[owner], member)
		}
	}
	ctx.imported[imported] = result
	return result
}

type enumTypeMembers struct {
	typeName *types.TypeName
	members []enumMember
}

// composingEnumTypes resolves the enum types a switch tag or map key type
// stands for, including every term of a type-parameter constraint.
func composingEnumTypes(ctx *enumPass, typ types.Type) ([]enumTypeMembers, bool) {
	_, typeParameter := typ.(*types.TypeParam)
	result, ok := enumTypesFrom(ctx, typ, typeParameter)
	if !typeParameter || !ok {
		return result, ok
	}
	var kind types.BasicKind
	for index, entry := range result {
		basic, isBasic := entry.typeName.Type().Underlying().(*types.Basic)
		if !isBasic || index > 0 && basic.Kind() != kind {
			return result, false
		}
		kind = basic.Kind()
	}
	return result, true
}

func enumTypesFrom(ctx *enumPass, typ types.Type, typeParameter bool) ([]enumTypeMembers, bool) {
	gather := func(count int, term func(int) types.Type) ([]enumTypeMembers, bool) {
		var result []enumTypeMembers
		allOK := true
		for index := range count {
			entries, ok := enumTypesFrom(ctx, term(index), typeParameter)
			result = append(result, entries...)
			allOK = allOK && ok
		}
		return result, allOK
	}
	switch typ := typ.(type) {
	case *types.Alias:
		return enumTypesFrom(ctx, types.Unalias(typ), typeParameter)
	case *types.Named:
		if typ.Obj().Pkg() == nil {
			return nil, false
		}
		if members, ok := enumMembersOf(ctx, typ.Obj()); ok {
			return []enumTypeMembers{{typeName: typ.Obj(), members: members}}, true
		}
		if face, isInterface := typ.Underlying().(*types.Interface);
			typeParameter && isInterface {
			return gather(face.NumEmbeddeds(), face.EmbeddedType)
		}
		return nil, false
	case *types.Union:
		return gather(
			typ.Len(),
			func(index int) types.Type {
				return typ.Term(index).Type()
			},
		)
	case *types.TypeParam:
		return enumTypesFrom(ctx, typ.Constraint().Underlying(), typeParameter)
	case *types.Interface:
		if !typeParameter {
			return nil, true
		}
		return gather(typ.NumEmbeddeds(), typ.EmbeddedType)
	default:
		return nil, true
	}
}

// enumConstantValue returns the exact value of a constant identifier or
// package-qualified constant, after removing type conversions such as T(A).
func enumConstantValue(info *types.Info, expression ast.Expr) (string, bool) {
	expression = ast.Unparen(expression)
	for {
		call, ok := expression.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			break
		}
		typ := info.TypeOf(call.Fun)
		if typ == nil {
			break
		}
		if _, function := typ.Underlying().(*types.Signature); function {
			break
		}
		expression = ast.Unparen(call.Args[0])
	}
	var identifier *ast.Ident
	switch expression := expression.(type) {
	case *ast.Ident:
		identifier = expression
	case *ast.SelectorExpr:
		qualifier, ok := ast.Unparen(expression.X).(*ast.Ident)
		if !ok {
			return "", false
		}
		if _, isPackage := info.ObjectOf(qualifier).(*types.PkgName); !isPackage {
			return "", false
		}
		identifier = expression.Sel
	default:
		return "", false
	}
	constant, ok := info.Uses[identifier].(*types.Const)
	if !ok {
		return "", false
	}
	return constant.Val().ExactString(), true
}

type enumRequirement struct {
	typeIndex int
	typeName *types.TypeName
	member enumMember
}

// enumChecklist tracks the members a switch or map literal must still name.
type enumChecklist struct {
	types []*types.TypeName
	remaining []enumRequirement
}

func newEnumChecklist(
	ctx *enumPass,
	entries []enumTypeMembers,
	ignoreTypes *regexp.Regexp,
	ignoreMembers *regexp.Regexp,
) *enumChecklist {
	result := &enumChecklist{}
	seen := make(map[*types.TypeName]int)
	required := make(map[enumRequirement]struct{})
	for _, entry := range entries {
		index, found := seen[entry.typeName]
		if !found {
			index = len(result.types)
			seen[entry.typeName] = index
			result.types = append(result.types, entry.typeName)
		}
		path := entry.typeName.Pkg().Path()
		if ignoreTypes != nil &&
			ignoreTypes.MatchString(path + "." + entry.typeName.Name()) {
			continue
		}
		local := entry.typeName.Pkg() == ctx.Package()
		for _, member := range entry.members {
			if !local && !token.IsExported(member.name) {
				continue
			}
			if ignoreMembers != nil &&
				ignoreMembers.MatchString(path + "." + member.name) {
				continue
			}
			requirement := enumRequirement{
				typeIndex: index,
				typeName: entry.typeName,
				member: member,
			}
			if _, duplicate := required[requirement]; !duplicate {
				required[requirement] = struct{}{}
				result.remaining = append(result.remaining, requirement)
			}
		}
	}
	return result
}

// found removes every remaining member with the given constant value.
func (c *enumChecklist) found(value string) {
	kept := c.remaining[:0]
	for _, requirement := range c.remaining {
		if requirement.member.value != value {
			kept = append(kept, requirement)
		}
	}
	c.remaining = kept
}

// typeList renders the checked enum types as upstream does: pkg.T|pkg.U.
func (c *enumChecklist) typeList() string {
	names := make([]string, len(c.types))
	for index, typeName := range c.types {
		names[index] = typeName.Pkg().Name() + "." + typeName.Name()
	}
	return strings.Join(names, "|")
}

// missingList renders the remaining members grouped by constant value and
// ordered by enum type, then declaration position.
func (c *enumChecklist) missingList() string {
	ordered := append([]enumRequirement(nil), c.remaining...)
	sort.SliceStable(
		ordered,
		func(left, right int) bool {
			a, b := ordered[left], ordered[right]
			if a.typeIndex != b.typeIndex {
				return a.typeIndex < b.typeIndex
			}
			if a.member.position.Filename != b.member.position.Filename {
				return a.member.position.Filename < b.member.position.Filename
			}
			if a.member.position.Line != b.member.position.Line {
				return a.member.position.Line < b.member.position.Line
			}
			return a.member.position.Column < b.member.position.Column
		},
	)
	groups := make(map[string]int)
	var rendered [][]string
	for _, requirement := range ordered {
		name := requirement.typeName.Pkg().Name() + "." + requirement.member.name
		index, found := groups[requirement.member.value]
		if !found {
			index = len(rendered)
			groups[requirement.member.value] = index
			rendered = append(rendered, nil)
		}
		rendered[index] = append(rendered[index], name)
	}
	parts := make([]string, len(rendered))
	for index, group := range rendered {
		parts[index] = strings.Join(group, "|")
	}
	return strings.Join(parts, ", ")
}

// enumIgnorePatterns compiles a rule's ignore-enum-types and
// ignore-enum-members options; an invalid pattern fails the run.
func enumIgnorePatterns(options OptionSet) (*regexp.Regexp, *regexp.Regexp, error) {
	compile := func(name string) (*regexp.Regexp, error) {
		pattern, _ := options.String(name)
		if pattern == "" {
			return nil, nil
		}
		compiled, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("option %s: %w", name, err)
		}
		return compiled, nil
	}
	types_, err := compile("ignore-enum-types")
	if err != nil {
		return nil, nil, err
	}
	members, err := compile("ignore-enum-members")
	if err != nil {
		return nil, nil, err
	}
	return types_, members, nil
}

func enumIgnoreOptions() []OptionMetadata {
	empty := StringOption("")
	return []OptionMetadata{
		{
			Name: "ignore-enum-members",
			Summary: "Go regular expression of import/path.Member names that are never required",
			Kind: OptionString,
			Default: &empty,
		},
		{
			Name: "ignore-enum-types",
			Summary: "Go regular expression of import/path.Type enum types that are never checked",
			Kind: OptionString,
			Default: &empty,
		},
	}
}
