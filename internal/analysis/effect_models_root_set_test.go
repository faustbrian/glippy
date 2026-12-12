package analysis_test

import (
	"context"
	"go/ast"
	"os"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunPackagesNeverReturnFactsDoNotDependOnWhichPackagesAreRoots covers a
// leaf root that calls mid.Wrap, which calls a function that never returns,
// where mid is a root in one run and only an effect layer in the other: the
// call is reported as never returning in both. The function is a
// third-party model entry, zap's Logger.Fatal from a vendored zap at
// v1.27.0 that the leaf does not import, or a function a project contract
// declares noreturn.
func TestRunPackagesNeverReturnFactsDoNotDependOnWhichPackagesAreRoots(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			name string
			files map[string]string
			contract string
			vendored bool
		}{
			{
				name: "third-party model",
				files: map[string]string{
					"go.mod": "module example.com/rootset\n\ngo 1.26.0\n\nrequire go.uber.org/zap v1.27.0\n",
					"vendor/modules.txt": "# go.uber.org/zap v1.27.0\n## explicit; go 1.26.0\ngo.uber.org/zap\n",
					"vendor/go.uber.org/zap/zap.go": "package zap\n\ntype Field struct{}\n\ntype Logger struct{}\n\n" +
						"func (log *Logger) Fatal(msg string, fields ...Field) {}\n\nfunc L() *Logger { return &Logger{} }\n",
					// Wrap is not inlined, so mid's export data does not name
					// zap and the leaf's types never reach it.
					"mid/mid.go": "package mid\n\nimport \"go.uber.org/zap\"\n\n//go:noinline\nfunc Wrap() { zap.L().Fatal(\"stop\") }\n",
				},
				vendored: true,
			},
			{
				name: "project contract",
				files: map[string]string{
					"go.mod": "module example.com/rootset\n\ngo 1.26.0\n",
					"stop/stop.go": "package stop\n\nfunc Stop() {}\n",
					"mid/mid.go": "package mid\n\nimport \"example.com/rootset/stop\"\n\n//go:noinline\nfunc Wrap() { stop.Stop() }\n",
				},
				contract: "version = 1\n[[functions]]\nsymbol = \"example.com/rootset/stop.Stop\"\nnoreturn = true\n",
			},
			{
				// A contract on a vendored package that only the effect layer
				// imports binds in that layer's load.
				name: "project contract on a vendored package",
				files: map[string]string{
					"go.mod": "module example.com/rootset\n\ngo 1.26.0\n\nrequire example.com/vendored v1.0.0\n",
					"vendor/modules.txt": "# example.com/vendored v1.0.0\n## explicit; go 1.26.0\nexample.com/vendored\n",
					"vendor/example.com/vendored/vendored.go": "package vendored\n\nfunc Stop() {}\n",
					"mid/mid.go": "package mid\n\nimport \"example.com/vendored\"\n\n//go:noinline\nfunc Wrap() { vendored.Stop() }\n",
				},
				contract: "version = 1\n[[functions]]\nsymbol = \"example.com/vendored.Stop\"\nnoreturn = true\n",
				vendored: true,
			},
			{
				// model reaches the layer mid only through store's API, so in
				// mid's load it is an incomplete package without Close. The
				// contract on Close stays deferred there instead of failing the
				// run, and binds in model's own load.
				name: "project contract on a package an import's API names",
				files: map[string]string{
					"go.mod": "module example.com/rootset\n\ngo 1.26.0\n",
					"model/model.go": "package model\n\ntype Thing struct{}\n\nfunc Close() {}\n",
					"store/store.go": "package store\n\nimport \"example.com/rootset/model\"\n\nfunc Get() *model.Thing { return nil }\n",
					"stop/stop.go": "package stop\n\nimport \"example.com/rootset/model\"\n\n//go:noinline\nfunc Stop() { model.Close() }\n",
					"mid/mid.go": "package mid\n\nimport (\n\t\"example.com/rootset/stop\"\n\t\"example.com/rootset/store\"\n)\n\n" +
						"//go:noinline\nfunc Wrap() { _ = store.Get(); stop.Stop() }\n",
				},
				contract: "version = 1\n[[functions]]\nsymbol = \"example.com/rootset/model.Close\"\nnoreturn = true\n",
			},
		} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				test.files["leaf/leaf.go"] = "package leaf\n\nimport \"example.com/rootset/mid\"\n\n" +
					"func run() { mid.Wrap(); println(\"after\") }\n"
				for path, contents := range test.files {
					writeTypesFixture(t, filepath.Join(root, path), contents)
				}
				var set contracts.Set
				if test.contract != "" {
					var err error
					set, err = contracts.ParseFiles(
						[]contracts.File{
							{
								Path: "contracts.toml",
								Bytes: []byte(test.contract),
							},
						},
					)
					if err != nil {
						t.Fatal(err)
					}
				}
				mode := analysis.ModuleReadonly
				if test.vendored {
					mode = analysis.ModuleVendor
				}
				for _, pattern := range []string{"./...", "./leaf"} {
					if found := neverReturningCalls(
						t,
						root,
						pattern,
						mode,
						set,
					);
						found != 1 {
						t.Errorf(
							"%s: %d calls reported as never returning, want 1",
							pattern,
							found,
						)
					}
				}
			},
		)
	}
}

// neverReturningCalls runs a control-flow rule that reports run's first
// call when it never returns, and counts its findings.
func neverReturningCalls(
	t *testing.T,
	root, pattern string,
	mode analysis.ModuleMode,
	set contracts.Set,
) int {
	t.Helper()
	metadata := controlFlowMetadata("never-returns")
	metadata.RequiresEffectFacts = true
	registry, err := rules.NewRegistry(
		controlFlowRule{
			metadata: metadata,
			run: func(ctx *rules.ControlFlowContext) ([]rules.Finding, error) {
				declaration, ok := ctx.Function().(*ast.FuncDecl)
				if !ok || declaration.Name.Name != "run" {
					return nil, nil
				}
				statement, _ := declaration.Body.List[0].(*ast.ExprStmt)
				call, _ := statement.X.(*ast.CallExpr)
				if ctx.CallMayReturn(call) {
					return nil, nil
				}
				range_, err := ctx.Range(statement)
				if err != nil {
					return nil, err
				}
				return []rules.Finding{
					{
						MessageKey: "stops",
						Message: "never returns",
						Range: range_,
					},
				}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{pattern},
			ModuleMode: mode,
			Contracts: set,
			Env: append(
				os.Environ(),
				"CGO_ENABLED=0",
				"GOENV=off",
				"GOFLAGS=",
				"GOPROXY=off",
				"GOWORK=off",
			),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, file := range result.Files {
		found += len(file.Diagnostics)
	}
	return found
}
