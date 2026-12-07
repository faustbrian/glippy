package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestCallWithoutContextReportsContextFreeCalls(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"time"
)

func run(client *http.Client, dialer *net.Dialer, secure *tls.Dialer, conn *tls.Conn) {
	_, _ = http.Get("https://example.com")
	_, _ = http.Head("https://example.com")
	_, _ = http.Post("https://example.com", "text/plain", nil)
	_, _ = http.PostForm("https://example.com", url.Values{})
	_, _ = http.NewRequest(http.MethodGet, "https://example.com", nil)
	_, _ = client.Get("https://example.com")
	_, _ = client.Head("https://example.com")
	_, _ = client.Post("https://example.com", "text/plain", nil)
	_, _ = client.PostForm("https://example.com", url.Values{})
	_, _ = net.Dial("tcp", "example.com:80")
	_, _ = net.DialTimeout("tcp", "example.com:80", time.Second)
	_, _ = dialer.Dial("tcp", "example.com:80")
	_, _ = net.Listen("tcp", ":0")
	_, _ = net.ListenPacket("udp", ":0")
	_, _ = net.LookupAddr("127.0.0.1")
	_, _ = net.LookupCNAME("example.com")
	_, _ = net.LookupHost("example.com")
	_, _ = net.LookupIP("example.com")
	_, _ = net.LookupMX("example.com")
	_, _ = net.LookupNS("example.com")
	_, _ = net.LookupPort("tcp", "http")
	_, _, _ = net.LookupSRV("", "", "example.com")
	_, _ = net.LookupTXT("example.com")
	_, _ = tls.Dial("tcp", "example.com:443", nil)
	_, _ = tls.DialWithDialer(dialer, "tcp", "example.com:443", nil)
	_, _ = secure.Dial("tcp", "example.com:443")
	_ = conn.Handshake()
	_ = exec.Command("true")
	_ = httptest.NewRequest(http.MethodGet, "/", nil)
}
`
	result := runOnePedanticRule(t, "call-without-context", input)
	want := []struct {
		call string
		name string
		variant string
	}{
		{"http.Get", "Get", "http.NewRequestWithContext and Client.Do"},
		{"http.Head", "Head", "http.NewRequestWithContext and Client.Do"},
		{"http.Post", "Post", "http.NewRequestWithContext and Client.Do"},
		{"http.PostForm", "PostForm", "http.NewRequestWithContext and Client.Do"},
		{"http.NewRequest", "NewRequest", "http.NewRequestWithContext"},
		{"client.Get", "Get", "http.NewRequestWithContext and Client.Do"},
		{"client.Head", "Head", "http.NewRequestWithContext and Client.Do"},
		{"client.Post", "Post", "http.NewRequestWithContext and Client.Do"},
		{"client.PostForm", "PostForm", "http.NewRequestWithContext and Client.Do"},
		{"net.Dial", "Dial", "(*net.Dialer).DialContext"},
		{"net.DialTimeout", "DialTimeout", "(*net.Dialer).DialContext"},
		{"dialer.Dial", "Dial", "(*net.Dialer).DialContext"},
		{"net.Listen", "Listen", "(*net.ListenConfig).Listen"},
		{"net.ListenPacket", "ListenPacket", "(*net.ListenConfig).ListenPacket"},
		{"net.LookupAddr", "LookupAddr", "(*net.Resolver).LookupAddr"},
		{"net.LookupCNAME", "LookupCNAME", "(*net.Resolver).LookupCNAME"},
		{"net.LookupHost", "LookupHost", "(*net.Resolver).LookupHost"},
		{"net.LookupIP", "LookupIP", "(*net.Resolver).LookupIP"},
		{"net.LookupMX", "LookupMX", "(*net.Resolver).LookupMX"},
		{"net.LookupNS", "LookupNS", "(*net.Resolver).LookupNS"},
		{"net.LookupPort", "LookupPort", "(*net.Resolver).LookupPort"},
		{"net.LookupSRV", "LookupSRV", "(*net.Resolver).LookupSRV"},
		{"net.LookupTXT", "LookupTXT", "(*net.Resolver).LookupTXT"},
		{"tls.Dial", "Dial", "(*tls.Dialer).DialContext"},
		{"tls.DialWithDialer", "DialWithDialer", "(*tls.Dialer).DialContext"},
		{"secure.Dial", "Dial", "(*tls.Dialer).DialContext"},
		{"conn.Handshake", "Handshake", "(*tls.Conn).HandshakeContext"},
		{"exec.Command", "Command", "exec.CommandContext"},
		{"httptest.NewRequest", "NewRequest", "httptest.NewRequestWithContext"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("call-without-context diagnostics = %#v", diagnostics)
	}
	offset := 0
	for index, diagnostic := range diagnostics {
		start := offset + strings.Index(input[offset:], want[index].call + "(")
		offset = start + 1
		if diagnostic.RuleID != "call-without-context" ||
			diagnostic.MessageKey != "call-without-context" ||
			diagnostic.Message !=
				want[index].name +
					" runs without a context, so cancellation cannot stop it" ||
			diagnostic.Help !=
				"use " + want[index].variant + " and pass the caller's context" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].call) {
			t.Fatalf(
				"call-without-context diagnostic[%d] = %#v, want %#v",
				index,
				diagnostic,
				want[index],
			)
		}
	}
}

func TestCallWithoutContextKeepsContextCalls(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"net"
	"net/http"
	"os/exec"
)

type client struct{}

func (client) Get(string) error { return nil }

func run(ctx context.Context, resolver *net.Resolver, local client) {
	_, _ = http.NewRequestWithContext(ctx, http.MethodGet, "https://example.com", nil)
	_, _ = resolver.LookupHost(ctx, "example.com")
	_ = exec.CommandContext(ctx, "true")
	_ = local.Get("https://example.com")
	get := http.Get
	_ = get
	func() {}()
}
`
	result := runOnePedanticRule(t, "call-without-context", input)
	if diagnostics := result.Files[0].Diagnostics; len(diagnostics) != 0 {
		t.Fatalf("call-without-context near misses = %#v", diagnostics)
	}
}

func BenchmarkCallWithoutContextPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"call-without-context",
		"package sample\nimport \"net/http\"\nfunc run() { _, _ = http.Get(\"https://example.com\") }\n",
	)
}

// runIncludeTestsRule runs one rule with the include-tests option over a
// package loaded with its tests.
func runIncludeTestsRule(
	t *testing.T,
	ruleID string,
	files map[string]string,
	includeTests bool,
) analysis.PackageResult {
	t.Helper()
	return runRuleWithOptions(
		t,
		ruleID,
		files,
		map[string]rules.OptionValue{"include-tests": rules.BooleanOption(includeTests)},
	)
}

// runRuleWithOptions runs one rule with options over a package loaded with
// its tests.
func runRuleWithOptions(
	t *testing.T,
	ruleID string,
	files map[string]string,
	options map[string]rules.OptionValue,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/includetests\n\ngo 1.25.0\n",
	)
	for name, contents := range files {
		writeFixture(t, filepath.Join(root, name), contents)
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
			Patterns: []string{"."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestCallWithoutContextAndUnwrappedExternalErrorSkipTestsByDefault(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"sample.go": "package sample\n",
		"sample_test.go": "package sample\n\nimport (\n\t\"net/http\"\n\t\"os\"\n)\n\n" +
			"func get() error {\n\t_, err := http.Get(\"https://example.com\")\n\treturn err\n}\n\n" +
			"func remove() error { return os.Remove(\"x\") }\n",
	}
	for _, ruleID := range []string{"call-without-context", "unwrapped-external-error"} {
		for _, include := range []bool{false, true} {
			result := runIncludeTestsRule(t, ruleID, files, include)
			found := 0
			for _, file := range result.Files {
				for _, diagnostic := range file.Diagnostics {
					if diagnostic.RuleID == ruleID &&
						strings.HasSuffix(file.Path, "sample_test.go") {
						found++
					}
				}
			}
			if (found != 0) != include {
				t.Fatalf("%s include-tests=%v found %d", ruleID, include, found)
			}
		}
	}
}
