package rulecatalog_test

import (
	"context"
	"go/ast"
	"go/importer"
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

// runContainerRule runs one rule over a module whose files are given, tests
// included, with the rule's options, and returns the results of the files
// that are not tests after checking that tests were not reported.
func runContainerRule(
	t *testing.T,
	ruleID string,
	options map[string]rules.OptionValue,
	files map[string]string,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/service\n\ngo 1.25.0\n")
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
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
	kept := make([]analysis.Result, 0)
	for _, file := range result.Files {
		if strings.HasSuffix(file.Path, "_test.go") {
			if len(file.Diagnostics) != 0 {
				t.Fatalf("%s reported a test file: %#v", ruleID, file.Diagnostics)
			}
			continue
		}
		if len(file.Diagnostics) != 0 {
			kept = append(kept, file)
		}
	}
	result.Files = kept
	return result
}

// containerTexts returns the source text of every diagnostic, by file base
// name, in order.
func containerTexts(t *testing.T, files map[string]string, result analysis.PackageResult) []string {
	t.Helper()
	texts := make([]string, 0)
	for _, file := range result.Files {
		input := files[filepath.ToSlash(relativeFixturePath(file.Path))]
		for _, diagnostic := range file.Diagnostics {
			texts = append(texts, input[diagnostic.Range.Start:diagnostic.Range.End])
		}
	}
	return texts
}

func relativeFixturePath(path string) string {
	for _, directory := range []string{"cmd/server/", "internal/store/", "tools/gen/"} {
		if index := strings.Index(path, directory); index >= 0 {
			return path[index:]
		}
	}
	return filepath.Base(path)
}

func TestLoopbackListenAddressReportsMainPrograms(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"cmd/server/main.go": `package main

import (
	"net"
	"net/http"
)

const admin = "localhost:9090"

func main() {
	_, _ = net.Listen("tcp", "127.0.0.1:8080")
	_, _ = net.ListenPacket("udp", "127.0.0.2:53")
	_ = http.ListenAndServe(admin, nil)
	_ = http.ListenAndServeTLS("[::1]:8443", "cert.pem", "key.pem", nil)
	server := &http.Server{ReadHeaderTimeout: 1, Addr: "LOCALHOST:8081"}
	server.Addr = "127.0.0.1:8082"
	var copied http.Server
	copied.Addr = "127.0.0.1:8083"
	_ = copied
}
`,
		"cmd/server/safe.go": `package main

import (
	"context"
	"net"
	"net/http"
	"os"
)

type peer struct{ Addr string }

func safe(address string) {
	_, _ = net.Listen("tcp", ":8080")
	_, _ = net.Listen("tcp", "0.0.0.0:8080")
	_, _ = net.Listen("tcp", "127.0.0.1:0")
	_, _ = net.Listen("tcp", "127.0.0.1:")
	_, _ = net.Listen("tcp", "[::1]:00")
	_, _ = net.Listen("tcp", address)
	_, _ = net.Listen("tcp", "localhost")
	_, _ = net.Listen("tcp", "example.com:80")
	_ = http.ListenAndServe(os.Getenv("ADDR"), nil)
	_, _ = (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:1")
	_, _ = net.Dial("tcp", "127.0.0.1:5432")
	_ = &http.Server{Handler: nil}
	_ = http.Server{ReadHeaderTimeout: 1}
	_ = []string{"127.0.0.1:1"}
	_ = peer{Addr: "127.0.0.1:1"}
	var other peer
	other.Addr = "127.0.0.1:1"
	first, second := "127.0.0.1:1", "x"
	_, _ = first, second
	value, err := net.ResolveTCPAddr("tcp", "x")
	_, _ = value, err
	println(len(address))
}
`,
		"cmd/server/main_test.go": `package main

import (
	"net"
	"testing"
)

func TestListen(t *testing.T) {
	_, _ = net.Listen("tcp", "127.0.0.1:8080")
}
`,
		"internal/store/store.go": `package store

import "net"

func Listen() (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:8080") }
`,
	}
	result := runContainerRule(t, "loopback-listen-address", nil, files)
	got := containerTexts(t, files, result)
	want := []string{
		`"127.0.0.1:8080"`,
		`"127.0.0.2:53"`,
		`admin`,
		`"[::1]:8443"`,
		`"LOCALHOST:8081"`,
		`"127.0.0.1:8082"`,
		`"127.0.0.1:8083"`,
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("loopback-listen-address = %q, want %q", got, want)
	}
	if message := result.Files[0].Diagnostics[2].Message;
		message !=
			"the program listens on localhost:9090, which is unreachable from outside its container" {
		t.Fatalf("loopback-listen-address message = %q", message)
	}
}

func TestRelativePathInServiceReportsConstantRelativePaths(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"internal/store/store.go": `package store

import (
	htmltemplate "html/template"
	"os"
	"path/filepath"
	"text/template"
)

const rates = "config/rates.yaml"

func Load(dir string, names []string) {
	_, _ = os.ReadFile(rates)
	_, _ = os.Open("./data.json")
	_, _ = os.OpenFile("../shared/state", os.O_RDONLY, 0)
	_ = os.WriteFile("out.txt", nil, 0o600)
	_, _ = os.Create("tmp/output")
	_, _ = os.Stat("./config")
	_ = os.DirFS(".")
	_ = os.DirFS("./")
	_, _ = os.Lstat("link")
	_, _ = os.ReadDir("assets")
	_ = os.Remove("stale")
	_ = os.RemoveAll("cache")
	_ = os.Mkdir("dir", 0o700)
	_ = os.MkdirAll("deep/dir", 0o700)
	_ = os.DirFS("static")
	_, _ = template.ParseFiles("/etc/base.tmpl", "page.tmpl")
	_, _ = htmltemplate.ParseGlob("views/*.html")
	_, _ = template.New("x").ParseFiles("layout.tmpl")
	_, _ = htmltemplate.New("x").ParseGlob("partials/*.html")

	_, _ = os.ReadFile("/etc/config.yaml")
	_, _ = os.ReadFile("")
	_, _ = os.ReadFile(filepath.Join(dir, "rates.yaml"))
	_, _ = os.ReadFile(dir)
	_, _ = template.ParseFiles(names...)
	file, _ := os.Open("/dev/null")
	_, _ = file.Stat()
	_ = filepath.Base("relative")
	println(len(names))
}
`,
		"internal/store/store_test.go": `package store

import (
	"os"
	"testing"
)

func TestLoad(t *testing.T) {
	_, _ = os.ReadFile("testdata/input.json")
}
`,
		"tools/gen/main.go": `package main

import "os"

func main() {
	_ = os.WriteFile("generated.go", nil, 0o600)
}
`,
	}
	result := runContainerRule(
		t,
		"relative-path-in-service",
		map[string]rules.OptionValue{
			"tool-packages": rules.StringsOption(
				[]string{"example.com/service/tools/..."},
			),
		},
		files,
	)
	got := containerTexts(t, files, result)
	want := []string{
		`rates`,
		`"./data.json"`,
		`"../shared/state"`,
		`"out.txt"`,
		`"tmp/output"`,
		`"./config"`,
		`"link"`,
		`"assets"`,
		`"stale"`,
		`"cache"`,
		`"dir"`,
		`"deep/dir"`,
		`"static"`,
		`"page.tmpl"`,
		`"views/*.html"`,
		`"layout.tmpl"`,
		`"partials/*.html"`,
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("relative-path-in-service = %q, want %q", got, want)
	}
	if message := result.Files[0].Diagnostics[0].Message;
		message !=
			`ReadFile uses "config/rates.yaml" relative to the working directory, which the container or process manager chooses` {
		t.Fatalf("relative-path-in-service message = %q", message)
	}
	unscoped := runContainerRule(
		t,
		"relative-path-in-service",
		map[string]rules.OptionValue{
			"tool-packages": rules.StringsOption(
				[]string{"example.com/service/tools/gen"},
			),
		},
		files,
	)
	if len(containerTexts(t, files, unscoped)) != len(want) {
		t.Fatalf("relative-path-in-service exact tool package = %#v", unscoped.Files)
	}
	everywhere := runContainerRule(t, "relative-path-in-service", nil, files)
	if len(containerTexts(t, files, everywhere)) != len(want) + 1 {
		t.Fatalf("relative-path-in-service without tools = %#v", everywhere.Files)
	}
}

func TestContainerPathRulesRejectBadInput(t *testing.T) {
	t.Parallel()

	input := "package main\n\nimport \"os\"\n\nfunc main() { _, _ = os.ReadFile(\"x\") }\n"
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "main.go", input, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	package_, err := (&types.Config{
		Importer: importer.ForCompiler(fileSet, "source", nil),
	}).Check("example.com/service", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	var call *ast.CallExpr
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			if found, isCall := node.(*ast.CallExpr); isCall && call == nil {
				call = found
			}
			return true
		},
	)
	file, err := source.Load("other.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			rule rules.Rule
			options rules.OptionSet
			message string
		}{
			{
				rules.NewRelativePathInServiceRule(),
				rules.OptionSet{},
				"positions belong to another source file",
			},
			{
				rules.NewRelativePathInServiceRule(),
				rules.NewOptionSet(
					map[string]rules.OptionValue{
						"tool-packages": rules.StringsOption(
							[]string{"./tools"},
						),
					},
				),
				`tool-packages entry "./tools" is not an import path`,
			},
		} {
		typed := test.rule.(rules.TypesRule)
		if findings, err := typed.RunTypes(nil, nil); err == nil || findings != nil {
			t.Fatalf(
				"%s RunTypes(nil) = %v, %v",
				test.rule.Metadata().ID,
				findings,
				err,
			)
		}
		ctx := rules.NewTypesContext(
			file,
			syntax,
			fileSet,
			"",
			package_,
			info,
			false,
			test.options,
			nil,
		)
		findings, err := typed.RunTypes(ctx, call)
		if err == nil || !strings.Contains(err.Error(), test.message) || findings != nil {
			t.Fatalf("%s RunTypes = %v, %v", test.rule.Metadata().ID, findings, err)
		}
	}
	loopback := rules.NewLoopbackListenAddressRule().(rules.TypesRule)
	if findings, err := loopback.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("loopback RunTypes(nil) = %v, %v", findings, err)
	}
	listen := strings.Replace(input, `os.ReadFile("x")`, `net.Listen("tcp", "127.0.0.1:1")`, 1)
	listen = strings.Replace(listen, `import "os"`, `import "net"`, 1)
	syntax, err = parser.ParseFile(fileSet, "listen.go", listen, 0)
	if err != nil {
		t.Fatal(err)
	}
	package_, err = (&types.Config{
		Importer: importer.ForCompiler(fileSet, "source", nil),
	}).Check("example.com/service", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	call = nil
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			if found, isCall := node.(*ast.CallExpr); isCall && call == nil {
				call = found
			}
			return true
		},
	)
	ctx := rules.NewTypesContext(
		file,
		syntax,
		fileSet,
		"",
		package_,
		info,
		false,
		rules.OptionSet{},
		nil,
	)
	if findings, err := loopback.RunTypes(ctx, call); err == nil || findings != nil {
		t.Fatalf("loopback RunTypes(other.go) = %v, %v", findings, err)
	}
}
