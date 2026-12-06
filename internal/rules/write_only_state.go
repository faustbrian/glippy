package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

type writeOnlyStateRule struct{}

// NewWriteOnlyStateRule constructs the rule for unexported struct fields and
// package variables that are assigned but never read.
func NewWriteOnlyStateRule() Rule {
	return writeOnlyStateRule{}
}

func (writeOnlyStateRule) Metadata() Metadata {
	return Metadata{
		ID: "write-only-state",
		Summary: "detects unexported struct fields and package variables that are assigned but never read",
		Documentation: "An unexported struct field or package variable can only be read by its own package and that package's tests. When those only ever assign it, the stored value has no effect: the writes are dead, and the field or variable often marks a feature that was never wired up or a read that was removed. unused-identifier and Staticcheck count a write as a use, so they do not report this.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryMaintainability, CategorySuspicious},
		TargetMatrix: TargetMatrixMerge{Intersect: true},
		KnownLimitations: []string{
			"Only unexported package-level variables and unexported fields of package-level struct types that no exported declaration exposes are checked; other packages can compare, hash, or reflect on values of an exposed type, and exported state may be read by other packages and modules.",
			"Packages that use cgo and variables named by go:linkname are skipped, because their reads can be invisible to Go; with cgo disabled, files that import C are excluded from the build and their reads are not seen.",
			"A write is an assignment, increment, compound assignment, or composite literal element whose target is the field or variable itself, or an element of an array value it holds; writing through a slice, map, or pointer reads the reference, and every other reference, such as taking its address, calling a method on it, or passing it to a function, counts as a read.",
			"Comparing structs, switching on them, using them as map keys, or passing them as type arguments to generic code counts as reading every field.",
			"Package variables declared in test files are not checked, because they are usually benchmark sinks.",
			"A struct value converted to an interface in a call, assignment, range statement, return, send, or composite literal counts as reading every field, because fmt, encoders, and other reflection may read them; fields with struct tags and fields of structs converted to other struct types or through unsafe.Pointer count as read too.",
			"Reads in files the current build tags exclude, or through reflection this rule cannot see, are not counted.",
			"No fix is offered because removing the state may also remove the code that computes it.",
		},
		Examples: []Example{
			{
				Title: "Remove a field nothing reads",
				Incorrect: "type client struct{ retries int }\nfunc (c *client) fail() { c.retries++ }",
				Correct: "type client struct{}\nfunc (c *client) fail() {}",
			},
		},
	}
}

func (writeOnlyStateRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf("write-only-state requires type information")
	}
	fileSet, info, files, package_ := ctx.FileSet(), ctx.Info(), ctx.Files(), ctx.Package()
	// The in-package test variant also sees the reads made by tests.
	if variant, found := ctx.TestVariant(); found {
		if variant.IllTyped() || variant.Info() == nil || variant.Package() == nil {
			return []PackageFinding{}, nil
		}
		fileSet, info, files, package_ = variant.FileSet(), variant.Info(), variant.Files(), variant.Package()
	}
	// The typed syntax omits cgo files, so their reads are invisible.
	if cgoPackage(package_) {
		return []PackageFinding{}, nil
	}
	state := newWriteOnlyAnalysis(info, files, exposedTypes(package_))
	targets := make(map[string]PackageFile)
	for _, file := range ctx.Files() {
		if file.Target() && file.Source() != nil {
			targets[file.Source().Path()] = file
		}
	}
	findings := make([]PackageFinding, 0)
	for _, candidate := range state.candidates {
		if state.read[candidate.object] || !state.written[candidate.object] {
			continue
		}
		position := fileSet.PositionFor(candidate.name.Pos(), false)
		file, found := targets[position.Filename]
		if !found {
			continue
		}
		tokenFile := ctx.FileSet().File(file.Syntax().Pos())
		if tokenFile == nil {
			return nil, fmt.Errorf(
				"write-only-state target file has no position mapping",
			)
		}
		start := tokenFile.Pos(position.Offset)
		range_, err := file.PositionRange(
			start,
			start + token.Pos(len(candidate.name.Name)),
		)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			PackageFinding{
				File: file,
				Finding: Finding{
					MessageKey: "write-only-state",
					Message: fmt.Sprintf(
						"%s %s is assigned but never read",
						candidate.kind,
						candidate.name.Name,
					),
					Range: range_,
					Help: "remove the " +
						candidate.kind +
						" and its assignments, or read it where its value matters",
				},
			},
		)
	}
	return findings, nil
}

type writeOnlyCandidate struct {
	kind string
	name *ast.Ident
	object types.Object
}

type writeOnlyAnalysis struct {
	info *types.Info
	candidates []writeOnlyCandidate
	tracked map[types.Object]bool
	read map[types.Object]bool
	written map[types.Object]bool
	// writeTargets holds the identifiers that name a write target, so the
	// general reference walk does not count them as reads.
	writeTargets map[*ast.Ident]bool
	// reflected holds the types already walked for fields reflection reads.
	reflected map[types.Type]bool
	// exposed holds the named types other packages can obtain values of.
	exposed map[*types.TypeName]bool
	// linked holds names a go:linkname directive exposes to other packages.
	linked map[string]bool
}

func newWriteOnlyAnalysis(
	info *types.Info,
	files []PackageFile,
	exposed map[*types.TypeName]bool,
) *writeOnlyAnalysis {
	state := &writeOnlyAnalysis{
		info: info,
		exposed: exposed,
		linked: linknamedNames(files),
		tracked: make(map[types.Object]bool),
		read: make(map[types.Object]bool),
		written: make(map[types.Object]bool),
		writeTargets: make(map[*ast.Ident]bool),
		reflected: make(map[types.Type]bool),
	}
	for _, file := range files {
		if file.Syntax() != nil && file.Source() != nil {
			state.collectCandidates(
				file.Syntax(),
				strings.HasSuffix(file.Source().Path(), "_test.go"),
			)
		}
	}
	for _, file := range files {
		if file.Syntax() != nil {
			state.collectWrites(file.Syntax())
		}
	}
	for _, file := range files {
		if file.Syntax() != nil {
			state.collectReads(file.Syntax())
		}
	}
	// A map key is hashed and compared, which reads every field, and generic
	// code may compare, hash, or reflect on any type argument.
	for _, typed := range info.Types {
		if mapType, ok := typed.Type.Underlying().(*types.Map); ok {
			state.readAllFields(mapType.Key())
		}
	}
	for _, instance := range info.Instances {
		for argument := range instance.TypeArgs.Types() {
			state.readAllFields(argument)
		}
	}
	return state
}

func (s *writeOnlyAnalysis) track(kind string, name *ast.Ident) {
	object := s.info.Defs[name]
	if object == nil || name.Name == "_" || name.IsExported() {
		return
	}
	s.tracked[object] = true
	s.candidates = append(s.candidates, writeOnlyCandidate{kind, name, object})
}

func (s *writeOnlyAnalysis) collectCandidates(file *ast.File, testFile bool) {
	for _, declaration := range file.Decls {
		general, _ := declaration.(*ast.GenDecl)
		if general == nil {
			continue
		}
		for _, spec := range general.Specs {
			switch value := spec.(type) {
			case *ast.ValueSpec:
				// A variable declared in a test file is usually a benchmark
				// sink, written only to keep the compiler from eliding work.
				if general.Tok != token.VAR || testFile {
					continue
				}
				for _, name := range value.Names {
					if !s.linked[name.Name] {
						s.track("variable", name)
					}
				}
			case *ast.TypeSpec:
				structure, ok := value.Type.(*ast.StructType)
				// Other packages can compare, hash, or reflect on values of an
				// exposed type, which reads its unexported fields too.
				typeName, _ := s.info.Defs[value.Name].(*types.TypeName)
				if !ok || typeName == nil || s.exposed[typeName] {
					continue
				}
				for _, field := range structure.Fields.List {
					if field.Tag != nil {
						continue
					}
					for _, name := range field.Names {
						s.track("field", name)
					}
				}
			}
		}
	}
}

// collectWrites records the identifiers that are write targets.
func (s *writeOnlyAnalysis) collectWrites(file *ast.File) {
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.AssignStmt:
				for _, target := range value.Lhs {
					s.writeTarget(target)
				}
			case *ast.IncDecStmt:
				s.writeTarget(value.X)
			case *ast.RangeStmt:
				if value.Key != nil {
					s.writeTarget(value.Key)
				}
				if value.Value != nil {
					s.writeTarget(value.Value)
				}
			case *ast.ValueSpec:
				if len(value.Values) != 0 {
					for _, name := range value.Names {
						s.markWrite(name, s.info.Defs[name])
					}
				}
			case *ast.CompositeLit:
				s.literalWrites(value)
			}
			return true
		},
	)
}

// writeTarget records the field or variable an assignment target names,
// through parentheses and indexing.
func (s *writeOnlyAnalysis) writeTarget(target ast.Expr) {
	for {
		switch value := ast.Unparen(target).(type) {
		case *ast.IndexExpr:
			// Writing an element of an array value writes the array itself;
			// writing through a slice, map, or pointer reads the reference to
			// shared storage the caller may hold.
			if _, array := unusedCoreType(s.info.TypeOf(value.X)).(*types.Array);
				!array {
				return
			}
			target = value.X
			continue
		case *ast.Ident:
			s.markWrite(value, s.info.Uses[value])
		case *ast.SelectorExpr:
			s.markWrite(value.Sel, s.info.Uses[value.Sel])
		}
		return
	}
}

func (s *writeOnlyAnalysis) markWrite(identifier *ast.Ident, object types.Object) {
	if object == nil {
		return
	}
	if variable, ok := object.(*types.Var); ok {
		object = variable.Origin()
	}
	if !s.tracked[object] {
		return
	}
	s.written[object] = true
	s.writeTargets[identifier] = true
}

// literalWrites records the fields a struct literal sets.
func (s *writeOnlyAnalysis) literalWrites(literal *ast.CompositeLit) {
	structure, ok := unusedCoreType(unusedDereference(s.info.TypeOf(literal))).(*types.Struct)
	if !ok || len(literal.Elts) == 0 {
		return
	}
	if _, keyed := literal.Elts[0].(*ast.KeyValueExpr); !keyed {
		for field := range structure.Fields() {
			if s.tracked[field.Origin()] {
				s.written[field.Origin()] = true
			}
		}
		return
	}
	for _, element := range literal.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			if key, ok := pair.Key.(*ast.Ident); ok {
				s.markWrite(key, s.info.Uses[key])
			}
		}
	}
}

// collectReads counts every other reference as a read, and marks the fields
// that interface conversions, struct conversions, and unsafe conversions may
// read.
func (s *writeOnlyAnalysis) collectReads(file *ast.File) {
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.Ident:
				if !s.writeTargets[value] {
					s.markRead(s.info.Uses[value])
				}
			case *ast.CallExpr:
				s.callReads(value)
			case *ast.AssignStmt:
				if len(value.Lhs) == len(value.Rhs) {
					for index, target := range value.Lhs {
						s.interfaceRead(
							s.info.TypeOf(target),
							value.Rhs[index],
						)
					}
				} else if len(value.Rhs) == 1 {
					// A multi-value call assigned to interface targets converts
					// only the values at those positions. go/types records a
					// comma-ok map index, receive, or type assertion as a
					// tuple too.
					tuple, _ := s.info.TypeOf(value.Rhs[0]).(*types.Tuple)
					for index, target := range value.Lhs {
						if tuple == nil || index >= tuple.Len() {
							continue
						}
						s.interfaceElementRead(
							s.info.TypeOf(target),
							tuple.At(index).Type(),
						)
					}
				}
			case *ast.RangeStmt:
				// A range statement that assigns to existing interface
				// variables converts each element it stores there.
				if value.Tok == token.ASSIGN {
					key, element := rangeElementTypes(s.info.TypeOf(value.X))
					s.rangeTargetRead(value.Key, key)
					s.rangeTargetRead(value.Value, element)
				}
			case *ast.SendStmt:
				// A channel of type-parameter type sends through its core type.
				if channel, ok := unusedCoreType(
					s.info.TypeOf(value.Chan),
				).(*types.Chan);
					ok {
					s.interfaceRead(channel.Elem(), value.Value)
				}
			case *ast.ValueSpec:
				if value.Type != nil {
					declared := s.info.TypeOf(value.Type)
					if tuple, ok := s.multiValue(value.Values); ok {
						// Each value of a multi-value call converts to the
						// declared type on its own.
						for element := range tuple.Variables() {
							s.interfaceElementRead(
								declared,
								element.Type(),
							)
						}
					} else {
						for _, initializer := range value.Values {
							s.interfaceRead(declared, initializer)
						}
					}
				}
			case *ast.IndexExpr:
				if mapType, ok := unusedCoreType(
					s.info.TypeOf(value.X),
				).(*types.Map);
					ok {
					s.interfaceRead(mapType.Key(), value.Index)
				}
			case *ast.CompositeLit:
				s.literalReads(value)
			case *ast.BinaryExpr:
				// Comparing structs reads every field.
				if value.Op == token.EQL || value.Op == token.NEQ {
					s.readAllFields(s.info.TypeOf(value.X))
					s.readAllFields(s.info.TypeOf(value.Y))
				}
			case *ast.SwitchStmt:
				if value.Tag != nil {
					s.readAllFields(s.info.TypeOf(value.Tag))
				}
			}
			return true
		},
	)
	for _, declaration := range file.Decls {
		switch value := declaration.(type) {
		case *ast.FuncDecl:
			if value.Body != nil {
				signature, _ := s.info.TypeOf(value.Name).(*types.Signature)
				s.returnReads(value.Body, signature)
			}
		case *ast.GenDecl:
			// Function literals in package-level initializers have their own
			// returns.
			ast.Inspect(
				value,
				func(node ast.Node) bool {
					if literal, ok := node.(*ast.FuncLit); ok {
						signature, _ := s.info.TypeOf(
							literal,
						).(*types.Signature)
						s.returnReads(literal.Body, signature)
						return false
					}
					return true
				},
			)
		}
	}
}

func (s *writeOnlyAnalysis) markRead(object types.Object) {
	if variable, ok := object.(*types.Var); ok {
		s.read[variable.Origin()] = true
	}
}

// callReads handles conversions and interface-typed arguments.
func (s *writeOnlyAnalysis) callReads(call *ast.CallExpr) {
	callee := s.info.Types[call.Fun]
	if callee.IsType() && len(call.Args) == 1 {
		source := s.info.TypeOf(call.Args[0])
		target := callee.Type
		_, sourceStruct := unusedDereference(source).Underlying().(*types.Struct)
		_, targetStruct := unusedDereference(target).Underlying().(*types.Struct)
		unsafePointer := types.Identical(
			target.Underlying(),
			types.Typ[types.UnsafePointer],
		) ||
			types.Identical(source.Underlying(), types.Typ[types.UnsafePointer])
		if (sourceStruct && targetStruct) || unsafePointer {
			s.readAllFields(source)
			s.readAllFields(target)
		}
		s.interfaceRead(target, call.Args[0])
		return
	}
	// A callee of type-parameter type, such as f in
	// func apply[F ~func(any)](f F), calls through its constraint's core type.
	signature, ok := unusedCoreType(s.info.TypeOf(call.Fun)).(*types.Signature)
	if !ok {
		return
	}
	if tuple, ok := s.multiValue(call.Args); ok {
		// A multi-value call spread into parameters converts each value to
		// its own parameter.
		for index := range tuple.Len() {
			s.interfaceElementRead(
				callParameter(signature, index, false),
				tuple.At(index).Type(),
			)
		}
		return
	}
	for index, argument := range call.Args {
		s.interfaceRead(callParameter(signature, index, call.Ellipsis.IsValid()), argument)
	}
}

// multiValue returns the result types of a single multi-value call that
// supplies every value of an argument or initializer list.
func (s *writeOnlyAnalysis) multiValue(values []ast.Expr) (*types.Tuple, bool) {
	if len(values) != 1 {
		return nil, false
	}
	tuple, ok := s.info.TypeOf(values[0]).(*types.Tuple)
	return tuple, ok
}

// callParameter returns the type the argument at index converts to: the
// element type past the last fixed parameter of a variadic call, or the
// slice itself when the call spreads one with an ellipsis.
func callParameter(signature *types.Signature, index int, ellipsis bool) types.Type {
	parameters := signature.Params()
	switch {
	case signature.Variadic() && index >= parameters.Len() - 1:
		last := parameters.At(parameters.Len() - 1).Type()
		if ellipsis {
			return last
		}
		if slice, ok := last.(*types.Slice); ok {
			return slice.Elem()
		}
		return nil
	case index < parameters.Len():
		return parameters.At(index).Type()
	}
	return nil
}

// literalReads handles interface-typed elements of composite literals.
func (s *writeOnlyAnalysis) literalReads(literal *ast.CompositeLit) {
	switch container := unusedCoreType(unusedDereference(s.info.TypeOf(literal))).(type) {
	case *types.Slice:
		for _, element := range literal.Elts {
			s.interfaceRead(container.Elem(), literalValue(element))
		}
	case *types.Array:
		for _, element := range literal.Elts {
			s.interfaceRead(container.Elem(), literalValue(element))
		}
	case *types.Map:
		for _, element := range literal.Elts {
			s.interfaceRead(container.Elem(), literalValue(element))
			if pair, ok := element.(*ast.KeyValueExpr); ok {
				s.interfaceRead(container.Key(), pair.Key)
			}
		}
	case *types.Struct:
		for index, element := range literal.Elts {
			if pair, ok := element.(*ast.KeyValueExpr); ok {
				s.interfaceRead(s.info.TypeOf(pair.Key), pair.Value)
			} else if index < container.NumFields() {
				s.interfaceRead(container.Field(index).Type(), element)
			}
		}
	}
}

func literalValue(element ast.Expr) ast.Expr {
	if pair, ok := element.(*ast.KeyValueExpr); ok {
		return pair.Value
	}
	return element
}

// returnReads handles values returned as interface-typed results, skipping
// nested function literals, whose returns belong to their own signatures.
func (s *writeOnlyAnalysis) returnReads(body *ast.BlockStmt, signature *types.Signature) {
	if signature == nil {
		return
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				literal, _ := s.info.TypeOf(value).(*types.Signature)
				s.returnReads(value.Body, literal)
				return false
			case *ast.ReturnStmt:
				if len(value.Results) == signature.Results().Len() {
					for index, result := range value.Results {
						s.interfaceRead(
							signature.Results().At(index).Type(),
							result,
						)
					}
				} else if len(value.Results) == 1 {
					// A multi-value call returned into interface results
					// converts only the values at those positions.
					tuple, _ := s.info.TypeOf(value.Results[0]).(*types.Tuple)
					for index := range signature.Results().Len() {
						if tuple == nil || index >= tuple.Len() {
							continue
						}
						s.interfaceElementRead(
							signature.Results().At(index).Type(),
							tuple.At(index).Type(),
						)
					}
				}
			}
			return true
		},
	)
}

// interfaceRead marks every field of a struct value converted to an
// interface type as read, because the receiver of the interface may inspect
// it by reflection.
func (s *writeOnlyAnalysis) interfaceRead(target types.Type, value ast.Expr) {
	if target == nil || value == nil {
		return
	}
	if !types.IsInterface(target) {
		return
	}
	s.readAllFields(s.info.TypeOf(value))
}

// rangeTargetRead marks the fields of a range element as read when the
// range assigns it to an existing interface target.
func (s *writeOnlyAnalysis) rangeTargetRead(target ast.Expr, element types.Type) {
	if target != nil {
		s.interfaceElementRead(s.info.TypeOf(target), element)
	}
}

// rangeElementTypes returns the types a range statement over a value of
// the given type yields for its key and value positions, through the core
// type of a type parameter. A position that yields no value that could hold
// a struct is nil. The rule runs only on well-typed packages, so a range
// over a pointer is a range over an array pointer, and a range over a
// function is over an iterator whose one parameter is a yield function.
func rangeElementTypes(type_ types.Type) (types.Type, types.Type) {
	switch value := unusedCoreType(type_).(type) {
	case *types.Pointer:
		return rangeElementTypes(value.Elem())
	case *types.Slice:
		return nil, value.Elem()
	case *types.Array:
		return nil, value.Elem()
	case *types.Map:
		return value.Key(), value.Elem()
	case *types.Chan:
		return value.Elem(), nil
	case *types.Signature:
		yield := unusedCoreType(value.Params().At(0).Type()).(*types.Signature)
		var yielded [2]types.Type
		for index := range yield.Params().Len() {
			yielded[index] = yield.Params().At(index).Type()
		}
		return yielded[0], yielded[1]
	}
	return nil, nil
}

// interfaceElementRead marks the fields of one value of a multi-value call
// as read when its destination is an interface type.
func (s *writeOnlyAnalysis) interfaceElementRead(target, element types.Type) {
	if target != nil && types.IsInterface(target) {
		s.readAllFields(element)
	}
}

func (s *writeOnlyAnalysis) readAllFields(type_ types.Type) {
	if type_ == nil || s.reflected[type_] {
		return
	}
	s.reflected[type_] = true
	// Callers split multi-value results per position, so a tuple never
	// reaches this point in well-typed code.
	switch value := type_.Underlying().(type) {
	case *types.Pointer:
		s.readAllFields(value.Elem())
	case *types.Slice:
		s.readAllFields(value.Elem())
	case *types.Array:
		s.readAllFields(value.Elem())
	case *types.Map:
		s.readAllFields(value.Key())
		s.readAllFields(value.Elem())
	case *types.Struct:
		for field := range value.Fields() {
			s.read[field.Origin()] = true
			s.readAllFields(field.Type())
		}
	}
}

// cgoPackage reports whether a package uses cgo. go/packages type-checks
// cgo files only in generated form, which links the package to runtime/cgo,
// and the analyzed syntax leaves them out.
func cgoPackage(package_ *types.Package) bool {
	if package_ == nil {
		return false
	}
	for _, imported := range package_.Imports() {
		if imported.Path() == "runtime/cgo" {
			return true
		}
	}
	return false
}

// exposedTypes returns the named types of a package whose values other
// packages can obtain: exported types and every named type reachable from
// the types of exported declarations and exported methods.
func exposedTypes(package_ *types.Package) map[*types.TypeName]bool {
	exposed := make(map[*types.TypeName]bool)
	seen := make(map[types.Type]bool)
	var expose func(types.Type)
	expose = func(type_ types.Type) {
		if type_ == nil || seen[type_] {
			return
		}
		seen[type_] = true
		if named, ok := types.Unalias(type_).(*types.Named); ok {
			exposed[named.Origin().Obj()] = true
			for method := range named.Methods() {
				if method.Exported() {
					expose(method.Type())
				}
			}
			for argument := range named.TypeArgs().Types() {
				expose(argument)
			}
		}
		switch value := type_.Underlying().(type) {
		case *types.Pointer:
			expose(value.Elem())
		case *types.Slice:
			expose(value.Elem())
		case *types.Array:
			expose(value.Elem())
		case *types.Chan:
			expose(value.Elem())
		case *types.Map:
			expose(value.Key())
			expose(value.Elem())
		case *types.Signature:
			for variable := range value.Params().Variables() {
				expose(variable.Type())
			}
			for variable := range value.Results().Variables() {
				expose(variable.Type())
			}
		case *types.Interface:
			for method := range value.Methods() {
				expose(method.Type())
			}
		case *types.Struct:
			for field := range value.Fields() {
				expose(field.Type())
			}
		}
	}
	scope := package_.Scope()
	for _, name := range scope.Names() {
		if object := scope.Lookup(name); object.Exported() {
			expose(object.Type())
		}
	}
	return exposed
}
