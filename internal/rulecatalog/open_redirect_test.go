package rulecatalog_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestOpenRedirectReportsRequestTargets(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/http"
	"net/url"
	"strings"
)

func next(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, r.FormValue("next"), http.StatusFound)
}

func header(w http.ResponseWriter, r *http.Request) {
	target := r.Header.Get("Referer")
	http.Redirect(w, r, target+"?from=login", http.StatusSeeOther)
}

func parsed(w http.ResponseWriter, r *http.Request) {
	target, _ := url.Parse(r.URL.Query().Get("return_to"))
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func handler(w http.ResponseWriter, r *http.Request) http.Handler {
	return http.RedirectHandler(r.PathValue("to"), http.StatusMovedPermanently)
}

func slashOnly(w http.ResponseWriter, r *http.Request) {
	back := r.FormValue("back")
	if !strings.HasPrefix(back, "/") {
		return
	}
	http.Redirect(w, r, back, http.StatusFound)
}

func hostRead(w http.ResponseWriter, r *http.Request) {
	target, _ := url.Parse(r.FormValue("continue"))
	host := target.Host
	_ = host
	http.Redirect(w, r, target.String(), http.StatusFound)
}
`
	result := runSecurityRule(t, "open-redirect", map[string]string{"sample.go": input})
	want := []string{
		"r.FormValue(\"next\")",
		"target+\"?from=login\"",
		"target.String()",
		"r.PathValue(\"to\")",
		"back",
		"target.String()",
	}
	if len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("open-redirect diagnostics = %#v", result.Files[0].Diagnostics)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.MessageKey != "open-redirect" ||
			input[diagnostic.Range.Start:diagnostic.Range.End] != want[index] {
			t.Fatalf(
				"open-redirect diagnostic %d = %q",
				index,
				input[diagnostic.Range.Start:diagnostic.Range.End],
			)
		}
	}
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"the redirect target comes from the request without a check that it stays on this site" ||
			diagnostic.Help !=
				"redirect only to relative paths, or parse the URL and compare its host with an allow list" {
			t.Fatalf("open-redirect diagnostic = %#v", diagnostic)
		}
	}
}

func TestOpenRedirectIgnoresCheckedAndConstantTargets(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"open-redirect",
		map[string]string{
			"sample.go": `package sample

import (
	"net/http"
	"net/url"
	"strings"
)

var allowed = map[string]bool{"example.com": true}

func constant(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/login", http.StatusFound)
}

func relative(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		next = "/"
	}
	http.Redirect(w, r, next, http.StatusFound)
}

func hosted(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	target, err := url.Parse(next)
	if err != nil || !allowed[target.Hostname()] {
		next = "/"
	}
	http.Redirect(w, r, next, http.StatusFound)
}

func absolute(w http.ResponseWriter, r *http.Request) {
	target, err := url.Parse(r.FormValue("next"))
	if err != nil || target.IsAbs() {
		return
	}
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func sameOrigin(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	if !strings.HasPrefix(next, "https://example.com/") {
		next = "https://example.com/"
	}
	http.Redirect(w, r, next, http.StatusFound)
}

func exact(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	if !strings.EqualFold(next, "/account") {
		return
	}
	http.Redirect(w, r, next, http.StatusFound)
}
`,
			"sample_test.go": "package sample\n\nimport \"net/http\"\n\nfunc redirectTest(w http.ResponseWriter, r *http.Request) {\n\thttp.Redirect(w, r, r.FormValue(\"next\"), http.StatusFound)\n}\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"open-redirect near misses in %s = %#v",
				file.Path,
				file.Diagnostics,
			)
		}
	}
}

func TestOpenRedirectMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("open-redirect")
	if !found ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeFuncDecl}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategorySafety, rules.CategorySuspicious},
		) ||
		len(metadata.KnownLimitations) != 4 {
		t.Fatalf("open-redirect metadata = %#v, found = %v", metadata, found)
	}
	typed, ok := rules.NewOpenRedirectRule().(rules.TypesRule)
	if !ok {
		t.Fatal("open-redirect is not a types rule")
	}
	if _, err := typed.RunTypes(nil, nil); err == nil {
		t.Fatal("open-redirect accepted a missing context")
	}
}
