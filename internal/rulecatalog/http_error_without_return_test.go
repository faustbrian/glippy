package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestHTTPErrorWithoutReturnReportsContinuedWrites(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"encoding/json"
	"fmt"
	"net/http"
)

func decode(r *http.Request) (string, error) { return "", nil }

func handler(w http.ResponseWriter, r *http.Request) {
	value, err := decode(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
	}
	_ = json.NewEncoder(w).Encode(value)
}

func sequential(w http.ResponseWriter, r *http.Request) {
	http.Error(w, "gone", http.StatusGone)
	fmt.Fprintln(w, "done")
}

func nested(writer http.ResponseWriter, r *http.Request, mode int) {
	switch mode {
	case 1:
		if r.Method != http.MethodPost {
			http.Error(writer, "method", http.StatusMethodNotAllowed)
		}
	default:
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

var literal = func(w http.ResponseWriter, r *http.Request) {
	{
		http.Error(w, "bad", http.StatusBadRequest)
	}
	_, _ = w.Write([]byte("ok"))
}

func flows(w http.ResponseWriter, fields []string, mode int, done chan struct{}, value any) {
	switch mode {
	case 1:
		http.Error(w, "one", http.StatusBadRequest)
		fallthrough
	case 2:
		w.WriteHeader(http.StatusAccepted)
		return
	}
	for _, field := range fields {
		if field == "" {
			http.Error(w, "missing", http.StatusBadRequest)
			break
		}
	}
	w.Header().Set("X-Fields", "ok")
	if mode == 3 {
		return
	} else if mode == 4 {
		http.Error(w, "four", http.StatusBadRequest)
	}
	select {
	case <-done:
		http.Error(w, "done", http.StatusServiceUnavailable)
	default:
	}
	switch value.(type) {
	case string:
		http.Error(w, "string", http.StatusBadRequest)
	}
	if mode == 5 {
		goto fail
	}
	w.WriteHeader(http.StatusOK)
	return
fail:
	http.Error(w, "fail", http.StatusBadRequest)
	_, _ = w.Write(nil)
}
`
	result := runOnePedanticRule(t, "http-error-without-return", input)
	want := [][2]string{
		{"http.Error(w, err.Error(), http.StatusBadRequest)", "json.NewEncoder(w)"},
		{"http.Error(w, \"gone\", http.StatusGone)", "fmt.Fprintln(w, "},
		{
			"http.Error(writer, \"method\", http.StatusMethodNotAllowed)",
			"writer.WriteHeader",
		},
		{"http.Error(w, \"bad\", http.StatusBadRequest)", "w.Write("},
		{
			"http.Error(w, \"one\", http.StatusBadRequest)",
			"w.WriteHeader(http.StatusAccepted)",
		},
		{"http.Error(w, \"missing\", http.StatusBadRequest)", "w.Header().Set"},
		{
			"http.Error(w, \"four\", http.StatusBadRequest)",
			"(w, \"done\", http.StatusService",
		},
		{"http.Error(w, \"done\", http.StatusServiceUnavailable)", "w, \"string\""},
		{
			"http.Error(w, \"string\", http.StatusBadRequest)",
			"w.WriteHeader(http.StatusOK)",
		},
		{"http.Error(w, \"fail\", http.StatusBadRequest)", "w.Write(nil)"},
	}
	names := []string{"w", "w", "writer", "w", "w", "w", "w", "w", "w", "w"}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("http-error-without-return result = %#v", result)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index][0])
		related := strings.Index(input, want[index][1])
		related += strings.Index(want[index][1], names[index])
		if index == 2 {
			related = strings.Index(input, "writer.WriteHeader")
		}
		if index == 0 {
			related = strings.Index(input, "json.NewEncoder(w)") +
				len("json.NewEncoder(")
		}
		if index == 1 {
			related = strings.Index(input, "fmt.Fprintln(w") + len("fmt.Fprintln(")
		}
		if diagnostic.RuleID != "http-error-without-return" ||
			diagnostic.MessageKey != "http-error-without-return" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index][0]) ||
			diagnostic.Message !=
				"the handler keeps using " +
					names[index] +
					" after http.Error has written the error response" ||
			diagnostic.Help != "return right after http.Error" ||
			len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Message != "writer used again here" ||
			diagnostic.Related[0].Label != "writer used again here" ||
			diagnostic.Label != "error response written here" ||
			diagnostic.Related[0].Range.Start != related ||
			diagnostic.Related[0].Range.End != related + len(names[index]) ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"http-error-without-return diagnostic[%d] (want %d %d) = %#v",
				index,
				start,
				related,
				diagnostic,
			)
		}
	}
}

func TestHTTPErrorWithoutReturnFollowsFieldsFallthroughsBreaksAndClosures(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func embeddedField(w http.ResponseWriter) {
	rec := &statusRecorder{ResponseWriter: w}
	http.Error(rec, "embedded", http.StatusBadRequest)
	_, _ = rec.ResponseWriter.Write([]byte("embedded"))
}

func emptyCaseFallthrough(w http.ResponseWriter, mode int) {
	switch mode {
	case 1:
		http.Error(w, "empty", http.StatusBadRequest)
		fallthrough
	case 2:
	case 3:
		w.WriteHeader(http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusTeapot)
}

func chainedFallthroughUse(w http.ResponseWriter, mode int, count int) {
	switch mode {
	case 1:
		http.Error(w, "chained", http.StatusBadRequest)
		fallthrough
	case 2:
		count++
		fallthrough
	case 3:
		w.WriteHeader(http.StatusAccepted + count)
	}
}

func labeledBreak(w http.ResponseWriter, items []string) {
outer:
	for _, item := range items {
		switch item {
		case "":
			http.Error(w, "labeled", http.StatusBadRequest)
			break outer
		}
	}
	w.WriteHeader(http.StatusCreated)
}

func closureOnce(mux *http.ServeMux) {
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "closure", http.StatusBadRequest)
		w.WriteHeader(http.StatusPartialContent)
	})
}
`
	result := runOnePedanticRule(t, "http-error-without-return", input)
	// Each pair is the http.Error call and the later use; the name of the
	// writer starts the use.
	want := [][2]string{
		{
			"http.Error(rec, \"embedded\", http.StatusBadRequest)",
			"rec.ResponseWriter.Write",
		},
		{
			"http.Error(w, \"empty\", http.StatusBadRequest)",
			"w.WriteHeader(http.StatusTeapot)",
		},
		{
			"http.Error(w, \"chained\", http.StatusBadRequest)",
			"w.WriteHeader(http.StatusAccepted",
		},
		{
			"http.Error(w, \"labeled\", http.StatusBadRequest)",
			"w.WriteHeader(http.StatusCreated)",
		},
		{
			"http.Error(w, \"closure\", http.StatusBadRequest)",
			"w.WriteHeader(http.StatusPartialContent)",
		},
	}
	names := []string{"rec", "w", "w", "w", "w"}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("http-error-without-return result = %#v", result)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index][0])
		related := strings.Index(input, want[index][1])
		if start < 0 ||
			related < 0 ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index][0]) ||
			diagnostic.Message !=
				"the handler keeps using " +
					names[index] +
					" after http.Error has written the error response" ||
			len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Range.Start != related ||
			diagnostic.Related[0].Range.End != related + len(names[index]) {
			t.Fatalf(
				"http-error-without-return diagnostic[%d] (want %d %d) = %#v",
				index,
				start,
				related,
				diagnostic,
			)
		}
	}
}

func TestHTTPErrorWithoutReturnIgnoresReturnedAndUnrelatedShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"log"
	"net/http"
	"os"
)

type recorder struct{ http.ResponseWriter }

func returned(w http.ResponseWriter, r *http.Request) {
	if r.URL == nil {
		http.Error(w, "url", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func elseBranch(w http.ResponseWriter, ok bool) {
	if !ok {
		http.Error(w, "no", http.StatusBadRequest)
	} else {
		w.WriteHeader(http.StatusOK)
	}
}

func logged(w http.ResponseWriter) {
	http.Error(w, "fail", http.StatusInternalServerError)
	log.Print("failed")
}

func loop(w http.ResponseWriter, items []string) {
	for _, item := range items {
		if item == "" {
			http.Error(w, "empty", http.StatusBadRequest)
			continue
		}
	}
	for range items {
		http.Error(w, "again", http.StatusBadRequest)
	}
	w.WriteHeader(http.StatusOK)
}

func exits(w http.ResponseWriter, fatal bool) {
	if fatal {
		http.Error(w, "fatal", http.StatusInternalServerError)
		os.Exit(1)
	}
	if !fatal {
		http.Error(w, "fatal", http.StatusInternalServerError)
		panic("stop")
	}
	w.WriteHeader(http.StatusOK)
}

func fieldWriter(rec recorder) {
	http.Error(rec.ResponseWriter, "field", http.StatusBadRequest)
	rec.WriteHeader(http.StatusOK)
}

func otherWriter(w, other http.ResponseWriter) {
	http.Error(w, "first", http.StatusBadRequest)
	other.WriteHeader(http.StatusOK)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func middleware(w http.ResponseWriter, allowed bool, record func(int)) {
	rec := &statusRecorder{ResponseWriter: w}
	if !allowed {
		http.Error(rec, "forbidden", http.StatusForbidden)
	}
	record(rec.status)
}

func fallthroughReturn(w http.ResponseWriter, mode int) {
	switch mode {
	case 1:
		http.Error(w, "one", http.StatusBadRequest)
		fallthrough
	case 2:
		return
	}
	w.WriteHeader(http.StatusOK)
}

func chainedFallthrough(w http.ResponseWriter, mode int, count int) {
	switch mode {
	case 1:
		http.Error(w, "one", http.StatusBadRequest)
		fallthrough
	case 2:
		count++
		fallthrough
	case 3:
		fallthrough
	case 4:
		return
	}
	w.WriteHeader(count)
}

func fatal(w http.ResponseWriter, broken bool) {
	if broken {
		http.Error(w, "broken", http.StatusInternalServerError)
		log.Fatalf("broken")
	}
	w.WriteHeader(http.StatusOK)
}

func jumps(w http.ResponseWriter, broken bool) {
	if broken {
		http.Error(w, "broken", http.StatusInternalServerError)
		goto end
	}
	w.WriteHeader(http.StatusOK)
end:
}

func caseBreak(w http.ResponseWriter, mode int) {
	switch mode {
	case 1:
		http.Error(w, "one", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusOK)
}
`
	result := runOnePedanticRule(t, "http-error-without-return", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("http-error-without-return negative result = %#v", result)
	}
}

func TestHTTPErrorWithoutReturnHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/httperror\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import "net/http"

func suppressed(w http.ResponseWriter) {
	//glippy:ignore http-error-without-return -- the trailer is part of the error body
	http.Error(w, "bad", http.StatusBadRequest)
	_, _ = w.Write([]byte("trailer"))
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import "net/http"

func generated(w http.ResponseWriter) {
	http.Error(w, "bad", http.StatusBadRequest)
	w.WriteHeader(http.StatusOK)
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import "net/http"

func invalid(w http.ResponseWriter) {
	var broken string = 1
	_ = broken
	http.Error(w, "bad", http.StatusBadRequest)
	w.WriteHeader(http.StatusOK)
}
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"http-error-without-return": rules.SeverityError,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("http-error-without-return policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID !=
					"http-error-without-return" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed http-error-without-return result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded http-error-without-return result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestHTTPErrorWithoutReturnMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"http-error-without-return": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 http-error-without-return selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("http-error-without-return")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{rules.NodeFuncDecl, rules.NodeFuncLit},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("http-error-without-return metadata = %#v, found = %v", metadata, found)
	}
}

func TestHTTPErrorWithoutReturnRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewHTTPErrorWithoutReturnRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkHTTPErrorWithoutReturnPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"http-error-without-return",
		"package sample\nimport \"net/http\"\nfunc run(w http.ResponseWriter, ok bool) {\n\tif !ok {\n\t\thttp.Error(w, \"bad\", http.StatusBadRequest)\n\t}\n\tw.WriteHeader(http.StatusOK)\n}\n",
	)
}
