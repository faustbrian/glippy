package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"strings"
)

const (
	relativePathInServiceID = "relative-path-in-service"
	relativePathToolsOption = "tool-packages"
)

type relativePathInServiceRule struct{}

// NewRelativePathInServiceRule constructs the rule for file operations on
// constant relative paths.
func NewRelativePathInServiceRule() Rule {
	return relativePathInServiceRule{}
}

// relativePathFunctions maps the checked file functions to the indexes of
// their path parameters; -1 means every argument of a variadic list.
var relativePathFunctions = map[string]int{
	"os.Open": 0,
	"os.OpenFile": 0,
	"os.ReadFile": 0,
	"os.WriteFile": 0,
	"os.Create": 0,
	"os.Stat": 0,
	"os.Lstat": 0,
	"os.ReadDir": 0,
	"os.Remove": 0,
	"os.RemoveAll": 0,
	"os.Mkdir": 0,
	"os.MkdirAll": 0,
	"os.DirFS": 0,
	"html/template.ParseFiles": -1,
	"html/template.ParseGlob": 0,
	"text/template.ParseFiles": -1,
	"text/template.ParseGlob": 0,
}

func (relativePathInServiceRule) Metadata() Metadata {
	toolsDefault := StringsOption([]string{})
	return Metadata{
		ID: relativePathInServiceID,
		Summary: "detects file operations on constant relative paths outside tool packages",
		Documentation: "A relative path is resolved against the process's working directory, which the image's WORKDIR, the process manager or the test runner chooses, not the source tree. config/rates.yaml found on a developer machine is missing in the container or names a different file. The rule reports a constant relative path passed to os.Open, OpenFile, ReadFile, WriteFile, Create, Stat, Lstat, ReadDir, Remove, RemoveAll, Mkdir, MkdirAll or DirFS, or to ParseFiles or ParseGlob of html/template and text/template, as a function or a Template method, outside the packages the tool-packages option lists.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		Options: []OptionMetadata{
			{
				Name: relativePathToolsOption,
				Summary: "import paths of command-line tools and generators that run from a known directory; a trailing /... matches a package and everything below it, and an external test package counts as the package it tests; an entry that is empty, relative, starts or ends with a slash, or has ... anywhere but a trailing /... fails the analysis when the rule runs",
				Kind: OptionStrings,
				Default: &toolsDefault,
			},
		},
		KnownLimitations: []string{
			"Only constant paths are read, including named constants; a path built at run time, such as filepath.Join(dir, \"rates.yaml\"), is not checked.",
			"A path is relative when it is not empty and does not start with a slash; Windows drive paths are treated as relative. The working directory itself, . or ./, is asked for on purpose, as in os.DirFS(\".\") for a .env lookup, and is not reported.",
			"Command-line tools and go:generate programs that run from a known directory use relative paths on purpose; list them in tool-packages. This is why the rule is opt-in.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Resolve files from configuration or embed them",
				Incorrect: "rates, err := os.ReadFile(\"config/rates.yaml\")",
				Correct: "rates, err := os.ReadFile(filepath.Join(config.Directory, \"rates.yaml\"))",
			},
		},
	}
}

func (relativePathInServiceRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, _ := node.(*ast.CallExpr)
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil || call == nil {
		return nil, fmt.Errorf(
			"%s requires a call and type information",
			relativePathInServiceID,
		)
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	tools, _ := ctx.StringsOption(relativePathToolsOption)
	excluded, err := packageMatches(ctx, relativePathToolsOption, tools)
	if err != nil || excluded {
		return nil, err
	}
	function := staticCalleeFunc(ctx.Info(), call)
	if function == nil || function.Pkg() == nil {
		return nil, nil
	}
	index, checked := relativePathFunctions[function.Pkg().Path() + "." + function.Name()]
	if !checked || function.Signature().Recv() != nil && !templateMethod(function) {
		return nil, nil
	}
	arguments := call.Args
	if index >= 0 {
		arguments = call.Args[index:index + 1]
	}
	findings := make([]Finding, 0)
	for _, argument := range arguments {
		value := ctx.Info().Types[argument].Value
		if value == nil || value.Kind() != constant.String {
			continue
		}
		path := constant.StringVal(value)
		// "." names the working directory on purpose, such as a .env
		// lookup in os.DirFS(".").
		if path == "" || path == "." || path == "./" || strings.HasPrefix(path, "/") {
			continue
		}
		range_, err := ctx.Range(argument)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: relativePathInServiceID,
				Message: fmt.Sprintf(
					"%s uses %q relative to the working directory, which the container or process manager chooses",
					function.Name(),
					path,
				),
				Range: range_,
				Help: "build the path from configuration or the executable's location, or embed the file",
			},
		)
	}
	return findings, nil
}

// templateMethod reports a ParseFiles or ParseGlob method of a template.
func templateMethod(function *types.Func) bool {
	receiver := function.Signature().Recv().Type()
	if pointer, isPointer := types.Unalias(receiver).(*types.Pointer); isPointer {
		receiver = pointer.Elem()
	}
	named, _ := types.Unalias(receiver).(*types.Named)
	return named != nil && named.Obj().Name() == "Template"
}
