package rulecatalog_test

import (
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// runBuildRule runs one package rule over a module with the given files,
// tests included, and returns "file: text | message" for each diagnostic.
func runBuildRule(
	t *testing.T,
	ruleID string,
	options map[string]rules.OptionValue,
	files map[string]string,
) []string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		t.Context(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			RuleOptions: map[string]rules.OptionSet{
				ruleID: rules.NewOptionSet(options),
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 {
		t.Fatalf("%s fixture does not load: %#v", ruleID, result.LoadDiagnostics)
	}
	got := make([]string, 0)
	for _, file := range result.Files {
		name := filepath.ToSlash(strings.TrimPrefix(file.Path, root + "/"))
		for _, diagnostic := range file.Diagnostics {
			got = append(
				got,
				name +
					": " +
					files[name][diagnostic.Range.Start:diagnostic.Range.End] +
					" | " +
					diagnostic.Message,
			)
		}
	}
	return got
}

func TestEmbedDropsDotfilesReportsPatternsThatLeaveFilesOut(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"go.mod": "module example.com/site\n\ngo 1.25.0\n",
		"site.go": `package site

import "embed"

//go:embed static "templates" assets/*
var content embed.FS

//go:embed all:public
var public embed.FS

//go:embed kept
var kept embed.FS

//go:embed robots.txt clean
var clean embed.FS

//go:embed	nested
var nested embed.FS

//go:embedded is not a directive
var _ = 0
`,
		"static/index.html": "index",
		"static/.well-known/assetlinks.json": "{}",
		"static/.well-known/security.txt": "contact",
		"static/.git": "gitdir: ../.git/modules/static",
		"static/aux/_x.css": "skipped",
		"templates/page.html": "page",
		"templates/_partial.html": "partial",
		"templates/.hidden": "hidden",
		"assets/css/site.css": "css",
		"assets/css/_draft.css": "draft",
		"assets/.direct": "direct",
		"public/.well-known/security.txt": "contact",
		"kept/.gitkeep": "",
		"kept/.DS_Store": "",
		"kept/file.txt": "file",
		"robots.txt": "robots",
		"clean/file.txt": "file",
		"nested/inner/go.mod": "module example.com/inner\n\ngo 1.25.0\n",
		"nested/inner/_skipped.txt": "skipped",
		"nested/file.txt": "file",
		"site_test.go": `package site

import (
	"embed"
	"testing"
)

//go:embed static
var testStatic embed.FS

func TestSite(t *testing.T) { _ = testStatic }
`,
	}
	got := runBuildRule(t, "embed-drops-dotfiles", nil, files)
	want := []string{
		`site.go: static | //go:embed static leaves out static/.well-known, whose names begin with . or _`,
		`site.go: "templates" | //go:embed templates leaves out templates/.hidden and 1 more, whose names begin with . or _`,
		`site.go: assets/* | //go:embed assets/* leaves out assets/css/_draft.css, whose names begin with . or _`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf(
			"embed-drops-dotfiles =\n%s\nwant\n%s",
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
}

func TestLocalModuleReplaceReportsLocallyReplacedImports(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"go.mod": `module example.com/app

go 1.25.0

require (
	example.com/local v0.0.0
	example.com/sibling v0.0.0
)

replace (
	example.com/local => ./local
	example.com/sibling => ../sibling
)
`,
		"local/go.mod": "module example.com/local\n\ngo 1.25.0\n",
		"local/local.go": "package local\n",
		"local/sub/sub.go": "package sub\n",
		"../sibling/go.mod": "module example.com/sibling\n\ngo 1.25.0\n",
		"../sibling/sibling.go": "package sibling\n",
		"app.go": `package app

import (
	"fmt"

	_ "example.com/local"
	_ "example.com/local/sub"
	_ "example.com/sibling"
)

var _ = fmt.Sprint
`,
		"other.go": `package app

import _ "example.com/local"
`,
		"app_test.go": `package app

import (
	"testing"

	_ "example.com/sibling"
)

func TestApp(t *testing.T) {}
`,
	}
	got := runBuildRule(t, "local-module-replace", nil, files)
	want := []string{
		`app.go: "example.com/local" | example.com/local comes from a replace directive that points example.com/local at the local directory ./local, which builds only where that checkout exists`,
		`app.go: "example.com/sibling" | example.com/sibling comes from a replace directive that points example.com/sibling at the local directory ../sibling, which builds only where that checkout exists`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf(
			"local-module-replace =\n%s\nwant\n%s",
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
	allowed := runBuildRule(
		t,
		"local-module-replace",
		map[string]rules.OptionValue{
			"allowed-modules": rules.StringsOption([]string{"example.com/app"}),
		},
		files,
	)
	if len(allowed) != 0 {
		t.Fatalf("local-module-replace with allowed module = %v", allowed)
	}
}

func TestPackageBuildRulesGuardTheirInput(t *testing.T) {
	t.Parallel()

	const input = "package app\n\nimport _ \"example.com/local\"\n\n//go:embed\n//go:embed \"unterminated\n//go:embed \"bad\\q\"\n//go:embed static\nvar _ string\n"
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "app.go", input, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	package_ := types.NewPackage("example.com/app", "app")
	info := &types.Info{}
	file, err := source.Load("other.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	ctx := rules.
		NewPackageContext(
			fileSet,
			"example.com/app",
			package_,
			info,
			nil,
			false,
			[]rules.PackageFile{rules.NewPackageFile(file, syntax, fileSet, true)},
			nil,
			rules.OptionSet{},
			rules.PackageTests{},
		).
		WithBuild(
			rules.PackageBuild{
				Module: "example.com/app",
				EmbedExclusions: []rules.EmbedExclusion{
					{Pattern: "static", Path: "static/.env"},
				},
				LocalReplacements: []rules.LocalReplacement{
					{
						ImportPath: "example.com/local",
						Module: "example.com/local",
						Directory: "./local",
					},
				},
			},
		)
	if build := (*rules.PackageContext)(nil).Build();
		build.Module != "" || (*rules.PackageContext)(nil).WithBuild(build) != nil {
		t.Fatalf("nil context build = %#v", build)
	}
	for _, rule := range
		[]rules.Rule{rules.NewEmbedDropsDotfilesRule(), rules.NewLocalModuleReplaceRule()} {
		packaged := rule.(rules.PackageRule)
		if findings, err := packaged.RunPackage(nil); err == nil || findings != nil {
			t.Fatalf("%s RunPackage(nil) = %v, %v", rule.Metadata().ID, findings, err)
		}
		findings, err := packaged.RunPackage(ctx)
		if err == nil ||
			findings != nil ||
			!strings.Contains(err.Error(), "another source file") {
			t.Fatalf(
				"%s RunPackage(other.go) = %v, %v",
				rule.Metadata().ID,
				findings,
				err,
			)
		}
	}
}
