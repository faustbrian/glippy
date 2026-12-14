package analysis

import (
	"context"
	"go/ast"
	"go/types"
	"os"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// TestNoReturnAnswersDoNotDependOnWhatIsAskedFirst checks that a call
// cycle resolves the same whichever function is asked about first. T
// exits, Y calls X and then T, and X calls Y: none of them returns.
func TestNoReturnAnswersDoNotDependOnWhatIsAskedFirst(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for path, contents := range
		map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.26.0\n",
			"b/b.go": "package b\n\nimport \"os\"\n\nfunc T() { Y(); os.Exit(1) }\n\nfunc Y() { X(); T() }\n\nfunc X() { Y(); println(\"after\") }\n",
			// D is declared before A, which never returns, so D's graph is
			// final only once A's answer is known.
			"d/d.go": "package d\n\nimport \"os\"\n\nvar c bool\n\nfunc D() {\n\tif c {\n\t\tA()\n\t\tprintln(\"dead\")\n\t}\n\tos.Exit(1)\n}\n\nfunc A() { os.Exit(2) }\n",
			// S and F skip and fail a test through a cycle.
			"s/s.go": "package s\n\nimport \"testing\"\n\nfunc S(t *testing.T) { S2(t) }\n\nfunc S2(t *testing.T) {\n\tif t == nil {\n\t\tS(t)\n\t}\n\tt.SkipNow()\n}\n\nfunc F(t *testing.T) { F2(t) }\n\nfunc F2(t *testing.T) {\n\tif t == nil {\n\t\tF(t)\n\t}\n\tt.FailNow()\n}\n",
		} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := LoadPackages(
		context.Background(),
		PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Requirement: rules.RequireControlFlow,
			Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	function := func(path, name string) *types.Func {
		t.Helper()
		for _, pkg := range loaded.Packages {
			if pkg.PkgPath == path {
				return pkg.Types.Scope().Lookup(name).(*types.Func)
			}
		}
		t.Fatalf("package %s is not loaded", path)
		return nil
	}
	for _, first := range []string{"T", "Y", "X"} {
		analysis := newNoReturnAnalysis(context.Background(), loaded.Packages, nil)
		analysis.noReturn(function("example.com/m/b", first))
		for _, name := range []string{"T", "Y", "X"} {
			if !analysis.noReturn(function("example.com/m/b", name)) {
				t.Errorf("asking about %s first, %s returns", first, name)
			}
		}
	}
	// T, Y and X never return, but each stops only through another member
	// of the cycle, so none of them is taken to exit the process; D and A
	// exit it on every path.
	for _, first := range []string{"T", "Y", "X", "D"} {
		analysis := newNoReturnAnalysis(context.Background(), loaded.Packages, nil)
		path := "example.com/m/b"
		if first == "D" {
			path = "example.com/m/d"
		}
		analysis.processExit(function(path, first))
		for _, name := range []string{"T", "Y", "X"} {
			if analysis.processExit(function("example.com/m/b", name)) {
				t.Errorf("asking about %s first, %s exits the process", first, name)
			}
		}
		for _, name := range []string{"D", "A"} {
			if !analysis.processExit(function("example.com/m/d", name)) {
				t.Errorf(
					"asking about %s first, %s does not exit the process",
					first,
					name,
				)
			}
		}
		for _, name := range []string{"S", "F"} {
			if analysis.processExit(function("example.com/m/s", name)) {
				t.Errorf("asking about %s first, %s exits the process", first, name)
			}
		}
	}
	analysis := newNoReturnAnalysis(context.Background(), loaded.Packages, nil)
	analysis.buildAll()
	for _, block := range analysis.definitions[function("example.com/m/d", "D")].graph.Blocks {
		for _, node := range block.Nodes {
			statement, ok := node.(*ast.ExprStmt)
			if !ok || !block.Live {
				continue
			}
			call, ok := statement.X.(*ast.CallExpr)
			if !ok {
				continue
			}
			if identifier, named := call.Fun.(*ast.Ident);
				named && identifier.Name == "println" {
				t.Error("D's graph keeps the call after A live")
			}
		}
	}
	// A helper that skips or fails a test only through a cycle back to
	// itself is not taken to, whichever function is asked about first.
	for _, first := range []string{"S", "S2", "F", "F2"} {
		analysis := newNoReturnAnalysis(context.Background(), loaded.Packages, nil)
		analysis.testingSkip(function("example.com/m/s", first))
		for _, name := range []string{"S", "S2", "F", "F2"} {
			if analysis.testingSkip(function("example.com/m/s", name)) ||
				analysis.testingFailure(function("example.com/m/s", name)) {
				t.Errorf(
					"asking about %s first, %s skips or fails the test",
					first,
					name,
				)
			}
		}
	}
}
