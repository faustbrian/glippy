package rulecatalog_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestCommandInjectionReportsRequestCommands(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

var allowed = map[string]bool{"date": true}

func handler(w http.ResponseWriter, r *http.Request) {
	script := r.FormValue("script")
	_, _ = os.StartProcess(r.FormValue("program"), []string{"program"}, nil)
	_ = syscall.Exec("/bin/sh", []string{"sh", "-c", script}, nil)
	_, _ = syscall.ForkExec(r.URL.Path, nil, nil)
	_, _, _ = syscall.StartProcess("/bin/true", nil, nil)
	_ = syscall.Exec(execArguments(r))
	_, _ = os.StartProcess(processArguments(r))
	if tool := r.FormValue("tool"); allowed[tool] {
		_ = exec.Command(tool)
	}
	_ = exec.Command("sh", "-c", script)
	_ = exec.CommandContext(context.Background(), r.URL.Query().Get("tool"), "--version")
	_ = exec.Command("grep", "--", "needle", "file-"+r.URL.Path)
	count, _ := strconv.Atoi(r.FormValue("count"))
	_ = exec.Command("seq", strconv.Itoa(count))
	_ = exec.Command("date")
	_, _ = exec.LookPath("date")
	_ = len(script)
	_ = exec.CommandContext(r.Context(), "date")
	_ = http.StatusText(200)
}

func noRequest(name string) {
	_ = exec.Command(name)
}

func execArguments(r *http.Request) (string, []string, []string) { return "", nil, nil }

func processArguments(r *http.Request) (string, []string, *os.ProcAttr) { return "", nil, nil }

func routes(mux *http.ServeMux) {
	mux.HandleFunc("/run", func(w http.ResponseWriter, request *http.Request) {
		_ = exec.Command(request.FormValue("x"))
	})
}
`
	result := runSecurityRule(t, "command-injection", map[string]string{"sample.go": input})
	assertReportedTexts(
		t,
		input,
		result,
		"command-injection",
		[]string{
			`r.FormValue("program")`,
			"script",
			"r.URL.Path",
			"tool",
			"script",
			`r.URL.Query().Get("tool")`,
			`"file-"+r.URL.Path`,
			`request.FormValue("x")`,
		},
	)
}

func TestRequestForgeryReportsRequestURLs(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

func handler(w http.ResponseWriter, r *http.Request, client *http.Client) {
	target := r.URL.Query().Get("url")
	_, _ = net.Dial("tcp", r.FormValue("addr"))
	_, _ = net.DialTimeout("tcp", r.FormValue("addr"), time.Second)
	_, _ = net.LookupHost(r.Host)
	parsed, _ := url.Parse(r.FormValue("backend"))
	_ = httputil.NewSingleHostReverseProxy(parsed)
	request, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, "https://example.com", nil)
	_, _ = client.Do(request)
	built, _ := http.NewRequest(http.MethodGet, target, nil)
	_, _ = client.Do(built)
	_, _ = client.Do(built.WithContext(context.Background()))
	copied := built
	_, _ = client.Do(copied)
	_ = len(target)
	client.CloseIdleConnections()
	_, _ = net.Dial("tcp", "localhost:80")
	_, _ = net.Dial(endpoint(r))
	_, _ = http.NewRequest(requestParts(r))
	_, _ = http.Get(target)
	_, _ = http.Head("https://" + r.Host)
	_, _ = http.Post(r.FormValue("callback"), "text/plain", strings.NewReader(""))
	_, _ = http.PostForm(r.PostFormValue("hook"), nil)
	_, _ = http.NewRequest(http.MethodGet, target, nil)
	_, _ = http.NewRequestWithContext(context.Background(), http.MethodGet, target, nil)
	_, _ = client.Get(target)
	_, _ = http.Get("https://example.com/feed")
	_ = r.Header.Get("X-Forwarded-For")
	_ = w.Header().Get("Location")
	_ = r.URL.Query().Get("url")
	_, _ = client.Do(nil)
}

func endpoint(r *http.Request) (string, string) { return "tcp", "" }

func requestParts(r *http.Request) (string, string, io.Reader) { return "", "", nil }

func noRequest(target string) {
	_, _ = http.Get(target)
}
`
	result := runSecurityRule(t, "request-forgery", map[string]string{"sample.go": input})
	assertReportedTexts(
		t,
		input,
		result,
		"request-forgery",
		[]string{
			`r.FormValue("addr")`,
			`r.FormValue("addr")`,
			"r.Host",
			"parsed",
			"target",
			"built.WithContext(context.Background())",
			"copied",
			"target",
			`"https://" + r.Host`,
			`r.FormValue("callback")`,
			`r.PostFormValue("hook")`,
			"target",
			"target",
			"target",
		},
	)
}

// assertReportedTexts checks the source text of each diagnostic, in order.
func assertReportedTexts(
	t *testing.T,
	input string,
	result analysis.PackageResult,
	ruleID string,
	want []string,
) {
	t.Helper()
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		var got []string
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				got = append(
					got,
					input[diagnostic.Range.Start:diagnostic.Range.End],
				)
			}
		}
		t.Fatalf("%s reported %q, want %q", ruleID, got, want)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		text := input[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.RuleID != ruleID ||
			diagnostic.MessageKey != ruleID ||
			text != want[index] {
			t.Fatalf("%s diagnostic %d = %q, %#v", ruleID, index, text, diagnostic)
		}
	}
}

func TestGosecTaintRulesIgnoreTests(t *testing.T) {
	t.Parallel()

	for _, id := range []string{"command-injection", "request-forgery"} {
		result := runSecurityRule(
			t,
			id,
			map[string]string{
				"sample.go": "package sample\n",
				"sample_test.go": "package sample\n\nimport (\n\t\"net/http\"\n\t\"os/exec\"\n)\n\nfunc testHandler(r *http.Request) {\n\t_ = exec.Command(r.FormValue(\"x\"))\n\t_, _ = http.Get(r.FormValue(\"u\"))\n}\n",
			},
		)
		for _, file := range result.Files {
			if len(file.Diagnostics) != 0 {
				t.Fatalf("%s reported %#v", id, file.Diagnostics)
			}
		}
	}
}

func TestGosecTaintMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"command-injection", "request-forgery"} {
		metadata, found := registry.Metadata(id)
		if !found ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetRestriction},
			) ||
			!reflect.DeepEqual(
				metadata.NodeInterests,
				[]rules.NodeKind{rules.NodeFuncDecl},
			) ||
			len(metadata.KnownLimitations) != 6 ||
			!strings.Contains(metadata.Documentation, "gosec") {
			t.Fatalf("%s metadata = %#v, found = %v", id, metadata, found)
		}
	}
	for _, rule := range
		[]rules.Rule{rules.NewCommandInjectionRule(), rules.NewRequestForgeryRule()} {
		typed, ok := rule.(rules.TypesRule)
		if !ok {
			t.Fatalf("%s is not a types rule", rule.Metadata().ID)
		}
		if _, err := typed.RunTypes(nil, nil); err == nil {
			t.Fatalf("%s accepted a missing context", rule.Metadata().ID)
		}
	}
}
