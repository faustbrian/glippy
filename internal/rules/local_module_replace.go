package rules

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const (
	localModuleReplaceID = "local-module-replace"
	localReplaceModulesOption = "allowed-modules"
)

type localModuleReplaceRule struct{}

// NewLocalModuleReplaceRule constructs the rule for imports served by a
// replace directive that points at a local directory.
func NewLocalModuleReplaceRule() Rule {
	return localModuleReplaceRule{}
}

func (localModuleReplaceRule) Metadata() Metadata {
	allowedDefault := StringsOption([]string{})
	return Metadata{
		ID: localModuleReplaceID,
		Summary: "detects imports that a replace directive serves from a local directory",
		Documentation: "A replace directive such as replace github.com/faustbrian/go-x => ../go-x builds on a workstation that has the sibling checkout and fails in a container build or CI job that does not, often only after merge. go.work is the local-only way to work on several modules together. The rule reports, once per package and replaced module, the first import of a package from a module that the build replaces with a local directory, unless the analyzed package's module is listed in the allowed-modules option.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresPackageBuild: true,
		Categories: []Category{CategoryCorrectness},
		Options: []OptionMetadata{
			{
				Name: localReplaceModulesOption,
				Summary: "module paths whose packages may import through a local replace directive, such as an examples module that replaces the module it ships with",
				Kind: OptionStrings,
				Default: &allowedDefault,
			},
		},
		KnownLimitations: []string{
			"The rule reads the replacements the go command applied to the load, so a replace in a go.work file is reported like one in go.mod; run the analysis with GOWORK=off to check only committed go.mod files.",
			"A replace that points inside the same repository, such as a monorepo module next to its consumer, builds everywhere the repository is checked out; list the consuming modules in allowed-modules. This is why the rule is opt-in.",
			"A replaced module that the package does not import is not reported, because the rule reports at an import.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Use go.work for local development",
				Incorrect: "// go.mod\nreplace github.com/faustbrian/go-x => ../go-x",
				Correct: "// go.work\ngo 1.25\n\nuse (\n\t.\n\t../go-x\n)",
			},
		},
	}
}

func (localModuleReplaceRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Package() == nil {
		return nil, fmt.Errorf("%s requires a package", localModuleReplaceID)
	}
	build := ctx.Build()
	allowed, _ := ctx.StringsOption(localReplaceModulesOption)
	if len(build.LocalReplacements) == 0 || slices.Contains(allowed, build.Module) {
		return []PackageFinding{}, nil
	}
	replacements := make(map[string]LocalReplacement, len(build.LocalReplacements))
	for _, replacement := range build.LocalReplacements {
		replacements[replacement.ImportPath] = replacement
	}
	reported := make(map[string]bool)
	findings := make([]PackageFinding, 0)
	for _, file := range ctx.Files() {
		if !file.Target() ||
			file.Syntax() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		for _, specification := range file.Syntax().Imports {
			// The parser accepts only valid import path literals.
			path, _ := strconv.Unquote(specification.Path.Value)
			replacement, found := replacements[path]
			if !found || reported[replacement.Module] {
				continue
			}
			reported[replacement.Module] = true
			range_, err := file.Range(specification.Path)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				PackageFinding{
					File: file,
					Finding: Finding{
						MessageKey: localModuleReplaceID,
						Message: fmt.Sprintf(
							"%s comes from a replace directive that points %s at the local directory %s, which builds only where that checkout exists",
							path,
							replacement.Module,
							replacement.Directory,
						),
						Range: range_,
						Help: "remove the replace directive and require a published version, or use go.work for local development",
					},
				},
			)
		}
	}
	return findings, nil
}
