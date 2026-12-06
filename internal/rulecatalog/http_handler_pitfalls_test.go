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

func chained(w http.ResponseWriter, r *http.Request) {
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

type key struct{}

func record(context.Context, string) {}

func work(*http.Request) {}

func detached(w http.ResponseWriter, r *http.Request) {
	ctx := context.WithoutCancel(r.Context())
	go record(ctx, "detached")
	go record(context.WithoutCancel(r.Context()), "inline")
	timed, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	go record(context.WithoutCancel(timed), "derived input")
	go record(context.Background(), "background")
}

func values(w http.ResponseWriter, r *http.Request) {
	go func() {
		_ = r.Context().Value(key{})
		record(context.Background(), "value only")
	}()
	go work(r)
}

func reassigned(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ctx = context.Background()
	go record(ctx, "reassigned")
}

func waited(w http.ResponseWriter, r *http.Request) {
	var group sync.WaitGroup
	group.Add(1)
	go func() {
		defer group.Done()
		record(r.Context(), "waited")
	}()
	group.Wait()
}

func deferredWait(w http.ResponseWriter, r *http.Request) {
	var group sync.WaitGroup
	defer group.Wait()
	group.Add(1)
	go func() {
		defer group.Done()
		record(r.Context(), "deferred")
	}()
}

func received(w http.ResponseWriter, r *http.Request) error {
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

type transport struct{}

func (transport) RoundTrip(r *http.Request) (*http.Response, error) {
	go record(r.Context(), "client")
	return nil, nil
}
`,
			"sample_test.go": "package sample\n\nimport \"net/http\"\n\nfunc handle(w http.ResponseWriter, r *http.Request) { go record(r.Context(), \"test\") }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("request-context-in-goroutine near misses = %#v", file.Diagnostics)
		}
	}
}

func TestRetriedRequestBodyReusedReportsDrainedBodies(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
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
	request, _ := http.NewRequestWithContext(context.Background(), http.MethodPut, "https://example.com", file)
	for range targets {
		_, _ = transport.RoundTrip(request)
	}
}

func buffered(client *http.Client, payload []byte) {
	request, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
	for range 3 {
		_, _ = client.Do(request)
	}
}

func withContext(ctx context.Context, client *http.Client) {
	base, _ := http.NewRequest(http.MethodPost, "https://example.com", strings.NewReader("x"))
	request := base.WithContext(ctx)
	for range 3 {
		_, _ = client.Do(request)
	}
}

func reassignedBefore(client *http.Client, body io.Reader) {
	request, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	request, _ = http.NewRequest(http.MethodPost, "https://example.com", body)
	for range 3 {
		_, _ = client.Do(request)
	}
}

func timeoutPerAttempt(ctx context.Context, client *http.Client, payload []byte) {
	request, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
	for range 3 {
		attemptCtx, cancel := context.WithTimeout(ctx, time.Second)
		_, _ = client.Do(request.WithContext(attemptCtx))
		cancel()
	}
}

func clonedPerAttempt(ctx context.Context, client *http.Client, payload []byte) {
	request, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
	for range 3 {
		attempt := request.Clone(ctx)
		_, _ = client.Do(attempt)
	}
}

func nestedRetry(client *http.Client, payloads [][]byte) {
	for _, payload := range payloads {
		request, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
		for attempt := 0; attempt < 3; attempt++ {
			if _, err := client.Do(request); err == nil {
				break
			}
		}
	}
}

func clonedInLoop(ctx context.Context, client *http.Client, body io.Reader) {
	for range 3 {
		request, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.com", body)
		_, _ = client.Do(request.WithContext(ctx))
	}
}

func outerBodyReset(client *http.Client, body io.Reader, payload []byte) {
	request, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
	for range 3 {
		request.Body = io.NopCloser(body)
		_, _ = client.Do(request)
	}
}

func rewoundFile(client *http.Client, file *os.File) {
	for range 3 {
		_, _ = file.Seek(0, io.SeekStart)
		request, _ := http.NewRequest(http.MethodPost, "https://example.com", file)
		_, _ = client.Do(request)
	}
}

func reassignedToCopy(client *http.Client, other *http.Request, payload []byte) {
	request, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
	for range 3 {
		_, _ = client.Do(request)
		request = other
	}
}

func wrappedAgain(client *http.Client, body io.Reader, payload []byte) {
	request, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
	for range 3 {
		body = io.NopCloser(body)
		request.Body = io.NopCloser(body)
		_, _ = client.Do(request)
	}
}

func baseReset(ctx context.Context, client *http.Client, payload []byte) {
	base, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
	request := base.WithContext(ctx)
	for range 3 {
		base.Body, _ = base.GetBody()
		_, _ = client.Do(request)
	}
}
`
	result := runSecurityRule(
		t,
		"retried-request-body-reused",
		map[string]string{"sample.go": input},
	)
	want := []string{
		"client.Do(request)",
		"transport.RoundTrip(request)",
		"client.Do(request)",
		"client.Do(request)",
		"client.Do(request)",
		"client.Do(request.WithContext(attemptCtx))",
		"client.Do(attempt)",
		"client.Do(request)",
		"client.Do(request.WithContext(ctx))",
		"client.Do(request)",
		"client.Do(request)",
		"client.Do(request)",
		"client.Do(request)",
		"client.Do(request)",
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		for _, diagnostic := range diagnostics {
			t.Logf("%q", input[diagnostic.Range.Start:diagnostic.Range.End])
		}
		t.Fatalf(
			"retried-request-body-reused diagnostics = %d, want %d",
			len(diagnostics),
			len(want),
		)
	}
	for index, diagnostic := range diagnostics {
		text := input[diagnostic.Range.Start:diagnostic.Range.End]
		if text != want[index] ||
			diagnostic.Message !=
				"the request is sent again in a loop, but its body was drained by the first send" ||
			diagnostic.Help !=
				"build the request inside the loop, or reset the body with request.GetBody before each send" {
			t.Fatalf(
				"retried-request-body-reused diagnostic = %q %#v",
				text,
				diagnostic,
			)
		}
	}
}

func TestRetriedRequestBodyReusedIgnoresRebuiltAndResetBodies(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"retried-request-body-reused",
		map[string]string{
			"sample.go": `package sample

import (
	"bytes"
	"context"
	"io"
	"net/http"
)

func rebuilt(client *http.Client, payload []byte) {
	for range 3 {
		request, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
		_, _ = client.Do(request)
	}
}

func reset(client *http.Client, payload []byte) error {
	request, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
	for range 3 {
		body, err := request.GetBody()
		if err != nil {
			return err
		}
		request.Body = body
		_, _ = client.Do(request)
	}
	return nil
}

func empty(client *http.Client) {
	request, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	none, _ := http.NewRequest(http.MethodGet, "https://example.com", http.NoBody)
	for range 3 {
		_, _ = client.Do(request)
		_, _ = client.Do(none)
	}
}

func resetAfterSend(client *http.Client, payload []byte) error {
	request, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err == nil {
			return response.Body.Close()
		}
		request.Body, _ = request.GetBody()
	}
	return nil
}

func freshReaderInLoop(ctx context.Context, client *http.Client, payload []byte) {
	request, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
	for range 3 {
		body := bytes.NewReader(payload)
		request.Body = io.NopCloser(body)
		_, _ = client.Do(request.WithContext(ctx))
	}
}

func rebuiltPerItem(client *http.Client, payloads [][]byte) {
	for _, payload := range payloads {
		var request *http.Request
		for attempt := 0; attempt < 3; attempt++ {
			request, _ = http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
			if _, err := client.Do(request); err == nil {
				break
			}
		}
	}
}

func derivedInLoop(ctx context.Context, client *http.Client, payload []byte) {
	base, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
	for range 3 {
		base.Body, _ = base.GetBody()
		request := base.WithContext(ctx)
		_, _ = client.Do(request)
	}
}

func rewound(client *http.Client, payload []byte) {
	reader := bytes.NewReader(payload)
	for range 3 {
		_, _ = reader.Seek(0, io.SeekStart)
		request, _ := http.NewRequest(http.MethodPost, "https://example.com", reader)
		_, _ = client.Do(request)
	}
}

func rewoundShared(client *http.Client, payload []byte) {
	reader := bytes.NewReader(payload)
	request, _ := http.NewRequest(http.MethodPost, "https://example.com", reader)
	for range 3 {
		_, _ = client.Do(request)
		_, _ = reader.Seek(0, io.SeekStart)
	}
}

func aliased(client *http.Client, other *http.Request) {
	request := other
	for range 3 {
		_, _ = client.Do(request)
	}
}

func nilRebuild(client *http.Client, payload []byte) {
	request, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
	for range 3 {
		_, _ = client.Do(request)
		request, _ = http.NewRequest(http.MethodGet, "https://example.com", nil)
	}
}

func emptyRebuild(client *http.Client, payload []byte) {
	request, _ := http.NewRequest(http.MethodPost, "https://example.com", bytes.NewReader(payload))
	for range 3 {
		_, _ = client.Do(request)
		request, _ = http.NewRequest(http.MethodGet, "https://example.com", http.NoBody)
	}
}

func once(client *http.Client, body io.Reader) {
	request, _ := http.NewRequest(http.MethodPost, "https://example.com", body)
	_, _ = client.Do(request)
}
`,
			"sample_test.go": "package sample\n\nimport (\n\t\"io\"\n\t\"net/http\"\n)\n\nfunc retryTest(client *http.Client, body io.Reader) {\n\trequest, _ := http.NewRequest(http.MethodPost, \"https://example.com\", body)\n\tfor range 2 {\n\t\t_, _ = client.Do(request)\n\t}\n}\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("retried-request-body-reused near misses = %#v", file.Diagnostics)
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

func TestDebugEndpointExposedReportsReachableDefaultMux(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"net"
	"net/http"
	_ "net/http/pprof"
	"strconv"
)

func serve(address string, listener net.Listener, port int) {
	go http.ListenAndServe(":6060", nil)
	go http.ListenAndServeTLS("0.0.0.0:6443", "cert.pem", "key.pem", http.DefaultServeMux)
	go http.ListenAndServe(address, nil)
	go http.Serve(listener, nil)
	server := &http.Server{Addr: ":8080"}
	_ = server
	go http.ListenAndServe("0.0.0.0:"+strconv.Itoa(port), nil)
	go http.ListenAndServe(fmt.Sprintf(":%d", port), nil)
	go http.ListenAndServe(net.JoinHostPort("", strconv.Itoa(port)), nil)
	open, _ := net.Listen("tcp", ":6060")
	go http.Serve(open, nil)
	reused, _ := net.Listen("tcp", "localhost:6061")
	reused, _ = net.Listen("tcp", ":6061")
	go http.Serve(reused, nil)
	defaulted := &http.Server{Addr: ":8082"}
	defaulted.Handler = http.DefaultServeMux
	go http.ListenAndServe(listenAddress(), nil)
	go http.ListenAndServe(settings.Addr, nil)
	go http.ListenAndServe(address+":6060", nil)
	go http.ListenAndServe(fmt.Sprintf("%s:%d", address, port), nil)
	go http.Serve(newListener(), nil)
	go http.ListenAndServe(packageAddress, nil)
	shared := "localhost:6063"
	override(&shared)
	go http.ListenAndServe(shared, nil)
	go (&http.Server{Addr: ":8083"}).ListenAndServe()
	exposed := &http.Server{}
	go exposed.Serve(open)
	mixed := &http.Server{}
	go mixed.ListenAndServe()
}

var settings struct{ Addr string }

var packageAddress = "localhost:6064"

func listenAddress() string { return ":6060" }

func newListener() net.Listener { return nil }

func override(address *string) { *address = ":6060" }
`
	result := runSecurityRule(
		t,
		"debug-endpoint-exposed",
		map[string]string{"sample.go": input},
	)
	want := []string{
		"http.ListenAndServe(\":6060\", nil)",
		"http.ListenAndServeTLS(\"0.0.0.0:6443\", \"cert.pem\", \"key.pem\", http.DefaultServeMux)",
		"http.ListenAndServe(address, nil)",
		"http.Serve(listener, nil)",
		"http.Server{Addr: \":8080\"}",
		"http.ListenAndServe(\"0.0.0.0:\"+strconv.Itoa(port), nil)",
		"http.ListenAndServe(fmt.Sprintf(\":%d\", port), nil)",
		"http.ListenAndServe(net.JoinHostPort(\"\", strconv.Itoa(port)), nil)",
		"http.Serve(open, nil)",
		"http.Serve(reused, nil)",
		"http.Server{Addr: \":8082\"}",
		"http.ListenAndServe(listenAddress(), nil)",
		"http.ListenAndServe(settings.Addr, nil)",
		"http.ListenAndServe(address+\":6060\", nil)",
		"http.ListenAndServe(fmt.Sprintf(\"%s:%d\", address, port), nil)",
		"http.Serve(newListener(), nil)",
		"http.ListenAndServe(packageAddress, nil)",
		"http.ListenAndServe(shared, nil)",
		"http.Server{Addr: \":8083\"}",
		"http.Server{}",
		"http.Server{}",
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		for _, diagnostic := range diagnostics {
			t.Logf("%q", input[diagnostic.Range.Start:diagnostic.Range.End])
		}
		t.Fatalf(
			"debug-endpoint-exposed diagnostics = %d, want %d",
			len(diagnostics),
			len(want),
		)
	}
	for index, diagnostic := range diagnostics {
		if input[diagnostic.Range.Start:diagnostic.Range.End] != want[index] ||
			diagnostic.Message !=
				"the default mux, which serves /debug/pprof/ from the imported net/http/pprof, is served on an address other hosts can reach" ||
			diagnostic.Help !=
				"serve the default mux only on localhost, or put the debug handlers on a separate mux behind authentication" {
			t.Fatalf("debug-endpoint-exposed diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestDebugEndpointExposedIgnoresLocalhostAndOwnMuxes(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"debug-endpoint-exposed",
		map[string]string{
			"debug.go": `package sample

import (
	"fmt"
	"log"
	"net"
	"net/http"
	_ "net/http/pprof"
	"strconv"
	"time"
)

func profile(port int, router http.Handler) {
	go func() {
		log.Println(http.ListenAndServe("localhost:6060", nil))
	}()
	go http.ListenAndServe("127.0.0.1:6061", nil)
	go http.ListenAndServe("[::1]:6062", nil)
	go http.ListenAndServe("localhost:"+strconv.Itoa(port), nil)
	go http.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", port), nil)
	go http.ListenAndServe(fmt.Sprintf("[::1]:%d", port), nil)
	go http.ListenAndServe(net.JoinHostPort("localhost", strconv.Itoa(port)), nil)
	addr := "localhost:6060"
	go http.ListenAndServe(addr, nil)
	var configured = fmt.Sprintf("localhost:%d", port)
	go http.ListenAndServe(configured, nil)
	listener, _ := net.Listen("tcp", "127.0.0.1:0")
	go http.Serve(listener, nil)
	server := &http.Server{Addr: ":8080", ReadHeaderTimeout: 5 * time.Second}
	server.Handler = router
	var declared = &http.Server{Addr: ":8081"}
	declared.Handler = router
	go http.ListenAndServe(debugHost+":"+strconv.Itoa(port), nil)
	go http.ListenAndServe("localhost"+":"+strconv.Itoa(port), nil)
	host := "127.0.0.1"
	go http.ListenAndServe(net.JoinHostPort(host, strconv.Itoa(port)), nil)
	local := &http.Server{ReadHeaderTimeout: time.Second}
	go local.Serve(listener)
	go (&http.Server{}).Serve(listener)
	var s app
	s.server = &http.Server{Addr: ":8084"}
	s.server.Handler = router
}

const debugHost = "localhost"

type app struct{ server *http.Server }
`,
			"server.go": `package sample

import "net/http"

func serve(mux *http.ServeMux) {
	go http.ListenAndServe(":8080", mux)
	server := &http.Server{Addr: ":8081", Handler: mux}
	_ = server
}
`,
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("debug-endpoint-exposed near misses = %#v", file.Diagnostics)
		}
	}
	without := runSecurityRule(
		t,
		"debug-endpoint-exposed",
		map[string]string{
			"sample.go": "package sample\n\nimport \"net/http\"\n\nfunc serve() { go http.ListenAndServe(\":8080\", nil) }\n",
		},
	)
	if len(without.Files[0].Diagnostics) != 0 {
		t.Fatalf(
			"debug-endpoint-exposed without debug import = %#v",
			without.Files[0].Diagnostics,
		)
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
			preset rules.Preset
			limitations int
		}{
			{
				"request-context-in-goroutine",
				[]rules.NodeKind{rules.NodeFuncDecl},
				[]rules.Category{
					rules.CategoryCorrectness,
					rules.CategorySuspicious,
				},
				rules.PresetSuspicious,
				6,
			},
			{
				"retried-request-body-reused",
				[]rules.NodeKind{rules.NodeFuncDecl},
				[]rules.Category{
					rules.CategoryCorrectness,
					rules.CategorySuspicious,
				},
				rules.PresetSuspicious,
				6,
			},
			{
				"debug-endpoint-import",
				[]rules.NodeKind{rules.NodeFile},
				[]rules.Category{rules.CategorySafety, rules.CategorySuspicious},
				rules.PresetRestriction,
				3,
			},
			{
				"debug-endpoint-exposed",
				[]rules.NodeKind{rules.NodeCallExpr, rules.NodeCompositeLit},
				[]rules.Category{rules.CategorySafety, rules.CategorySuspicious},
				rules.PresetSuspicious,
				5,
			},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{test.preset}) ||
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
			rules.NewRetriedRequestBodyReusedRule(),
			rules.NewDebugEndpointImportRule(),
			rules.NewDebugEndpointExposedRule(),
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
