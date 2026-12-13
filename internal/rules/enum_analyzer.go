package rules

import (
	"bytes"
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"regexp"
	"strings"

	goanalysis "golang.org/x/tools/go/analysis"
)

// enumIgnoreDirective is the declaration directive that crosses packages
// through enumIgnoresFact.
const enumIgnoreDirective = "//exhaustive:ignore"

// enumIgnoresFact lists the package-scope enum types and constants of one
// package that an //exhaustive:ignore doc comment excludes. Export data has
// no comments, so importing packages learn of the directives only through
// this fact, as upstream exhaustive does through its own facts.
type enumIgnoresFact struct {
	Types []string
	Members []string
}

func (*enumIgnoresFact) AFact() {}

func (f *enumIgnoresFact) String() string {
	return "exhaustive-ignore(types " +
		strings.Join(f.Types, ",") +
		"; members " +
		strings.Join(f.Members, ",") +
		")"
}

// EnumRule describes one enum exhaustiveness rule that runs as a Glippy
// go/analysis analyzer, so its fact carries declaration directives across
// packages.
type EnumRule struct {
	Metadata Metadata
	// Analyzer runs with the default options.
	Analyzer *goanalysis.Analyzer
	// Run builds the analyzer's Run from the configured options.
	Run func(OptionSet) (func(*goanalysis.Pass) (any, error), error)
	// Options lists the options Run reads.
	Options []string
}

// EnumSourceMayExport reports whether a compiled source may carry an
// //exhaustive:ignore declaration directive, so packages without one never
// need fact computation.
func EnumSourceMayExport(source []byte) bool {
	// go/scanner drops carriage returns from comment text, so the
	// directive may be split by them in the raw bytes.
	return bytes.Contains(
		bytes.ReplaceAll(source, []byte("\r"), nil),
		[]byte(enumIgnoreDirective),
	)
}

// enumReport records one finding between two package positions.
type enumReport func(start, end token.Pos, key, message string)

// enumCheck checks one file with the rule's compiled options.
type enumCheck func(*enumPass, *ast.File, enumOptions, enumReport)

type enumOptions struct {
	values OptionSet
	ignoreTypes *regexp.Regexp
	ignoreMembers *regexp.Regexp
}

func newEnumRule(metadata Metadata, check enumCheck) EnumRule {
	options := make([]string, len(metadata.Options))
	defaults := make(map[string]OptionValue, len(metadata.Options))
	for index, option := range metadata.Options {
		options[index] = option.Name
		defaults[option.Name] = *option.Default
	}
	name := strings.ReplaceAll(metadata.ID, "-", "")
	run := func(values OptionSet) (func(*goanalysis.Pass) (any, error), error) {
		ignoreTypes, ignoreMembers, err := enumIgnorePatterns(values)
		if err != nil {
			return nil, err
		}
		compiled := enumOptions{
			values: values,
			ignoreTypes: ignoreTypes,
			ignoreMembers: ignoreMembers,
		}
		return func(pass *goanalysis.Pass) (any, error) {
			runEnumCheck(pass, check, compiled)
			return nil, nil
		}, nil
	}
	// The defaults are valid patterns, so building cannot fail.
	defaultRun, _ := run(NewOptionSet(defaults))
	return EnumRule{
		Metadata: metadata,
		Analyzer: &goanalysis.Analyzer{
			Name: name,
			Doc: metadata.Summary,
			Requires: []*goanalysis.Analyzer{enumIgnoresAnalyzer},
			Run: defaultRun,
		},
		Run: run,
		Options: options,
	}
}

// enumIgnoresAnalyzer only collects and exports a package's enum
// declarations, so dependencies run it alone and skip the rules' checks.
var enumIgnoresAnalyzer = &goanalysis.Analyzer{
	Name: "exhaustiveignores",
	Doc: "export the enum declarations that //exhaustive:ignore excludes",
	FactTypes: []goanalysis.Fact{new(enumIgnoresFact)},
	ResultType: reflect.TypeFor[*enumPass](),
	Run: func(pass *goanalysis.Pass) (any, error) {
		ctx := &enumPass{
			fileSet: pass.Fset,
			package_: pass.Pkg,
			info: pass.TypesInfo,
			files: pass.Files,
			importedIgnores: func(imported *types.Package) enumIgnoresFact {
				var fact enumIgnoresFact
				pass.ImportPackageFact(imported, &fact)
				return fact
			},
			imported: make(map[*types.Package]map[*types.TypeName][]enumMember),
		}
		enums := enumsOfPackage(ctx)
		if len(enums.ignores.Types) + len(enums.ignores.Members) > 0 {
			fact := enums.ignores
			pass.ExportPackageFact(&fact)
		}
		return ctx, nil
	},
}

// runEnumCheck checks every file against the package's own and its
// imports' enums.
func runEnumCheck(pass *goanalysis.Pass, check enumCheck, options enumOptions) {
	ctx := pass.ResultOf[enumIgnoresAnalyzer].(*enumPass)
	report := func(start, end token.Pos, key, message string) {
		pass.Report(
			goanalysis.Diagnostic{
				Pos: start,
				End: end,
				Category: key,
				Message: message,
			},
		)
	}
	for _, file := range pass.Files {
		check(ctx, file, options, report)
	}
}
