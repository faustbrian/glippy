package rulecatalog_test

import (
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

func render(value string) []any {
	return []any{
		template.HTML(banner),
		template.HTML("<br>"),
		HTML(value),
		text.HTMLEscapeString(value),
		template.HTMLEscapeString(value),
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
`,
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("text-template-response near misses = %#v", file.Diagnostics)
		}
	}
}

func TestDynamicRegexpReportsRuntimeAndRequestPatterns(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/http"
	"regexp"
)

type settings struct{ Filter string }

func configured(s settings) *regexp.Regexp {
	return regexp.MustCompile(s.Filter)
}

func posix(prefix string) *regexp.Regexp {
	return regexp.MustCompilePOSIX("^" + prefix)
}

func search(w http.ResponseWriter, r *http.Request) {
	pattern, err := regexp.Compile(r.URL.Query().Get("q"))
	_, _ = pattern, err
}
`
	result := runSecurityRule(t, "dynamic-regexp", map[string]string{"sample.go": input})
	want := []struct {
		key, text, message, help string
	}{
		{
			"dynamic-must-compile",
			"regexp.MustCompile(s.Filter)",
			"regexp.MustCompile panics if the runtime pattern does not parse",
			"use regexp.Compile and handle the error",
		},
		{
			"dynamic-must-compile",
			"regexp.MustCompilePOSIX(\"^\" + prefix)",
			"regexp.MustCompilePOSIX panics if the runtime pattern does not parse",
			"use regexp.Compile and handle the error",
		},
		{
			"request-pattern",
			"regexp.Compile(r.URL.Query().Get(\"q\"))",
			"the regular expression is taken from the request, so the client chooses what is compiled and matched",
			"quote the request text with regexp.QuoteMeta to match it literally",
		},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("dynamic-regexp diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		if diagnostic.MessageKey != want[index].key ||
			input[diagnostic.Range.Start:diagnostic.Range.End] != want[index].text ||
			diagnostic.Message != want[index].message ||
			diagnostic.Help != want[index].help {
			t.Fatalf("dynamic-regexp diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestDynamicRegexpIgnoresConstantAndQuotedPatterns(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"dynamic-regexp",
		map[string]string{
			"sample.go": `package sample

import (
	"net/http"
	"regexp"
)

const word = "[a-z]+"

var configured = regexp.MustCompile(loadPattern())

func loadPattern() string { return word }

func search(r *http.Request, s string) {
	_ = regexp.MustCompile("^" + word + "$")
	_ = regexp.MustCompile("(?i)" + regexp.QuoteMeta(s) + "$")
	_, _ = regexp.Compile("^" + regexp.QuoteMeta(r.FormValue("q")) + "$")
	_, _ = regexp.Compile(s)
}
`,
			"sample_test.go": "package sample\n\nimport \"regexp\"\n\nfunc compile(s string) *regexp.Regexp { return regexp.MustCompile(s) }\n",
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
			{"unsafe-template-conversion", []rules.NodeKind{rules.NodeCallExpr}, 3},
			{"text-template-response", []rules.NodeKind{rules.NodeCallExpr}, 4},
			{"dynamic-regexp", []rules.NodeKind{rules.NodeFuncDecl}, 5},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetSuspicious},
			) ||
			!reflect.DeepEqual(metadata.NodeInterests, test.interests) ||
			len(metadata.KnownLimitations) != test.limitations {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
	for _, rule := range
		[]rules.Rule{
			rules.NewUnsafeTemplateConversionRule(),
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
