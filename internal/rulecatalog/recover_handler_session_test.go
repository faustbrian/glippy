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

// TestNamedRecoverHandlersInVariantFilesMatchInSessions defines a root's
// recover handler in build-variant files. A package session leaves root
// facts to the tiers, whose return states skip variant files, so the
// tiers must record the handler themselves to match a cold run.
func TestNamedRecoverHandlersInVariantFilesMatchInSessions(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/variantrecover\n\ngo 1.26.0\n",
	)
	for name, constraint := range
		map[string]string{"handler_unix.go": "unix", "handler_other.go": "!unix"} {
		writeFixture(
			t,
			filepath.Join(root, name),
			"//go:build " +
				constraint +
				"\n\npackage sample\n\nfunc handler() { _ = recover() }\n",
		)
	}
	input := `package sample

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

type Value struct{}

var mu sync.Mutex

func Lookup(found bool) (*Value, error) {
	defer handler()
	if !found { return nil, errors.New("missing") }
	return &Value{}, nil
}

func LockedLookup(found bool) (*Value, error) {
	mu.Lock()
	defer mu.Unlock()
	if !found { return nil, errors.New("missing") }
	return &Value{}, nil
}

func Partial(found bool) (err error) {
	defer handler()
	err = errors.New("partial")
	if found { panic("found") }
	return nil
}

func LockedPartial(found bool) (err error) {
	mu.Lock()
	defer mu.Unlock()
	err = errors.New("partial")
	if found { panic("found") }
	return nil
}

func inspect(found bool) []error {
	value, err := Lookup(found)
	if err == nil && value == nil { println("value") }
	locked, err := LockedLookup(found)
	if err == nil && locked == nil { println("locked") }
	return []error{
		fmt.Errorf("partial: %w", Partial(found)),
		fmt.Errorf("locked partial: %w", LockedPartial(found)),
	}
}

type Client struct{}

func (*Client) Close() error { return nil }
func (*Client) Ping() error { return nil }

func step(explode bool) {
	if explode { panic("step") }
}

func NewClient() (client *Client, err error) {
	defer handler()
	client = &Client{}
	err = errors.New("unavailable")
	step(true)
	return nil, errors.New("unavailable")
}

func guarded(t *testing.T) (*Client, error) {
	native, err := NewClient()
	if err == nil { t.Cleanup(func() { _ = native.Close() }) }
	return native, err
}

func use(t *testing.T) {
	client, _ := guarded(t)
	_ = client.Ping()
}
`
	path := filepath.Join(root, "sample.go")
	writeFixture(t, path, input)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	want := []int{
		strings.Index(input, "locked == nil") + len("locked "),
		strings.Index(input, "LockedPartial(found)),"),
		strings.Index(input, "client, _ :="),
	}
	for name, session := range
		map[string]*analysis.PackageSession{
			"cold": nil,
			"session": analysis.NewPackageSession(),
		} {
		result, err := runFixturePackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"nilness": rules.SeverityWarn,
					"nil-error-wrap": rules.SeverityWarn,
					"resource-not-closed": rules.SeverityWarn,
				},
				SourceGoVersion: "go1.26",
				PackageSession: session,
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
		var got []int
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				got = append(got, diagnostic.Range.Start)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf(
				"%s variant-file handler diagnostics = %v, want %v",
				name,
				got,
				want,
			)
		}
	}
}
