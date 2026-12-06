package rulecatalog_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// runRootCAsRule runs missing-root-cas over a module that replaces
// golang.org/x/crypto with a local stub holding x509roots/fallback, and
// returns the files and lines it reported and those marked //@ diag.
func runRootCAsRule(t *testing.T, files map[string]string) (got, want []string) {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/annotated\n\ngo 1.25.0\n\nrequire golang.org/x/crypto v0.0.0\n\nreplace golang.org/x/crypto => ./xcrypto\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "xcrypto", "go.mod"),
		"module golang.org/x/crypto\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "xcrypto", "x509roots", "fallback", "fallback.go"),
		"// Package fallback embeds a set of fallback X.509 trusted roots.\npackage fallback\n",
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
		for index, line := range strings.Split(content, "\n") {
			if strings.Contains(line, "//@ diag") {
				want = append(want, name + ":" + strconv.Itoa(index + 1))
			}
		}
	}
	result := runOneRulePackages(t, root, "missing-root-cas")
	if len(result.LoadDiagnostics) != 0 {
		t.Fatalf("missing-root-cas fixture does not load: %v", result.LoadDiagnostics)
	}
	for _, file := range result.Files {
		name := filepath.ToSlash(strings.TrimPrefix(file.Path, root + "/"))
		content := files[name]
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.Message !=
				"this program makes TLS client connections without embedding root certificates, so they fail where the host has none" ||
				content[diagnostic.Range.Start:diagnostic.Range.End] != "main" {
				t.Fatalf("missing-root-cas diagnostic = %#v", diagnostic)
			}
			got = append(
				got,
				name +
					":" +
					strconv.Itoa(
						strings.Count(
							content[:diagnostic.Range.Start],
							"\n",
						) +
							1,
					),
			)
		}
	}
	sort.Strings(got)
	sort.Strings(want)
	return got, want
}

func TestMissingRootCAsReportsTLSClientsWithoutTheFallbackBundle(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"client/client.go": `package client

import "net/http"

func Rates() error {
	_, err := http.Get("https://api.example.com/rates")
	return err
}

func Unused() error {
	_, err := http.Get("https://api.example.com/unused")
	return err
}
`,
		"roots/roots.go": `package roots

import _ "golang.org/x/crypto/x509roots/fallback"
`,
		"cmd/client/main.go": `package main

import "example.com/annotated/client"

func main() { _ = client.Rates() } //@ diag
`,
		"cmd/direct/main.go": `package main

import "crypto/tls"

func main() { //@ diag
	conn, err := tls.Dial("tcp", "example.com:443", nil)
	if err == nil {
		_ = conn.Close()
	}
}
`,
		"cmd/bound/main.go": `package main

import (
	"context"
	"crypto/tls"
)

func main() { //@ diag
	dial := (&tls.Dialer{}).DialContext
	conn, err := dial(context.Background(), "tcp", "example.com:443")
	if err == nil {
		_ = conn.Close()
	}
}
`,
		"cmd/dialer/main.go": `package main

import "crypto/tls"

func main() { //@ diag
	conn, err := (&tls.Dialer{}).Dial("tcp", "example.com:443")
	if err == nil {
		_ = conn.Close()
	}
}
`,
		"cmd/quic/main.go": `package main

import (
	"context"
	"crypto/tls"
)

func main() { //@ diag
	conn := tls.QUICClient(&tls.QUICConfig{TLSConfig: &tls.Config{}})
	_ = conn.Start(context.Background())
}
`,
		"cmd/proxy/main.go": `package main

import (
	"net/http"
	"net/http/httputil"
	"net/url"
)

func main() { //@ diag
	target, _ := url.Parse("https://api.example.com")
	_ = http.ListenAndServe(":8080", httputil.NewSingleHostReverseProxy(target))
}
`,
		"cmd/transport/main.go": `package main

import "net/http"

func main() { //@ diag
	request, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	_, _ = http.DefaultTransport.RoundTrip(request)
}
`,
		"dialing/dialing.go": `package dialing

import (
	"context"
	"net"
)

type ContextDialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

func Connect(dialer ContextDialer) error {
	conn, err := dialer.DialContext(context.Background(), "tcp", "example.com:443")
	if err == nil {
		_ = conn.Close()
	}
	return err
}
`,
		"cmd/promoted/main.go": `package main

import (
	"crypto/tls"

	"example.com/annotated/dialing"
)

type dialer struct{ *tls.Dialer }

func main() { _ = dialing.Connect(dialer{&tls.Dialer{}}) } //@ diag
`,
		"cmd/thunk/main.go": `package main

import (
	"context"
	"crypto/tls"
)

func main() { //@ diag
	dial := (*tls.Dialer).DialContext
	conn, err := dial(&tls.Dialer{}, context.Background(), "tcp", "example.com:443")
	if err == nil {
		_ = conn.Close()
	}
}
`,
		"cmd/embedded/main.go": `package main

import (
	_ "golang.org/x/crypto/x509roots/fallback"

	"example.com/annotated/client"
)

func main() { _ = client.Rates() }
`,
		"cmd/transitive/main.go": `package main

import (
	_ "example.com/annotated/roots"

	"example.com/annotated/client"
)

func main() { _ = client.Rates() }
`,
		"cmd/server/main.go": `package main

import "net/http"

func main() { _ = http.ListenAndServeTLS(":8443", "cert.pem", "key.pem", nil) }
`,
		"cmd/plain/main.go": `package main

import "fmt"

func main() { fmt.Println("no network") }
`,
		"cmd/unreached/main.go": `package main

import "example.com/annotated/client"

func main() { _ = client.Unused } // never called
`,
		"cmd/nomain/nomain.go": `package main

import "example.com/annotated/client"

var _ = client.Rates
`,
		"cmd/client/main_test.go": `package main

import (
	"net/http"
	"testing"
)

func TestRates(t *testing.T) { _, _ = http.Get("https://example.com") }
`,
	}
	got, want := runRootCAsRule(t, files)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("missing-root-cas lines = %v, want %v", got, want)
	}
}

func TestMissingRootCAsSkipsProgramsWithTypeErrors(t *testing.T) {
	t.Parallel()

	got, _ := runRootCAsRuleAllowingErrors(
		t,
		map[string]string{
			"broken/broken.go": "package broken\n\nvar Value int = \"text\"\n",
			"cmd/app/main.go": "package main\n\nimport (\n\t\"net/http\"\n\n\t_ \"example.com/annotated/broken\"\n)\n\nfunc main() { _, _ = http.Get(\"https://example.com\") }\n",
		},
	)
	if len(got) != 0 {
		t.Fatalf("missing-root-cas with type errors = %v", got)
	}
}

func runRootCAsRuleAllowingErrors(t *testing.T, files map[string]string) ([]string, int) {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/annotated\n\ngo 1.25.0\n",
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	result := runOneRulePackages(t, root, "missing-root-cas")
	got := make([]string, 0)
	for _, file := range result.Files {
		for range file.Diagnostics {
			got = append(got, file.Path)
		}
	}
	return got, len(result.LoadDiagnostics)
}

func TestMissingRootCAsGuardsItsInput(t *testing.T) {
	t.Parallel()

	const input = "package main\n\nfunc main() {}\n"
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "main.go", input, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
	}
	package_, err := (&types.Config{
		Importer: importer.Default(),
	}).Check("example.com/app", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load("main.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	rule := rules.NewMissingRootCAsRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(nil); err == nil || findings != nil {
		t.Fatalf("RunPackage(nil) = %v, %v", findings, err)
	}
	ctx := rules.NewPackageContext(
		fileSet,
		"example.com/app",
		package_,
		info,
		nil,
		false,
		[]rules.PackageFile{rules.NewPackageFile(file, syntax, fileSet, true)},
		nil,
		rules.OptionSet{},
		rules.PackageTests{},
	)
	if findings, err := rule.RunPackage(ctx); err == nil || findings != nil {
		t.Fatalf("RunPackage without program = %v, %v", findings, err)
	}
	self := rules.NewPackageDependency(
		fileSet,
		"example.com/app",
		package_,
		info,
		nil,
		false,
		nil,
	)
	missing := rules.NewPackageDependency(
		fileSet,
		"example.com/missing",
		nil,
		nil,
		nil,
		false,
		nil,
	)
	findings, err := rule.RunPackage(
		ctx.WithProgram([]rules.PackageDependency{self, missing}, rules.NewProgramValues()),
	)
	if err == nil ||
		findings != nil ||
		!strings.Contains(err.Error(), "missing type information") {
		t.Fatalf("RunPackage with a view missing types = %v, %v", findings, err)
	}
}

// TestProgramRulesReportUnmappedMainFunctions seeds each program rule's
// memoized result for a package whose main file is registered under
// another path, so the rule fails to place its finding.
func TestProgramRulesReportUnmappedMainFunctions(t *testing.T) {
	t.Parallel()

	const input = "package main\n\nfunc main() {}\n"
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "main.go", input, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
	}
	package_, err := (&types.Config{
		Importer: importer.Default(),
	}).Check("example.com/app", fileSet, []*ast.File{syntax}, info)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load("other.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			rule rules.Rule
			value any
		}{
			{rules.NewMissingRootCAsRule(), map[string]bool{"example.com/app": true}},
			{
				rules.NewMissingTZDataRule(),
				map[string]string{"example.com/app": "example.com/app/main.go:3"},
			},
		} {
		values := rules.NewProgramValues()
		if _, err := values.Value(
			test.rule.Metadata().ID,
			func() (any, error) {
				return test.value, nil
			},
		);
			err != nil {
			t.Fatal(err)
		}
		ctx := rules.
			NewPackageContext(
				fileSet,
				"example.com/app",
				package_,
				info,
				nil,
				false,
				[]rules.PackageFile{
					rules.NewPackageFile(file, syntax, fileSet, true),
				},
				nil,
				rules.OptionSet{},
				rules.PackageTests{},
			).
			WithProgram(nil, values)
		findings, err := test.rule.(rules.PackageRule).RunPackage(ctx)
		if err == nil ||
			findings != nil ||
			!strings.Contains(err.Error(), "another source file") {
			t.Fatalf("%s RunPackage = %v, %v", test.rule.Metadata().ID, findings, err)
		}
	}
}
