package rulecatalog_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// checkedSource parses and type-checks one standalone file.
func checkedSource(
	t *testing.T,
	input string,
) (*token.FileSet, *ast.File, *types.Package, *types.Info) {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "a.go", input, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
	}
	package_, err := (&types.Config{}).Check("example.com/p", fileSet, []*ast.File{file}, info)
	if err != nil {
		t.Fatal(err)
	}
	return fileSet, file, package_, info
}

func TestMapOrderRulesReportRangeFailures(t *testing.T) {
	t.Parallel()

	input := `package p

type summer struct{}

func (*summer) Write(p []byte) (int, error) { return len(p), nil }
func (*summer) Sum(b []byte) []byte { return b }
func (*summer) Reset() {}
func (*summer) BlockSize() int { return 1 }

func hash(m map[string]string) {
	var s summer
	for k := range m {
		s.Write([]byte(k))
	}
}
`
	fileSet, file, package_, info := checkedSource(t, input)
	var statement *ast.RangeStmt
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if found, ok := node.(*ast.RangeStmt); ok {
				statement = found
			}
			return true
		},
	)
	// A context without its source file cannot map the range expression.
	context := rules.NewTypesContext(
		nil,
		file,
		fileSet,
		"example.com/p",
		package_,
		info,
		false,
		rules.OptionSet{},
		nil,
	)
	rule := rules.NewMapOrderHashRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(context, statement); err == nil {
		t.Fatalf("RunTypes() = %#v, want a range error", findings)
	}
}

func TestPersistedIotaEnumReportsRangeFailures(t *testing.T) {
	t.Parallel()

	input := "package p\n\ntype K int\n\nconst (\n\tA K = iota\n\tB\n)\n\n" +
		"type S struct {\n\tF K `json:\"f\"`\n}\n"
	fileSet, file, package_, info := checkedSource(t, input)
	// The source belongs to another path than the parsed file, so no
	// package position maps into it.
	loaded, err := source.Load("b.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	sizes := types.SizesFor("gc", "amd64")
	context := rules.
		NewPackageContext(
			fileSet,
			"example.com/p",
			package_,
			info,
			sizes,
			false,
			[]rules.PackageFile{rules.NewPackageFile(loaded, file, fileSet, true)},
			nil,
			rules.OptionSet{},
			rules.PackageTests{},
		).
		WithProgram(
			[]rules.PackageDependency{
				rules.
					NewPackageDependency(
						fileSet,
						"example.com/p",
						package_,
						info,
						sizes,
						false,
						nil,
					).
					WithModulePath("example.com/p"),
			},
			rules.NewProgramValues(),
		)
	rule := rules.NewPersistedIotaEnumRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(context); err == nil {
		t.Fatalf("RunPackage() = %#v, want a range error", findings)
	}
}
