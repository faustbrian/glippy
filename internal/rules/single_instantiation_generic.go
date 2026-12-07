package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"
)

type singleInstantiationGenericRule struct{}

// NewSingleInstantiationGenericRule constructs the rule for exported generic
// declarations in internal packages that the load instantiates with only one
// type-argument list.
func NewSingleInstantiationGenericRule() Rule {
	return singleInstantiationGenericRule{}
}

func (singleInstantiationGenericRule) Metadata() Metadata {
	return Metadata{
		ID: "single-instantiation-generic",
		Summary: "detects internal generic declarations the load instantiates with only one type-argument list",
		Documentation: "When To Use Generics and the Google style guide advise against a type parameter that only ever takes one type: the generic code is harder to read than the plain code it stands for, and nothing gains from the abstraction. Code under an internal directory can only be imported from below its parent directory, so linting that tree finds every instantiation. This restriction rule reports an exported generic function or type in an internal package that every instantiation in the load gives the same type arguments, and names them so the declaration can be written for that type.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresDependencySyntax: true,
		Categories: []Category{CategoryMaintainability},
		TargetMatrix: TargetMatrixMerge{Intersect: true},
		KnownLimitations: []string{
			"Only exported declarations in internal packages are reported, because exported API outside internal packages may have instantiations in other modules.",
			"Instantiations are counted across every module package and test in the load, so lint the whole tree; a partial load can hide the second instantiation. Loads that do not include every test variant, such as file= queries from editors, and loads with a type error in any module package report nothing. Modules whose own path has an internal element are skipped.",
			"An instantiation whose type arguments mention another type parameter, such as a call from inside another generic function, depends on that function's instantiations, so the declaration is not reported at all.",
			"Instantiations inside the declaration itself, and inside the methods of a generic type, do not count. A declaration that is never instantiated belongs to unused-interface-or-generic.",
			"Uses in files the build selection excludes are not seen unless analysis.targets adds a target that compiles them.",
			"No fix is offered because rewriting a generic declaration for one type is a design decision.",
		},
		Examples: []Example{
			{
				Title: "Write the helper for the one type it serves",
				Incorrect: "// internal/orders/orders.go\nfunc Total[T Order](items []T) int { ... } // only Total[Order] is used",
				Correct: "// internal/orders/orders.go\nfunc Total(items []Order) int { ... }",
			},
		},
	}
}

func (singleInstantiationGenericRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf("single-instantiation-generic requires type information")
	}
	if !internalPackagePath(ctx.Package().Path()) || !ctx.Tests().Loaded {
		return []PackageFinding{}, nil
	}
	module := packageModulePath(ctx)
	if module == "" || internalPackagePath(module) {
		return []PackageFinding{}, nil
	}
	value, err := ctx.ProgramValue(
		"loaded instantiations",
		func() (any, error) {
			views, _ := ctx.ProgramPackages()
			return collectInstantiations(views), nil
		},
	)
	if err != nil {
		return nil, err
	}
	instances := value.(*loadedInstantiations)
	if instances.incomplete {
		return []PackageFinding{}, nil
	}
	ownMethods := genericMethodRanges(ctx)
	findings := make([]PackageFinding, 0)
	for _, file := range ctx.Files() {
		if !file.Target() ||
			file.Syntax() == nil ||
			file.Source() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		for _, candidate := range unusedCandidates(ctx.Info(), file.Syntax()) {
			if candidate.kind == "interface" {
				continue
			}
			only, single := instances.single(
				positionKey(ctx.FileSet(), candidate.object.Pos()),
				ownRegions(ctx, candidate, ownMethods),
			)
			if !single {
				continue
			}
			range_, err := file.Range(candidate.name)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				PackageFinding{
					File: file,
					Finding: Finding{
						MessageKey: "single-instantiation-generic",
						Message: fmt.Sprintf(
							"generic %s %s is instantiated only as %s[%s] in the load",
							candidate.kind,
							candidate.name.Name,
							candidate.name.Name,
							only,
						),
						Range: range_,
						Help: "write the declaration for " +
							only +
							" instead of a type parameter",
					},
				},
			)
		}
	}
	return findings, nil
}

type sourceRegion struct {
	start sourceKey
	end sourceKey
}

// ownRegions returns the source regions of a declaration and of the methods
// written for it, where a reference cannot choose its type arguments.
func ownRegions(
	ctx *PackageContext,
	candidate unusedAbstraction,
	methods map[types.Object][]ast.Node,
) []sourceRegion {
	nodes := append([]ast.Node{candidate.own}, methods[candidate.object]...)
	regions := make([]sourceRegion, 0, len(nodes))
	for _, node := range nodes {
		regions = append(
			regions,
			sourceRegion{
				positionKey(ctx.FileSet(), node.Pos()),
				positionKey(ctx.FileSet(), node.End()),
			},
		)
	}
	return regions
}

type instantiation struct {
	at sourceKey
	key string
	display string
	open bool
}

type loadedInstantiations struct {
	incomplete bool
	// byDeclaration maps a generic declaration's position to every
	// instantiation of it in the load.
	byDeclaration map[sourceKey][]instantiation
}

// collectInstantiations indexes every instantiation of an internal generic
// declaration made by any module package or test variant in the load.
func collectInstantiations(views []PackageDependency) *loadedInstantiations {
	loaded := &loadedInstantiations{byDeclaration: make(map[sourceKey][]instantiation)}
	for _, view := range views {
		if view.ModulePath() == "" || view.Info() == nil || view.FileSet() == nil {
			continue
		}
		if view.IllTyped() {
			loaded.incomplete = true
		}
		for identifier, instance := range view.Info().Instances {
			object := view.Info().Uses[identifier]
			if object == nil ||
				object.Pkg() == nil ||
				!internalPackagePath(object.Pkg().Path()) {
				continue
			}
			full := make([]string, 0, instance.TypeArgs.Len())
			short := make([]string, 0, instance.TypeArgs.Len())
			open := false
			for index := range instance.TypeArgs.Len() {
				argument := instance.TypeArgs.At(index)
				open = open || mentionsTypeParameter(argument)
				full = append(full, types.TypeString(argument, nil))
				short = append(
					short,
					types.TypeString(argument, (*types.Package).Name),
				)
			}
			declared := positionKey(view.FileSet(), object.Pos())
			loaded.byDeclaration[declared] = append(
				loaded.byDeclaration[declared],
				instantiation{
					at: positionKey(view.FileSet(), identifier.Pos()),
					key: strings.Join(full, ", "),
					display: strings.Join(short, ", "),
					open: open,
				},
			)
		}
	}
	return loaded
}

// single reports the one type-argument list every instantiation outside the
// given regions uses, when there is exactly one and none is open.
func (l *loadedInstantiations) single(declared sourceKey, regions []sourceRegion) (string, bool) {
	key, display := "", ""
	for _, instance := range l.byDeclaration[declared] {
		inside := false
		for _, region := range regions {
			inside = inside ||
				instance.at.file == region.start.file &&
					instance.at.offset >= region.start.offset &&
					instance.at.offset < region.end.offset
		}
		if inside {
			continue
		}
		if instance.open || key != "" && instance.key != key {
			return "", false
		}
		key, display = instance.key, instance.display
	}
	return display, key != ""
}

// mentionsTypeParameter reports whether a type refers to a type parameter
// anywhere in its structure.
func mentionsTypeParameter(type_ types.Type) bool {
	switch value := type_.(type) {
	case *types.TypeParam:
		return true
	case *types.Pointer:
		return mentionsTypeParameter(value.Elem())
	case *types.Slice:
		return mentionsTypeParameter(value.Elem())
	case *types.Array:
		return mentionsTypeParameter(value.Elem())
	case *types.Chan:
		return mentionsTypeParameter(value.Elem())
	case *types.Map:
		return mentionsTypeParameter(value.Key()) || mentionsTypeParameter(value.Elem())
	case *types.Named:
		for index := range value.TypeArgs().Len() {
			if mentionsTypeParameter(value.TypeArgs().At(index)) {
				return true
			}
		}
		return false
	case *types.Signature:
		return tupleMentionsTypeParameter(value.Params()) ||
			tupleMentionsTypeParameter(value.Results())
	case *types.Struct:
		for index := range value.NumFields() {
			if mentionsTypeParameter(value.Field(index).Type()) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func tupleMentionsTypeParameter(tuple *types.Tuple) bool {
	for index := range tuple.Len() {
		if mentionsTypeParameter(tuple.At(index).Type()) {
			return true
		}
	}
	return false
}
