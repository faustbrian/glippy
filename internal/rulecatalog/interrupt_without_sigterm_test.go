package rulecatalog_test

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func sigtermFixture() map[string]string {
	return map[string]string{
		"server/main.go": `package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt) //@ server
	defer stop()
	server := &http.Server{Addr: ":8080"}
	go func() { _ = server.ListenAndServe() }()
	<-ctx.Done()
	_ = server.Shutdown(context.Background())
}
`,
		"plain/main.go": `package main

import (
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGHUP) //@ server
	go func() { _ = http.ListenAndServe(":8080", nil) }()
	<-signals
}
`,
		"tool/main.go": `package main

import (
	"context"
	"os"
	"os/signal"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt) //@ other
	defer stop()
	<-ctx.Done()
}
`,
		"worker/main.go": `package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, os.Kill, syscall.SIGQUIT) //@ other
	defer stop()
	<-ctx.Done()
}
`,
		"fine/main.go": `package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

var stopSignals = []os.Signal{os.Interrupt}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	all := make(chan os.Signal, 1)
	signal.Notify(all)
	spread := make(chan os.Signal, 1)
	signal.Notify(spread, stopSignals...)
	variable := stopSignals[0]
	signal.Notify(spread, variable)
	hang := make(chan os.Signal, 1)
	signal.Notify(hang, syscall.SIGHUP)
	go func() { _ = http.ListenAndServe(":8080", nil) }()
	<-ctx.Done()
}
`,
		"split/main.go": `package main

import (
	"os"
	"os/signal"
	"syscall"
)

func main() {
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	terminations := make(chan os.Signal, 1)
	signal.Notify(terminations, syscall.SIGTERM)
	select {
	case <-interrupts:
	case <-terminations:
	}
}
`,
		"named/main.go": `package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

const sigterm = syscall.SIGTERM

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, sigterm)
	defer stop()
	other, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.Signal(15))
	defer cancel()
	go func() { _ = http.ListenAndServe(":8080", nil) }()
	<-other.Done()
}
`,
		"spread/main.go": `package main

import (
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

var shutdown = []os.Signal{syscall.SIGTERM}

func main() {
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	terminations := make(chan os.Signal, 1)
	signal.Notify(terminations, shutdown...)
	go func() { _ = http.ListenAndServe(":8080", nil) }()
	<-interrupts
}
`,
		"variable/main.go": `package main

import (
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	sig := syscall.SIGTERM
	terminations := make(chan os.Signal, 1)
	signal.Notify(terminations, sig)
	go func() { _ = http.ListenAndServe(":8080", nil) }()
	<-interrupts
}
`,
		"notifyterm/main.go": `package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	all, stop := signal.NotifyContext(context.Background())
	defer stop()
	go func() { _ = http.ListenAndServe(":8080", nil) }()
	select {
	case <-signals:
	case <-all.Done():
	}
}
`,
		"serve/main.go": `package main

import (
	"net"
	"net/http"
	"os"
	"os/signal"
)

func main() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt) //@ server
	listener, err := net.Listen("tcp", ":8080")
	if err != nil {
		return
	}
	server := &http.Server{}
	go func() { _ = server.Serve(listener) }()
	<-signals
}
`,
		"methodvalue/main.go": `package main

import (
	"net/http"
	"os"
	"os/signal"
)

func run(start func() error) { go func() { _ = start() }() }

func main() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt) //@ server
	server := &http.Server{Addr: ":8080"}
	run(server.ListenAndServe)
	<-signals
}
`,
		"odd/main.go": `package main

import (
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

type custom int

func (custom) String() string { return "custom" }
func (custom) Signal()        {}

const mine custom = 1

var stops = []os.Signal{syscall.SIGTERM}

func main() {
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	a := make(chan os.Signal, 1)
	signal.Notify(a, mine)
	b := make(chan os.Signal, 1)
	signal.Notify(b, syscall.Signal(0))
	c := make(chan os.Signal, 1)
	signal.Notify(c, stops[0])
	go func() { _ = http.ListenAndServe(":8080", nil) }()
	<-interrupts
}
`,
		"go.mod": "module example.com/annotated\n\ngo 1.25.0\n\nrequire (\n\tgolang.org/x/sys v0.0.0\n\tgoogle.golang.org/grpc v0.0.0\n)\n\nreplace golang.org/x/sys => ./stubs/sys\n\nreplace google.golang.org/grpc => ./stubs/grpc\n",
		"stubs/sys/go.mod": "module golang.org/x/sys\n\ngo 1.25.0\n",
		"stubs/sys/unix/unix.go": `package unix

import "syscall"

type Signal = syscall.Signal

const (
	SIGINT  = syscall.Signal(0x2)
	SIGTERM = syscall.Signal(0xf)
)
`,
		"stubs/grpc/go.mod": "module google.golang.org/grpc\n\ngo 1.25.0\n",
		"stubs/grpc/grpc.go": `package grpc

import "net"

type Server struct{}

func NewServer() *Server { return &Server{} }

func (*Server) Serve(net.Listener) error { return nil }
`,
		"unixsig/main.go": `package main

import (
	"net/http"
	"os"
	"os/signal"

	"golang.org/x/sys/unix"
)

func main() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, unix.SIGINT) //@ server
	go func() { _ = http.ListenAndServe(":8080", nil) }()
	<-signals
}
`,
		"unixterm/main.go": `package main

import (
	"net/http"
	"os"
	"os/signal"

	"golang.org/x/sys/unix"
)

func main() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, unix.SIGINT, unix.SIGTERM)
	go func() { _ = http.ListenAndServe(":8080", nil) }()
	<-signals
}
`,
		"grpcserver/main.go": `package main

import (
	"context"
	"net"
	"os"
	"os/signal"

	"google.golang.org/grpc"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt) //@ server
	defer stop()
	listener, err := net.Listen("tcp", ":9090")
	if err != nil {
		return
	}
	server := grpc.NewServer()
	go func() { _ = server.Serve(listener) }()
	<-ctx.Done()
}
`,
		"tested/main.go": `package main

func main() {}
`,
		"tested/main_test.go": `package main

import (
	"os"
	"os/signal"
	"testing"
)

func TestSignals(t *testing.T) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt)
	signal.Stop(signals)
}
`,
	}
}

func TestServerIgnoresSIGTERMReportsServerPackages(t *testing.T) {
	t.Parallel()

	got, want, messages := runAnnotatedRuleMarked(
		t,
		"server-ignores-sigterm",
		sigtermFixture(),
		"//@ server",
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("server-ignores-sigterm lines = %v, want %v (%v)", got, want, messages)
	}
	if message := messages["server/main.go:11"];
		message !=
			"this server stops on an interrupt but not on SIGTERM, so its graceful shutdown never runs when a deploy stops it | signal.NotifyContext(context.Background(), os.Interrupt)" {
		t.Fatalf("server-ignores-sigterm message = %q", message)
	}
}

func TestInterruptWithoutSIGTERMReportsOtherPackages(t *testing.T) {
	t.Parallel()

	got, want, messages := runAnnotatedRuleMarked(
		t,
		"interrupt-without-sigterm",
		sigtermFixture(),
		"//@ other",
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("interrupt-without-sigterm lines = %v, want %v (%v)", got, want, messages)
	}
}

func TestSIGTERMRulesMetadata(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.Rule{
			rules.NewServerIgnoresSIGTERMRule(),
			rules.NewInterruptWithoutSIGTERMRule(),
		} {
		if findings, err := rule.(rules.TypesRule).RunTypes(nil, &ast.CallExpr{});
			err == nil || findings != nil {
			t.Fatalf("RunTypes(nil) = %#v, %v", findings, err)
		}
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for id, preset := range
		map[string]rules.Preset{
			"server-ignores-sigterm": rules.PresetSuspicious,
			"interrupt-without-sigterm": rules.PresetRestriction,
		} {
		rule, found := registry.Lookup(id)
		if !found {
			t.Fatalf("%s is not registered", id)
		}
		metadata := rule.Metadata()
		if metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{preset}) ||
			len(metadata.Examples) != 1 {
			t.Fatalf("%s metadata = %#v", id, metadata)
		}
	}
}

// runAnnotatedRuleMarked runs one rule over a module of files and returns
// the reported file:line pairs and the lines that carry the marker.
func runAnnotatedRuleMarked(
	t *testing.T,
	ruleID string,
	files map[string]string,
	marker string,
) (got, want []string, messages map[string]string) {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/annotated\n\ngo 1.25.0\n",
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
		for index, line := range strings.Split(content, "\n") {
			if strings.Contains(line, marker) {
				want = append(want, fmt.Sprintf("%s:%d", name, index + 1))
			}
		}
	}
	result := runOneRulePackages(t, root, ruleID)
	if len(result.LoadDiagnostics) != 0 {
		t.Fatalf("%s fixture does not load: %v", ruleID, result.LoadDiagnostics)
	}
	messages = make(map[string]string)
	for _, file := range result.Files {
		name := filepath.ToSlash(strings.TrimPrefix(file.Path, root + "/"))
		content := files[name]
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.MessageKey != ruleID {
				t.Fatalf("%s diagnostic = %#v", ruleID, diagnostic)
			}
			key := fmt.Sprintf(
				"%s:%d",
				name,
				strings.Count(content[:diagnostic.Range.Start], "\n") + 1,
			)
			got = append(got, key)
			messages[key] = diagnostic.Message +
				" | " +
				content[diagnostic.Range.Start:diagnostic.Range.End]
		}
	}
	sort.Strings(got)
	sort.Strings(want)
	return got, want, messages
}

func TestSIGTERMRulesReportRangeFailuresAndSkipTestFiles(t *testing.T) {
	t.Parallel()

	input := "package main\n\nimport (\n\t\"context\"\n\t\"net/http\"\n\t\"os\"\n\t\"os/signal\"\n)\n\nfunc main() {\n\tctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)\n\tdefer stop()\n\tgo func() { _ = http.ListenAndServe(\":8080\", nil) }()\n\t<-ctx.Done()\n}\n"
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "main.go", input, parser.ParseComments)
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
		Importer: importer.Default(),
	}).Check("example.com/sample", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	var notify *ast.CallExpr
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok && notify == nil {
				if selector, ok := call.Fun.(*ast.SelectorExpr);
					ok && selector.Sel.Name == "NotifyContext" {
					notify = call
				}
			}
			return true
		},
	)
	// A test file in the package that asks for SIGTERM doesn't stop the
	// production call from being reported.
	testSyntax, err := parser.ParseFile(
		fileSet,
		"main_test.go",
		"package main\n\nimport (\n\t\"os\"\n\t\"os/signal\"\n\t\"syscall\"\n)\n\nfunc stop(c chan os.Signal) { signal.Notify(c, syscall.SIGTERM) }\n",
		parser.ParseComments,
	)
	if err != nil {
		t.Fatal(err)
	}
	production, err := source.Load("main.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	withTests := rules.NewTypesContext(
		production,
		syntax,
		fileSet,
		"example.com/sample",
		package_,
		info,
		false,
		rules.OptionSet{},
		rules.NewPackageSyntax([]*ast.File{syntax, testSyntax}),
	)
	if findings, err := rules.NewServerIgnoresSIGTERMRule().(rules.TypesRule).RunTypes(
		withTests,
		notify,
	);
		err != nil || len(findings) != 1 {
		t.Fatalf("RunTypes with a test file = %#v, %v", findings, err)
	}
	for name, wantErr := range map[string]bool{"foreign.go": true, "main_test.go": false} {
		// A source path other than the parsed one maps no node, and a test
		// file is skipped before anything is reported.
		file, err := source.Load(name, []byte(input))
		if err != nil {
			t.Fatal(err)
		}
		ctx := rules.NewTypesContext(
			file,
			syntax,
			fileSet,
			"example.com/sample",
			package_,
			info,
			false,
			rules.OptionSet{},
			nil,
		)
		findings, runErr := rules.NewServerIgnoresSIGTERMRule().(rules.TypesRule).RunTypes(
			ctx,
			notify,
		)
		if (runErr != nil) != wantErr || findings != nil {
			t.Fatalf("%s RunTypes = %#v, %v", name, findings, runErr)
		}
	}
}
