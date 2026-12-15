package idempotentmutation

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/analysis"
)

func TestModulePackageMatchesMajorVersionRoots(t *testing.T) {
	t.Parallel()

	cases := map[string]bool{
		"github.com/faustbrian/go-jsonrpc": true,
		"github.com/faustbrian/go-jsonrpc/v2": true,
		"github.com/faustbrian/go-jsonrpc/v10": true,
		"github.com/faustbrian/go-jsonrpc/v9": true,
		"github.com/faustbrian/go-jsonrpc/v1": false,
		"github.com/faustbrian/go-jsonrpc/v0": false,
		"github.com/faustbrian/go-jsonrpc/v": false,
		"github.com/faustbrian/go-jsonrpc/v2x": false,
		"github.com/faustbrian/go-jsonrpc/v2/sub": false,
		"github.com/faustbrian/go-jsonrpc/interop": false,
		"github.com/faustbrian/go-jsonrpcx": false,
		"example.com/github.com/faustbrian/go-jsonrpc": false,
	}
	for path, want := range cases {
		if got := modulePackage(path, jsonrpcModule); got != want {
			t.Errorf("modulePackage(%q) = %t, want %t", path, got, want)
		}
	}
}

func TestMutatingPatternReadsMethodToken(t *testing.T) {
	t.Parallel()

	cases := map[string]bool{
		"POST /orders": true,
		"  PUT\t/orders/{id}": true,
		"PATCH example.com/orders": true,
		"DELETE /orders/{id}": true,
		"GET /orders": false,
		"/orders": false,
		"POST": false,
		"post /orders": false,
		"": false,
		"OPTIONS /orders": false,
	}
	for pattern, want := range cases {
		if got := mutatingPattern(pattern); got != want {
			t.Errorf("mutatingPattern(%q) = %t, want %t", pattern, got, want)
		}
	}
}

func TestRunChecksFilesAfterTestFiles(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	var files []*ast.File
	for _, source := range
		[]struct {
			name, text string
		}{
			{"a_test.go", "package sample\n"},
			{
				"b.go",
				"package sample\nimport \"net/http\"\n" +
					"func Routes(handler http.HandlerFunc) { http.HandleFunc(\"POST /orders\", handler) }\n",
			},
		} {
		file, err := parser.ParseFile(fset, source.name, source.text, parser.ParseComments)
		if err != nil {
			t.Fatalf("ParseFile(%s) error = %v", source.name, err)
		}
		files = append(files, file)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}
	pkg, err := (&types.Config{Importer: importer.Default()}).Check("sample", fset, files, info)
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	reported := 0
	pass := &analysis.Pass{
		Fset: fset,
		Files: files,
		Pkg: pkg,
		TypesInfo: info,
		Report: func(analysis.Diagnostic) {
			reported++
		},
	}
	run(pass)
	if reported != 1 {
		t.Fatalf("reported = %d, want 1 from the file after the test file", reported)
	}
}

func TestReadMethodReadsTheOperationVerb(t *testing.T) {
	t.Parallel()

	cases := map[string]bool{
		"get_operation": true,
		"list_tracking_events_feed": true,
		"orders.get": true,
		"orders/searchByCustomer": true,
		"GetOrder": true,
		"query-shipment-status": true,
		"lookup": true,
		"orders.create_list": false,
		"list.delete": false,
		"get_or_create_cart": false,
		"fetchAndLockJob": false,
		"settle_listing": false,
		"getter": false,
		"orders.": false,
		"": false,
	}
	for name, want := range cases {
		if got := readMethod(name); got != want {
			t.Errorf("readMethod(%q) = %t, want %t", name, got, want)
		}
	}
}
