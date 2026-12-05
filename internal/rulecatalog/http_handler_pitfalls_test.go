package rulecatalog_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestRequestContextInGoroutineReportsDetachedWork(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"net/http"
	"time"
)

func record(context.Context, string) {}

func direct(w http.ResponseWriter, r *http.Request) {
	go record(r.Context(), "direct")
	w.WriteHeader(http.StatusAccepted)
}

func derived(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	go func() {
		record(ctx, "derived")
	}()
}

func chained(r *http.Request) {
	base := r.Context()
	valued := context.WithValue(base, struct{}{}, 1)
	go record(valued, "chained")
}

func register(mux *http.ServeMux) {
	mux.HandleFunc("/", func(w http.ResponseWriter, request *http.Request) {
		go func() { record(request.Context(), "literal") }()
	})
}
`
	result := runSecurityRule(
		t,
		"request-context-in-goroutine",
		map[string]string{"sample.go": input},
	)
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 4 {
		t.Fatalf("request-context-in-goroutine diagnostics = %#v", diagnostics)
	}
	for _, diagnostic := range diagnostics {
		if diagnostic.MessageKey != "request-context-in-goroutine" ||
			input[diagnostic.Range.Start:diagnostic.Range.End] != "go" ||
			diagnostic.Message !=
				"the goroutine uses the request's context, which is canceled when the handler returns" ||
			diagnostic.Help !=
				"pass context.WithoutCancel(r.Context()) with its own deadline, or wait for the goroutine before returning" {
			t.Fatalf("request-context-in-goroutine diagnostic = %#v", diagnostic)
		}
	}
}

func TestRequestContextInGoroutineIgnoresDetachedAndWaitedWork(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"request-context-in-goroutine",
		map[string]string{
			"sample.go": `package sample

import (
	"context"
	"net/http"
	"sync"
	"time"
)

func record(context.Context, string) {}

func detached(r *http.Request) {
	ctx := context.WithoutCancel(r.Context())
	go record(ctx, "detached")
	go record(context.Background(), "background")
}

func waited(r *http.Request) {
	var group sync.WaitGroup
	group.Add(1)
	go func() {
		defer group.Done()
		record(r.Context(), "waited")
	}()
	group.Wait()
}

func received(r *http.Request) error {
	done := make(chan error, 1)
	go func() { record(r.Context(), "received"); done <- nil }()
	return <-done
}

func middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		completed := make(chan struct{})
		go func() {
			defer close(completed)
			next.ServeHTTP(w, r.WithContext(ctx))
		}()
		select {
		case <-completed:
		case <-ctx.Done():
		}
	})
}

func client(ctx context.Context) {
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.com", nil)
	go record(request.Context(), "client")
}
`,
			"sample_test.go": "package sample\n\nimport \"net/http\"\n\nfunc handle(r *http.Request) { go record(r.Context(), \"test\") }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("request-context-in-goroutine near misses = %#v", file.Diagnostics)
		}
	}
}

func TestRetriedRequestWithoutGetBodyReportsOneShotBodies(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io"
	"net/http"
	"os"
)

func retry(client *http.Client, body io.Reader) error {
	request, err := http.NewRequest(http.MethodPost, "https://example.com", body)
	if err != nil {
		return err
	}
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err == nil {
			return response.Body.Close()
		}
	}
	return nil
}

func upload(transport http.RoundTripper, file *os.File, targets []string) {
	request, _ := http.NewRequestWithContext(nil, http.MethodPut, "https://example.com", file)
	for range targets {
		_, _ = transport.RoundTrip(request)
	}
}
`
	result := runSecurityRule(
		t,
		"retried-request-without-getbody",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"retried-request-without-getbody",
		"retried-request-without-getbody",
		[]string{"client.Do(request)", "transport.RoundTrip(request)"},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"the request is sent again in a loop, but its body can be read only once" ||
			diagnostic.Help !=
				"build the request inside the loop, set GetBody, or use a bytes or strings reader body" {
			t.Fatalf("retried-request-without-getbody diagnostic = %#v", diagnostic)
		}
	}
}

func TestRetriedRequestWithoutGetBodyIgnoresReplayableBodies(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"retried-request-without-getbody",
		map[string]string{
			"sample.go": `package sample

import (
	"bytes"
	"io"
	"net/http"
	"strings"
)

func replayable(client *http.Client, payload []byte, body io.Reader) {
	buffered, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
	text, _ := http.NewRequest(http.MethodPost, "https://example.com", strings.NewReader("x"))
	empty, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	none, _ := http.NewRequest(http.MethodGet, "https://example.com", http.NoBody)
	withGetBody, _ := http.NewRequest(http.MethodPost, "https://example.com", body)
	withGetBody.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(payload)), nil }
	for range 3 {
		_, _ = client.Do(buffered)
		_, _ = client.Do(text)
		_, _ = client.Do(empty)
		_, _ = client.Do(none)
		_, _ = client.Do(withGetBody)
		rebuilt, _ := http.NewRequest(http.MethodPost, "https://example.com", body)
		_, _ = client.Do(rebuilt)
	}
	once, _ := http.NewRequest(http.MethodPost, "https://example.com", body)
	_, _ = client.Do(once)
}
`,
			"sample_test.go": "package sample\n\nimport (\n\t\"io\"\n\t\"net/http\"\n)\n\nfunc retryTest(client *http.Client, body io.Reader) {\n\trequest, _ := http.NewRequest(http.MethodPost, \"https://example.com\", body)\n\tfor range 2 {\n\t\t_, _ = client.Do(request)\n\t}\n}\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"retried-request-without-getbody near misses = %#v",
				file.Diagnostics,
			)
		}
	}
}

func TestDebugEndpointImportReportsPprofAndExpvar(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"expvar"
	_ "net/http/pprof"
)

var counter = expvar.NewInt("requests")
`
	result := runSecurityRule(
		t,
		"debug-endpoint-import",
		map[string]string{
			"sample.go": input,
			"sample_test.go": "package sample\n\nimport _ \"net/http/pprof\"\n",
		},
	)
	var diagnostics []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			diagnostics = append(diagnostics, diagnostic.Message)
			if diagnostic.Help !=
				"serve debug handlers on a separate localhost-only listener and never serve http.DefaultServeMux" {
				t.Fatalf("debug-endpoint-import diagnostic = %#v", diagnostic)
			}
		}
	}
	want := []string{
		"importing expvar registers /debug/vars on http.DefaultServeMux",
		"importing net/http/pprof registers /debug/pprof/ on http.DefaultServeMux",
	}
	if len(diagnostics) != len(want) || diagnostics[0] != want[0] || diagnostics[1] != want[1] {
		t.Fatalf("debug-endpoint-import diagnostics = %q", diagnostics)
	}
}

func TestHTTPHandlerPitfallMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			id string
			interests []rules.NodeKind
			categories []rules.Category
			limitations int
		}{
			{
				"request-context-in-goroutine",
				[]rules.NodeKind{rules.NodeFuncDecl},
				[]rules.Category{
					rules.CategoryCorrectness,
					rules.CategorySuspicious,
				},
				5,
			},
			{
				"retried-request-without-getbody",
				[]rules.NodeKind{rules.NodeFuncDecl},
				[]rules.Category{
					rules.CategoryCorrectness,
					rules.CategorySuspicious,
				},
				5,
			},
			{
				"debug-endpoint-import",
				[]rules.NodeKind{rules.NodeFile},
				[]rules.Category{rules.CategorySafety, rules.CategorySuspicious},
				3,
			},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetSuspicious},
			) ||
			metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(metadata.NodeInterests, test.interests) ||
			!reflect.DeepEqual(metadata.Categories, test.categories) ||
			len(metadata.KnownLimitations) != test.limitations ||
			len(metadata.Fixes) != 0 {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
	for _, rule := range
		[]rules.Rule{
			rules.NewRequestContextInGoroutineRule(),
			rules.NewRetriedRequestWithoutGetBodyRule(),
			rules.NewDebugEndpointImportRule(),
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
