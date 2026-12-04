package deniedmodule

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policy/importgraph"
)

// TestReportImportSkipsUnresolvedImports covers imports without a package
// name, such as cgo's import "C", which name no package to follow.
func TestReportImportSkipsUnresolvedImports(t *testing.T) {
	t.Parallel()

	reported := 0
	pass := &analysis.Pass{
		TypesInfo: &types.Info{},
		Report: func(analysis.Diagnostic) {
			reported++
		},
	}
	spec := &ast.ImportSpec{Path: &ast.BasicLit{Kind: token.STRING, Value: `"C"`}}
	err := reportImport(
		pass,
		[]deniedModule{{path: "C", reason: "reason"}},
		importgraph.NewGraph(nil),
		spec,
	)
	if err != nil || reported != 0 {
		t.Fatalf("reportImport reported %d diagnostics", reported)
	}
}

func TestContainsSeparatesMajorVersionModules(t *testing.T) {
	t.Parallel()

	module := deniedModule{path: "example.com/m"}
	for packagePath, want := range
		map[string]bool{
			"example.com/m": true,
			"example.com/m/sub": true,
			"example.com/m/v1": true,
			"example.com/m/v0": true,
			"example.com/m/v": true,
			"example.com/m/v02": true,
			"example.com/m/v2x": true,
			"example.com/m/version": true,
			"example.com/m/v2": false,
			"example.com/m/v10/sub": false,
			"example.com/mx": false,
			"example.com": false,
		} {
		if got := module.contains(packagePath); got != want {
			t.Fatalf("contains(%q) = %v, want %v", packagePath, got, want)
		}
	}
}

// TestReportImportReturnsGraphErrors covers an import graph that fails to
// load, which fails the analysis instead of hiding transitive findings.
func TestReportImportReturnsGraphErrors(t *testing.T) {
	t.Parallel()

	imported := types.NewPackage("example.com/client", "client")
	spec := &ast.ImportSpec{
		Path: &ast.BasicLit{Kind: token.STRING, Value: `"example.com/client"`},
	}
	info := &types.Info{
		Implicits: map[ast.Node]types.Object{
			spec: types.NewPkgName(token.NoPos, nil, "client", imported),
		},
	}
	unavailable := errors.New("graph unavailable")
	err := reportImport(
		&analysis.Pass{TypesInfo: info},
		[]deniedModule{{path: "example.com/denied", reason: "r", transitive: true}},
		importgraph.Load(
			func() (map[string][]string, error) {
				return nil, unavailable
			},
		),
		spec,
	)
	if !errors.Is(err, unavailable) ||
		err.Error() != "trace imports of example.com/client: graph unavailable" {
		t.Fatalf("reportImport() = %v", err)
	}
}

// TestRunReturnsGraphErrors covers the analyzer returning a graph failure
// rather than reporting a partial result, and skipping the test files of an
// augmented test variant, whose test-only imports the graph leaves out.
func TestRunReturnsGraphErrors(t *testing.T) {
	t.Parallel()

	analyzer, err := New(
		[]policy.DeniedModulePolicy{
			{Module: "example.com/denied", Reason: "r", Transitive: true},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	unavailable := errors.New("graph unavailable")
	for _, test := range
		[]struct {
			filename string
			want error
		}{{"/module/p/p.go", unavailable}, {"/module/p/p_test.go", nil}} {
		fileSet := token.NewFileSet()
		file, err := parser.ParseFile(
			fileSet,
			test.filename,
			"package p\n\nimport \"example.com/client\"\n",
			0,
		)
		if err != nil {
			t.Fatal(err)
		}
		imported := types.NewPackage("example.com/client", "client")
		pass := &analysis.Pass{
			Fset: fileSet,
			Files: []*ast.File{file},
			TypesInfo: &types.Info{
				Implicits: map[ast.Node]types.Object{
					file.Imports[0]: types.NewPkgName(
						token.NoPos,
						nil,
						"client",
						imported,
					),
				},
			},
			ResultOf: map[*analysis.Analyzer]any{
				analyzer.Requires[0]: importgraph.Load(
					func() (map[string][]string, error) {
						return nil, unavailable
					},
				),
			},
		}
		if _, err := analyzer.Run(pass); !errors.Is(err, test.want) {
			t.Fatalf("Run(%s) = %v, want %v", test.filename, err, test.want)
		}
	}
}
