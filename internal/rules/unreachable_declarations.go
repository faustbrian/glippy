package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// declarationIndex finds the syntax that declares a package-level type,
// constant, variable, or struct field, by declaration position, so a newly
// used declaration can mark what its own syntax refers to.
type declarationIndex struct {
	fileSet *token.FileSet
	nodes map[mainReachabilityKey][]declarationNode
	// groups maps a constant to the constants of its block, which are used
	// together, as unused-identifier treats them.
	groups map[mainReachabilityKey][]mainReachabilityKey
	used map[mainReachabilityKey]bool
	pending []declarationNode
	// reflected holds the types already walked for fields that reflection
	// or a public API's callers may read.
	reflected map[types.Type]bool
}

type declarationNode struct {
	info *types.Info
	node ast.Node
}

// usedDeclarations returns the declaration positions of the package-level
// types, constants, variables, and struct fields that reachable code uses,
// directly or through other used declarations. Reachable function bodies,
// the exported declarations of public packages in main modules, and every
// package variable initializer are the roots, and a value converted to an
// interface uses every exported field reflection can read.
func usedDeclarations(
	selected []PackageDependency,
	fileSet *token.FileSet,
	reachable map[mainReachabilityKey]bool,
	functions map[*ssa.Function]struct {
		AddrTaken bool
	},
	mainModules map[string]bool,
	hiddenUses []types.Object,
) map[mainReachabilityKey]bool {
	index := &declarationIndex{
		fileSet: fileSet,
		nodes: make(map[mainReachabilityKey][]declarationNode),
		groups: make(map[mainReachabilityKey][]mainReachabilityKey),
		used: make(map[mainReachabilityKey]bool),
		reflected: make(map[types.Type]bool),
	}
	for _, view := range selected {
		for _, file := range viewSyntax(view) {
			index.indexFile(view.Info(), file)
		}
	}
	for _, view := range selected {
		library := nestedInMainModule(view.ModulePath(), mainModules) &&
			!testPackageID(view.PackageID()) &&
			view.Package().Name() != "main" &&
			!internalPackagePath(view.Package().Path())
		for _, file := range viewSyntax(view) {
			index.markRoots(view.Info(), file, reachable, library)
		}
	}
	for function := range functions {
		for _, block := range function.Blocks {
			for _, instruction := range block.Instrs {
				if conversion, ok := instruction.(*ssa.MakeInterface); ok {
					index.markReflectedFields(conversion.X.Type())
				}
			}
		}
	}
	// Syntax the views lack, such as a cgo file, may use a struct type's
	// fields without naming them, in an unkeyed literal.
	for _, object := range hiddenUses {
		index.mark(object)
		if name, ok := object.(*types.TypeName); ok {
			if structure, ok := name.Type().Underlying().(*types.Struct); ok {
				for field := range structure.Fields() {
					index.mark(field)
				}
			}
		}
	}
	index.drain()
	return index.used
}

func (d *declarationIndex) key(position token.Pos) mainReachabilityKey {
	physical := d.fileSet.PositionFor(position, false)
	return mainReachabilityKey{physical.Filename, physical.Offset}
}

func (d *declarationIndex) indexFile(info *types.Info, file *ast.File) {
	for _, declaration := range file.Decls {
		general, _ := declaration.(*ast.GenDecl)
		if general == nil {
			continue
		}
		group := make([]mainReachabilityKey, 0)
		for _, spec := range general.Specs {
			switch value := spec.(type) {
			case *ast.TypeSpec:
				key := d.key(value.Name.Pos())
				d.nodes[key] = append(
					d.nodes[key],
					declarationNode{info, value.Type},
				)
				if value.TypeParams != nil {
					d.nodes[key] = append(
						d.nodes[key],
						declarationNode{info, value.TypeParams},
					)
				}
				if structure, ok := value.Type.(*ast.StructType); ok {
					d.indexFields(info, structure)
				}
			case *ast.ValueSpec:
				for position, name := range value.Names {
					key := d.key(name.Pos())
					if value.Type != nil {
						d.nodes[key] = append(
							d.nodes[key],
							declarationNode{info, value.Type},
						)
					}
					switch {
					case len(value.Values) == len(value.Names):
						d.nodes[key] = append(
							d.nodes[key],
							declarationNode{
								info,
								value.Values[position],
							},
						)
					case len(value.Values) == 1:
						d.nodes[key] = append(
							d.nodes[key],
							declarationNode{info, value.Values[0]},
						)
					}
					if general.Tok == token.CONST && name.Name != "_" {
						group = append(group, key)
					}
				}
			}
		}
		for _, key := range group {
			d.groups[key] = group
		}
	}
}

// indexFields records each named struct field's type syntax, including the
// fields of anonymous structs nested in field types.
func (d *declarationIndex) indexFields(info *types.Info, structure *ast.StructType) {
	for _, field := range structure.Fields.List {
		for _, name := range field.Names {
			key := d.key(name.Pos())
			d.nodes[key] = append(d.nodes[key], declarationNode{info, field.Type})
		}
		ast.Inspect(
			field.Type,
			func(node ast.Node) bool {
				if nested, ok := node.(*ast.StructType); ok {
					d.indexFields(info, nested)
					return false
				}
				return true
			},
		)
	}
}

// markRoots marks what reachable function declarations refer to, the
// exported declarations of a public package, and package variable
// initializers, which run whether or not anything reads the variable.
func (d *declarationIndex) markRoots(
	info *types.Info,
	file *ast.File,
	reachable map[mainReachabilityKey]bool,
	library bool,
) {
	for _, declaration := range file.Decls {
		switch value := declaration.(type) {
		case *ast.FuncDecl:
			if reachable[d.key(value.Name.Pos())] {
				d.pending = append(d.pending, declarationNode{info, value})
			}
			// Callers in other modules can read every exported field of what a
			// public function accepts or returns.
			if function, ok := info.Defs[value.Name].(*types.Func);
				library && ok && exportedAPIFunction(function) {
				signature := function.Type().(*types.Signature)
				for variable := range signature.Params().Variables() {
					d.markReflectedFields(variable.Type())
				}
				for variable := range signature.Results().Variables() {
					d.markReflectedFields(variable.Type())
				}
			}
		case *ast.GenDecl:
			for _, spec := range value.Specs {
				switch typed := spec.(type) {
				case *ast.TypeSpec:
					if library && typed.Name.IsExported() {
						d.markAPI(info.Defs[typed.Name])
					}
				case *ast.ValueSpec:
					// Package variable initializers run whether or not anything
					// reads the variable.
					if value.Tok == token.VAR {
						for _, initializer := range typed.Values {
							d.pending = append(
								d.pending,
								declarationNode{info, initializer},
							)
						}
					}
					for _, name := range typed.Names {
						if name.Name == "_" {
							d.mark(info.Defs[name])
						} else if library && name.IsExported() {
							d.markAPI(info.Defs[name])
						}
					}
				}
			}
		}
	}
}

// markAPI marks a public declaration and every exported field reachable
// through its type, which callers in other modules can read.
func (d *declarationIndex) markAPI(object types.Object) {
	if object == nil {
		return
	}
	d.mark(object)
	d.markReflectedFields(object.Type())
}

// mark records an object as used and queues its declaration syntax, and for
// a constant, the rest of its block.
func (d *declarationIndex) mark(object types.Object) {
	if object == nil || !object.Pos().IsValid() {
		return
	}
	if variable, ok := object.(*types.Var); ok {
		object = variable.Origin()
	}
	key := d.key(object.Pos())
	if d.used[key] {
		return
	}
	d.used[key] = true
	d.pending = append(d.pending, d.nodes[key]...)
	for _, member := range d.groups[key] {
		if !d.used[member] {
			d.used[member] = true
			d.pending = append(d.pending, d.nodes[member]...)
		}
	}
}

// markReflectedFields marks every exported and embedded field of a struct,
// through pointers, slices, arrays, channels, map keys and values, function
// signatures, and interface methods, because a value converted to an
// interface may be read by reflection, as encoders do, and a value that
// crosses a public API may be read by its callers.
func (d *declarationIndex) markReflectedFields(type_ types.Type) {
	if type_ == nil || d.reflected[type_] {
		return
	}
	d.reflected[type_] = true
	switch value := type_.Underlying().(type) {
	case *types.Pointer:
		d.markReflectedFields(value.Elem())
	case *types.Slice:
		d.markReflectedFields(value.Elem())
	case *types.Array:
		d.markReflectedFields(value.Elem())
	case *types.Chan:
		d.markReflectedFields(value.Elem())
	case *types.Map:
		d.markReflectedFields(value.Key())
		d.markReflectedFields(value.Elem())
	case *types.Signature:
		for variable := range value.Params().Variables() {
			d.markReflectedFields(variable.Type())
		}
		for variable := range value.Results().Variables() {
			d.markReflectedFields(variable.Type())
		}
	case *types.Interface:
		for method := range value.Methods() {
			d.markReflectedFields(method.Type())
		}
	case *types.Struct:
		for field := range value.Fields() {
			if field.Exported() || field.Embedded() {
				d.mark(field)
				d.markReflectedFields(field.Type())
			}
		}
	}
}

func (d *declarationIndex) drain() {
	for len(d.pending) != 0 {
		current := d.pending[len(d.pending) - 1]
		d.pending = d.pending[:len(d.pending) - 1]
		d.visit(current)
	}
}

// visit marks what one piece of syntax refers to: identifiers, including a
// method's receiver type and promoted fields, every field of an unkeyed
// struct literal, and every field of both sides of a struct conversion.
func (d *declarationIndex) visit(item declarationNode) {
	info := item.info
	ast.Inspect(
		item.node,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.Ident:
				d.mark(info.Uses[value])
			case *ast.CompositeLit:
				structure, ok := unusedCoreType(
					unusedDereference(info.TypeOf(value)),
				).(*types.Struct)
				if ok && len(value.Elts) != 0 {
					if _, keyed := value.Elts[0].(*ast.KeyValueExpr); !keyed {
						for field := range structure.Fields() {
							d.mark(field)
						}
					}
				}
			case *ast.CallExpr:
				// Converting between struct types needs identical fields, so a
				// conversion uses every field of both types.
				if conversion, ok := info.Types[value.Fun];
					ok && conversion.IsType() && len(value.Args) == 1 {
					for _, type_ := range
						[]types.Type{
							conversion.Type,
							info.TypeOf(value.Args[0]),
						} {
						if structure, ok := unusedDereference(
							type_,
						).Underlying().(*types.Struct);
							ok {
							for field := range structure.Fields() {
								d.mark(field)
							}
						}
					}
				}
			}
			return true
		},
	)
}

// unreachableDeclarationFindings reports exported package-level types,
// constants, and variables, and exported fields of used struct types, in a
// package's non-test files that no reachable code uses.
func unreachableDeclarationFindings(
	ctx *PackageContext,
	used map[mainReachabilityKey]bool,
) ([]PackageFinding, error) {
	findings := make([]PackageFinding, 0)
	isUsed := func(position token.Pos) bool {
		physical := ctx.FileSet().PositionFor(position, false)
		return used[mainReachabilityKey{physical.Filename, physical.Offset}]
	}
	for _, file := range ctx.Files() {
		if !file.Target() ||
			file.Syntax() == nil ||
			file.Source() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		report := func(name *ast.Ident, kind string) error {
			range_, err := file.Range(name)
			if err != nil {
				return err
			}
			findings = append(
				findings,
				PackageFinding{
					File: file,
					Finding: Finding{
						MessageKey: "unreachable-from-main",
						Message: fmt.Sprintf(
							"%s %s is not used by code reachable from any main package",
							kind,
							name.Name,
						),
						Range: range_,
						Help: "remove the unused " +
							kind +
							", or list the code that uses it in the rule's roots option",
					},
				},
			)
			return nil
		}
		for _, declaration := range file.Syntax().Decls {
			general, _ := declaration.(*ast.GenDecl)
			if general == nil {
				continue
			}
			for _, spec := range general.Specs {
				switch value := spec.(type) {
				case *ast.TypeSpec:
					if !value.Name.IsExported() {
						continue
					}
					if !isUsed(value.Name.Pos()) {
						if err := report(value.Name, "type"); err != nil {
							return nil, err
						}
						continue
					}
					structure, ok := value.Type.(*ast.StructType)
					if !ok {
						continue
					}
					for _, field := range structure.Fields.List {
						for _, name := range field.Names {
							if name.IsExported() &&
								!isUsed(name.Pos()) {
								if err := report(name, "field");
									err != nil {
									return nil, err
								}
							}
						}
					}
				case *ast.ValueSpec:
					kind := "variable"
					if general.Tok == token.CONST {
						kind = "constant"
					}
					for position, name := range value.Names {
						if !name.IsExported() || isUsed(name.Pos()) {
							continue
						}
						// A variable whose initializer calls something with
						// possible side effects, such as a registration, may be
						// kept for that effect.
						if general.Tok == token.VAR &&
							len(value.Values) != 0 {
							initializer := value.Values[min(
								position,
								len(value.Values) - 1,
							)]
							if effectfulInitializer(
								ctx.Info(),
								initializer,
							) {
								continue
							}
						}
						if err := report(name, kind); err != nil {
							return nil, err
						}
					}
				}
			}
		}
	}
	return findings, nil
}

// effectfulInitializer reports whether an initializer calls anything other
// than a conversion, a builtin, errors.New, or fmt.Errorf, outside function
// literals, which do not run during initialization.
func effectfulInitializer(info *types.Info, expression ast.Expr) bool {
	effectful := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			if effectful {
				return false
			}
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				callee := info.Types[value.Fun]
				if callee.IsType() || callee.IsBuiltin() {
					return true
				}
				var object types.Object
				switch function := ast.Unparen(value.Fun).(type) {
				case *ast.Ident:
					object = info.Uses[function]
				case *ast.SelectorExpr:
					object = info.Uses[function.Sel]
				}
				if !exactPackageFunction(object, "errors", "New") &&
					!exactPackageFunction(object, "fmt", "Errorf") {
					effectful = true
				}
			}
			return true
		},
	)
	return effectful
}
