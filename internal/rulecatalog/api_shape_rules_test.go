package rulecatalog_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestPointerToReferenceFieldOrResultReportsFieldsAndResults(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io"
	"net/http"
)

type Handler func(int)

type Index map[string]int

type Generic[K comparable] map[K]int

type Pair[K comparable, V any] map[K]V

type Cache struct {
	entries *map[string]int
	Writer, backup *io.Writer
	done *chan struct{}
	hook *Handler
	*Index
	*http.Header
	*Generic[string]
	*Pair[string, int]
	plain map[string]int
	count *int
	items *[]string
}

type Source interface {
	Open() (*io.Reader, error)
}

func load() (*Index, error) { return nil, nil }

func named() (result *func()) { return nil }

var build = func() *any { return nil }

func values() (map[string]int, *int, *struct{}) { return nil, nil, nil }

func generic[T any]() *T { return nil }

func takes(seen *map[string]int) {}
`
	result := runOnePedanticRule(t, "pointer-to-reference-field-or-result", input)
	assertRuleRanges(
		t,
		input,
		result,
		"pointer-to-reference-field-or-result",
		"pointer-to-reference-field-or-result",
		[]string{
			"*map[string]int",
			"*io.Writer",
			"*chan struct{}",
			"*Handler",
			"*Index",
			"*http.Header",
			"*Generic[string]",
			"*Pair[string, int]",
			"*io.Reader",
			"*Index",
			"*func()",
			"*any",
		},
	)
	wantMessages := []string{
		"field entries is a pointer to a map, which is already a reference",
		"fields Writer, backup are a pointer to an interface, which is already a reference",
		"field done is a pointer to a channel, which is already a reference",
		"field hook is a pointer to a function, which is already a reference",
		"field Index is a pointer to a map, which is already a reference",
		"field Header is a pointer to a map, which is already a reference",
		"field Generic is a pointer to a map, which is already a reference",
		"field Pair is a pointer to a map, which is already a reference",
		"result is a pointer to an interface, which is already a reference",
		"result is a pointer to a map, which is already a reference",
		"result result is a pointer to a function, which is already a reference",
		"result is a pointer to an interface, which is already a reference",
	}
	wantHelps := []string{
		"hold the map by value",
		"hold the interface by value",
		"hold the channel by value",
		"hold the function by value",
		"hold the map by value",
		"hold the map by value",
		"hold the map by value",
		"hold the map by value",
		"return the interface by value",
		"return the map by value",
		"return the function by value",
		"return the interface by value",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] ||
			diagnostic.Help != wantHelps[index] {
			t.Fatalf(
				"diagnostic[%d] = %q / %q, want %q / %q",
				index,
				diagnostic.Message,
				diagnostic.Help,
				wantMessages[index],
				wantHelps[index],
			)
		}
	}
}

func TestPartiallyTaggedStructReportsUntaggedFields(t *testing.T) {
	t.Parallel()

	input := `package sample

type Order struct {
	ID string ` +
		"`json:\"id\"`" +
		`
	Total int
	Note, Extra string
	hidden int
	Embedded
	Skipped bool ` +
		"`json:\"-\"`" +
		`
}

type Embedded struct{}

type Envelope struct {
	XMLName struct{}
	Code string ` +
		"`xml:\"code\"`" +
		`
}

type Feed struct {
	Title string ` +
		"`xml:\"title\" yaml:\"title\"`" +
		`
	Body string ` +
		"`yaml:\"body\"`" +
		`
	Link string
}

type Untagged struct {
	A string
	B int
}

type GoNames struct {
	A string ` +
		"`json:\",omitempty\"`" +
		`
	B int ` +
		"`json:\"-\"`" +
		`
	C bool
}

type AllTagged struct {
	A string ` +
		"`json:\"a\"`" +
		`
	b int
}

type Event struct {
	id string ` +
		"`json:\"id\"`" +
		`
	Name string
}

type Bare struct {
	A string ` +
		"`db:\"a\"`" +
		`
	B int
}

var value = struct {
	Name string ` +
		"`toml:\"name\"`" +
		`
	Size int
}{}
`
	result := runAdoptionSyntaxRule(t, "partially-tagged-struct", input)
	assertRuleRanges(
		t,
		input,
		analysis.PackageResult{Files: []analysis.Result{result}},
		"partially-tagged-struct",
		"partially-tagged-struct",
		[]string{"Total", "Note", "Extra", "Body", "Link", "Size"},
	)
	wantMessages := []string{
		"field Total has no json tag, but other fields of the struct have one",
		"field Note has no json tag, but other fields of the struct have one",
		"field Extra has no json tag, but other fields of the struct have one",
		"field Body has no xml tag, but other fields of the struct have one",
		"field Link has no xml or yaml tag, but other fields of the struct have them",
		"field Size has no toml tag, but other fields of the struct have one",
	}
	wantLabels := [][]string{
		{"json tag here"},
		{"json tag here"},
		{"json tag here"},
		{"xml tag here"},
		{"xml tag here", "yaml tag here"},
		{"toml tag here"},
	}
	for index, diagnostic := range result.Diagnostics {
		labels := make([]string, 0, len(diagnostic.Related))
		for _, related := range diagnostic.Related {
			labels = append(labels, related.Label)
		}
		if diagnostic.Message != wantMessages[index] ||
			diagnostic.Help !=
				"tag the field, or give it a \"-\" tag to leave it out" ||
			!reflect.DeepEqual(labels, wantLabels[index]) {
			t.Fatalf("diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	link := result.Diagnostics[4]
	if input[link.Related[0].Range.Start:link.Related[0].Range.End] !=
		"`xml:\"title\" yaml:\"title\"`" ||
		input[link.Related[1].Range.Start:link.Related[1].Range.End] !=
			"`xml:\"title\" yaml:\"title\"`" {
		t.Fatalf("related ranges = %#v", link.Related)
	}
}

func TestPartiallyTaggedStructReportsRangeErrors(t *testing.T) {
	t.Parallel()

	file, err := source.Load("sample.go", []byte("package sample\n"))
	if err != nil {
		t.Fatal(err)
	}
	structType := &ast.StructType{
		Fields: &ast.FieldList{
			List: []*ast.Field{
				{
					Names: []*ast.Ident{ast.NewIdent("A")},
					Type: ast.NewIdent("int"),
					Tag: &ast.BasicLit{
						Kind: token.STRING,
						Value: "`json:\"a\"`",
					},
				},
				{Names: []*ast.Ident{ast.NewIdent("B")}, Type: ast.NewIdent("int")},
			},
		},
	}
	rule := rules.NewPartiallyTaggedStructRule().(rules.SyntaxRule)
	if findings, err := rule.RunSyntax(rules.NewContext(file, rules.OptionSet{}), structType);
		err == nil || findings != nil {
		t.Fatalf("RunSyntax(unmapped) = %#v, %v", findings, err)
	}
}

func TestBroadInterfaceParameterReportsUnusedMethods(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"
)

type Store interface {
	Get(key string) string
	Put(key, value string)
	Delete(key string)
}

type Repository interface {
	Find() string
	Save()
	Remove()
	Count() int
}

type Point struct{}

func read(source io.ReadCloser) {
	_, _ = source.Read(nil)
}

func sync(repository Repository, at Point) {
	repository.Save()
	repository.Remove()
	_ = repository.Count()
}

func lookup(store Store, keys []string) {
	for _, key := range keys {
		_ = store.Get(key)
		func() { store.Put(key, "") }()
	}
}

func all(store Store) {
	store.Put("", store.Get(""))
	store.Delete("")
}

func passes(source io.ReadCloser, sink func(io.Reader)) {
	sink(source)
}

func asserts(source io.ReadCloser) {
	_, _ = source.(io.Writer)
	_, _ = source.Read(nil)
}

func compares(source io.ReadCloser) bool {
	_ = source.Close()
	return source == nil
}

func methodValue(source io.ReadCloser) func([]byte) (int, error) {
	return source.Read
}

func unused(source io.ReadCloser) {}

func single(reader io.Reader) { _, _ = reader.Read(nil) }

func ctx(ctx context.Context) { <-ctx.Done() }

func tb(t testing.TB) { t.Helper() }

func generic[T io.ReadCloser](value T) { _ = value.Close() }

func blank(_ io.ReadCloser, kept Store) { kept.Delete("") }

var literal = func(source io.ReadWriteCloser) { _ = source.Close() }

func viaValue(store Store) { store.Delete("") }

var _ = viaValue

type Fetcher interface{ Fetch(store Store) }

type fetcher struct{}

func (fetcher) Fetch(store Store) { store.Delete("") }

func (*fetcher) Other(cache Store) { cache.Delete("") }

func one[T any](gone Store, value T) { gone.Delete("") }

func two[T, U any](gtwo Store, first T, second U) { gtwo.Delete("") }

type server struct{}

func (s *server) health(writer http.ResponseWriter, _ *http.Request) {
	writer.WriteHeader(http.StatusOK)
}

func (s *server) routes(mux *http.ServeMux) {
	mux.HandleFunc("/health", s.health)
	_ = (*server).expression
}

func (*server) expression(byExpression Store) { byExpression.Delete("") }

type money struct{}

func (money) Format(state fmt.State, verb rune) { _, _ = state.Write(nil) }

func callers() {
	(&fetcher{}).Other(nil)
	one[int](nil, 0)
	(two[int, int])(nil, 0, 0)
}
`
	result := runOnePedanticRule(t, "broad-interface-parameter", input)
	assertRuleRanges(
		t,
		input,
		result,
		"broad-interface-parameter",
		"broad-interface-parameter",
		[]string{"source", "repository", "store", "kept", "cache", "gone", "gtwo"},
	)
	wantMessages := []string{
		"parameter source is an io.ReadCloser, which has 2 methods, but the function calls only Read",
		"parameter repository is a Repository, which has 4 methods, but the function calls only Count, Remove and Save",
		"parameter store is a Store, which has 3 methods, but the function calls only Get and Put",
		"parameter kept is a Store, which has 3 methods, but the function calls only Delete",
		"parameter cache is a Store, which has 3 methods, but the function calls only Delete",
		"parameter gone is a Store, which has 3 methods, but the function calls only Delete",
		"parameter gtwo is a Store, which has 3 methods, but the function calls only Delete",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] ||
			diagnostic.Help !=
				"accept an interface with only the methods the function calls" {
			t.Fatalf(
				"diagnostic[%d] = %q / %q",
				index,
				diagnostic.Message,
				diagnostic.Help,
			)
		}
	}
}

func TestUnnamedSameTypeResultsReportsIndistinguishableResults(t *testing.T) {
	t.Parallel()

	input := `package sample

type Coord struct{}

func bounds() (int, int) { return 0, 0 }

func triple() (string, error, string, string) { return "", nil, "", "" }

func pair() (Coord, Coord, error, error) { return Coord{}, Coord{}, nil, nil }

type Shape interface {
	Size() (float64, float64)
}

var split = func() ([]byte, []byte) { return nil, nil }

func aliased() (int, alias) { return 0, 0 }

func named() (width, height int) { return 0, 0 }

func distinct() (int, string, error) { return 0, "", nil }

func one() int { return 0 }

func none() {}

type alias = int
`
	result := runOnePedanticRule(t, "unnamed-same-type-results", input)
	assertRuleRanges(
		t,
		input,
		result,
		"unnamed-same-type-results",
		"unnamed-same-type-results",
		[]string{"int", "string", "Coord", "error", "float64", "[]byte", "int"},
	)
	wantMessages := []string{
		"unnamed results 1 and 2 have the same type int",
		"unnamed results 1, 3 and 4 have the same type string",
		"unnamed results 1 and 2 have the same type Coord",
		"unnamed results 3 and 4 have the same type error",
		"unnamed results 1 and 2 have the same type float64",
		"unnamed results 1 and 2 have the same type []byte",
		"unnamed results 1 and 2 have the same type int",
	}
	wantRelated := []int{1, 2, 1, 1, 1, 1, 1}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] ||
			diagnostic.Help != "name the results so callers can tell them apart" ||
			len(diagnostic.Related) != wantRelated[index] ||
			diagnostic.Related[0].Label != "same type here" {
			t.Fatalf("diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestAPIShapeRulesMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		requirement rules.Requirement
		interests []rules.NodeKind
	}{
		"pointer-to-reference-field-or-result": {
			rules.RequireTypes,
			[]rules.NodeKind{rules.NodeStructType, rules.NodeFuncType},
		},
		"partially-tagged-struct": {
			rules.RequireSyntax,
			[]rules.NodeKind{rules.NodeStructType},
		},
		"broad-interface-parameter": {
			rules.RequireTypes,
			[]rules.NodeKind{rules.NodeFuncDecl},
		},
		"unnamed-same-type-results": {
			rules.RequireTypes,
			[]rules.NodeKind{rules.NodeFuncType},
		},
	}
	for id, want := range cases {
		metadata, found := registry.Metadata(id)
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetRestriction},
			) ||
			metadata.MinimumGoVersion != "1.25" ||
			metadata.Requirement != want.requirement ||
			!reflect.DeepEqual(metadata.NodeInterests, want.interests) ||
			metadata.RunOnGenerated ||
			len(metadata.Fixes) != 0 ||
			metadata.Why == "" ||
			len(metadata.Examples) == 0 {
			t.Fatalf("%s metadata = %#v, found = %v", id, metadata, found)
		}
	}
}

func TestAPIShapeRulesRejectInvalidInput(t *testing.T) {
	t.Parallel()

	typed := []rules.TypesRule{
		rules.NewPointerToReferenceFieldOrResultRule().(rules.TypesRule),
		rules.NewBroadInterfaceParameterRule().(rules.TypesRule),
		rules.NewUnnamedSameTypeResultsRule().(rules.TypesRule),
	}
	for _, rule := range typed {
		if findings, err := rule.RunTypes(nil, &ast.FuncType{});
			err == nil || findings != nil {
			t.Fatalf("%T RunTypes(nil) = %#v, %v", rule, findings, err)
		}
		context := rules.NewTypesContext(
			nil,
			nil,
			token.NewFileSet(),
			"",
			nil,
			&types.Info{},
			false,
			rules.OptionSet{},
			nil,
		)
		if findings, err := rule.RunTypes(context, &ast.BadExpr{});
			err == nil || findings != nil {
			t.Fatalf("%T RunTypes(bad node) = %#v, %v", rule, findings, err)
		}
	}
	bodiless := &ast.FuncDecl{Name: ast.NewIdent("external"), Type: &ast.FuncType{}}
	context := rules.NewTypesContext(
		nil,
		nil,
		token.NewFileSet(),
		"",
		nil,
		&types.Info{},
		false,
		rules.OptionSet{},
		nil,
	)
	if findings, err := typed[1].RunTypes(context, bodiless); err != nil || len(findings) != 0 {
		t.Fatalf("broad-interface-parameter RunTypes(no body) = %#v, %v", findings, err)
	}
	syntax := rules.NewPartiallyTaggedStructRule().(rules.SyntaxRule)
	if findings, err := syntax.RunSyntax(nil, &ast.StructType{});
		err == nil || findings != nil {
		t.Fatalf("partially-tagged-struct RunSyntax(nil) = %#v, %v", findings, err)
	}
}

// TestAPIShapeRulesReportRangeErrors runs the typed rules with a context
// that has type information but no source file, so every range lookup
// fails and the rule must return the error.
func TestAPIShapeRulesReportRangeErrors(t *testing.T) {
	t.Parallel()

	input := `package sample

import "io"

type Cache struct{ entries *map[string]int }

func load() *io.Reader { return nil }

func read(source io.ReadCloser) { _, _ = source.Read(nil) }

func bounds() (int, int) { return 0, 0 }
`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "sample.go", input, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	config := types.Config{Importer: importer.Default()}
	if _, err := config.Check("sample", fileSet, []*ast.File{file}, info); err != nil {
		t.Fatal(err)
	}
	context := rules.NewTypesContext(
		nil,
		file,
		fileSet,
		"",
		nil,
		info,
		false,
		rules.OptionSet{},
		nil,
	)
	var structType *ast.StructType
	var results []*ast.FuncType
	var declarations []*ast.FuncDecl
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.StructType:
				structType = value
			case *ast.FuncDecl:
				declarations = append(declarations, value)
				results = append(results, value.Type)
			}
			return true
		},
	)
	pointer := rules.NewPointerToReferenceFieldOrResultRule().(rules.TypesRule)
	broad := rules.NewBroadInterfaceParameterRule().(rules.TypesRule)
	unnamed := rules.NewUnnamedSameTypeResultsRule().(rules.TypesRule)
	for name, run := range
		map[string]func() (
			[]rules.Finding,
			error,
		){
			"field": func() ([]rules.Finding, error) {
				return pointer.RunTypes(context, structType)
			},
			"result": func() ([]rules.Finding, error) {
				return pointer.RunTypes(context, results[0])
			},
			"broad": func() ([]rules.Finding, error) {
				return broad.RunTypes(context, declarations[1])
			},
			"unnamed": func() ([]rules.Finding, error) {
				return unnamed.RunTypes(context, results[2])
			},
		} {
		if findings, err := run(); err == nil || findings != nil {
			t.Fatalf("%s with no file = %#v, %v", name, findings, err)
		}
	}
}
