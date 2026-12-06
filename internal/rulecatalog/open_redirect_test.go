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

func requestPath(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, r.URL.Path, http.StatusMovedPermanently)
}

func prefixed(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	http.Redirect(w, r, "/orders/"+id, http.StatusFound)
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

func hostCheckedPath(w http.ResponseWriter, r *http.Request) {
	target, err := url.Parse(r.FormValue("next"))
	if err != nil || target.Host != "" {
		return
	}
	http.Redirect(w, r, target.Path, http.StatusFound)
}

func dynamicCase(w http.ResponseWriter, r *http.Request, home string) {
	next := r.FormValue("next")
	switch next {
	case home, "/account":
		http.Redirect(w, r, next, http.StatusFound)
	}
}

func schemeOnly(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "https://"+r.FormValue("host"), http.StatusFound)
	http.Redirect(w, r, "https://"+r.URL.Path, http.StatusFound)
}

func opaque(w http.ResponseWriter, r *http.Request) {
	target, err := url.Parse(r.FormValue("next"))
	if err != nil || target.Host != "" {
		target = &url.URL{Path: "/"}
	}
	http.Redirect(w, r, target.RequestURI(), http.StatusFound)
}

func hostOnly(w http.ResponseWriter, r *http.Request) {
	target, err := url.Parse(r.FormValue("next"))
	if err != nil || target.Hostname() != "" {
		return
	}
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func hostThenInput(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "https://"+r.Host+r.FormValue("next"), http.StatusFound)
}

func emptyFallback(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	if next == "" {
		next = "/"
	}
	http.Redirect(w, r, next, http.StatusFound)
}

func emptyGuard(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	if next != "" {
		http.Redirect(w, r, next, http.StatusFound)
	}
}

func emptyCase(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	switch next {
	case "":
		next = "/"
	}
	http.Redirect(w, r, next, http.StatusFound)
}

func emptyFold(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	if strings.EqualFold(next, "") {
		return
	}
	http.Redirect(w, r, next, http.StatusFound)
}

func exactHost(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	target, err := url.Parse(next)
	if err != nil || !strings.EqualFold(target.Hostname(), "example.com") {
		return
	}
	http.Redirect(w, r, next, http.StatusFound)
}

func emptyOrExact(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	target, err := url.Parse(next)
	if err != nil || target.Host != "" && target.Host != "example.com" {
		return
	}
	http.Redirect(w, r, target.RequestURI(), http.StatusFound)
	http.Redirect(w, r, target.String(), http.StatusFound)
	http.Redirect(w, r, next, http.StatusFound)
}

func copiedHost(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	target, err := url.Parse(next)
	if err != nil {
		return
	}
	host := target.Hostname()
	if host != "" && host != "example.com" {
		return
	}
	http.Redirect(w, r, target.RequestURI(), http.StatusFound)
	http.Redirect(w, r, target.String(), http.StatusFound)
	http.Redirect(w, r, next, http.StatusFound)
}

func copiedHostRaw(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	if target, err := url.Parse(next); err == nil {
		host := target.Hostname()
		if host != "example.com" {
			return
		}
	}
	http.Redirect(w, r, next, http.StatusFound)
}

func urlHost(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "https://"+r.URL.Host+r.URL.RequestURI(), http.StatusMovedPermanently)
	http.Redirect(w, r, "https://"+r.URL.Host+"/", http.StatusMovedPermanently)
}

func prefixNoSlash(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	if !strings.HasPrefix(next, "https://example.com") {
		next = "/"
	}
	http.Redirect(w, r, next, http.StatusFound)
}

var allowed = map[string]bool{"example.com": true}
`
	result := runSecurityRule(t, "open-redirect", map[string]string{"sample.go": input})
	want := []string{
		"r.FormValue(\"next\")",
		"target+\"?from=login\"",
		"target.String()",
		"r.PathValue(\"to\")",
		"back",
		"target.String()",
		"r.URL.Path",
		"\"/orders/\"+id",
		"next",
		"next",
		"target.String()",
		"target.Path",
		"next",
		"\"https://\"+r.FormValue(\"host\")",
		"\"https://\"+r.URL.Path",
		"target.RequestURI()",
		"target.String()",
		"\"https://\"+r.Host+r.FormValue(\"next\")",
		"next",
		"next",
		"next",
		"next",
		"next",
		"target.RequestURI()",
		"target.String()",
		"next",
		"target.RequestURI()",
		"target.String()",
		"next",
		"next",
		"\"https://\"+r.URL.Host+r.URL.RequestURI()",
		"\"https://\"+r.URL.Host+\"/\"",
		"next",
	}
	if len(result.Files[0].Diagnostics) != len(want) {
		for _, diagnostic := range result.Files[0].Diagnostics {
			t.Logf("%q", input[diagnostic.Range.Start:diagnostic.Range.End])
		}
		t.Fatalf(
			"open-redirect diagnostics = %d, want %d",
			len(result.Files[0].Diagnostics),
			len(want),
		)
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
				"compare the target with an exact allow list, or parse it, check its host, and redirect to the parsed URL's String()" {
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
	"slices"
	"strings"
)

var allowed = map[string]bool{"/account": true}

func constant(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/login", http.StatusFound)
}

func listed(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	if next == "/account" || "/orders" == next {
		http.Redirect(w, r, next, http.StatusFound)
	}
}

func mapped(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	if !allowed[next] {
		return
	}
	http.Redirect(w, r, next, http.StatusFound)
}

func switched(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	switch next {
	case "/account", "/orders":
		http.Redirect(w, r, next, http.StatusFound)
	default:
		http.Redirect(w, r, "/", http.StatusFound)
	}
}

func parsedHost(w http.ResponseWriter, r *http.Request) {
	target, err := url.Parse(r.FormValue("next"))
	if err != nil || target.Host != "" || target.Scheme != "" {
		target = &url.URL{Path: "/"}
	}
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func parsedHostname(w http.ResponseWriter, r *http.Request) {
	target, err := url.Parse(r.FormValue("next"))
	if err != nil || target.Hostname() != "example.com" {
		return
	}
	http.Redirect(w, r, target.RequestURI(), http.StatusFound)
}

var allowedTargets = []string{"/account", "/orders"}

func contained(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	if !slices.Contains(allowedTargets, next) {
		next = "/"
	}
	http.Redirect(w, r, next, http.StatusFound)
}

func ranged(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	for _, target := range allowedTargets {
		if next == target {
			http.Redirect(w, r, next, http.StatusFound)
		}
	}
}

func sameOrigin(w http.ResponseWriter, r *http.Request) {
	next := r.FormValue("next")
	if !strings.HasPrefix(next, "https://example.com/") {
		next = "https://example.com/"
	}
	http.Redirect(w, r, next, http.StatusFound)
}

func copiedHostChecked(w http.ResponseWriter, r *http.Request) {
	target, err := url.Parse(r.FormValue("next"))
	if err != nil {
		return
	}
	host := target.Hostname()
	if !strings.EqualFold(host, "example.com") || target.Scheme != "https" {
		return
	}
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func strictReject(w http.ResponseWriter, r *http.Request) {
	target, err := url.Parse(r.FormValue("next"))
	if err != nil || target.Host == "" || target.Host != "example.com" {
		return
	}
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func upgradedPaths(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "https://"+r.Host+"/login?next="+r.FormValue("next"), http.StatusFound)
	http.Redirect(w, r, "https://"+r.Host+r.URL.EscapedPath(), http.StatusFound)
	http.Redirect(w, r, "https://"+r.Host+r.RequestURI, http.StatusFound)
	http.Redirect(w, r, "https://"+r.Host+r.URL.Path, http.StatusFound)
	http.Redirect(w, r, "https://"+r.Host, http.StatusFound)
}

func upgrade(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusMovedPermanently)
	target := "http://" + r.Host + r.URL.Path
	http.Redirect(w, r, target, http.StatusMovedPermanently)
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
		len(metadata.KnownLimitations) != 6 {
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
