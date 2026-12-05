package rulecatalog_test

import (
	"context"
	"path/filepath"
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
	_, _ = io.Copy(file, response.Body)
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
		"json.NewDecoder reads the response body before its status code is checked",
		"xml.NewDecoder reads the response body before its status code is checked",
		"bytes.Buffer.ReadFrom reads the response body before its status code is checked",
		"io.Copy reads the response body before its status code is checked",
		"io.ReadAll reads the response body before its status code is checked",
		"io.ReadAll reads the response body before its status code is checked",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] ||
			diagnostic.Help !=
				"check StatusCode before decoding, and handle error statuses separately" ||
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

func TestHTTPResponseBodyNotDrainedReportsUnreadBodies(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"encoding/json"
	"errors"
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

func head(client *http.Client, url string) (int, error) {
	response, err := client.Head(url)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	return response.StatusCode, nil
}
`
	result := runHTTPClientResponse(
		t,
		"http-response-body-not-drained",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"http-response-body-not-drained",
		"http-response-body-not-drained",
		[]string{
			"return errors.New(response.Status)",
			"response.Body.Close()",
			"return response.StatusCode, nil",
		},
	)
	deferredMessage := "this return runs the deferred Body.Close on a body that was never read, so its connection is not reused"
	wantMessages := []string{
		deferredMessage,
		"the response body is closed without being read, so its connection is not reused",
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
	result := runHTTPClientResponse(
		t,
		"http-response-body-not-drained",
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
