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
	"os/exec"
	"strconv"
)

func handler(w http.ResponseWriter, r *http.Request) {
	script := r.FormValue("script")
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
`
	result := runSecurityRule(t, "command-injection", map[string]string{"sample.go": input})
	assertReportedTexts(
		t,
		input,
		result,
		"command-injection",
		[]string{"script", `r.URL.Query().Get("tool")`, `"file-"+r.URL.Path`},
	)
}

func TestRequestForgeryReportsRequestURLs(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"net/http"
	"strings"
)

func handler(w http.ResponseWriter, r *http.Request, client *http.Client) {
	target := r.URL.Query().Get("url")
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
		t.Fatalf("%s result = %#v", ruleID, result)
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
			len(metadata.KnownLimitations) != 5 ||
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
