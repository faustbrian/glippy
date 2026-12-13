package analysis

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/faustbrian/glippy/internal/rules"
)

// TargetFacts holds the effect facts one target of a matrix loaded before
// its run, and the variant facts recorded with them.
type TargetFacts struct {
	options PackageLoadOptions
	effects *nativeEffectFacts
}

// CollectTargetFacts loads one target's effect facts as RunPackages with
// the same options would load them, recording its variant facts. It
// returns nil when the selected rules read no effect facts.
func CollectTargetFacts(
	ctx context.Context,
	registry *rules.Registry,
	options RunOptions,
	loadOptions PackageLoadOptions,
) (*TargetFacts, error) {
	if options.PackageSession != nil {
		return nil, fmt.Errorf("target facts need a run without a package session")
	}
	resolution, err := options.RuleResolution()
	if err != nil {
		return nil, fmt.Errorf("resolve package analysis rules: %w", err)
	}
	selection, err := registry.ResolveOptions(resolution)
	if err != nil {
		return nil, fmt.Errorf("resolve package analysis rules: %w", err)
	}
	loadOptions, err = packageRunLoadOptions(registry, selection, options, loadOptions)
	if err != nil || !loadOptions.LoadEffectFacts {
		return nil, err
	}
	collect := clonePackageLoadOptions(loadOptions)
	collect.CollectVariantFacts = true
	loaded, err := LoadPackages(ctx, collect)
	if err != nil {
		return nil, err
	}
	return &TargetFacts{options: loadOptions, effects: loaded.effectFacts}, nil
}

// IntersectTargetFacts returns the variant facts every target agrees on.
func IntersectTargetFacts(targets []*TargetFacts) *VariantFacts {
	variants := make([]*VariantFacts, len(targets))
	for index, target := range targets {
		variants[index] = target.effects.variants
	}
	return intersectVariantFacts(variants)
}

// use sets a run's load to read the target's facts with variants added.
// The facts and their record come from one full load of the target, never
// a partial or cache-restored run, so the run must ask for the same
// packages, build and test coverage; a partial load inside the run reads
// a subset of them.
func (t *TargetFacts) use(
	variants *VariantFacts,
	options PackageLoadOptions,
) (PackageLoadOptions, error) {
	switch {
	case t == nil && variants == nil:
		return options, nil
	case t == nil || variants == nil:
		return options, fmt.Errorf("variant facts and target facts are used together")
	case !sameTargetLoad(t.options, options):
		return options, fmt.Errorf("target facts were loaded for another selection")
	}
	// Adding a fact twice, as a restarted run does, changes nothing.
	t.effects.addVariantFacts(variants)
	options.effectFacts = t.effects
	return options, nil
}

// sameTargetLoad reports whether two loads select the same packages, build
// and facts.
func sameTargetLoad(left, right PackageLoadOptions) bool {
	return left.Dir == right.Dir &&
		slices.Equal(left.Patterns, right.Patterns) &&
		left.Requirement == right.Requirement &&
		left.Tests == right.Tests &&
		left.LoadDependencySyntax == right.LoadDependencySyntax &&
		left.LoadEffectFacts == right.LoadEffectFacts &&
		left.LoadPurityFacts == right.LoadPurityFacts &&
		left.LoadNilabilityFacts == right.LoadNilabilityFacts &&
		slices.Equal(left.BuildTags, right.BuildTags) &&
		left.ModuleMode == right.ModuleMode &&
		slices.Equal(left.Env, right.Env) &&
		maps.EqualFunc(left.Overlay, right.Overlay, bytes.Equal) &&
		left.GOOS == right.GOOS &&
		left.GOARCH == right.GOARCH
}
