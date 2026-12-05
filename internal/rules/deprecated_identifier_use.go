package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"go/version"
	"strings"
)

const (
	// deprecatedNeverUse marks an API that should never have been used.
	deprecatedNeverUse = "never"
	// deprecatedUseNoLonger marks an API that no longer has a purpose.
	deprecatedUseNoLonger = "no longer"
)

// stdlibDeprecation records the Go version that deprecated a standard-library
// API and the version since which its alternative exists.
type stdlibDeprecation struct {
	since string
	alternative string
}

type deprecatedIdentifierUseRule struct{}

// NewDeprecatedIdentifierUseRule constructs the rule for uses of identifiers
// and packages whose documentation marks them deprecated.
func NewDeprecatedIdentifierUseRule() Rule {
	return deprecatedIdentifierUseRule{}
}

func (deprecatedIdentifierUseRule) Metadata() Metadata {
	return Metadata{
		ID: "deprecated-identifier-use",
		Summary: "detects uses of functions, variables, constants, fields, and packages documented as deprecated",
		Documentation: "A paragraph starting with \"Deprecated: \" in a declaration's or package's doc comment is the Go convention for retiring an API, and the notice usually names the replacement. The compiler and go vet ignore it, so callers keep using the old API until it is removed or its known defect bites. This rule reports each use from another package, as Staticcheck SA1019 does, and reports a standard-library deprecation only once the module targets the Go version that deprecated it.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetMigration},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresDependencySyntax: true,
		Categories: []Category{CategoryMigration, CategoryMaintainability},
		KnownLimitations: []string{
			"A package may use its own deprecated declarations, and its internal and external tests may use the package under test; uses inside a function that is itself deprecated are not reported.",
			"Only selectors, struct literal keys, and imports are checked, so an object reached through a dot import is not reported.",
			"A deprecated standard-library object is reported only when Glippy's table records the Go version that deprecated it, and only when the file's Go version, the later of the module's go directive and the file's build constraint, has reached that version; a module without a go directive reports none of them.",
			"Only the first \"Deprecated: \" paragraph of a doc comment counts, and notices on declarations inside functions, in anonymous struct types, or in a trailing line comment are not seen.",
			"syscall is not treated as deprecated, because its constants such as SIGKILL have no portable replacement; io/ioutil is reported at its import only, while deprecated-ioutil reports each use.",
			"A package whose import path has no dot, such as one in a module named app, is treated as standard library, so its deprecations are reported only when the version table lists them.",
			"Generated files are not checked.",
			"No fix is offered because the replacement API differs per deprecation.",
		},
		Examples: []Example{
			{
				Title: "Use the replacement the notice names",
				Incorrect: "import \"io/ioutil\"\n\ndata, err := ioutil.ReadAll(r)",
				Correct: "import \"io\"\n\ndata, err := io.ReadAll(r)",
			},
		},
	}
}

// deprecationIndex maps every object and package in the load whose doc
// comment carries a deprecation notice to that notice.
type deprecationIndex struct {
	objects map[types.Object]string
	packages map[*types.Package]string
}

func (deprecatedIdentifierUseRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf("deprecated-identifier-use requires type information")
	}
	value, err := ctx.ProgramValue(
		"deprecations",
		func() (any, error) {
			views, found := ctx.ProgramPackages()
			if !found {
				return nil, fmt.Errorf(
					"deprecated-identifier-use requires program packages",
				)
			}
			return collectDeprecations(views), nil
		},
	)
	if err != nil {
		return nil, err
	}
	check := deprecationCheck{ctx: ctx, index: value.(*deprecationIndex)}
	for _, file := range ctx.Files() {
		if !file.Target() || file.Syntax() == nil {
			continue
		}
		if err := check.file(file); err != nil {
			return nil, err
		}
	}
	return check.findings, nil
}

func collectDeprecations(views []PackageDependency) *deprecationIndex {
	index := &deprecationIndex{
		objects: make(map[types.Object]string),
		packages: make(map[*types.Package]string),
	}
	for _, view := range views {
		info := view.Info()
		if info == nil || view.Package() == nil {
			continue
		}
		mark := func(names []*ast.Ident, docs ...*ast.CommentGroup) {
			notice := deprecationNotice(docs...)
			if notice == "" {
				return
			}
			for _, name := range names {
				if object := info.Defs[name]; object != nil {
					index.objects[object] = notice
				}
			}
		}
		var packageDocs []*ast.CommentGroup
		for _, file := range view.Files() {
			syntax := file.Syntax()
			if syntax == nil {
				continue
			}
			packageDocs = append(packageDocs, syntax.Doc)
			for _, declaration := range syntax.Decls {
				markDeclaration(declaration, mark)
			}
		}
		// syscall is deprecated, but its constants such as SIGKILL have no
		// portable replacement.
		notice := deprecationNotice(packageDocs...)
		if notice != "" && view.Package().Path() != "syscall" {
			index.packages[view.Package()] = notice
		}
	}
	return index
}

// markDeclaration records the deprecation notices of a package-level
// declaration, its specs, and the fields and methods of the struct and
// interface types it declares.
func markDeclaration(declaration ast.Decl, mark func([]*ast.Ident, ...*ast.CommentGroup)) {
	switch declaration := declaration.(type) {
	case *ast.FuncDecl:
		mark([]*ast.Ident{declaration.Name}, declaration.Doc)
	case *ast.GenDecl:
		if declaration.Tok == token.IMPORT {
			return
		}
		var names []*ast.Ident
		for _, spec := range declaration.Specs {
			switch spec := spec.(type) {
			case *ast.ValueSpec:
				names = append(names, spec.Names...)
			case *ast.TypeSpec:
				names = append(names, spec.Name)
			}
		}
		mark(names, declaration.Doc)
		for _, spec := range declaration.Specs {
			switch spec := spec.(type) {
			case *ast.ValueSpec:
				mark(spec.Names, spec.Doc)
			case *ast.TypeSpec:
				mark([]*ast.Ident{spec.Name}, spec.Doc)
				var fields *ast.FieldList
				switch type_ := spec.Type.(type) {
				case *ast.StructType:
					fields = type_.Fields
				case *ast.InterfaceType:
					fields = type_.Methods
				}
				if fields == nil {
					continue
				}
				for _, field := range fields.List {
					mark(field.Names, field.Doc)
				}
			}
		}
	}
}

// deprecationNotice returns the first paragraph that starts with
// "Deprecated: " in the comment groups, joined onto one line.
func deprecationNotice(docs ...*ast.CommentGroup) string {
	for _, doc := range docs {
		if doc == nil {
			continue
		}
		for paragraph := range strings.SplitSeq(doc.Text(), "\n\n") {
			if notice, found := strings.CutPrefix(paragraph, "Deprecated: "); found {
				return strings.TrimSpace(strings.ReplaceAll(notice, "\n", " "))
			}
		}
	}
	return ""
}

type deprecationCheck struct {
	ctx *PackageContext
	index *deprecationIndex
	findings []PackageFinding
}

func (c *deprecationCheck) file(file PackageFile) error {
	syntax := file.Syntax()
	info := c.ctx.Info()
	goVersion := c.ctx.Package().GoVersion()
	if fileVersion := info.FileVersions[syntax]; version.Compare(fileVersion, goVersion) == 1 {
		goVersion = fileVersion
	}
	for _, spec := range syntax.Imports {
		imported := info.PkgNameOf(spec)
		if imported == nil {
			continue
		}
		notice, found := c.index.packages[imported.Imported()]
		path := imported.Imported().Path()
		if !found || testRelatedPackage(c.ctx.Package().Path(), path) {
			continue
		}
		if err := c.report(file, spec.Path, path, path, notice, goVersion); err != nil {
			return err
		}
	}
	for _, declaration := range syntax.Decls {
		if function, ok := declaration.(*ast.FuncDecl); ok {
			if _, deprecated := c.index.objects[info.Defs[function.Name]]; deprecated {
				continue
			}
		}
		var failure error
		ast.Inspect(
			declaration,
			func(node ast.Node) bool {
				if failure != nil {
					return false
				}
				switch node := node.(type) {
				case *ast.SelectorExpr:
					failure = c.selector(file, node, goVersion)
				case *ast.CompositeLit:
					failure = c.literalKeys(file, node, goVersion)
				}
				return failure == nil
			},
		)
		if failure != nil {
			return failure
		}
	}
	return nil
}

func (c *deprecationCheck) selector(
	file PackageFile,
	selector *ast.SelectorExpr,
	goVersion string,
) error {
	info := c.ctx.Info()
	object := deprecationOrigin(info.ObjectOf(selector.Sel))
	notice, found := c.index.objects[object]
	if !found || c.ownPackage(object) {
		return nil
	}
	var node ast.Node = selector
	if info.Types[selector.X].IsType() {
		node = selector.Sel
	}
	return c.report(
		file,
		node,
		deprecatedName(info, selector, object),
		object.Pkg().Path(),
		notice,
		goVersion,
	)
}

func (c *deprecationCheck) literalKeys(
	file PackageFile,
	literal *ast.CompositeLit,
	goVersion string,
) error {
	info := c.ctx.Info()
	// An elided element of a []*T literal records the type *T.
	type_ := info.TypeOf(literal)
	if type_ == nil {
		return nil
	}
	type_ = dereferenceAll(type_)
	if _, ok := type_.Underlying().(*types.Struct); !ok {
		return nil
	}
	for _, element := range literal.Elts {
		pair, ok := element.(*ast.KeyValueExpr)
		if !ok {
			return nil
		}
		key, ok := pair.Key.(*ast.Ident)
		if !ok {
			return nil
		}
		object := deprecationOrigin(info.ObjectOf(key))
		notice, found := c.index.objects[object]
		if !found || c.ownPackage(object) {
			continue
		}
		name := fmt.Sprintf(
			"(%s).%s",
			types.TypeString(dereferenceAll(type_), nil),
			key.Name,
		)
		if err := c.report(file, key, name, object.Pkg().Path(), notice, goVersion);
			err != nil {
			return err
		}
	}
	return nil
}

// ownPackage reports whether the object belongs to the package under analysis
// or to the package its tests exercise.
func (c *deprecationCheck) ownPackage(object types.Object) bool {
	return object.Pkg() == nil ||
		object.Pkg() == c.ctx.Package() ||
		testRelatedPackage(c.ctx.Package().Path(), object.Pkg().Path())
}

// testRelatedPackage reports whether a package may use another's deprecated
// API because it is that package, its external test package, or the test
// main that go test generates for either.
func testRelatedPackage(user, owner string) bool {
	return user == owner ||
		strings.TrimSuffix(user, "_test") == owner ||
		strings.TrimSuffix(user, ".test") == owner ||
		strings.TrimSuffix(user, ".test") == strings.TrimSuffix(owner, "_test")
}

func (c *deprecationCheck) report(
	file PackageFile,
	node ast.Node,
	name string,
	path string,
	notice string,
	goVersion string,
) error {
	message := fmt.Sprintf("%s is deprecated: %s", name, notice)
	if std, known := deprecatedStdlib[name]; known {
		if version.Compare(goVersion, std.since) == -1 {
			return nil
		}
		switch std.alternative {
		case deprecatedNeverUse:
			message = fmt.Sprintf(
				"%s has been deprecated since %s because it shouldn't be used: %s",
				name,
				goVersionName(std.since),
				notice,
			)
		case std.since, deprecatedUseNoLonger:
			message = fmt.Sprintf(
				"%s has been deprecated since %s: %s",
				name,
				goVersionName(std.since),
				notice,
			)
		default:
			message = fmt.Sprintf(
				"%s has been deprecated since %s and an alternative has been available since %s: %s",
				name,
				goVersionName(std.since),
				goVersionName(std.alternative),
				notice,
			)
		}
	} else if !strings.Contains(path, ".") {
		// The deprecating Go version is unknown, so the target may predate it.
		return nil
	}
	range_, err := file.Range(node)
	if err != nil {
		return err
	}
	c.findings = append(
		c.findings,
		PackageFinding{
			File: file,
			Finding: Finding{
				MessageKey: "deprecated-identifier-use",
				Message: message,
				Range: range_,
				Help: "use the replacement the deprecation notice names",
			},
		},
	)
	return nil
}

// deprecationOrigin maps an instantiated generic method or field to the
// declaration that carries its doc comment.
func deprecationOrigin(object types.Object) types.Object {
	switch object := object.(type) {
	case *types.Func:
		return object.Origin()
	case *types.Var:
		return object.Origin()
	}
	return object
}

// deprecatedName spells a selected object as Staticcheck's standard-library
// table does: path.Name for package members, (T).Field for fields of the
// struct T that declares them, and the method's full name for methods.
func deprecatedName(info *types.Info, selector *ast.SelectorExpr, object types.Object) string {
	if function, ok := object.(*types.Func); ok && function.Signature().Recv() != nil {
		return function.FullName()
	}
	if selection := info.Selections[selector]; selection != nil {
		// A promoted field is named after the struct that declares it.
		owner := dereferenceAll(selection.Recv())
		path := selection.Index()
		for _, index := range path[:len(path) - 1] {
			structure, ok := owner.Underlying().(*types.Struct)
			if !ok {
				break
			}
			owner = dereferenceAll(structure.Field(index).Type())
		}
		return fmt.Sprintf("(%s).%s", types.TypeString(owner, nil), object.Name())
	}
	if identifier, ok := selector.X.(*ast.Ident); ok {
		if name, ok := info.ObjectOf(identifier).(*types.PkgName); ok {
			return name.Imported().Path() + "." + selector.Sel.Name
		}
	}
	return fmt.Sprintf(
		"(%s).%s",
		types.TypeString(info.TypeOf(selector.X), nil),
		selector.Sel.Name,
	)
}

// dereferenceAll strips pointers, including named pointer types and aliases
// of pointers, down to the pointed-to type.
func dereferenceAll(type_ types.Type) types.Type {
	for {
		pointer, ok := type_.Underlying().(*types.Pointer)
		if !ok {
			return type_
		}
		type_ = pointer.Elem()
	}
}

func goVersionName(version string) string {
	return "Go " + strings.TrimPrefix(version, "go")
}
