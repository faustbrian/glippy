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

// TestResourceNotClosedSeesThroughFieldAddressesAndCopies covers an API
// client whose request method passes the address of a timeout field to a
// policy literal, which only borrows the client, so a caller that never
// closes it is reported. A method that may close its copy of the client,
// or hands the copy out, hands the client off.
func TestResourceNotClosedSeesThroughFieldAddressesAndCopies(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/clients\n\ngo 1.26.0\n")
	writeFixture(
		t,
		filepath.Join(root, "api", "api.go"),
		`package api

import (
	"io"
	"net/http"
	"time"
)

type policy struct{ timeout *time.Duration }

type Client struct {
	base string
	http *http.Client
	timeout time.Duration
}

func New(base string) (*Client, error) { return &Client{base: base, http: &http.Client{}}, nil }
func (client *Client) Close() error {
	client.http.CloseIdleConnections()
	return nil
}
func (client *Client) request(path string) ([]byte, error) {
	limits := policy{timeout: &client.timeout}
	_ = limits
	response, err := client.http.Get(client.base + path)
	if err != nil { return nil, err }
	defer response.Body.Close()
	return io.ReadAll(response.Body)
}
func (client *Client) Refresh(reconnect bool) ([]byte, error) {
	peer := *client
	peer.timeout = 25 * time.Second
	data, err := peer.request("/refresh")
	if reconnect { _ = peer.Close() }
	return data, err
}
func (client *Client) Status() ([]byte, error) { return client.request("/status") }
func (client *Client) Detach() *Client {
	peer := *client
	return &peer
}
func (client *Client) Shutdown() error {
	peer := *client
	return peer.Close()
}
`,
	)
	path := filepath.Join(root, "sample.go")
	sample := `package sample

import "example.com/clients/api"

func refresh(reconnect bool) ([]byte, error) {
	client, err := api.New("https://example.test")
	if err != nil { return nil, err }
	return client.Refresh(reconnect)
}

func status() ([]byte, error) {
	client, err := api.New("https://example.test") // want resource-not-closed
	if err != nil { return nil, err }
	return client.Status()
}

func closed() ([]byte, error) {
	client, err := api.New("https://example.test")
	if err != nil { return nil, err }
	defer client.Close()
	return client.Status()
}

func detached() *api.Client {
	client, err := api.New("https://example.test")
	if err != nil { return nil }
	return client.Detach()
}

func shutdown() error {
	client, err := api.New("https://example.test")
	if err != nil { return err }
	return client.Shutdown()
}
`
	writeFixture(t, path, sample)
	want := make(map[string][]int)
	for index, line := range strings.Split(sample, "\n") {
		if _, rule, found := strings.Cut(line, "// want "); found {
			want[rule] = append(want[rule], index + 1)
		}
	}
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
				"resource-not-closed": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.26",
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
		t.Fatalf("client source ownership = %#v", result.Files)
	}
	physical, found := result.Sources.Lookup(path)
	if !found {
		t.Fatal("analyzed source is missing")
	}
	got := make(map[string][]int)
	for _, diagnostic := range result.Files[0].Diagnostics {
		position, valid := physical.Position(diagnostic.Range.Start)
		if !valid {
			t.Fatalf("diagnostic has invalid range: %#v", diagnostic)
		}
		got[diagnostic.RuleID] = append(got[diagnostic.RuleID], position.Line)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("client diagnostics = %#v, want %#v", got, want)
	}
}
