package rulecatalog_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func runUnescapedURLSegment(t *testing.T, files map[string]string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/unescapedurl\n\ngo 1.25.0\n",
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
			Overrides: map[string]rules.Severity{
				"unescaped-url-segment": rules.SeverityWarn,
			},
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

func TestUnescapedURLSegmentReportsRawSegments(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"fmt"
	"net/http"
)

type client struct {
	base string
	http *http.Client
}

func (c client) track(ctx context.Context) error {
	_, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/shipments/"+tracking(), nil)
	if err != nil {
		return err
	}
	_, err = http.NewRequest(http.MethodGet, fmt.Sprintf("%s/postcodes/%s?country=%v", c.base, postal(), country()), nil)
	if err != nil {
		return err
	}
	endpoint := "https://example.com/labels/" + label() + "/pdf"
	_, err = c.http.Get(endpoint)
	if err != nil {
		return err
	}
	_, err = http.Post("https://example.com/v1/"+(account()), "text/plain", nil)
	if err != nil {
		return err
	}
	_, err = http.NewRequestWithContext(ctx, http.MethodGet, c.base+suffix(), nil)
	return err
}

func tracking() string { return "" }

func postal() string { return "" }

func country() string { return "" }

func label() string { return "" }

func account() string { return "" }

func suffix() string { return "" }
`
	result := runUnescapedURLSegment(t, map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"unescaped-url-segment",
		"unescaped-url-segment",
		[]string{"tracking()", "postal()", "country()", "label()", "account()", "suffix()"},
	)
	wantMessages := []string{
		"tracking() is inserted into the request URL without escaping",
		"postal() is inserted into the request URL without escaping",
		"country() is inserted into the request URL without escaping",
		"label() is inserted into the request URL without escaping",
		"account() is inserted into the request URL without escaping",
		"suffix() is inserted into the request URL without escaping",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] ||
			diagnostic.Help !=
				"escape the value with url.PathEscape for a path segment or url.QueryEscape or url.Values for a query" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("unescaped-url-segment diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestUnescapedURLSegmentIgnoresEscapedAndSafeSegments(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

type ShipmentID string

type client struct {
	base string
	version string
}

func (c client) requests(ctx context.Context, trackingNumber, domain, port string, id ShipmentID, page int, query url.Values) {
	_, _ = http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/shipments/"+url.PathEscape(trackingNumber), nil)
	_, _ = http.NewRequest(http.MethodGet, c.base+"/search?q="+url.QueryEscape(trackingNumber), nil)
	_, _ = http.NewRequest(http.MethodGet, c.base+"/search?"+query.Encode(), nil)
	_, _ = http.NewRequest(http.MethodGet, "https://"+domain+":"+port+"/.well-known/x", nil)
	_, _ = http.NewRequest(http.MethodGet, c.base+"/"+c.version+"/items", nil)
	_, _ = http.NewRequest(http.MethodGet, c.base+"/shipments/"+string(id)+"/x", nil)
	_, _ = http.NewRequest(http.MethodGet, c.base+"/shipments/"+strconv.Itoa(page), nil)
	_, _ = http.NewRequest(http.MethodGet, fmt.Sprintf("%s/pages/%d", c.base, page), nil)
	escaped := url.PathEscape(trackingNumber)
	_, _ = http.NewRequest(http.MethodGet, c.base+"/shipments/"+escaped, nil)
	_, _ = http.NewRequest(http.MethodGet, trackingNumber, nil)
	_, _ = http.Get(c.base + "/health")
	target := c.base + "/x/"
	target += trackingNumber
	_, _ = http.Get(target)
	_ = fmt.Sprintf("%s/%s", c.base, trackingNumber)
}

func typed(id ShipmentID) {
	_, _ = http.Get("https://example.com/shipments/" + string(id))
	_, _ = http.Get(fmt.Sprintf("https://example.com/shipments/%s", id))
}
`
	testInput := `package sample

import "net/http"

func helper(id string) { _, _ = http.Get("https://example.com/x/" + id) }
`
	result := runUnescapedURLSegment(
		t,
		map[string]string{"sample.go": input, "sample_test.go": testInput},
	)
	if len(result.Files) != 2 {
		t.Fatalf("loaded %d files, want the source and test files", len(result.Files))
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("unescaped-url-segment negative result = %#v", file.Diagnostics)
		}
	}
}
