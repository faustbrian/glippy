package floatamount

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ssa"
)

func TestFloatElementBoundsNesting(t *testing.T) {
	t.Parallel()

	var nested types.Type = types.Typ[types.Float64]
	for range maximumElementDepth - 1 {
		nested = types.NewPointer(nested)
	}
	if !floatElement(nested) {
		t.Fatal("floatElement() rejected nesting within the bound")
	}
	if floatElement(types.NewSlice(nested)) {
		t.Fatal("floatElement() accepted nesting beyond the bound")
	}
}

func TestMoneyPackageMatchesEveryMajorVersionRoot(t *testing.T) {
	t.Parallel()

	cases := map[string]bool{
		"github.com/faustbrian/go-money": true,
		"github.com/faustbrian/go-money/v2": true,
		"github.com/faustbrian/go-money/v12": true,
		"github.com/faustbrian/go-money/v10": true,
		"github.com/faustbrian/go-money/v9": true,
		"github.com/faustbrian/go-money/v1": false,
		"github.com/faustbrian/go-money/v0": false,
		"github.com/faustbrian/go-money/v02": false,
		"github.com/faustbrian/go-money/v": false,
		"github.com/faustbrian/go-money/v2x": false,
		"github.com/faustbrian/go-money/format": false,
		"github.com/faustbrian/go-money/v3/format": false,
		"github.com/faustbrian/go-moneyx": false,
		"example.com/go-money": false,
	}
	for path, want := range cases {
		if got := moneyPackage(path); got != want {
			t.Errorf("moneyPackage(%q) = %t, want %t", path, got, want)
		}
	}
}

func TestMonetaryNameUsesLastWord(t *testing.T) {
	t.Parallel()

	cases := map[string]bool{
		"Amount": true,
		"amounts": true,
		"unitPrice": true,
		"tax_total": true,
		"VATRefunds": true,
		"HTTPFee": true,
		"PriceCents": true,
		"TaxRate": false,
		"PriceUSD": false,
		"Totality": false,
		"_": false,
		"__": false,
		"amount_": true,
		"shipping_unitPrice": true,
		"DiscountPercent": false,
	}
	for name, want := range cases {
		if got := monetaryName(name); got != want {
			t.Errorf("monetaryName(%q) = %t, want %t", name, got, want)
		}
	}
}

func TestTraceStopsAtBudget(t *testing.T) {
	t.Parallel()

	trace := tracer{visited: make(map[ssa.Value]struct{}, maximumTraceNodes)}
	for range maximumTraceNodes {
		// Each constant is a distinct value identity.
		trace.visited[ssa.NewConst(nil, types.Typ[types.Int])] = struct{}{}
	}
	floating := ssa.NewConst(nil, types.Typ[types.Float64])
	if origin := trace.value(floating); origin != nil {
		t.Fatalf("value() = %v after the budget was exhausted", origin)
	}
}

func TestCalleeNameWithoutNamedReceiver(t *testing.T) {
	t.Parallel()

	receiver := types.NewVar(0, nil, "receiver", types.NewStruct(nil, nil))
	signature := types.NewSignatureType(receiver, nil, nil, nil, nil, false)
	if got := calleeName(types.NewFunc(0, nil, "Method", signature)); got != "Method" {
		t.Fatalf("calleeName() = %q, want Method", got)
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
			{"a_test.go", "package sample\ntype fixture struct { Amount float64 }\n"},
			{"b.go", "package sample\ntype Invoice struct { Amount float64 }\n"},
		} {
		file, err := parser.ParseFile(fset, source.name, source.text, 0)
		if err != nil {
			t.Fatalf("ParseFile(%s) error = %v", source.name, err)
		}
		files = append(files, file)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
	}
	pkg, err := (&types.Config{}).Check("sample", fset, files, info)
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	var reported []string
	pass := &analysis.Pass{
		Fset: fset,
		Files: files,
		Pkg: pkg,
		TypesInfo: info,
		Report: func(diagnostic analysis.Diagnostic) {
			reported = append(reported, fset.Position(diagnostic.Pos).Filename)
		},
	}
	if _, err := run(pass); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if len(reported) != 1 || reported[0] != "b.go" {
		t.Fatalf("reported = %v, want only b.go", reported)
	}
}
