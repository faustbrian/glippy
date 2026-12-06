package rulecatalog_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func proxyDiagnosticTexts(input string, result []rules.Diagnostic) []string {
	texts := make([]string, 0, len(result))
	for _, diagnostic := range result {
		texts = append(texts, input[diagnostic.Range.Start:diagnostic.Range.End])
	}
	return texts
}

func TestForwardedForTrustedReportsClientChosenAddresses(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

var allowed = map[string]bool{"10.0.0.1": true}

var office = netip.MustParsePrefix("10.0.0.0/8")

var admins = []string{"10.0.0.2"}

var hits = map[string]int{}

func guard(w http.ResponseWriter, r *http.Request) {
	ip := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0])
	if !allowed[ip] {
		return
	}
	if r.Header.Get("x-forwarded-for") == "127.0.0.1" {
		return
	}
	address, err := netip.ParseAddr(r.Header.Values("X-Forwarded-For")[0])
	if err != nil || !office.Contains(address) {
		return
	}
	if !slices.Contains(admins, r.Header["Forwarded"][0]) {
		return
	}
	hits[net.ParseIP(r.Header.Get("X-Forwarded-For")).String()]++
	switch r.Header.Get("X-Forwarded-For") {
	case "10.0.0.3":
	}
	if trustedHost := admins[0]; r.Header.Get("Forwarded") != trustedHost {
		return
	}
	switch forwardedFor := r.Header.Get("X-Forwarded-For"); forwardedFor {
	case "unknown", "10.0.0.0/8":
	}
	s := store{limits: map[string]int{}}
	s.limits[r.Header.Get("Forwarded")]++
	chain := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(chain) - 1; i >= 0; i-- {
		if allowed[chain[i]] {
			return
		}
	}
	raw := r.Header.Get("X-Forwarded-For")
	if allowed[raw[strings.LastIndexByte(raw, ',')+1:]] {
		return
	}
	if "10.0.0.9" == r.Header.Get("Forwarded") {
		return
	}
	shared := hits
	shared[r.Header.Get("Forwarded")]++
}

type store struct{ limits map[string]int }
`
	result := runSecurityRule(t, "forwarded-for-trusted", map[string]string{"sample.go": input})
	want := []string{
		"ip",
		"r.Header.Get(\"x-forwarded-for\")",
		"address",
		"r.Header[\"Forwarded\"][0]",
		"net.ParseIP(r.Header.Get(\"X-Forwarded-For\")).String()",
		"r.Header.Get(\"X-Forwarded-For\")",
		"r.Header.Get(\"Forwarded\")",
		"forwardedFor",
		"r.Header.Get(\"Forwarded\")",
		"chain[i]",
		"raw[strings.LastIndexByte(raw, ',')+1:]",
		"r.Header.Get(\"Forwarded\")",
		"r.Header.Get(\"Forwarded\")",
	}
	if got := proxyDiagnosticTexts(input, result.Files[0].Diagnostics);
		!reflect.DeepEqual(got, want) {
		t.Fatalf("forwarded-for-trusted diagnostics = %q, want %q", got, want)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Message !=
		"this address comes from the client-supplied part of X-Forwarded-For, so the client can choose it" ||
		diagnostic.Help !=
			"use the entry your own proxy appended, counted from the right, or RemoteAddr behind a proxy that overwrites the header" {
		t.Fatalf("forwarded-for-trusted diagnostic = %#v", diagnostic)
	}
}

func TestForwardedForTrustedIgnoresProxyEntriesAndOtherInput(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"forwarded-for-trusted",
		map[string]string{
			"sample.go": `package sample

import (
	"log"
	"net/http"
	"net/netip"
	"strings"
)

var allowed = map[string]bool{"10.0.0.1": true}

func guard(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	if !allowed[strings.TrimSpace(parts[len(parts)-1])] {
		return
	}
	log.Printf("client %s", r.Header.Get("X-Forwarded-For"))
	if r.Header.Get("X-Real-IP") == "127.0.0.1" || r.FormValue("ip") == "x" || r.RemoteAddr == "y" {
		return
	}
	if allowed[r.URL.Query().Get("ip")] || r.URL.EscapedPath() != r.URL.Path {
		return
	}
	headers := r.Header
	_ = headers
	if r.Header == nil || r.Header.Get("X-Forwarded-For") == "" {
		return
	}
	for key, values := range r.Header {
		if key == "Cookie" || len(values) == 0 {
			return
		}
		allowed[values[0]] = true
	}
}

func helper(header http.Header) bool {
	return header.Get("X-Forwarded-For") == "127.0.0.1"
}

type holder struct{ request *http.Request }

func placeholders(r *http.Request, h holder) {
	values := r.Header.Values("X-Forwarded-For")
	if values == nil {
		return
	}
	log.Printf("forwarded %v", values)
	address, _ := netip.ParseAddr(r.Header.Get("X-Forwarded-For"))
	if address == (netip.Addr{}) || address != (netip.Addr{}) {
		return
	}
	for _, element := range strings.Split(r.Header.Get("Forwarded"), ";") {
		key, value, _ := strings.Cut(element, "=")
		switch strings.ToLower(key) {
		case "for", "proto":
		}
		if value == "unknown" || value == "-" || value == "_hidden" {
			continue
		}
	}
	seen := map[string]bool{}
	counts := make(map[string]int)
	var order map[string]int
	seen[r.Header.Get("X-Forwarded-For")] = true
	counts[r.Header.Get("X-Forwarded-For")]++
	_ = order[r.Header.Get("X-Forwarded-For")]
	if strings.Count(r.Header.Get("X-Forwarded-For"), ",") == 3 {
		return
	}
	if h.request.Header.Get("X-Forwarded-For") == "127.0.0.1" {
		return
	}
}
`,
			"sample_test.go": "package sample\n\nimport \"net/http\"\n\nfunc guardTest(r *http.Request) bool { return r.Header.Get(\"X-Forwarded-For\") == \"x\" }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"forwarded-for-trusted near misses in %s = %#v",
				file.Path,
				file.Diagnostics,
			)
		}
	}
}

func TestClientIPHeaderReportsEveryRead(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

func client(r *http.Request, response *http.Response, key string) []string {
	return []string{
		r.Header.Get("X-Real-IP"),
		r.Header.Get("cf-connecting-ip"),
		r.Header["X-Forwarded-For"][0],
		r.Header.Values("X-Forwarded-Host")[0],
		r.Header.Get("User-Agent"),
		r.Header.Get(key),
		response.Header.Get("X-Real-IP"),
	}
}
`
	result := runSecurityRule(
		t,
		"client-ip-header",
		map[string]string{
			"sample.go": input,
			"sample_test.go": "package sample\n\nimport \"net/http\"\n\nfunc clientTest(r *http.Request) string { return r.Header.Get(\"X-Real-IP\") }\n",
		},
	)
	var diagnostics []rules.Diagnostic
	for _, file := range result.Files {
		diagnostics = append(diagnostics, file.Diagnostics...)
	}
	want := []string{
		"r.Header.Get(\"X-Real-IP\")",
		"r.Header.Get(\"cf-connecting-ip\")",
		"r.Header[\"X-Forwarded-For\"]",
		"r.Header.Values(\"X-Forwarded-Host\")",
	}
	if got := proxyDiagnosticTexts(input, diagnostics); !reflect.DeepEqual(got, want) {
		t.Fatalf("client-ip-header diagnostics = %q, want %q", got, want)
	}
	if diagnostics[1].Message !=
		"Cf-Connecting-Ip is set by the client unless a trusted proxy overwrites it" ||
		diagnostics[1].Help !=
			"read client addresses in one helper that trusts only your proxy, and suppress there with the reason" {
		t.Fatalf("client-ip-header diagnostic = %#v", diagnostics[1])
	}
}

func TestHostHeaderURLReportsLinksBuiltFromHost(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"net/http"
)

func links(w http.ResponseWriter, r *http.Request, token, scheme string) []string {
	http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusMovedPermanently)
	handler := http.RedirectHandler(fmt.Sprintf("https://%s/", r.Host), http.StatusFound)
	_ = handler
	return []string{
		"https://" + r.Host + "/reset?token=" + token,
		fmt.Sprintf("https://%s/confirm/%s", r.Host, token),
		fmt.Sprintf("%s://%s/hook", scheme, r.Header.Get("X-Forwarded-Host")),
		"http://" + r.Header.Get("x-forwarded-host"),
		"https://example.com/" + r.Host,
		"https://" + token,
		fmt.Sprintf("https://%s", token),
		fmt.Sprintf("mailto:%s", r.Host),
		fmt.Sprint(r.Host),
	}
}

func remote(response *http.Response) string { return "https://" + response.Request.Host }
`
	result := runSecurityRule(
		t,
		"host-header-url",
		map[string]string{
			"sample.go": input,
			"sample_test.go": "package sample\n\nimport \"net/http\"\n\nfunc linkTest(r *http.Request) string { return \"https://\" + r.Host }\n",
		},
	)
	var diagnostics []rules.Diagnostic
	for _, file := range result.Files {
		diagnostics = append(diagnostics, file.Diagnostics...)
	}
	want := []string{
		"\"https://\" + r.Host + \"/reset?token=\" + token",
		"fmt.Sprintf(\"https://%s/confirm/%s\", r.Host, token)",
		"fmt.Sprintf(\"%s://%s/hook\", scheme, r.Header.Get(\"X-Forwarded-Host\"))",
		"\"http://\" + r.Header.Get(\"x-forwarded-host\")",
	}
	if got := proxyDiagnosticTexts(input, diagnostics); !reflect.DeepEqual(got, want) {
		t.Fatalf("host-header-url diagnostics = %q, want %q", got, want)
	}
	if diagnostics[0].Message !=
		"this absolute URL takes its host from the request's Host header, which the sender chooses" ||
		diagnostics[0].Help != "build the URL from a configured base URL" {
		t.Fatalf("host-header-url diagnostic = %#v", diagnostics[0])
	}
}

func TestProxyHeaderRuleMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			id string
			preset rules.Preset
			interests []rules.NodeKind
			limitations int
		}{
			{
				"forwarded-for-trusted",
				rules.PresetRestriction,
				[]rules.NodeKind{rules.NodeFuncDecl},
				6,
			},
			{
				"client-ip-header",
				rules.PresetRestriction,
				[]rules.NodeKind{rules.NodeCallExpr, rules.NodeIndexExpr},
				4,
			},
			{
				"host-header-url",
				rules.PresetRestriction,
				[]rules.NodeKind{rules.NodeFuncDecl},
				4,
			},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{test.preset}) ||
			!reflect.DeepEqual(metadata.NodeInterests, test.interests) ||
			len(metadata.KnownLimitations) != test.limitations {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
	for _, rule := range
		[]rules.Rule{
			rules.NewForwardedForTrustedRule(),
			rules.NewClientIPHeaderRule(),
			rules.NewHostHeaderURLRule(),
		} {
		typed, ok := rule.(rules.TypesRule)
		if !ok {
			t.Fatalf("%s is not a types rule", rule.Metadata().ID)
		}
		if _, err := typed.RunTypes(nil, nil); err == nil {
			t.Fatalf("%s accepted a missing context", rule.Metadata().ID)
		}
	}
}
