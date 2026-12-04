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
		KnownLimitations: []string{
			"Only unexported package-level variables and unexported fields of package-level struct types are checked; exported state may be read by other packages.",
			"A write is an assignment, increment, compound assignment, or composite literal element whose target is the field or variable itself, or an element of it reached through indexing; every other reference, such as taking its address, calling a method on it, or passing it to a function, counts as a read.",
			"Comparing structs, switching on them, or using them as map keys counts as reading every field.",
			"Package variables declared in test files are not checked, because they are usually benchmark sinks.",
			"A struct value converted to an interface in a call, assignment, return, send, or composite literal counts as reading every field, because fmt, encoders, and other reflection may read them; fields with struct tags and fields of structs converted to other struct types or through unsafe.Pointer count as read too.",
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
	fileSet, info, files := ctx.FileSet(), ctx.Info(), ctx.Files()
	// The in-package test variant also sees the reads made by tests.
	if variant, found := ctx.TestVariant(); found {
		if variant.IllTyped() || variant.Info() == nil {
			return []PackageFinding{}, nil
		}
		fileSet, info, files = variant.FileSet(), variant.Info(), variant.Files()
	}
	state := newWriteOnlyAnalysis(info, files)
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
}

func newWriteOnlyAnalysis(info *types.Info, files []PackageFile) *writeOnlyAnalysis {
	state := &writeOnlyAnalysis{
		info: info,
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
					s.track("variable", name)
				}
			case *ast.TypeSpec:
				structure, ok := value.Type.(*ast.StructType)
				if !ok {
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
				}
			case *ast.SendStmt:
				if channel, ok := s.info.TypeOf(value.Chan).Underlying().(*types.Chan);
					ok {
					s.interfaceRead(channel.Elem(), value.Value)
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
	// A map key is hashed and compared, which reads every field.
	for _, typed := range s.info.Types {
		if mapType, ok := typed.Type.(*types.Map); ok {
			s.readAllFields(mapType.Key())
		}
	}
	for _, declaration := range file.Decls {
		function, _ := declaration.(*ast.FuncDecl)
		if function == nil || function.Body == nil {
			continue
		}
		signature, _ := s.info.TypeOf(function.Name).(*types.Signature)
		s.returnReads(function.Body, signature)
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
	signature, ok := s.info.TypeOf(call.Fun).Underlying().(*types.Signature)
	if !ok {
		return
	}
	for index, argument := range call.Args {
		var parameter types.Type
		switch {
		case signature.Variadic() && index >= signature.Params().Len() - 1:
			last := signature.Params().At(signature.Params().Len() - 1).Type()
			if call.Ellipsis.IsValid() {
				parameter = last
			} else if slice, ok := last.(*types.Slice); ok {
				parameter = slice.Elem()
			}
		case index < signature.Params().Len():
			parameter = signature.Params().At(index).Type()
		}
		s.interfaceRead(parameter, argument)
	}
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
	if target == nil || value == nil || !types.IsInterface(target) {
		return
	}
	s.readAllFields(s.info.TypeOf(value))
}

func (s *writeOnlyAnalysis) readAllFields(type_ types.Type) {
	if type_ == nil || s.reflected[type_] {
		return
	}
	s.reflected[type_] = true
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
