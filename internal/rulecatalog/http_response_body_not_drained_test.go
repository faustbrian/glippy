package rulecatalog_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// runBodyNotDrained runs http-response-body-not-drained over files in a
// module whose go.mod declares goDirective, selecting rules for that
// version the way the command line does.
func runBodyNotDrained(
	t *testing.T,
	goDirective string,
	files map[string]string,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/drain\n\n" + goDirective + "\n",
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	version := "go" + goDirective[len("go "):len(goDirective) - len(".0")]
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"http-response-body-not-drained": rules.SeverityWarn,
			},
			SourceGoVersion: version,
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestHTTPResponseBodyNotDrainedReportsUnreadBodies(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

func deferred(client *http.Client, request *http.Request, target any) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New(response.Status)
	}
	return json.NewDecoder(response.Body).Decode(target)
}

func explicit(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	if response.StatusCode == http.StatusNoContent {
		return response.Body.Close()
	}
	_ = json.NewDecoder(response.Body).Decode(new(any))
	return response.Body.Close()
}

func literal(client *http.Client, request *http.Request) error {
	wrapped, err := client.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = wrapped.Body.Close() }()
	return errors.New(wrapped.Status)
}

func branches(client *http.Client, request *http.Request, verbose bool) error {
	branched, err := client.Do(request)
	if err != nil {
		return err
	}
	if verbose {
		defer branched.Body.Close()
	}
	return errors.New(branched.Status)
}

func later(client *http.Client, request *http.Request) func() []byte {
	closed, err := client.Do(request)
	if err != nil {
		return nil
	}
	read := func() []byte {
		data, _ := io.ReadAll(closed.Body)
		return data
	}
	_ = errors.Join(nil, closed.Body.Close())
	return read
}

func oneBranchReads(client *http.Client, request *http.Request, verbose bool) error {
	partly, err := client.Do(request)
	if err != nil {
		return err
	}
	if verbose {
		_, _ = io.ReadAll(partly.Body)
	}
	return partly.Body.Close()
}

func elseReads(client *http.Client, request *http.Request, verbose bool) error {
	inverse, err := client.Do(request)
	if err != nil {
		return err
	}
	for verbose {
		_, _ = io.ReadAll(inverse.Body)
		verbose = false
	}
	return inverse.Body.Close()
}

func getDo(client *http.Client, url string, method string) (int, error) {
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	other, _ := http.NewRequest(method, url, nil)
	_ = other
	request = request.WithContext(context.Background())
	fetched, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	defer io.Discard.Write(nil)
	defer fetched.Body.Close()
	return fetched.StatusCode, nil
}

func rejected(client *http.Client, url string) (int, error) {
	response, err := client.Get(url)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	return response.StatusCode, nil
}
`
	result := runBodyNotDrained(t, "go 1.26.0", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"http-response-body-not-drained",
		"http-response-body-not-drained",
		[]string{
			"return errors.New(response.Status)",
			"response.Body.Close()",
			"return errors.New(wrapped.Status)",
			"return errors.New(branched.Status)",
			"closed.Body.Close()",
			"partly.Body.Close()",
			"inverse.Body.Close()",
			"return fetched.StatusCode, nil",
			"return response.StatusCode, nil",
		},
	)
	deferredMessage := "this return runs the deferred Body.Close on a body that was never read, so its connection is not reused"
	explicitMessage := "the response body is closed without being read, so its connection is not reused"
	wantMessages := []string{
		deferredMessage,
		explicitMessage,
		deferredMessage,
		deferredMessage,
		explicitMessage,
		explicitMessage,
		explicitMessage,
		deferredMessage,
		deferredMessage,
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] ||
			diagnostic.Help !=
				"drain the body with io.Copy(io.Discard, io.LimitReader(body, limit)) before closing it" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"http-response-body-not-drained diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestHTTPResponseBodyNotDrainedIgnoresReadBodies(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

func drained(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<16))
		return errors.New(response.Status)
	}
	return json.NewDecoder(response.Body).Decode(new(any))
}

func deferredDrain(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	defer drain(response.Body)
	if response.StatusCode != http.StatusOK {
		return errors.New(response.Status)
	}
	return nil
}

func drain(io.Reader) {}

func handedOff(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	return inspect(response)
}

func inspect(*http.Response) error { return nil }

func read(client *http.Client, request *http.Request) ([]byte, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(response.Body)
	closeErr := response.Body.Close()
	return data, errors.Join(err, closeErr)
}

func head(client *http.Client, url string) (int, error) {
	response, err := client.Head(url)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	return response.StatusCode, nil
}

func packageHead(url string) (int, error) {
	response, err := http.Head(url)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	return response.StatusCode, nil
}

func switched(client *http.Client, request *http.Request) error {
	tagged, err := client.Do(request)
	if err != nil {
		return err
	}
	defer tagged.Body.Close()
	switch tagged {
	case nil:
	}
	return nil
}

func replaced(client *http.Client, request *http.Request) error {
	swapped, err := client.Do(request)
	if err != nil {
		return err
	}
	swapped = nil
	_ = swapped
	return nil
}

func drainClosure(client *http.Client, request *http.Request) error {
	drainedAndClosed, err := client.Do(request)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, drainedAndClosed.Body)
		_ = drainedAndClosed.Body.Close()
	}()
	if drainedAndClosed.StatusCode != http.StatusOK {
		return errors.New(drainedAndClosed.Status)
	}
	return nil
}

func closeThenDrainLiteral(client *http.Client, request *http.Request) error {
	separate, err := client.Do(request)
	if err != nil {
		return err
	}
	defer separate.Body.Close()
	defer func() { _, _ = io.Copy(io.Discard, separate.Body) }()
	if separate.StatusCode != http.StatusOK {
		return errors.New(separate.Status)
	}
	return nil
}

func drainLiteralThenClose(client *http.Client, request *http.Request) error {
	reversed, err := client.Do(request)
	if err != nil {
		return err
	}
	defer func() { _, _ = io.Copy(io.Discard, reversed.Body) }()
	defer reversed.Body.Close()
	if reversed.StatusCode != http.StatusOK {
		return errors.New(reversed.Status)
	}
	return nil
}

func headDo(client *http.Client, ctx context.Context, url string) (int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return 0, err
	}
	headed, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	defer headed.Body.Close()
	return headed.StatusCode, nil
}

func headLiteral(client *http.Client, url string) (int, error) {
	request, err := http.NewRequest("HEAD", url, nil)
	if err != nil {
		return 0, err
	}
	literalHead, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	defer literalHead.Body.Close()
	return literalHead.StatusCode, nil
}

func noArguments(request *http.Request, response *http.Response) error {
	reader, err := request.MultipartReader()
	if err != nil {
		return err
	}
	_ = reader
	location, err := response.Location()
	if err != nil {
		return err
	}
	_ = location
	return nil
}

func doExpression(client *http.Client, requests []*http.Request) error {
	indexed, err := client.Do(requests[0])
	if err != nil {
		return err
	}
	defer indexed.Body.Close()
	_, err = io.ReadAll(indexed.Body)
	return err
}

func requestArgs() (context.Context, string, string, io.Reader) {
	return context.Background(), http.MethodGet, "http://localhost", nil
}

func spreadRequest(client *http.Client) error {
	request, err := http.NewRequestWithContext(requestArgs())
	if err != nil {
		return err
	}
	spread, err := client.Do(request)
	if err != nil {
		return err
	}
	defer spread.Body.Close()
	_, err = io.ReadAll(spread.Body)
	return err
}

func nilBody(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	if response.Body == nil {
		return nil
	}
	defer response.Body.Close()
	_, err = io.ReadAll(response.Body)
	return err
}
`
	result := runBodyNotDrained(
		t,
		"go 1.26.0",
		map[string]string{"sample.go": input, "sample_test.go": httpClientResponseTestFile},
	)
	if len(result.Files) != 2 {
		t.Fatalf("loaded %d files, want the source and test files", len(result.Files))
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"http-response-body-not-drained negative result = %#v",
				file.Diagnostics,
			)
		}
	}
}

func TestHTTPResponseBodyNotDrainedSkipsGo127AndLater(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"net/http"
)

func deferred(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New(response.Status)
	}
	return nil
}
`
	for _, directive := range []string{"go 1.25.0", "go 1.26.0"} {
		result := runBodyNotDrained(t, directive, map[string]string{"sample.go": input})
		if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 2 {
			t.Fatalf("%s result = %#v, want 2 diagnostics", directive, result.Files)
		}
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for version, want := range
		map[string]bool{"go1.26": true, "go1.27": false, "go1.28": false} {
		selection, err := registry.ResolveConfiguredForGoVersion(
			rules.PresetCorrectness,
			map[string]rules.Severity{
				"http-response-body-not-drained": rules.SeverityWarn,
			},
			nil,
			version,
		)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, selected := range selection {
			found = found || selected.ID == "http-response-body-not-drained"
		}
		if found != want {
			t.Fatalf(
				"%s selects http-response-body-not-drained = %v, want %v",
				version,
				found,
				want,
			)
		}
	}
}
