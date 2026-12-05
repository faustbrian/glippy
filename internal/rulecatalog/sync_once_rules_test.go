package rulecatalog_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestPanickingSyncOnceReportsPanicsAndMustCalls(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"regexp"
	"sync"
	"text/template"
)

var (
	once      sync.Once
	pattern   *regexp.Regexp
	page      *template.Template
	fixed     *regexp.Regexp
	ready     bool
	generic   int
)

func Must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

func parse() (int, error) { return 1, nil }

func load(source, expression string) {
	once.Do(func() {
		if source == "" {
			panic("missing source") //@ diag explicit panic
		}
		pattern = regexp.MustCompile(expression) //@ diag non-constant pattern
		page = template.Must(template.New("page").Parse(source)) //@ diag template.Must
		generic = Must(parse()) //@ diag generic Must
		fixed = regexp.MustCompile("^[a-z]+$")
		defer func() {
			if recover() != nil {
				panic("nested literal")
			}
		}()
		ready = true
	})
	retry := sync.OnceFunc(func() { panic("repeats on every call") })
	_ = retry
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"panicking-sync-once",
		map[string]string{"sample.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("panicking-sync-once lines = %v, want %v (%v)", got, want, messages)
	}
	if message := messages["sample.go:32"];
		message !=
			"regexp.MustCompile can panic inside sync.Once.Do, which then marks the Once done and never runs it again | regexp.MustCompile(expression)" {
		t.Fatalf("panicking-sync-once message = %q", message)
	}
}

func TestOnceCachedErrorReportsCachedInitializationErrors(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"sample.go": `package sample

import (
	"errors"
	"sync"
)

type Client struct{}

func dial(string) (*Client, error) { return &Client{}, nil }

var (
	clientOnce sync.Once
	client     *Client
	clientErr  error
)

func Connect(address string) (*Client, error) {
	clientOnce.Do(func() {
		client, clientErr = dial(address) //@ diag package variable
	})
	return client, clientErr
}

type service struct {
	once sync.Once
	conn *Client
}

func newService(address string) func() (*Client, error) {
	var s service
	var connectErr error
	return func() (*Client, error) {
		s.once.Do(func() {
			s.conn, connectErr = dial(address) //@ diag captured from the outer function
		})
		return s.conn, connectErr
	}
}

func closeOnce(once *sync.Once, closer func() error) func() error {
	var closeErr error
	return func() error {
		once.Do(func() { closeErr = closer() })
		return closeErr
	}
}

func perCall(once *sync.Once, address string) (*Client, error) {
	var local *Client
	var err error
	once.Do(func() { local, err = dial(address) })
	return local, err
}

var (
	unreadOnce sync.Once
	unread     *Client
	unreadErr  error
)

func Warm(address string) {
	unreadOnce.Do(func() { unread, unreadErr = dial(address) })
}

var (
	innerOnce sync.Once
	inner     *Client
)

func Inner(address string) *Client {
	innerOnce.Do(func() {
		var err error
		inner, err = dial(address)
		_ = errors.Unwrap(err)
	})
	return inner
}
`,
		"sample_test.go": `package sample

import "sync"

var (
	fixtureOnce sync.Once
	fixture     *Client
	fixtureErr  error
)

func sharedFixture() (*Client, error) {
	fixtureOnce.Do(func() { fixture, fixtureErr = dial("test") })
	return fixture, fixtureErr
}
`,
	}
	got, want, messages := runAnnotatedRule(t, "once-cached-error", files)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("once-cached-error lines = %v, want %v (%v)", got, want, messages)
	}
	if message := messages["sample.go:20"];
		message !=
			"clientErr keeps the first error from sync.Once.Do, so every later caller gets it even after a transient failure | clientErr" {
		t.Fatalf("once-cached-error message = %q", message)
	}
}

func TestSyncOnceRulesMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for id, preset := range
		map[string]rules.Preset{
			"panicking-sync-once": rules.PresetRestriction,
			"once-cached-error": rules.PresetSuspicious,
		} {
		rule, found := registry.Lookup(id)
		if !found {
			t.Fatalf("%s is not registered", id)
		}
		metadata := rule.Metadata()
		if metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{preset}) ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			len(metadata.Examples) != 1 {
			t.Fatalf("%s metadata = %#v", id, metadata)
		}
	}
}
