package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func runHTTPClientResponse(
	t *testing.T,
	ruleID string,
	files map[string]string,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/httpclientresponse\n\ngo 1.25.0\n",
	)
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			SourceGoVersion: "go1.25",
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

const httpClientResponseTestFile = `package sample

import (
	"encoding/json"
	"io"
	"net/http"
)

func helper(client *http.Client, request *http.Request) {
	response, err := client.Do(request)
	if err != nil {
		return
	}
	defer response.Body.Close()
	if response.Header.Get("X") == "" {
		return
	}
	_ = json.NewDecoder(response.Body).Decode(new(any))
	_, _ = io.ReadAll(response.Body)
}
`

func TestHTTPResponseStatusNotCheckedReportsUncheckedReads(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"os"
)

type doer interface {
	Do(*http.Request) (*http.Response, error)
}

func decode(client *http.Client, request *http.Request, target any) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	return json.NewDecoder(response.Body).Decode(target)
}

func others(client doer, request *http.Request, file *os.File) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.Header.Get("Content-Type") == "application/xml" {
		return xml.NewDecoder(response.Body).Decode(new(any))
	}
	var buffer bytes.Buffer
	_, _ = buffer.ReadFrom(response.Body)
	if _, err := io.Copy(file, response.Body); err != nil {
		return err
	}
	data, err := io.ReadAll(response.Body)
	_ = data
	return err
}

func get(url string) ([]byte, error) {
	response, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	return io.ReadAll(response.Body)
}
`
	result := runHTTPClientResponse(
		t,
		"http-response-status-not-checked",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"http-response-status-not-checked",
		"http-response-status-not-checked",
		[]string{
			"json.NewDecoder(response.Body)",
			"xml.NewDecoder(response.Body)",
			"buffer.ReadFrom(response.Body)",
			"io.Copy(file, response.Body)",
			"io.ReadAll(response.Body)",
			"io.ReadAll(response.Body)",
		},
	)
	wantMessages := []string{
		"json.NewDecoder reads a response body whose status code is never checked",
		"xml.NewDecoder reads a response body whose status code is never checked",
		"bytes.Buffer.ReadFrom reads a response body whose status code is never checked",
		"io.Copy reads a response body whose status code is never checked",
		"io.ReadAll reads a response body whose status code is never checked",
		"io.ReadAll reads a response body whose status code is never checked",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] ||
			diagnostic.Help !=
				"check StatusCode and handle error statuses before trusting the body" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"http-response-status-not-checked diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestHTTPResponseStatusNotCheckedIgnoresCheckedResponses(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

func checked(client *http.Client, request *http.Request, target any) error {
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

func status(client *http.Client, request *http.Request) ([]byte, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	switch response.Status {
	case "200 OK":
	default:
		return nil, errors.New("status")
	}
	return io.ReadAll(response.Body)
}

func delegated(client *http.Client, request *http.Request) ([]byte, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if err := expectOK(response); err != nil {
		return nil, err
	}
	return io.ReadAll(response.Body)
}

func expectOK(*http.Response) error { return nil }

func drained(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, response.Body)
	return response.Body.Close()
}

func unguarded(client *http.Client, request *http.Request) {
	response, _ := client.Do(request)
	_, _ = io.ReadAll(response.Body)
}

func deferred(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer io.ReadAll(response.Body)
	return response.Body.Close()
}

func readThenCheck(client *http.Client, request *http.Request) ([]byte, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		return nil, errors.New(string(data))
	}
	return data, nil
}

func decodeThenCheck(client *http.Client, request *http.Request, target any) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(response.Body).Decode(target); err != nil || response.StatusCode >= 400 {
		return errors.New("request failed")
	}
	return nil
}

type passThrough struct{ base http.RoundTripper }

func (t passThrough) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := t.base.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	_ = data
	return response, nil
}

type wrapper struct{}

func (wrapper) Do(*http.Request) (*http.Response, error) { return nil, nil }

func concrete(client wrapper, request *http.Request) ([]byte, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(response.Body)
}
`
	result := runHTTPClientResponse(
		t,
		"http-response-status-not-checked",
		map[string]string{"sample.go": input, "sample_test.go": httpClientResponseTestFile},
	)
	if len(result.Files) != 2 {
		t.Fatalf("loaded %d files, want the source and test files", len(result.Files))
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"http-response-status-not-checked negative result = %#v",
				file.Diagnostics,
			)
		}
	}
}

func TestHTTPResponseStatusNotCheckedHandlesDrainsStoresAndHelpers(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io"
	"io/ioutil"
	"net/http"
)

type cache struct{ last *http.Response }

func decode(io.Reader) error { return nil }

func discard(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	_, _ = io.Copy(ioutil.Discard, response.Body)
	_, _ = io.ReadAll(response.Body)
	io.Copy(io.Discard, response.Body)
	return response.Body.Close()
}

func drainChecked(client *http.Client, request *http.Request) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		return err
	}
	return response.Body.Close()
}

func stored(client *http.Client, request *http.Request, c *cache) ([]byte, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	c.last = response
	return io.ReadAll(response.Body)
}

func closure(client *http.Client, request *http.Request) ([]byte, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	ok := func() bool { return response.StatusCode == http.StatusOK }
	_ = ok
	return io.ReadAll(response.Body)
}

func helper(client *http.Client, request *http.Request) ([]byte, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	if err := decode(response.Body); err != nil {
		return nil, err
	}
	return io.ReadAll(response.Body)
}
`
	result := runHTTPClientResponse(
		t,
		"http-response-status-not-checked",
		map[string]string{"sample.go": input},
	)
	diagnostics := result.Files[0].Diagnostics
	want := strings.LastIndex(input, "io.ReadAll(response.Body)")
	if len(diagnostics) != 1 || diagnostics[0].Range.Start != want {
		t.Fatalf("http-response-status-not-checked diagnostics = %#v", diagnostics)
	}
}

func TestHTTPResponseStatusNotCheckedReportsBlankCopiesIntoFiles(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io"
	"net/http"
	"os"
)

func save(client *http.Client, request *http.Request, out *os.File) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(out, response.Body)
	return nil
}
`
	result := runHTTPClientResponse(
		t,
		"http-response-status-not-checked",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"http-response-status-not-checked",
		"http-response-status-not-checked",
		[]string{"io.Copy(out, response.Body)"},
	)
}
