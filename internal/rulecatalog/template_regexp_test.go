package rulecatalog_test

import (
	"go/ast"
	"go/types"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestUnsafeTemplateConversionReportsNonConstantValues(t *testing.T) {
	t.Parallel()

	input := `package sample

import trusted "html/template"

type profile struct{ Bio, Link, Style string }

func render(p profile, handler string) map[string]any {
	return map[string]any{
		"bio":     trusted.HTML(p.Bio),
		"link":    trusted.URL(p.Link),
		"style":   trusted.CSS(p.Style),
		"handler": trusted.JS("run(" + handler + ")"),
	}
}
`
	result := runSecurityRule(
		t,
		"unsafe-template-conversion",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"unsafe-template-conversion",
		"unsafe-template-conversion",
		[]string{
			"trusted.HTML(p.Bio)",
			"trusted.URL(p.Link)",
			"trusted.CSS(p.Style)",
			"trusted.JS(\"run(\" + handler + \")\")",
		},
	)
	for index, kind := range []string{"HTML", "URL", "CSS", "JS"} {
		diagnostic := result.Files[0].Diagnostics[index]
		if diagnostic.Message !=
			"converting a non-constant value to template." +
				kind +
				" switches off html/template's escaping for it" ||
			diagnostic.Help !=
				"pass the plain string so the template escapes it, or build the fragment only from constants and escaped values" {
			t.Fatalf(
				"unsafe-template-conversion diagnostic %d = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestUnsafeTemplateConversionIgnoresConstantsAndOtherTypes(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"unsafe-template-conversion",
		map[string]string{
			"sample.go": `package sample

import (
	"html/template"
	text "text/template"
)

const banner = "<b>Welcome</b>"

type HTML string

func render(value string, fragment template.HTML) []any {
	return []any{
		template.HTML(banner),
		template.HTML("<br>"),
		HTML(value),
		text.HTMLEscapeString(value),
		template.HTMLEscapeString(value),
		template.HTML(fragment),
	}
}
`,
			"sample_test.go": "package sample\n\nimport \"html/template\"\n\nfunc fixture(value string) template.HTML { return template.HTML(value) }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("unsafe-template-conversion near misses = %#v", file.Diagnostics)
		}
	}
}

func TestRequestTemplateConversionReportsRequestValues(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"html/template"
	"net/http"
	"strings"
)

func render(w http.ResponseWriter, r *http.Request) map[string]any {
	name := strings.TrimSpace(r.FormValue("name"))
	return map[string]any{
		"bio":  template.HTML(r.FormValue("bio")),
		"name": template.HTML(fmt.Sprintf("<b>%s</b>", name)),
		"next": template.URL(r.URL.Query().Get("next")),
		"raw":  template.HTML(template.HTML(r.FormValue("raw"))),
	}
}
`
	result := runSecurityRule(
		t,
		"request-template-conversion",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"request-template-conversion",
		"request-template-conversion",
		[]string{
			"template.HTML(r.FormValue(\"bio\"))",
			"template.HTML(fmt.Sprintf(\"<b>%s</b>\", name))",
			"template.URL(r.URL.Query().Get(\"next\"))",
			"template.HTML(r.FormValue(\"raw\"))",
		},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"converting request input to template.HTML switches off html/template's escaping for it" {
		t.Fatalf(
			"request-template-conversion diagnostic = %#v",
			result.Files[0].Diagnostics[0],
		)
	}
}

func TestRequestTemplateConversionIgnoresEscapedAndStoredValues(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"request-template-conversion",
		map[string]string{
			"sample.go": `package sample

import (
	"fmt"
	"html"
	"html/template"
	"net/http"
	"net/url"
)

type sanitizer struct{}

func (sanitizer) Sanitize(value string) string { return value }

type profile struct{ Bio string }

func render(w http.ResponseWriter, r *http.Request, policy sanitizer, p profile, fragment template.HTML) []any {
	return []any{
		template.HTML(template.HTMLEscapeString(r.FormValue("bio"))),
		template.HTML(policy.Sanitize(r.FormValue("bio"))),
		template.HTML(fmt.Sprintf("<b>%s</b>", template.HTMLEscapeString(r.FormValue("name")))),
		template.HTML(p.Bio),
		template.HTML(fragment),
		template.HTML("<br>"),
		template.HTML("<a href=\"/s?q=" + url.QueryEscape(r.FormValue("q")) + "\">"),
		template.URL("/files/" + url.PathEscape(r.FormValue("f"))),
		template.URL("/s?" + r.URL.Query().Encode()),
		template.HTML(html.EscapeString(r.FormValue("name"))),
	}
}

func static(value string) template.HTML { return template.HTML(value) }
`,
			"sample_test.go": "package sample\n\nimport (\n\t\"html/template\"\n\t\"net/http\"\n)\n\nfunc fixture(r *http.Request) template.HTML { return template.HTML(r.FormValue(\"x\")) }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("request-template-conversion near misses = %#v", file.Diagnostics)
		}
	}
}

func TestTextTemplateResponseReportsResponseWriters(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/http"
	"text/template"
)

var page = template.Must(template.New("page").Parse("<p>{{.}}</p>"))

func serve(w http.ResponseWriter, r *http.Request) {
	_ = page.Execute(w, r.FormValue("name"))
	_ = page.ExecuteTemplate(w, "page", nil)
}

func htmlType(w http.ResponseWriter, other http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	other.Header().Set("Content-Type", "text/plain")
	_ = page.Execute(w, nil)
}

func setLater(w http.ResponseWriter, kind string) {
	w.Header().Set("Content-Type", kind)
	w.Header().Set("X-Frame-Options", "DENY")
	_ = page.Execute(w, nil)
	w.Header().Set("Content-Type", "text/plain")
}

func svg(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "image/svg+xml")
	_ = page.Execute(w, nil)
}

func empty(w http.ResponseWriter) {
	w.Header()["Content-Type"] = []string{""}
	_ = page.Execute(w, nil)
}

func overridden(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain")
	w.Header().Set("Content-Type", "text/xml")
	_ = page.Execute(w, nil)
}

func afterWrite(w http.ResponseWriter) {
	w.WriteHeader(http.StatusOK)
	w.Header().Set("Content-Type", "text/plain")
	_ = page.Execute(w, nil)
}

func cleared(w http.ResponseWriter, h http.Header) {
	w.Header()["Content-Type"] = nil
	h.Set("Content-Type", "text/plain")
	_ = page.Execute(w, nil)
}
`
	result := runSecurityRule(
		t,
		"text-template-response",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"text-template-response",
		"text-template-response",
		[]string{
			"page.Execute(w, r.FormValue(\"name\"))",
			"page.ExecuteTemplate(w, \"page\", nil)",
			"page.Execute(w, nil)",
			"page.Execute(w, nil)",
			"page.Execute(w, nil)",
			"page.Execute(w, nil)",
			"page.Execute(w, nil)",
			"page.Execute(w, nil)",
			"page.Execute(w, nil)",
		},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"text/template output is written to an HTTP response without any escaping" ||
			diagnostic.Help !=
				"render HTML with html/template, which escapes each value for its context" {
			t.Fatalf("text-template-response diagnostic = %#v", diagnostic)
		}
	}
}

func TestTextTemplateResponseIgnoresOtherWriters(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"text-template-response",
		map[string]string{
			"sample.go": `package sample

import (
	"bytes"
	html "html/template"
	"io"
	"net/http"
	"text/template"
)

var (
	page   = template.Must(template.New("page").Parse("{{.}}"))
	secure = html.Must(html.New("page").Parse("{{.}}"))
)

func serve(w http.ResponseWriter, out io.Writer) {
	var buffer bytes.Buffer
	_ = page.Execute(&buffer, nil)
	_ = page.Execute(out, nil)
	_ = secure.Execute(w, nil)
}

func plain(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_ = page.Execute(w, nil)
}

func script(w http.ResponseWriter) {
	w.Header().Add("content-type", "application/x-sh")
	_ = page.ExecuteTemplate(w, "install", nil)
}

func aliased(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	_ = page.Execute(w, nil)
}

func indexed(w http.ResponseWriter) {
	w.Header()["Content-Type"] = []string{"text/csv"}
	_ = page.Execute(w, nil)
}
`,
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("text-template-response near misses = %#v", file.Diagnostics)
		}
	}
}

func TestDynamicRegexpReportsRequestPatterns(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/http"
	"regexp"
)

func search(w http.ResponseWriter, r *http.Request) {
	pattern, err := regexp.Compile(r.URL.Query().Get("q"))
	_, _ = pattern, err
	_, _ = regexp.CompilePOSIX("^" + r.FormValue("p"))
	_ = regexp.MustCompile(r.Header.Get("X-Filter"))
	_ = regexp.MustCompilePOSIX(r.PathValue("f"))
}
`
	result := runSecurityRule(t, "dynamic-regexp", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"dynamic-regexp",
		"request-pattern",
		[]string{
			"regexp.Compile(r.URL.Query().Get(\"q\"))",
			"regexp.CompilePOSIX(\"^\" + r.FormValue(\"p\"))",
			"regexp.MustCompile(r.Header.Get(\"X-Filter\"))",
			"regexp.MustCompilePOSIX(r.PathValue(\"f\"))",
		},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"the regular expression is taken from the request, so the client chooses what is compiled and matched" ||
			diagnostic.Help !=
				"quote the request text with regexp.QuoteMeta to match it literally" {
			t.Fatalf("dynamic-regexp diagnostic = %#v", diagnostic)
		}
	}
}

func TestDynamicRegexpIgnoresConstantConfiguredAndQuotedPatterns(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"dynamic-regexp",
		map[string]string{
			"sample.go": `package sample

import (
	"net/http"
	"regexp"
	"strings"
)

const word = "[a-z]+"

type settings struct{ Filter string }

var keywords []string

var configured = regexp.MustCompile(loadPattern())

func loadPattern() string { return word }

func init() {
	_ = regexp.MustCompile(` +
				"`\\b(`" +
				` + strings.Join(keywords, "|") + ` +
				"`)\\b`" +
				`)
}

func fromSettings(s settings) *regexp.Regexp {
	return regexp.MustCompile(s.Filter)
}

func search(r *http.Request, s string) {
	_ = regexp.MustCompile("^" + word + "$")
	_ = regexp.MustCompile("(?i)" + regexp.QuoteMeta(s) + "$")
	_, _ = regexp.Compile("^" + regexp.QuoteMeta(r.FormValue("q")) + "$")
	_, _ = regexp.Compile(s)
	_ = regexp.QuoteMeta(r.FormValue("q"))
}
`,
			"sample_test.go": "package sample\n\nimport (\n\t\"net/http\"\n\t\"regexp\"\n)\n\nfunc compile(r *http.Request) *regexp.Regexp { return regexp.MustCompile(r.FormValue(\"q\")) }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("dynamic-regexp near misses = %#v", file.Diagnostics)
		}
	}
}

func TestTemplateAndRegexpRuleMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			id string
			interests []rules.NodeKind
			limitations int
		}{
			{"unsafe-template-conversion", []rules.NodeKind{rules.NodeCallExpr}, 4},
			{"request-template-conversion", []rules.NodeKind{rules.NodeFuncDecl}, 6},
			{"text-template-response", []rules.NodeKind{rules.NodeFuncDecl}, 5},
			{"dynamic-regexp", []rules.NodeKind{rules.NodeFuncDecl}, 5},
		} {
		metadata, found := registry.Metadata(test.id)
		preset := rules.PresetSuspicious
		if test.id == "unsafe-template-conversion" {
			preset = rules.PresetRestriction
		}
		if !found ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{preset}) ||
			!reflect.DeepEqual(metadata.NodeInterests, test.interests) ||
			len(metadata.KnownLimitations) != test.limitations {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
	for _, rule := range
		[]rules.Rule{
			rules.NewUnsafeTemplateConversionRule(),
			rules.NewRequestTemplateConversionRule(),
			rules.NewTextTemplateResponseRule(),
			rules.NewDynamicRegexpRule(),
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

func TestTemplateConversionRulesRejectOtherNodes(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			rule rules.Rule
			node ast.Node
		}{
			{rules.NewUnsafeTemplateConversionRule(), &ast.FuncDecl{}},
			{rules.NewRequestTemplateConversionRule(), &ast.CallExpr{}},
		} {
		typed := test.rule.(rules.TypesRule)
		context := rules.NewTypesContext(
			nil,
			nil,
			nil,
			"",
			nil,
			&types.Info{},
			false,
			rules.OptionSet{},
			nil,
		)
		if _, err := typed.RunTypes(context, test.node); err == nil {
			t.Fatalf("%s accepted a %T", test.rule.Metadata().ID, test.node)
		}
	}
}
