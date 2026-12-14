package rules

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Enum exhaustiveness follows nishanths/exhaustive v0.13.0: an enum is a
// defined type with an integer, float, or string underlying type and at least
// one constant of that type declared in the type's own scope.

type enumMember struct {
	name string
	value string
	// exact orders members that share a line: a package read from export
	// data has no columns, so its members could not otherwise be ordered
	// as when it is type-checked from source.
	exact constant.Value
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

// packageEnums holds the members of enums declared in one package's syntax
// and the declaration directive errors found while collecting them.
type packageEnums struct {
	members map[*types.TypeName][]enumMember
	errors []enumDirectiveError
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
// package once and shares them between the enum rules.
func enumsOfPackage(ctx *TypesContext) *packageEnums {
	build := func() any {
		return collectPackageEnums(ctx)
	}
	if syntax := ctx.PackageSyntax(); syntax != nil {
		return syntax.memoized("enum-members", build).(*packageEnums)
	}
	return ctx.memoized("enum-members", build).(*packageEnums)
}

func collectPackageEnums(ctx *TypesContext) *packageEnums {
	result := &packageEnums{members: make(map[*types.TypeName][]enumMember)}
	files := []*ast.File{ctx.Syntax()}
	if syntax := ctx.PackageSyntax(); syntax != nil && syntax.Len() > 0 {
		files = make([]*ast.File, 0, syntax.Len())
		for index := range syntax.Len() {
			files = append(files, syntax.At(index))
		}
	}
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
	ignoredTypes := make(map[*types.TypeName]bool)
	var constants []*ast.GenDecl
	for _, file := range files {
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
							if object, isType := ctx.
								Info().
								Defs[typeSpec.Name].(*types.TypeName);
								isType {
								ignoredTypes[object] = true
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
		if ignored(declaration.Doc) {
			continue
		}
		for _, spec := range declaration.Specs {
			valueSpec := spec.(*ast.ValueSpec)
			if ignored(valueSpec.Doc) {
				continue
			}
			for _, name := range valueSpec.Names {
				constant, ok := ctx.Info().Defs[name].(*types.Const)
				if !ok {
					continue
				}
				if enumTypeExcluded(
					constant.Type(),
					func(object *types.TypeName) bool {
						return ignoredTypes[object]
					},
				) {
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
func enumMemberOf(fileSet *token.FileSet, member *types.Const) (*types.TypeName, enumMember, bool) {
	if member.Name() == "_" {
		return nil, enumMember{}, false
	}
	named, ok := types.Unalias(member.Type()).(*types.Named)
	if !ok {
		return nil, enumMember{}, false
	}
	basic, ok := named.Underlying().(*types.Basic)
	if !ok || basic.Info() & (types.IsInteger | types.IsFloat | types.IsString) == 0 {
		return nil, enumMember{}, false
	}
	if named.Obj().Parent() != member.Parent() {
		return nil, enumMember{}, false
	}
	return named.Obj(), enumMember{
		name: member.Name(),
		value: member.Val().ExactString(),
		exact: member.Val(),
		position: declaredAt(fileSet, member.Pos()),
	}, true
}

// exportDataMaxLines is the most lines of a file that export data records:
// the importer gives a later line as line 1.
const exportDataMaxLines = 64 * 1024

// declaredAt returns a member's file and line as export data records
// them: the file a //line directive names, but the physical line, and
// line 1 past exportDataMaxLines, so a member checked from source orders
// as it does when read from export data.
func declaredAt(fileSet *token.FileSet, pos token.Pos) token.Position {
	position := fileSet.Position(pos)
	position.Line = fileSet.PositionFor(pos, false).Line
	if position.Line > exportDataMaxLines {
		position.Line = 1
	}
	position.Column = 0
	return position
}

// enumMembersOf returns the members of one enum type. Members of an enum
// declared in another package come from its type-checked scope, which holds
// every exported package-level constant.
func enumMembersOf(ctx *TypesContext, typeName *types.TypeName) ([]enumMember, bool) {
	if typeName.Pkg() == nil {
		return nil, false
	}
	if typeName.Pkg() == ctx.Package() {
		members, found := enumsOfPackage(ctx).members[typeName]
		return members, found
	}
	return importedEnumMembers(ctx, typeName)
}

// importedEnumSets holds, for one analyzed package, the candidate enum
// constants of each imported package it uses, the directives read from
// those that declare a checked enum, and the first error reading them.
type importedEnumSets struct {
	lock sync.Mutex
	constants map[*types.Package]map[*types.TypeName][]enumCandidate
	ignores map[*types.Package]enumIgnores
	err error
}

// enumCandidate is a constant of an imported enum before the declaring
// package's directives are applied, with the type it is declared with.
type enumCandidate struct {
	member enumMember
	typ types.Type
}

// importedEnumMembers returns the members of an enum declared in another
// package, leaving out the types and constants that an //exhaustive:ignore
// doc comment in that package's sources excludes. It reads a package's
// sources only when the package declares the enum being checked, or, for
// a package known only through export data, an integer, float or string
// type being checked, once per analyzed package.
func importedEnumMembers(ctx *TypesContext, typeName *types.TypeName) ([]enumMember, bool) {
	basic, ok := typeName.Type().Underlying().(*types.Basic)
	if !ok || basic.Info() & (types.IsInteger | types.IsFloat | types.IsString) == 0 {
		return nil, false
	}
	imported := typeName.Pkg()
	sets := importedEnumSetsOf(ctx)
	sets.lock.Lock()
	defer sets.lock.Unlock()
	constants, found := sets.constants[imported]
	if !found {
		constants = make(map[*types.TypeName][]enumCandidate)
		if imported.Complete() {
			scopeEnumConstants(
				ctx.DeclarationFileSet(imported),
				imported,
				func(
					owner *types.TypeName,
					declared *types.Const,
					member enumMember,
				) {
					constants[owner] = append(
						constants[owner],
						enumCandidate{member: member, typ: declared.Type()},
					)
				},
			)
		} else if err := sourceEnumConstants(ctx, imported, constants);
			err != nil && sets.err == nil {
			sets.err = err
		}
		sets.constants[imported] = constants
	}
	candidates, found := constants[typeName]
	if !found {
		return nil, false
	}
	ignores, read := sets.ignores[imported]
	if !read {
		var err error
		ignores, err = importedEnumIgnores(ctx, imported)
		if err != nil && sets.err == nil {
			sets.err = err
		}
		sets.ignores[imported] = ignores
	}
	var members []enumMember
	for _, candidate := range candidates {
		if ignores.members[candidate.member.name] ||
			ignores.typeOf(imported, candidate.typ) {
			continue
		}
		members = append(members, candidate.member)
	}
	return members, len(members) > 0
}

// scopeEnumConstants calls add for every enum constant in a package's
// scope, with the enum type it belongs to.
func scopeEnumConstants(
	fileSet *token.FileSet,
	pkg *types.Package,
	add func(*types.TypeName, *types.Const, enumMember),
) {
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		declared, ok := scope.Lookup(name).(*types.Const)
		if !ok {
			continue
		}
		if owner, member, ok := enumMemberOf(fileSet, declared); ok {
			add(owner, declared, member)
		}
	}
}

// sourceEnumConstants fills constants for a package that the analyzed
// package reaches only through another package's export data, whose
// scope holds only the objects that export data carries. It type-checks
// the package's const declarations from its compiled sources, so the
// members are those a complete scope would give: the exported constants,
// keyed by the enum types the partial scope holds. A member whose
// constant the partial scope also holds takes its value from there, so it
// compares equal to the cases read from export data.
func sourceEnumConstants(
	ctx *TypesContext,
	imported *types.Package,
	constants map[*types.TypeName][]enumCandidate,
) error {
	checker := enumSourceCheckerOf(ctx)
	if checker == nil {
		return fmt.Errorf("read enum constants of %s: no load scope", imported.Path())
	}
	checker.lock.Lock()
	checked, err := checker.check(ctx, imported.Path())
	checker.lock.Unlock()
	if err != nil {
		return err
	}
	scope := imported.Scope()
	scopeEnumConstants(
		checker.fileSet,
		checked,
		func(owner *types.TypeName, declared *types.Const, member enumMember) {
			typeName, isType := scope.Lookup(owner.Name()).(*types.TypeName)
			if !isType || !declared.Exported() {
				return
			}
			if known, isConst := scope.Lookup(declared.Name()).(*types.Const); isConst {
				member.value, member.exact = known.Val().ExactString(), known.Val()
			} else if declared.Val().Kind() == constant.Unknown {
				return
			}
			constants[typeName] = append(
				constants[typeName],
				enumCandidate{member: member, typ: declared.Type()},
			)
		},
	)
	return nil
}

// enumSourceChecker type-checks packages of an import closure from their
// compiled sources, keeping only what constants need: const declarations,
// type declarations that name another type, and the imports those use.
// Each import is checked the same way, with the analysis target's sizes,
// so a constant derived from another package's constant or from a type's
// size has the same value whichever packages the run selects. Type errors
// in what is left out are ignored; a constant that depends on it has no
// value.
//
// One checker serves every analyzed package of a load that has the same
// sizes, and checks each package the load lists once: a package's
// identity fixes its files and the packages its imports bind to, so the
// result is the same whichever analyzed package asks first.
type enumSourceChecker struct {
	lock sync.Mutex
	fileSet *token.FileSet
	checked map[any]enumSourceCheck
	// checks counts the packages type-checked.
	checks int
}

// enumSourceCheck is a package's reduced check and the first error
// reading its sources or those of a package it imports, which go/types
// would otherwise drop.
type enumSourceCheck struct {
	checked *types.Package
	err error
}

// enumSourceKey keys a load's enum source checker by the target's sizes.
type enumSourceKey struct {
	sizes types.Sizes
}

// enumSourceCheckerOf returns the checker the load shares for the
// context's sizes, or nil when the context has no load scope.
func enumSourceCheckerOf(ctx *TypesContext) *enumSourceChecker {
	if ctx.loadScope == nil {
		return nil
	}
	return ctx.loadScope.memoized(
		enumSourceKey{sizes: ctx.Sizes()},
		func() any {
			return &enumSourceChecker{
				fileSet: token.NewFileSet(),
				checked: make(map[any]enumSourceCheck),
			}
		},
	).(*enumSourceChecker)
}

// check type-checks the package with the given package path, resolving
// it and its imports through ctx, once per package the load lists. The
// caller holds the lock.
func (c *enumSourceChecker) check(ctx *TypesContext, path string) (*types.Package, error) {
	identity, listed := ctx.identifyImport(path)
	if !listed {
		return nil, fmt.Errorf("sources of %s are not listed", path)
	}
	if done, found := c.checked[identity]; found {
		return done.checked, done.err
	}
	files, err := c.parse(ctx, path)
	if err != nil {
		c.checked[identity] = enumSourceCheck{err: err}
		return nil, err
	}
	for _, file := range files {
		keepEnumDeclarations(file)
		pruneEnumImports(ctx, path, file)
	}
	importer := &enumImporter{checker: c, ctx: ctx, from: path}
	config := types.Config{Importer: importer, Sizes: ctx.Sizes(), Error: func(error) {}}
	checked, _ := config.Check(path, c.fileSet, files, nil)
	c.checks++
	c.checked[identity] = enumSourceCheck{checked: checked, err: importer.err}
	return checked, importer.err
}

// enumImporter resolves the imports of one package's source as the load
// binds them, so a vendored import finds its vendor/ package, and keeps
// the first error reading an import's sources.
type enumImporter struct {
	checker *enumSourceChecker
	ctx *TypesContext
	from string
	err error
}

func (i *enumImporter) Import(path string) (*types.Package, error) {
	imported, bound := i.ctx.ResolveImport(i.from, path)
	if !bound {
		return nil, i.fail(fmt.Errorf("import %q of %s is not listed", path, i.from))
	}
	checked, err := i.checker.check(i.ctx, imported.Path)
	if err != nil {
		i.fail(err)
	}
	return checked, err
}

// fail records the first error and returns it.
func (i *enumImporter) fail(err error) error {
	if i.err == nil {
		i.err = err
	}
	return err
}

// parse parses a package's compiled sources.
func (c *enumSourceChecker) parse(ctx *TypesContext, path string) ([]*ast.File, error) {
	sources, listed, err := ctx.ImportSources(path)
	if err != nil {
		return nil, fmt.Errorf("read enum constants of %s: %w", path, err)
	}
	if !listed {
		return nil, fmt.Errorf("sources of %s are not listed", path)
	}
	files := make([]*ast.File, 0, len(sources))
	for _, source := range sources {
		file, err := parser.ParseFile(
			c.fileSet,
			source.Path,
			source.Contents,
			parser.SkipObjectResolution,
		)
		if err != nil {
			return nil, fmt.Errorf("parse enum constants of %s: %w", path, err)
		}
		files = append(files, file)
	}
	return files, nil
}

// keepEnumDeclarations leaves a file's imports, const declarations and the
// type declarations whose type is another named type, such as type T int
// or type A = T, which are all a constant's type and value can use.
func keepEnumDeclarations(file *ast.File) {
	kept := file.Decls[:0]
	for _, declaration := range file.Decls {
		general, ok := declaration.(*ast.GenDecl)
		if !ok || general.Tok == token.VAR {
			continue
		}
		if general.Tok == token.TYPE {
			specs := general.Specs[:0]
			for _, spec := range general.Specs {
				switch ast.Unparen(spec.(*ast.TypeSpec).Type).(type) {
				case *ast.Ident, *ast.SelectorExpr:
					specs = append(specs, spec)
				}
			}
			general.Specs = specs
		}
		kept = append(kept, general)
	}
	file.Decls = kept
}

// pruneEnumImports keeps only the imports of a file of the package from whose
// names its kept declarations qualify, so only the packages constants use
// are checked, and a dot import. An import the load does not bind is
// kept, and fails the check, only while a used qualifier has no import.
// Unsafe is dropped: unsafe.Sizeof of a left-out type would give a wrong
// size rather than no value. Declarations left with no specs are dropped.
func pruneEnumImports(ctx *TypesContext, from string, file *ast.File) {
	used := make(map[string]bool)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if selector, ok := node.(*ast.SelectorExpr); ok {
				if qualifier, ok := selector.X.(*ast.Ident); ok {
					used[qualifier.Name] = true
				}
			}
			return true
		},
	)
	names := make(map[*ast.ImportSpec]string)
	bound := make(map[string]bool)
	for _, spec := range file.Imports {
		name := ""
		if spec.Name != nil {
			name = spec.Name.Name
		} else if imported, found := ctx.ResolveImport(
			from,
			strings.Trim(spec.Path.Value, `"`),
		);
			found {
			name = imported.Name
		}
		names[spec], bound[name] = name, true
	}
	unbound := false
	for qualifier := range used {
		unbound = unbound || !bound[qualifier]
	}
	kept := file.Decls[:0]
	for _, declaration := range file.Decls {
		general := declaration.(*ast.GenDecl)
		if general.Tok == token.IMPORT {
			specs := general.Specs[:0]
			for _, spec := range general.Specs {
				spec := spec.(*ast.ImportSpec)
				name := names[spec]
				if spec.Path.Value != `"unsafe"` &&
					(name == "." || used[name] || name == "" && unbound) {
					specs = append(specs, spec)
				}
			}
			general.Specs = specs
		}
		// An emptied declaration without parentheses has no end.
		if len(general.Specs) > 0 {
			kept = append(kept, general)
		}
	}
	file.Decls = kept
}

func importedEnumSetsOf(ctx *TypesContext) *importedEnumSets {
	build := func() any {
		return &importedEnumSets{
			constants: make(map[*types.Package]map[*types.TypeName][]enumCandidate),
			ignores: make(map[*types.Package]enumIgnores),
		}
	}
	if syntax := ctx.PackageSyntax(); syntax != nil {
		return syntax.memoized("imported-enum-members", build).(*importedEnumSets)
	}
	return ctx.memoized("imported-enum-members", build).(*importedEnumSets)
}

// importedEnumError returns the first error reading an imported package's
// sources for the analyzed package.
func importedEnumError(ctx *TypesContext) error {
	sets := importedEnumSetsOf(ctx)
	sets.lock.Lock()
	defer sets.lock.Unlock()
	return sets.err
}

// enumIgnores names the package-scope types, aliases included, and the
// constants of one package that an //exhaustive:ignore doc comment
// excludes.
type enumIgnores struct {
	types map[string]bool
	members map[string]bool
}

// typeOf reports whether an enum constant's type, or an alias it is
// declared with, is an excluded type of the imported package, matched by
// path so a type checked again from source counts too.
func (i enumIgnores) typeOf(imported *types.Package, typ types.Type) bool {
	return enumTypeExcluded(
		typ,
		func(object *types.TypeName) bool {
			return object.Pkg().Path() == imported.Path() && i.types[object.Name()]
		},
	)
}

// enumTypeExcluded reports whether a constant's type is excluded: its named
// type or any alias on the chain the constant is declared with, so an alias
// of an ignored alias counts the same in the declaring package and in its
// importers.
func enumTypeExcluded(typ types.Type, excluded func(*types.TypeName) bool) bool {
	for {
		alias, isAlias := typ.(*types.Alias)
		if !isAlias {
			named, isNamed := typ.(*types.Named)
			return isNamed && excluded(named.Obj())
		}
		if excluded(alias.Obj()) {
			return true
		}
		typ = alias.Rhs()
	}
}

// importedEnumIgnores reads the //exhaustive:ignore doc comments of an
// imported package's top-level type and const declarations. Export data
// keeps no comments, so it parses the package's compiled sources, and only
// those that contain the directive.
func importedEnumIgnores(ctx *TypesContext, imported *types.Package) (enumIgnores, error) {
	result := enumIgnores{types: make(map[string]bool), members: make(map[string]bool)}
	sources, listed, err := ctx.ImportSources(imported.Path())
	if err != nil {
		return result, fmt.Errorf("read enum directives of %s: %w", imported.Path(), err)
	}
	if !listed {
		return result, fmt.Errorf("sources of %s are not listed", imported.Path())
	}
	ignored := func(group *ast.CommentGroup) bool {
		directives, err := parseEnumDirectives([]*ast.CommentGroup{group})
		return err == nil && directives & enumIgnore != 0
	}
	for _, source := range sources {
		if !bytes.Contains(source.Contents, []byte("//exhaustive:ignore")) {
			continue
		}
		file, err := parser.ParseFile(
			token.NewFileSet(),
			source.Path,
			source.Contents,
			parser.ParseComments | parser.SkipObjectResolution,
		)
		if err != nil {
			return result, fmt.Errorf(
				"parse enum directives of %s: %w",
				imported.Path(),
				err,
			)
		}
		for _, declaration := range file.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.TYPE && general.Tok != token.CONST {
				continue
			}
			all := ignored(general.Doc)
			for _, spec := range general.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					if all || ignored(spec.Doc) {
						result.types[spec.Name.Name] = true
					}
				case *ast.ValueSpec:
					if all || ignored(spec.Doc) {
						for _, name := range spec.Names {
							result.members[name.Name] = true
						}
					}
				}
			}
		}
	}
	return result, nil
}

type enumTypeMembers struct {
	typeName *types.TypeName
	members []enumMember
}

// composingEnumTypes resolves the enum types a switch tag or map key type
// stands for, including every term of a type-parameter constraint.
func composingEnumTypes(ctx *TypesContext, typ types.Type) ([]enumTypeMembers, bool) {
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

func enumTypesFrom(
	ctx *TypesContext,
	typ types.Type,
	typeParameter bool,
) ([]enumTypeMembers, bool) {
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
	ctx *TypesContext,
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

// comparableValues reports whether constant.Compare can order two enum
// values: both numeric or both strings.
func comparableValues(a, b constant.Value) bool {
	numeric := func(value constant.Value) bool {
		return value.Kind() == constant.Int || value.Kind() == constant.Float
	}
	if numeric(a) && numeric(b) {
		return true
	}
	return a.Kind() == constant.String && b.Kind() == constant.String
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
// ordered by enum type, then declaration file and line, then value and
// name. Columns are not used: export data drops them.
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
			if comparableValues(a.member.exact, b.member.exact) &&
				!constant.Compare(a.member.exact, token.EQL, b.member.exact) {
				return constant.Compare(a.member.exact, token.LSS, b.member.exact)
			}
			return a.member.name < b.member.name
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
func enumIgnorePatterns(ctx *TypesContext) (*regexp.Regexp, *regexp.Regexp, error) {
	compile := func(name string) (*regexp.Regexp, error) {
		pattern, _ := ctx.StringOption(name)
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
