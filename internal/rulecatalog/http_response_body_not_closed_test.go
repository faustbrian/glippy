package rulecatalog_test

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestHTTPResponseBodyNotClosedReportsOpenNormalReturns(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"io"
	"net/http"
	"net/url"
)

func missing(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}
func earlyStatus() error {
	response, err := http.Get("https://example.com")
	if err != nil { return err }
	if response.StatusCode != http.StatusOK { return errors.New("status") }
	defer response.Body.Close()
	return nil
}

func readFailure() error {
	response, err := http.Get("https://example.com")
	if err != nil { return err }
	_, err = io.ReadAll(response.Body)
	if err != nil { return err }
	return response.Body.Close()
}

func overwritten(client *http.Client) error {
	response, err := client.Get("https://example.com/first")
	if err != nil { return err }
	response, err = client.PostForm("https://example.com/second", url.Values{})
	if err != nil { return err }
	defer response.Body.Close()
	return nil
}

func readWithoutClose() error {
	response, err := http.Post("https://example.com", "text/plain", nil)
	if err != nil { return err }
	_, _ = io.ReadAll(response.Body)
	return nil
}

func deferred() error {
	response, err := http.Get("https://example.com")
	if err != nil { return err }
	defer response.Body.Close()
	return nil
}

func completedBranches(closeNow bool) error {
	response, err := http.Get("https://example.com")
	if err != nil { return err }
	if closeNow { return response.Body.Close() }
	defer response.Body.Close()
	return nil
}

func transferResponse() (*http.Response, error) {
	response, err := http.Get("https://example.com")
	if err != nil { return nil, err }
	return response, nil
}

func passResponse() error {
	response, err := http.Get("https://example.com")
	if err != nil { return err }
	takeResponse(response)
	return nil
}

func transferBody() (io.ReadCloser, error) {
	response, err := http.Get("https://example.com")
	if err != nil { return nil, err }
	return response.Body, nil
}

func passBody() error {
	response, err := http.Get("https://example.com")
	if err != nil { return err }
	takeBody(response.Body)
	return nil
}

func passBodyVariadic() error {
	response, err := http.Get("https://example.com")
	if err != nil { return err }
	takeBodies(response.Body)
	return nil
}

func takeResponse(*http.Response) {}
func takeBody(io.ReadCloser) {}
func takeBodies(...io.ReadCloser) {}
`
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/httpresponsebody\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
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
				"http-response-body-not-closed": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 7 {
		t.Fatalf("http-response-body-not-closed result = %#v", result)
	}
	expectedFunctions := []string{
		"func missing(",
		"func earlyStatus()",
		"func readFailure()",
		"func overwritten(",
		"func readWithoutClose()",
		"func passResponse()",
		"func passBody()",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		functionStart := strings.Index(input, expectedFunctions[index])
		if functionStart < 0 {
			t.Fatalf("missing function %d", index)
		}
		relative := strings.Index(input[functionStart:], "response, err")
		if relative < 0 {
			t.Fatalf("missing acquisition %d", index)
		}
		start := functionStart + relative
		if diagnostic.RuleID != "http-response-body-not-closed" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len("response") ||
			!strings.Contains(diagnostic.Message, "body is not closed") ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestHTTPResponseBodyNotClosedRecognizesSupportedNetHTTPCalls(t *testing.T) {
	t.Parallel()

	input := `package sample
import (
	"net/http"
	"net/url"
)
func packageGet() error { response, err := http.Get("https://example.com"); if err != nil { return err }; _ = response.StatusCode; return nil }
func packageHead() error { response, err := http.Head("https://example.com"); if err != nil { return err }; _ = response.StatusCode; return nil }
func packagePost() error { response, err := http.Post("https://example.com", "text/plain", nil); if err != nil { return err }; _ = response.StatusCode; return nil }
func packagePostForm() error { response, err := http.PostForm("https://example.com", url.Values{}); if err != nil { return err }; _ = response.StatusCode; return nil }
func clientDo(client *http.Client, request *http.Request) error { response, err := client.Do(request); if err != nil { return err }; _ = response.StatusCode; return nil }
func clientGet(client *http.Client) error { response, err := client.Get("https://example.com"); if err != nil { return err }; _ = response.StatusCode; return nil }
func clientHead(client *http.Client) error { response, err := client.Head("https://example.com"); if err != nil { return err }; _ = response.StatusCode; return nil }
func clientPost(client *http.Client) error { response, err := client.Post("https://example.com", "text/plain", nil); if err != nil { return err }; _ = response.StatusCode; return nil }
func clientPostForm(client *http.Client) error { response, err := client.PostForm("https://example.com", url.Values{}); if err != nil { return err }; _ = response.StatusCode; return nil }
type wrapper struct{}
func (*wrapper) Get(string) (*http.Response, error) { return nil, nil }
func lookalike(client *wrapper) error { response, err := client.Get("https://example.com"); if err != nil { return err }; _ = response.StatusCode; return nil }
func noncanonicalGuard() error { response, err := http.Get("https://example.com"); if err == nil { defer response.Body.Close(); return nil }; return err }
`
	result := runHTTPResponseBodyNotClosed(t, input, "go1.25")
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 9 {
		t.Fatalf("supported net/http calls result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.RuleID != "http-response-body-not-closed" ||
			diagnostic.Range.End - diagnostic.Range.Start != len("response") {
			t.Fatalf("diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestHTTPResponseBodyNotClosedMetadataAndEligibility(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("http-response-body-not-closed")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.Requirement != rules.RequireControlFlow ||
		len(metadata.NodeInterests) != 0 ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 ||
		metadata.MinimumGoVersion != "1.25" {
		t.Fatalf(
			"http-response-body-not-closed metadata = %#v, found = %v",
			metadata,
			found,
		)
	}

	suppressed := runHTTPResponseBodyNotClosed(
		t,
		`package sample
import "net/http"
func run() error {
	//glippy:ignore http-response-body-not-closed -- caller owns this response
	response, err := http.Get("https://example.com")
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}
`,
		"go1.25",
	)
	if len(suppressed.Files) != 1 ||
		len(suppressed.Files[0].Diagnostics) != 0 ||
		len(suppressed.Files[0].Suppressed) != 1 ||
		suppressed.Files[0].Suppressed[0].Diagnostic.RuleID !=
			"http-response-body-not-closed" ||
		suppressed.Files[0].Suppressed[0].Diagnostic.Severity != rules.SeverityError {
		t.Fatalf("suppressed result = %#v", suppressed)
	}

	for name, input := range
		map[string]string{
			"generated": `// Code generated by test. DO NOT EDIT.
package sample
import "net/http"
func run() error { response, err := http.Get("https://example.com"); if err != nil { return err }; _ = response.StatusCode; return nil }
`,
			"type-error": `package sample
import "net/http"
func run() error { response, err := http.Get("https://example.com"); if err != nil { return err }; _ = response.StatusCode; undefined(); return nil }
`,
		} {
		result := runHTTPResponseBodyNotClosed(t, input, "go1.25")
		if len(result.Files) != 1 ||
			len(result.Files[0].Diagnostics) != 0 ||
			len(result.Files[0].Suppressed) != 0 {
			t.Fatalf("%s result = %#v", name, result)
		}
		if name == "type-error" && len(result.LoadDiagnostics) == 0 {
			t.Fatalf("type-error result has no load diagnostics: %#v", result)
		}
	}

	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"http-response-body-not-closed": rules.SeverityError,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(older) != 0 {
		t.Fatalf("go1.24 result = %#v", older)
	}
}

func BenchmarkHTTPResponseBodyNotClosedPackageAnalysis(b *testing.B) {
	var input strings.Builder
	input.WriteString("package sample\nimport \"net/http\"\n")
	for index := 0; index < 100; index++ {
		fmt.Fprintf(
			&input,
			"func run%d() error { response, err := http.Get(\"https://example.com\"); if err != nil { return err }; _ = response.StatusCode; return nil }\n",
			index,
		)
	}
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/httpresponsebodybenchmark\n\ngo 1.25.0\n",
	)
	writeFixture(b, filepath.Join(root, "sample.go"), input.String())
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	benchmarkPackageRuns(
		b,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"http-response-body-not-closed": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
		100,
	)
}

func runHTTPResponseBodyNotClosed(
	t *testing.T,
	input string,
	goVersion string,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/httpresponsebodypolicy\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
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
				"http-response-body-not-closed": rules.SeverityError,
			},
			SourceGoVersion: goVersion,
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestHTTPResponseBodyNotClosedTracksInitializedLocalDeclarations(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

func missing() error {
	var response, err = http.Get("https://example.com")
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}
`
	result := runHTTPResponseBodyNotClosed(t, input, "go1.25")
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("initialized declaration result = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	start := strings.Index(input, "response, err")
	if diagnostic.RuleID != "http-response-body-not-closed" ||
		diagnostic.Range.Start != start ||
		diagnostic.Range.End != start + len("response") {
		t.Fatalf("initialized declaration diagnostic = %#v", diagnostic)
	}
}

func TestHTTPResponseBodyNotClosedFollowsWiderAcquisitionShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"time"
)

type api struct {
	client *http.Client
	last *http.Response
}

type holder struct{ response *http.Response }

func lateGuard(client *http.Client, request *http.Request) error {
	started := time.Now()
	response, err := client.Do(request)
	log.Println(time.Since(started))
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}

func lateGuardClosed(client *http.Client, request *http.Request) error {
	started := time.Now()
	response, err := client.Do(request)
	log.Println(time.Since(started))
	if err != nil { return err }
	defer response.Body.Close()
	return nil
}

func conjunctionGuard(retry bool) error {
	response, err := http.Get("https://example.com")
	if err != nil && retry { return err }
	if nil != err { return err }
	_ = response.StatusCode
	return nil
}

func discardedError() error {
	response, _ := http.Get("https://example.com")
	_ = response.StatusCode
	return nil
}

func discardedErrorClosed() error {
	response, _ := http.Get("https://example.com")
	defer response.Body.Close()
	return nil
}

func singleSpecDiscarded() int {
	var response, _ = http.Head("https://example.com")
	return response.StatusCode
}

func multiSpec() error {
	var (
		attempts = 1
		response, err = http.Get("https://example.com")
	)
	if err != nil { return err }
	_ = attempts
	_ = response.StatusCode
	return nil
}

func multiSpecClosed() error {
	var (
		attempts = 1
		response, err = http.Get("https://example.com")
	)
	if err != nil { return err }
	defer response.Body.Close()
	_ = attempts
	return nil
}

func nilCheckedFirst() error {
	response, err := http.Get("https://example.com")
	if response != nil { defer response.Body.Close() }
	if err != nil { return err }
	return nil
}

func successBranch() error {
	response, err := http.Get("https://example.com")
	if err == nil {
		defer response.Body.Close()
		return nil
	}
	return err
}

func failureOrNil() error {
	response, err := http.Get("https://example.com")
	if err != nil || response == nil { return err }
	defer response.Body.Close()
	return nil
}

func nilBody(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	if err != nil || response == nil || response.Body == nil {
		if response != nil && response.Body != nil { _ = response.Body.Close() }
		return errors.New("unavailable")
	}
	defer response.Body.Close()
	return nil
}

func nilBodyLater(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	if err != nil { return err }
	if response.Body == nil || nil == response.Body { return errors.New("empty") }
	return response.Body.Close()
}

func namedResult(client *http.Client, request *http.Request) (response *http.Response, err error) {
	response, err = client.Do(request)
	return
}

func canceledFirst(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	if errors.Is(err, context.Canceled) { return nil }
	if err != nil { return err }
	defer response.Body.Close()
	return nil
}

func timeoutFirst(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	if os.IsTimeout(err) { return nil }
	if err != nil { return err }
	defer response.Body.Close()
	return nil
}

func switchChecked(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	switch {
	case err != nil:
		return err
	}
	defer response.Body.Close()
	_, err = io.ReadAll(response.Body)
	if err != nil { return err }
	return nil
}

func readBeforeCheck(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	log.Println(err)
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}

func closeEach(client *http.Client, requests []*http.Request) {
	var err error
	_ = err
	for index := 0; index < len(requests); index++ {
		var response *http.Response
		response, err = client.Do(requests[index])
		if response != nil { _ = response.Body.Close() }
	}
}

func overwrittenError(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	err = nil
	defer response.Body.Close()
	return err
}

func successOnly() error {
	response, err := http.Get("https://example.com")
	if !(err == nil && response != nil) { return err }
	defer response.Body.Close()
	return nil
}

func uncheckedError() error {
	response, err := http.Get("https://example.com")
	_ = response
	return err
}

func retry(client *http.Client, request *http.Request) error {
	const attempts = 3
	for attempt := 0; attempt < attempts; attempt++ {
		response, err := client.Do(request)
		if err != nil { continue }
		if response.StatusCode != http.StatusOK {
			_ = response.Body.Close()
			continue
		}
		defer response.Body.Close()
		return nil
	}
	return errors.New("exhausted")
}

func retryLeak(client *http.Client, request *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err != nil { continue }
		if response.StatusCode == http.StatusOK {
			defer response.Body.Close()
			return nil
		}
	}
	return errors.New("exhausted")
}

func closureAcquisition() func() error {
	return func() error {
		response, _ := http.Get("https://example.com")
		_ = response.StatusCode
		return nil
	}
}

func deadAcquisition() error {
	panic("unreachable")
	response, _ := http.Get("https://example.com")
	_ = response.StatusCode
	return nil
}

func (c *api) fetch(url string) (*http.Response, error) {
	response, err := c.client.Get(url)
	if err != nil { return nil, err }
	if response.StatusCode >= 500 {
		_ = response.Body.Close()
		return nil, errors.New("server error")
	}
	return response, nil
}

func fetchDirect(url string) (*http.Response, error) { return http.Get(url) }

func fetchDelegated(url string) (*http.Response, error) { return fetchDirect(url) }

func fetchOnly(url string) *http.Response {
	response, _ := http.Get(url)
	return response
}

func fetchClosed(url string) (*http.Response, error) {
	response, err := http.Get(url)
	if err != nil { return nil, err }
	defer response.Body.Close()
	return response, nil
}

func fetchRead(url string) (*http.Response, []byte, error) {
	response, err := http.Get(url)
	if err != nil { return nil, nil, err }
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	return response, body, err
}

func (c *api) fetchStored(url string) (*http.Response, error) {
	response, err := c.client.Get(url)
	if err != nil { return nil, err }
	c.last = response
	return response, nil
}

func fetchWithError(url string) (*http.Response, error) {
	response, err := http.Get(url)
	if err != nil { return nil, err }
	if response.StatusCode >= 400 { return response, errors.New("status") }
	return response, nil
}

func fetchNamedDeferred(url string) (result *http.Response, err error) {
	defer func() {
		if err != nil && result != nil { _ = result.Body.Close() }
	}()
	response, err := http.Get(url)
	if err != nil { return nil, err }
	return response, nil
}

func fetchWritten(url string, writer io.Writer) (*http.Response, error) {
	response, err := http.Get(url)
	if err != nil { return nil, err }
	_ = response.Write(writer)
	return response, nil
}

func wrapperWithError() error {
	response, err := fetchWithError("https://example.com")
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}

func wrapperNamedDeferred() error {
	response, err := fetchNamedDeferred("https://example.com")
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}

func wrapperWritten(writer io.Writer) error {
	response, err := fetchWritten("https://example.com", writer)
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}

func passThrough(response *http.Response, err error) (*http.Response, error) {
	return response, err
}

func fetchNothing(string) (*http.Response, error) { return nil, nil }

func wrapperMethod(c *api) error {
	response, err := c.fetch("https://example.com")
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}

func wrapperDirect() error {
	response, err := fetchDirect("https://example.com")
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}

func wrapperDelegated() error {
	response, err := fetchDelegated("https://example.com")
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}

func wrapperSingleResult() int {
	response := fetchOnly("https://example.com")
	return response.StatusCode
}

func wrapperClosedByCaller(c *api) error {
	response, err := c.fetch("https://example.com")
	if err != nil { return err }
	defer response.Body.Close()
	return nil
}

func wrapperReturned(c *api) (*http.Response, error) {
	response, err := c.fetch("https://example.com")
	if err != nil { return nil, err }
	return response, nil
}

func wrapperStored(c *api, target *holder) error {
	response, err := c.fetch("https://example.com")
	if err != nil { return err }
	target.response = response
	return nil
}

func wrapperPassed(c *api, sink chan<- *http.Response) error {
	response, err := c.fetch("https://example.com")
	if err != nil { return err }
	sink <- response
	return nil
}

func wrapperClosedInside() error {
	response, err := fetchClosed("https://example.com")
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}

func wrapperReadInside() error {
	response, body, err := fetchRead("https://example.com")
	if err != nil { return err }
	_ = body
	_ = response.StatusCode
	return nil
}

func wrapperStoredInside(c *api) error {
	response, err := c.fetchStored("https://example.com")
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}

func wrapperAlias(input *http.Response) error {
	response, err := passThrough(input, nil)
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}

func wrapperNil() error {
	response, err := fetchNothing("https://example.com")
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}
`
	result := runHTTPResponseBodyNotClosed(t, input, "go1.25")
	if len(result.Files) != 1 {
		t.Fatalf("wider acquisition result = %#v", result)
	}
	got := httpResponseDiagnosticFunctions(t, input, result.Files[0].Diagnostics)
	want := []string{
		"lateGuard",
		"conjunctionGuard",
		"discardedError",
		"singleSpecDiscarded",
		"multiSpec",
		"retryLeak",
		"closureAcquisition",
		"wrapperMethod",
		"wrapperDirect",
		"wrapperDelegated",
		"wrapperSingleResult",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("wider acquisition diagnostics = %#v, want %#v", got, want)
	}
}

func TestHTTPResponseBodyNotClosedFollowsImportedWrappers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/httpresponsewrappers\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "remote", "remote.go"),
		`package remote

import (
	"log"
	"net/http"
)

type Client struct{ HTTP *http.Client }

func logStatus(response *http.Response) { log.Println(response.StatusCode) }

func (c *Client) Fetch(request *http.Request) (*http.Response, error) {
	response, err := c.HTTP.Do(request)
	if err != nil { return nil, err }
	log.Printf("fetched %v", response)
	return response, nil
}

func (c *Client) FetchLogged(request *http.Request) (*http.Response, error) {
	response, err := c.HTTP.Do(request)
	if err != nil { return nil, err }
	logStatus(response)
	return response, nil
}

func (c *Client) FetchClosed(request *http.Request) (*http.Response, error) {
	response, err := c.HTTP.Do(request)
	if err != nil { return nil, err }
	defer response.Body.Close()
	return response, nil
}

func Get(url string) (*http.Response, error) { return http.Get(url) }
`,
	)
	input := `package sample

import (
	"net/http"

	"example.com/httpresponsewrappers/remote"
)

func leaked(client *remote.Client, request *http.Request) error {
	response, err := client.Fetch(request)
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}

func leakedFunction() error {
	response, err := remote.Get("https://example.com")
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}

func closed(client *remote.Client, request *http.Request) error {
	response, err := client.Fetch(request)
	if err != nil { return err }
	defer response.Body.Close()
	return nil
}

func passedInside(client *remote.Client, request *http.Request) error {
	response, err := client.FetchLogged(request)
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}

func closedInside(client *remote.Client, request *http.Request) error {
	response, err := client.FetchClosed(request)
	if err != nil { return err }
	_ = response.StatusCode
	return nil
}
`
	path := filepath.Join(root, "sample.go")
	writeFixture(t, path, input)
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
				"http-response-body-not-closed": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || result.Files[0].Path != path {
		t.Fatalf("imported wrapper result = %#v", result.Files)
	}
	got := httpResponseDiagnosticFunctions(t, input, result.Files[0].Diagnostics)
	want := []string{"leaked", "leakedFunction", "passedInside"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("imported wrapper diagnostics = %#v, want %#v", got, want)
	}
}

func httpResponseDiagnosticFunctions(
	t *testing.T,
	input string,
	diagnostics []rules.Diagnostic,
) []string {
	t.Helper()
	result := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		if diagnostic.RuleID != "http-response-body-not-closed" ||
			diagnostic.Range.End - diagnostic.Range.Start != len("response") ||
			input[diagnostic.Range.Start:diagnostic.Range.End] != "response" {
			t.Fatalf("diagnostic = %#v", diagnostic)
		}
		start := strings.LastIndex(input[:diagnostic.Range.Start], "\nfunc ")
		if start < 0 {
			t.Fatalf("diagnostic outside a function: %#v", diagnostic)
		}
		name := input[start + len("\nfunc "):]
		if strings.HasPrefix(name, "(") {
			name = name[strings.Index(name, ")") + 2:]
		}
		result = append(result, name[:strings.IndexAny(name, "(")])
	}
	return result
}

func TestHTTPResponseBodyNotClosedFollowsResponseHelpers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/httpresponsehelpers\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "remote", "remote.go"),
		`package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
)

var kept *http.Response
func Close(response *http.Response) { response.Body.Close() }
func Drain(response *http.Response) error { defer response.Body.Close(); _, err := io.Copy(io.Discard, response.Body); return err }
func CloseVia(response *http.Response) { Close(response) }
func CloseBody(body io.ReadCloser) { body.Close() }
func CloseBodyVia(response *http.Response) { CloseBody(response.Body) }
func CloseOnFailure(response *http.Response) error {
	if response.StatusCode != http.StatusOK { response.Body.Close(); return errors.New("status") }
	return nil
}
func CloseUnlessNil(response *http.Response) { if response == nil { return }; response.Body.Close() }
func Read(response *http.Response) ([]byte, error) {
	defer fmt.Println(response.Status); response.Body.Read(nil); return io.ReadAll(response.Body)
}
func ReadVia(response *http.Response) { Read(response) }
func Status(response *http.Response) {
	log.Println(response.StatusCode, response.Cookies(), response.ProtoAtLeast(1, 1))
}
func Keep(response *http.Response) { kept = response }
func Replace(response *http.Response) { response.Body = io.NopCloser(strings.NewReader("")) }
func Write(response *http.Response, writer io.Writer) { response.Write(writer) }
func Address(response *http.Response) { _ = &response }
func Copy(response *http.Response) { copied := *response; _ = copied }
func Alias(response *http.Response) { body := response.Body; _ = body }
func Rebind(response *http.Response, other *http.Response) { response = other; response.Body.Close() }
func Keeper(body io.ReadCloser) { go body.Close() }
func KeepBody(response *http.Response) { Keeper(response.Body) }
func Limit(response *http.Response) { http.MaxBytesReader(nil, response.Body, 1) }
func Switch(response *http.Response) {
	switch response.Body {
	}
}
func Method(response *http.Response) { close := response.Body.Close; _ = close }
func Partial(body io.ReadCloser, now bool) { if now { body.Close() } }
func PartialBody(response *http.Response) { Partial(response.Body, true) }
func Erase(value any) { _ = value }
func EraseVia(response *http.Response) { Erase(response) }
func Dynamic(response *http.Response, use func(*http.Response)) { use(response) }
func Body(response *http.Response, use func(io.ReadCloser)) { use(response.Body) }
func Wrap(response *http.Response) *http.Response {
	Status(response)
	return response
}
type Transport struct{ Base *http.Transport }
func (t Transport) RoundTrip(request *http.Request) (*http.Response, error) {
	return t.Base.RoundTrip(request)
}
type Middleware struct{ Next http.RoundTripper }
func (m Middleware) RoundTrip(request *http.Request) (*http.Response, error) {
	return m.Next.RoundTrip(request)
}
type Fresh struct{}
func (Fresh) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
}
func Format(response *http.Response) { fmt.Println(response.Body) }
func CloseAll(bodies ...io.ReadCloser) {
	for _, body := range bodies { body.Close() }
}
func CloseAllVia(response *http.Response) { CloseAll(response.Body) }
func FetchErased(request *http.Request) (*http.Response, error) {
	response, err := http.DefaultClient.Do(request)
	if err != nil { return nil, err }
	Erase(response)
	return response, nil
}
func Fetch(request *http.Request) (*http.Response, error) {
	response, err := http.DefaultClient.Do(request)
	if err != nil { return nil, err }
	Status(response)
	return response, nil
}
func Forward(response *http.Response) { http.Post("u", "t", response.Body) }
func ForwardClient(response *http.Response, client *http.Client) { client.Post("u", "t", response.Body) }
func ForwardRequest(response *http.Response) error {
	request, err := http.NewRequest(http.MethodPost, "u", response.Body)
	if err != nil { return err }
	_, err = http.DefaultClient.Do(request)
	return err
}
func ForwardContext(response *http.Response, ctx context.Context) {
	http.NewRequestWithContext(ctx, http.MethodPost, "u", response.Body)
}
func Decode(response *http.Response) { json.NewDecoder(io.NopCloser(response.Body)).Decode(nil) }
func finish(body io.Reader) { if closer, ok := body.(io.Closer); ok { closer.Close() } }
func Finish(response *http.Response) { finish(response.Body) }
func finishVar(body io.ReadCloser) { var closer io.Closer = body; closer.Close() }
func FinishVar(response *http.Response) { finishVar(response.Body) }
func closeQuietly(close func() error) { close() }
func closeValue(body io.ReadCloser) { defer closeQuietly(body.Close) }
func FinishValue(response *http.Response) { closeValue(response.Body) }
func CloseByAddress(body io.ReadCloser) { closePointer(&body) }
func closeCalled(body io.ReadCloser) { closer := body.Close; closer() }
func FinishCalled(response *http.Response) { closeCalled(response.Body) }
func closePointer(body *io.ReadCloser) { (*body).Close() }
func closeAddress(body io.ReadCloser) { closePointer(&body) }
func FinishAddress(response *http.Response) { closeAddress(response.Body) }
func StoreValue(value http.Response) { _ = value }
func readBody(body io.ReadCloser) { for body != nil { io.ReadAll(body) } }
func ReadBody(response *http.Response) { readBody(response.Body) }
func CloseAsync(response *http.Response) { go response.Body.Close() }
func CloseLater(response *http.Response) { func() { response.Body.Close() }() }
func Send(response *http.Response, sent chan<- *http.Response) { sent <- response }
func Recurse(response *http.Response, depth int) { if depth > 0 { Recurse(response, depth - 1) } }
func Ping(response *http.Response, depth int) { if depth > 0 { Pong(response, depth - 1) } }
func Pong(response *http.Response, depth int) { Ping(response, depth) }
type Holder struct{ Response *http.Response }
func (h *Holder) Store(response *http.Response) { h.Response = response }
func (*Holder) Done(response *http.Response) { response.Body.Close() }
func (*Holder) Peek(response *http.Response) { _ = response.StatusCode }
func CloseGeneric[T any](response *http.Response, _ T) { response.Body.Close() }
func PeekGeneric[T any](response *http.Response, _ T) { _ = response.StatusCode }
type Box[T any] struct{}
func (Box[T]) Done(response *http.Response) { response.Body.Close() }
func (Box[T]) Peek(response *http.Response) { _ = response.StatusCode }
`,
	)
	input := `package sample

import (
	"fmt"
	"io"
	"net/http"

	"example.com/httpresponsehelpers/remote"
)

func closeLocal(response *http.Response) { defer response.Body.Close() }
type checked struct{ base *http.Transport }
func (t checked) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := t.base.RoundTrip(request)
	if err != nil { return nil, err }
	if response.StatusCode == http.StatusOK { return response, nil }
	response.Body.Close()
	return &http.Response{StatusCode: http.StatusBadGateway, Body: http.NoBody}, nil
}
type retry struct{ base *http.Transport }
func (t retry) RoundTrip(request *http.Request) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		response, err := t.base.RoundTrip(request)
		if err != nil { return nil, err }
		if response.StatusCode < 500 || attempt == 2 { return response, nil }
		response.Body.Close()
	}
}
func readLocal(response *http.Response) { io.ReadAll(response.Body) }
func dereferenced() (http.Response, error) {
	response, err := http.Get("https://example.com")
	if err != nil { return http.Response{}, err }
	return *response, nil
}
`
	want := make([]string, 0)
	for index, current := range
		[]struct {
			acquisition string
			statement string
			reported bool
		}{
			{"", "remote.Close(response)", false},
			{"", "remote.Drain(response)", false},
			{"", "remote.CloseVia(response)", false},
			{"", "remote.CloseBodyVia(response)", false},
			{"", "closeLocal(response)", false},
			{"", "remote.CloseOnFailure(response)", false},
			{"", "remote.CloseUnlessNil(response)", false},
			{"", "remote.Read(response)", true},
			{"", "remote.ReadVia(response)", true},
			{"", "remote.Status(response)", true},
			{"", "readLocal(response)", true},
			{"", "remote.Wrap(response)", false},
			{"", "remote.CloseAll(response.Body)", false},
			{"", "remote.Format(response)", true},
			{"base.RoundTrip(request)", "_ = response.StatusCode", true},
			{
				"remote.Transport{Base: base}.RoundTrip(request)",
				"_ = response.StatusCode",
				true,
			},
			{"next.RoundTrip(request)", "_ = response.StatusCode", false},
			{
				"remote.Middleware{Next: next}.RoundTrip(request)",
				"_ = response.StatusCode",
				false,
			},
			{"remote.Fresh{}.RoundTrip(request)", "_ = response.StatusCode", false},
			{"remote.Fetch(request)", "_ = response.StatusCode", true},
			{"remote.FetchErased(request)", "_ = response.StatusCode", false},
			{"fetch(request)", "_ = response.StatusCode", false},
			{"", "remote.Keep(response)", false},
			{"", "remote.Replace(response)", false},
			{"", "remote.Write(response, writer)", false},
			{"", "remote.Address(response)", false},
			{"", "remote.Copy(response)", false},
			{"", "remote.Alias(response)", false},
			{"", "remote.Rebind(response, nil)", false},
			{"", "remote.KeepBody(response)", false},
			{"", "remote.PartialBody(response)", false},
			{"", "remote.EraseVia(response)", false},
			{"", "remote.Dynamic(response, use)", false},
			{"", "remote.Body(response, useBody)", false},
			{"", "remote.Limit(response)", false},
			{"", "remote.Switch(response)", false},
			{"", "remote.Method(response)", false},
			{"", "remote.CloseAllVia(response)", false},
			{"", "remote.Erase(response)", false},
			{"", "remote.Forward(response)", false},
			{"", "remote.ForwardClient(response, nil)", false},
			{"", "remote.ForwardRequest(response)", false},
			{"", "remote.ForwardContext(response, nil)", false},
			{"", "remote.Decode(response)", false},
			{"", "remote.Finish(response)", false},
			{"", "remote.FinishVar(response)", false},
			{"", "remote.CloseAsync(response)", false},
			{"", "remote.CloseLater(response)", false},
			{"", "remote.Send(response, nil)", false},
			{"", "remote.Recurse(response, 1)", false},
			{"", "remote.Ping(response, 1)", false},
			{"", "(&remote.Holder{}).Store(response)", false},
			{"", "(&remote.Holder{}).Done(response)", false},
			{"", "remote.CloseGeneric(response, 0)", false},
			{"", "remote.Box[int]{}.Done(response)", false},
			{"", "http.Post(\"u\", \"t\", response.Body)", false},
			{
				"",
				"(*http.Client).Post(http.DefaultClient, \"u\", \"t\", response.Body)",
				false,
			},
			{"", "clone := *response; _ = &clone", false},
			{"", "var clone = *response; _ = clone", false},
			{"", "_ = []http.Response{*response}", false},
			{"", "remote.FinishValue(response)", false},
			{"", "remote.CloseByAddress(response.Body)", false},
			{"", "remote.FinishCalled(response)", false},
			{"", "remote.FinishAddress(response)", false},
			{"", "remote.StoreValue(*response)", false},
			{"", "make(chan http.Response, 1) <- *response", false},
			{"", "fmt.Println(*response)", true},
			{"", "remote.ReadBody(response)", true},
			{"", "use(response)", false},
			{"", "(&remote.Holder{}).Peek(response)", true},
			{"", "remote.PeekGeneric(response, 0)", true},
			{"", "remote.Box[int]{}.Peek(response)", true},
		} {
		if current.acquisition == "" {
			current.acquisition = `http.Get("https://example.com")`
		}
		input += fmt.Sprintf(
			"\nfunc case%d(writer io.Writer, use func(*http.Response), useBody func(io.ReadCloser), base *http.Transport, next http.RoundTripper, request *http.Request, fetch func(*http.Request) (*http.Response, error)) error {\n\tresponse, err := %s\n\tif err != nil { return err }\n\t%s\n\treturn nil\n}\n",
			index,
			current.acquisition,
			current.statement,
		)
		if current.reported {
			want = append(want, fmt.Sprintf("case%d", index))
		}
	}
	path := filepath.Join(root, "sample.go")
	writeFixture(t, path, input)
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
				"http-response-body-not-closed": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || result.Files[0].Path != path {
		t.Fatalf("response helper result = %#v", result.Files)
	}
	got := httpResponseDiagnosticFunctions(t, input, result.Files[0].Diagnostics)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("response helper diagnostics = %#v, want %#v", got, want)
	}
}

// TestHTTPResponseBodyNotClosedReadsShortCircuitClosesAsConditional
// covers a body Close on the right of && or || in one control-flow node,
// which runs only when the left operand does not decide the result, so
// the body stays open on the other path. A Close on the left, or one
// behind a left operand that proves the response or its body nil when
// it skips the Close, chained, reversed or negated, closes it.
func TestHTTPResponseBodyNotClosedReadsShortCircuitClosesAsConditional(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

func use(bool) {}

func andClose(flag bool) {
	andResponse, err := http.Get("https://example.com/and")
	if err != nil { return }
	_ = flag && andResponse.Body.Close() == nil
}

func orClose(flag bool) {
	orResponse, err := http.Get("https://example.com/or")
	if err != nil { return }
	_ = flag || orResponse.Body.Close() == nil
}

func argumentClose(flag bool) {
	argumentResponse, err := http.Get("https://example.com/argument")
	if err != nil { return }
	use(flag && argumentResponse.Body.Close() == nil)
}

func returnClose(flag bool) bool {
	returnResponse, err := http.Get("https://example.com/return")
	if err != nil { return false }
	return flag && returnResponse.Body.Close() == nil
}

func conditionClose(flag bool) {
	conditionResponse, err := http.Get("https://example.com/condition")
	if err != nil { return }
	if flag && conditionResponse.Body.Close() == nil { return }
}

func otherGuard(other *http.Response) {
	otherResponse, err := http.Get("https://example.com/other")
	if err != nil { return }
	_ = other == nil || otherResponse.Body.Close() == nil
}

func invertedGuard() {
	invertedResponse, err := http.Get("https://example.com/inverted")
	if err != nil { return }
	_ = invertedResponse.Body == nil && invertedResponse.Body.Close() == nil
}

func leftClose(flag bool) {
	leftResponse, err := http.Get("https://example.com/left")
	if err != nil { return }
	_ = leftResponse.Body.Close() == nil && flag
}

func responseGuardOr() {
	orGuard, err := http.Get("https://example.com/or-guard")
	if err != nil { return }
	_ = orGuard == nil || orGuard.Body.Close() == nil
}

func responseGuardAnd() {
	andGuard, err := http.Get("https://example.com/and-guard")
	if err != nil { return }
	_ = andGuard != nil && andGuard.Body.Close() == nil
}

func bodyGuardOr() {
	bodyOrGuard, err := http.Get("https://example.com/body-or")
	if err != nil { return }
	_ = bodyOrGuard.Body == nil || bodyOrGuard.Body.Close() == nil
}

func bodyGuardAnd() {
	bodyAndGuard, err := http.Get("https://example.com/body-and")
	if err != nil { return }
	_ = (bodyAndGuard.Body) != nil && bodyAndGuard.Body.Close() == nil
}

func chainedGuard() {
	chainedGuard, err := http.Get("https://example.com/chained")
	if err != nil { return }
	_ = chainedGuard != nil && chainedGuard.Body != nil && chainedGuard.Body.Close() == nil
}

func reversedGuard() {
	reversedGuard, err := http.Get("https://example.com/reversed")
	if err != nil { return }
	_ = nil != reversedGuard && reversedGuard.Body.Close() == nil
}

func negatedGuard() {
	negatedGuard, err := http.Get("https://example.com/negated")
	if err != nil { return }
	_ = !(negatedGuard == nil) && negatedGuard.Body.Close() == nil
}

func chainedBodyGuard() {
	chainedBody, err := http.Get("https://example.com/chained-body")
	if err != nil { return }
	_ = chainedBody == nil || chainedBody.Body == nil || chainedBody.Body.Close() != nil
}

func reversedBodyGuard() {
	reversedBody, err := http.Get("https://example.com/reversed-body")
	if err != nil { return }
	_ = nil == reversedBody.Body || reversedBody.Body.Close() != nil
}

func negatedBodyGuard() {
	negatedBody, err := http.Get("https://example.com/negated-body")
	if err != nil { return }
	_ = !(negatedBody.Body == nil) && negatedBody.Body.Close() == nil
}

func partialGuard(flag bool) {
	partialResponse, err := http.Get("https://example.com/partial")
	if err != nil { return }
	_ = flag && partialResponse != nil && partialResponse.Body.Close() == nil
}

func negatedWrongGuard() {
	negatedWrongResponse, err := http.Get("https://example.com/negated-wrong")
	if err != nil { return }
	_ = !(negatedWrongResponse != nil) && negatedWrongResponse.Body.Close() == nil
}
`
	result := runHTTPResponseBodyNotClosed(t, input, "go1.25")
	want := []string{
		"andResponse",
		"orResponse",
		"argumentResponse",
		"returnResponse",
		"conditionResponse",
		"otherResponse",
		"invertedResponse",
		// A guard that proves nothing when the Close is skipped, behind
		// another operand or negated the wrong way, leaves it conditional.
		"partialResponse",
		"negatedWrongResponse",
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("http-response-body-not-closed short-circuit result = %#v", result)
	}
	for index, name := range want {
		diagnostic := result.Files[0].Diagnostics[index]
		start := strings.Index(input, name + ", err")
		if diagnostic.RuleID != "http-response-body-not-closed" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(name) {
			t.Fatalf("diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

// TestHTTPResponseBodyNotClosedAcceptsBodyNilGuardBeforeHelper covers a
// closing helper on the right of && or ||. The helper closes the body on
// every path only behind a left operand that proves the response or its
// own body nil whenever it skips the helper, as a direct Close does,
// chained, reversed or negated; a guard behind another operand, one
// negated the wrong way, a guard on another response's body, one that
// lets only a nil body through, or a comparison with something other
// than nil leaves the close conditional.
func TestHTTPResponseBodyNotClosedAcceptsBodyNilGuardBeforeHelper(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

func closeBody(response *http.Response) bool { return response.Body.Close() == nil }

func helperClose() {
	helperResponse, err := http.Get("https://example.com/helper")
	if err != nil { return }
	_ = closeBody(helperResponse)
}

func flagClose(flag bool) {
	flagResponse, err := http.Get("https://example.com/flag")
	if err != nil { return }
	_ = flag && closeBody(flagResponse)
}

func bodyGuardAnd() {
	bodyAndResponse, err := http.Get("https://example.com/body-and")
	if err != nil { return }
	_ = bodyAndResponse.Body != nil && closeBody(bodyAndResponse)
}

func bodyGuardOr() {
	bodyOrResponse, err := http.Get("https://example.com/body-or")
	if err != nil { return }
	_ = bodyOrResponse.Body == nil || closeBody(bodyOrResponse)
}

func bodyGuardParenthesized() bool {
	parenthesizedResponse, err := http.Get("https://example.com/parenthesized")
	if err != nil { return false }
	return (parenthesizedResponse.Body) != nil && closeBody(parenthesizedResponse)
}

func bodyGuardCondition() {
	conditionResponse, err := http.Get("https://example.com/condition")
	if err != nil { return }
	if conditionResponse.Body == nil || closeBody(conditionResponse) { return }
}

func responseGuardAnd() {
	responseAndResponse, err := http.Get("https://example.com/response-and")
	if err != nil { return }
	_ = responseAndResponse != nil && closeBody(responseAndResponse)
}

func responseGuardParenthesized() {
	responseOrResponse, err := http.Get("https://example.com/response-or")
	if err != nil { return }
	_ = (responseOrResponse) == nil || closeBody(responseOrResponse)
}

func chainedGuardAnd() {
	chainedAndResponse, err := http.Get("https://example.com/chained-and")
	if err != nil { return }
	_ = chainedAndResponse != nil && chainedAndResponse.Body != nil && closeBody(chainedAndResponse)
}

func reversedBodyGuard() {
	reversedBodyResponse, err := http.Get("https://example.com/reversed-body")
	if err != nil { return }
	_ = nil != reversedBodyResponse.Body && closeBody(reversedBodyResponse)
}

func negatedBodyGuard() {
	negatedBodyResponse, err := http.Get("https://example.com/negated-body")
	if err != nil { return }
	_ = !(negatedBodyResponse.Body == nil) && closeBody(negatedBodyResponse)
}

func chainedGuardOr() {
	chainedOrResponse, err := http.Get("https://example.com/chained-or")
	if err != nil { return }
	_ = chainedOrResponse == nil || chainedOrResponse.Body == nil || closeBody(chainedOrResponse)
}

func reversedResponseGuard() {
	reversedResponse, err := http.Get("https://example.com/reversed")
	if err != nil { return }
	_ = nil != reversedResponse && closeBody(reversedResponse)
}

func otherBodyGuard(other *http.Response) {
	otherResponse, err := http.Get("https://example.com/other")
	if err != nil { return }
	_ = other.Body != nil && closeBody(otherResponse)
}

func invertedBodyGuard() {
	invertedResponse, err := http.Get("https://example.com/inverted")
	if err != nil { return }
	_ = invertedResponse.Body == nil && closeBody(invertedResponse)
}

func comparedBodyGuard(other *http.Response) {
	comparedResponse, err := http.Get("https://example.com/compared")
	if err != nil { return }
	_ = comparedResponse.Body != other.Body && closeBody(comparedResponse)
}

func nestedBodyGuard(flag bool) {
	nestedResponse, err := http.Get("https://example.com/nested")
	if err != nil { return }
	_ = nestedResponse.Body != nil && (flag && closeBody(nestedResponse))
}

func partialBodyGuard(flag bool) {
	partialResponse, err := http.Get("https://example.com/partial")
	if err != nil { return }
	_ = flag && partialResponse.Body != nil && closeBody(partialResponse)
}

func negatedWrongBodyGuard() {
	negatedWrongResponse, err := http.Get("https://example.com/negated-wrong")
	if err != nil { return }
	_ = !(negatedWrongResponse.Body != nil) && closeBody(negatedWrongResponse)
}
`
	result := runHTTPResponseBodyNotClosed(t, input, "go1.25")
	want := []string{
		"flagResponse",
		"otherResponse",
		"invertedResponse",
		"comparedResponse",
		"nestedResponse",
		"partialResponse",
		"negatedWrongResponse",
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("http-response-body-not-closed body guard result = %#v", result)
	}
	for index, name := range want {
		diagnostic := result.Files[0].Diagnostics[index]
		start := strings.Index(input, name + ", err")
		if diagnostic.RuleID != "http-response-body-not-closed" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(name) {
			t.Fatalf("diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}
