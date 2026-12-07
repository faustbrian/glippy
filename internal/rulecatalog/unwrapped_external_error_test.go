package rulecatalog_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"golang.org/x/tools/go/cfg"

	"github.com/faustbrian/glippy/internal/rules"
)

// unwrappedReportedFixture holds every function the rule must report.
const unwrappedReportedFixture = `package sample

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
)

func direct(path string) error {
	return os.Remove(path)
}

func through(text string) (int, error) {
	value, err := strconv.Atoi(text)
	if err != nil {
		return 0, err
	}
	return value, nil
}

func declared(reader io.Reader) error {
	var _, err = reader.Read(nil)
	return (err)
}

var literal = func(path string) error {
	_, err := os.Stat(path)
	return err
}

func forwarded(text string) (int, error) {
	return strconv.Atoi(text)
}

func bare(path string) (err error) {
	err = os.Remove(path)
	return
}

func logged(text string, done chan struct{}) (int, error) {
	value, err := strconv.Atoi(text)
	if err != nil {
		fmt.Println(err)
	}
	if err != nil {
		<-done
	}
	if len(text) != 0 {
		return 0, nil
	}
	if value != 0 {
		return value, err
	}
	// final
	return value, err
}

func dial(address string, secure bool) error {
	conn, err := net.Dial("tcp", address)
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	if secure {
		err = tls.Client(conn, nil).Handshake()
	}
	// dial
	return err
}

func elseBranch(path string, flag bool) error {
	_, err := os.Stat(path)
	if nil != err {
		return fmt.Errorf("stat: %w", err)
	}
	if flag {
		return nil
	} else {
		err = os.Remove(path)
	}
	// else
	return err
}

func looped(paths []string) error {
	_, err := os.Stat("root")
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	for _, path := range paths {
		err = os.Remove(path)
	}
	// loop
	return err
}

func early(path string) (err error) {
	if path == "" {
		// early
		return os.Remove(path)
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("remove: %w", err)
		}
	}()
	return os.Remove(path)
}

func jumped(path string, again bool) error {
	_, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
retry:
	if again {
		again = false
		err = os.Remove(path)
		goto retry
	}
	// jumped
	return err
}

func initialized(path string, flag bool) error {
	_, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	if err = os.Remove(path); flag {
		flag = false
	}
	// initialized
	return err
}

func switched(path string, flag bool) error {
	_, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	switch {
	case flag:
		err = os.Remove(path)
	}
	// switched
	return err
}

func taggedSwitch(path string, flag bool) error {
	_, err := os.Stat(path)
	switch flag {
	case err != nil:
		return fmt.Errorf("stat: %w", err)
	}
	// tagged
	return err
}

func twoSources(path string, flag bool) error {
	var err error
	if flag {
		err = os.Remove(path)
	} else {
		err = os.Chmod(path, 0)
	}
	// two
	return err
}

func closeInto(file *os.File) (err error) {
	defer func() {
		err = file.Close()
	}()
	// close
	return file.Sync()
}

func recovered(path string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	// recover
	return os.Remove(path)
}

`

func TestUnwrappedExternalErrorReportsBareExternalErrors(t *testing.T) {
	t.Parallel()

	input := unwrappedReportedFixture
	result := runOnePedanticRule(t, "unwrapped-external-error", input)
	want := []struct {
		after string
		text string
		callee string
	}{
		{"func direct", "os.Remove(path)", "os.Remove"},
		{"func through", "err", "strconv.Atoi"},
		{"func declared", "err", "io.Read"},
		{"var literal", "err\n", "os.Stat"},
		{"func forwarded", "strconv.Atoi(text)", "strconv.Atoi"},
		{"func bare", "return", "os.Remove"},
		{"if value != 0", "err", "strconv.Atoi"},
		{"// final", "err", "strconv.Atoi"},
		{"// dial", "err", "tls.Handshake"},
		{"// else", "err", "os.Remove"},
		{"// loop", "err", "os.Remove"},
		{"// early", "os.Remove(path)", "os.Remove"},
		{"// jumped", "err", "os.Remove"},
		{"// initialized", "err", "os.Remove"},
		{"// switched", "err", "os.Remove"},
		{"// tagged", "err", "os.Stat"},
		{"// two", "err", "os.Remove"},
		{"// close", "file.Sync()", "os.Sync"},
		{"// recover", "os.Remove(path)", "os.Remove"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("unwrapped-external-error diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].after)
		start += strings.Index(input[start:], "return")
		start += strings.Index(input[start:], want[index].text)
		end := start + len(strings.TrimSuffix(want[index].text, "\n"))
		if diagnostic.RuleID != "unwrapped-external-error" ||
			diagnostic.MessageKey != "unwrapped-external-error" ||
			diagnostic.Message !=
				"returns the error from " +
					want[index].callee +
					" without saying which operation failed" ||
			diagnostic.Help != `wrap it with fmt.Errorf("...: %w", err)` ||
			diagnostic.Label != "returned here without context" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != end {
			t.Fatalf(
				"unwrapped-external-error diagnostic[%d] = %#v, want %#v",
				index,
				diagnostic,
				want[index],
			)
		}
	}
}

func TestUnwrappedExternalErrorKeepsWrappedAndLocalErrors(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"sync"
)

var errLocal = errors.New("local")

func local() error { return errLocal }

func wrapped(path string) error {
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	err := os.Remove(path)
	err = local()
	return err
}

func constructors(first, second error) error {
	if first != nil {
		return errors.Join(first, second)
	}
	err := errors.New("x")
	if second != nil {
		return errors.Unwrap(second)
	}
	return err
}

func parameter(err error) error {
	return err
}

func canceled(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return context.Cause(ctx)
}

func noError() int {
	return len(os.Args)
}

func later(path string) error {
	var err error
	if path == "" {
		return err
	}
	err = os.Remove(path)
	_ = err
	go func() { _ = os.Remove(path) }()
	return nil
}

func multiple() (a, b error) {
	a, b = errLocal, errLocal
	var c, d = errLocal, errLocal
	_, _ = c, d
	return
}

func deferredWrap(path string) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("remove %s: %w", path, err)
		}
	}()
	return os.Remove(path)
}

func deferredPointer(path string) (err error) {
	defer annotate(&err)
	return os.Remove(path)
}

func annotate(*error) {}

func checkedFirst(text string) (int, error) {
	value, err := strconv.Atoi(text)
	if err != nil {
		return 0, fmt.Errorf("parse %q: %w", text, err)
	}
	return value, err
}

func checkedClauses(text string, done chan struct{}) (int, error) {
	switch {
	case text != "":
		value, err := strconv.Atoi(text)
		if err != nil {
			return 0, fmt.Errorf("parse: %w", err)
		}
		return value, err
	}
	select {
	case <-done:
		value, err := strconv.Atoi(text)
		if err != nil {
			return 0, fmt.Errorf("parse: %w", err)
		}
		return value, err
	}
}

func nested(text string) (int, error) {
	value, err := strconv.Atoi(text)
	if err != nil {
		return 0, fmt.Errorf("parse: %w", err)
	}
	if value > 0 {
		return value, err
	}
	return value, nil
}

func notVariable(path string) error {
	if os.Remove(path) != nil {
		return nil
	}
	return nil
}

func ranged(paths []string, errs []error) error {
	_, err := os.Stat("root")
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	for _, err = range errs {
	}
	return err
}

func captured(path string) error {
	_, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	reset := func(errs []error) {
		for _, err = range errs {
		}
	}
	reset(nil)
	return err
}

func validate() error { return nil }

func validatedStat(path string, needStat bool) error {
	err := validate()
	if err == nil && needStat {
		_, err = os.Stat(path)
		if err != nil {
			return fmt.Errorf("stat: %w", err)
		}
	}
	return err
}

func declaredStat(path string, needStat bool) error {
	func() {
		var unrelated error
		_ = unrelated
	}()
	var err error
	if needStat {
		_, err = os.Stat(path)
		if err != nil {
			return fmt.Errorf("stat: %w", err)
		}
	}
	return err
}

func statusChecked(request *http.Request, client *http.Client) (*http.Response, error) {
	response, err := client.Do(request)
	if err != nil || response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("do: %w", err)
	}
	return response, err
}

func conjunctionChecked(text string, ok bool) (int, error) {
	value, err := strconv.Atoi(text)
	if err == nil && ok {
		return value, err
	}
	return 0, fmt.Errorf("parse: %w", err)
}

func retried(request *http.Request, client *http.Client) error {
	var err error
	attempt := func() error {
		_, err = client.Do(request)
		if err != nil {
			return fmt.Errorf("do: %w", err)
		}
		return err
	}
	return attempt()
}

func once(guard *sync.Once, path string) error {
	var err error
	guard.Do(func() { err = os.Remove(path) })
	return err
}

func checkedPanic(text string) (int, error) {
	value, err := strconv.Atoi(text)
	if err != nil {
		panic(err)
	}
	return value, err
}

func checkedLoop(texts []string) error {
	var err error
	for _, text := range texts {
		_, err = strconv.Atoi(text)
		if err != nil {
			continue
		}
		return err
	}
	return nil
}

func deferredLog(path string) (err error) {
	defer fmt.Println(err)
	err = os.Remove(path)
	if err != nil {
		return fmt.Errorf("remove: %w", err)
	}
	return nil
}

type holder struct{ err error }

func value(h *holder, path string) error {
	err := errLocal
	h.err = os.Remove(path)
	return err
}

func builtin() error {
	var values []int
	_ = append(values, 1)
	return error(nil)
}
`
	result := runOnePedanticRule(t, "unwrapped-external-error", input)
	if diagnostics := result.Files[0].Diagnostics; len(diagnostics) != 0 {
		t.Fatalf("unwrapped-external-error near misses = %#v", diagnostics)
	}
}

func BenchmarkUnwrappedExternalErrorPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"unwrapped-external-error",
		"package sample\nimport \"os\"\nfunc run(path string) error { return os.Remove(path) }\n",
	)
}

func TestUnwrappedExternalErrorHonorsIgnoreCalls(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"sample.go": "package sample\n\nimport (\n\t\"io\"\n\t\"os\"\n\t\"strconv\"\n)\n\n" +
			"func remove(path string) error { return os.Remove(path) }\n\n" +
			"func parse(text string) (int, error) { return strconv.Atoi(text) }\n\n" +
			"func read(reader io.Reader) error {\n\t_, err := reader.Read(nil)\n\treturn err\n}\n\n" +
			"func stat(path string) error {\n\t_, err := os.Stat(path)\n\treturn err\n}\n",
	}
	result := runRuleWithOptions(
		t,
		"unwrapped-external-error",
		files,
		map[string]rules.OptionValue{
			"include-tests": rules.BooleanOption(false),
			"ignore-calls": rules.StringsOption(
				[]string{"os.Remove", "strconv", "(io.Reader).*"},
			),
		},
	)
	var messages []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			messages = append(messages, diagnostic.Message)
		}
	}
	if len(messages) != 1 || !strings.Contains(messages[0], "os.Stat") {
		t.Fatalf("ignore-calls diagnostics = %q", messages)
	}
}

// TestUnwrappedExternalErrorReportsOnlyLiveErrors is a guard independent of
// the rule's own analysis: for every reported return of a variable, some
// assignment from the call the message names must reach the return without
// a redefinition and without passing the edge of a nil check that proves the
// variable nil.
func TestUnwrappedExternalErrorReportsOnlyLiveErrors(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "unwrapped-external-error", unwrappedReportedFixture)
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "sample.go", unwrappedReportedFixture, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		offset := diagnostic.Range.Start
		function, returned := enclosingReturn(file, fileSet, offset)
		if function == nil {
			t.Fatalf("no return at %d", offset)
		}
		expression := unwrappedReportedFixture[diagnostic.Range.Start:diagnostic.Range.End]
		if strings.Contains(expression, "(") {
			// A call's own result is live at the return by construction.
			continue
		}
		variable := expression
		if expression == "return" {
			variable = namedErrorResult(function)
		}
		callee := strings.TrimSuffix(
			strings.TrimPrefix(diagnostic.Message, "returns the error from "),
			" without saying which operation failed",
		)
		name := callee[strings.LastIndex(callee, ".") + 1:]
		if !errorLiveAtReturn(function, returned, variable, name) {
			t.Fatalf(
				"%q at %d is attributed to %s, whose error is not live there",
				expression,
				offset,
				callee,
			)
		}
	}
}

// enclosingReturn returns the innermost function containing offset and the
// return statement there.
func enclosingReturn(
	file *ast.File,
	fileSet *token.FileSet,
	offset int,
) (ast.Node, *ast.ReturnStmt) {
	position := fileSet.File(file.Pos()).Pos(offset)
	var function ast.Node
	var returned *ast.ReturnStmt
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if node == nil || position < node.Pos() || position >= node.End() {
				return false
			}
			switch node := node.(type) {
			case *ast.FuncDecl, *ast.FuncLit:
				function = node
			case *ast.ReturnStmt:
				returned = node
			}
			return true
		},
	)
	return function, returned
}

func functionBody(function ast.Node) *ast.BlockStmt {
	if declaration, ok := function.(*ast.FuncDecl); ok {
		return declaration.Body
	}
	return function.(*ast.FuncLit).Body
}

func namedErrorResult(function ast.Node) string {
	var results *ast.FieldList
	if declaration, ok := function.(*ast.FuncDecl); ok {
		results = declaration.Type.Results
	} else {
		results = function.(*ast.FuncLit).Type.Results
	}
	last := results.List[len(results.List) - 1]
	return last.Names[len(last.Names) - 1].Name
}

// errorLiveAtReturn searches the function's control-flow graph forward from
// each assignment of variable from a call named name for a path to returned.
func errorLiveAtReturn(function ast.Node, returned *ast.ReturnStmt, variable, name string) bool {
	graph := cfg.New(
		functionBody(function),
		func(*ast.CallExpr) bool {
			return true
		},
	)
	writes := func(node ast.Node) bool {
		written := false
		ast.Inspect(
			node,
			func(inner ast.Node) bool {
				switch inner := inner.(type) {
				case *ast.FuncLit:
					return false
				case *ast.AssignStmt:
					for _, target := range inner.Lhs {
						identifier, ok := target.(*ast.Ident)
						written = written ||
							(ok && identifier.Name == variable)
					}
				case *ast.ValueSpec:
					for _, identifier := range inner.Names {
						written = written || identifier.Name == variable
					}
				}
				return true
			},
		)
		return written
	}
	assignsFromCall := func(node ast.Node) bool {
		var values []ast.Expr
		switch node := node.(type) {
		case *ast.AssignStmt:
			values = node.Rhs
		case *ast.ValueSpec:
			// The builder adds each var specification as its own node.
			values = node.Values
		}
		if !writes(node) || len(values) != 1 {
			return false
		}
		call, ok := ast.Unparen(values[0]).(*ast.CallExpr)
		if !ok {
			return false
		}
		switch fun := ast.Unparen(call.Fun).(type) {
		case *ast.SelectorExpr:
			return fun.Sel.Name == name
		case *ast.Ident:
			return fun.Name == name
		}
		return false
	}
	type position struct {
		block *cfg.Block
		index int
	}
	var work []position
	for _, block := range graph.Blocks {
		for index, node := range block.Nodes {
			if assignsFromCall(node) {
				work = append(work, position{block, index + 1})
			}
		}
	}
	seen := make(map[position]bool)
	for len(work) > 0 {
		current := work[len(work) - 1]
		work = work[:len(work) - 1]
		if seen[current] {
			continue
		}
		seen[current] = true
		blocked := false
		for _, node := range current.block.Nodes[current.index:] {
			if node == returned {
				return true
			}
			if writes(node) {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		for index, successor := range current.block.Succs {
			if provesNil(current.block, index, variable) ||
				rangeWrites(successor, variable) {
				continue
			}
			work = append(work, position{successor, 0})
		}
	}
	return false
}

// provesNil reports an if or for condition that makes variable nil on the
// successor edge: a disjunct variable != nil of an || chain on the false
// edge, or a conjunct variable == nil of an && chain on the true edge.
func provesNil(block *cfg.Block, successor int, variable string) bool {
	if len(block.Succs) != 2 ||
		(block.Succs[0].Kind != cfg.KindIfThen && block.Succs[0].Kind != cfg.KindForBody) {
		return false
	}
	chain, nilWhen := token.LAND, token.EQL
	if successor == 1 {
		chain, nilWhen = token.LOR, token.NEQ
	}
	var operands []ast.Expr
	var flatten func(ast.Expr)
	flatten = func(expression ast.Expr) {
		binary, ok := ast.Unparen(expression).(*ast.BinaryExpr)
		if ok && binary.Op == chain {
			flatten(binary.X)
			flatten(binary.Y)
			return
		}
		operands = append(operands, expression)
	}
	flatten(block.Nodes[len(block.Nodes) - 1].(ast.Expr))
	for _, operand := range operands {
		comparison, ok := ast.Unparen(operand).(*ast.BinaryExpr)
		if !ok || comparison.Op != nilWhen {
			continue
		}
		for _, side := range []ast.Expr{comparison.X, comparison.Y} {
			if identifier, isIdent := side.(*ast.Ident);
				isIdent && identifier.Name == variable {
				return true
			}
		}
	}
	return false
}

func rangeWrites(block *cfg.Block, variable string) bool {
	loop, ok := block.Stmt.(*ast.RangeStmt)
	if !ok || block.Kind != cfg.KindRangeBody || loop.Tok != token.ASSIGN {
		return false
	}
	for _, target := range []ast.Expr{loop.Key, loop.Value} {
		if identifier, isIdent := target.(*ast.Ident);
			isIdent && identifier.Name == variable {
			return true
		}
	}
	return false
}
