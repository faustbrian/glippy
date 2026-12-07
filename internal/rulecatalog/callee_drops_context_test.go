package rulecatalog_test

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// calleeDropsContextFiles is a module with a second, replaced module beside
// it. Callees live in store and zhelper; callers live in use.
func calleeDropsContextFiles() map[string]string {
	return map[string]string{
		"go.mod": "module example.com/annotated\n\ngo 1.25.0\n\nrequire example.com/other v0.0.0\n\nreplace example.com/other => ./other\n",
		"other/go.mod": "module example.com/other\n\ngo 1.25.0\n",
		"other/other.go": `package other

import "context"

func Refresh() error {
	return load(context.Background())
}

func load(context.Context) error { return nil }
`,
		"store/store.go": `package store

import (
	"context"
	"net/http"
	"time"

	"example.com/annotated/zhelper"
	"example.com/other"
)

type Store struct{ ctx context.Context }

func (s *Store) Load(ctx context.Context) error { return nil }

// Refresh starts its own root context directly.
func Refresh() error {
	return (&Store{}).Load(context.Background())
}

// Pending uses TODO.
func Pending() error {
	return (&Store{}).Load(context.TODO())
}

// Timed derives from a new root, so it still drops the caller's context.
func Timed() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return (&Store{}).Load(ctx)
}

// Warm reaches a root through a helper in another package of the module,
// one whose path sorts after this package.
func Warm() error { return zhelper.Refresh() }

// Wrap calls a function of another module that starts a root context.
func Wrap() error { return other.Refresh() }

// Reload reaches it through a method.
func (s *Store) Reload() error { return s.reset() }

func (s *Store) reset() error { return Pending() }

// Detach takes a context and detaches on purpose.
func Detach(ctx context.Context) error {
	return (&Store{}).Load(context.WithoutCancel(ctx))
}

// Owned uses the context stored in its receiver.
func (s *Store) Owned() error { return s.Load(s.ctx) }

// Background starts detached work in a goroutine literal.
func Background() {
	go func() { _ = (&Store{}).Load(context.Background()) }()
}

// NewContext hands a root context back to its caller.
func NewContext() context.Context { return context.Background() }

// Handler has the request's context.
func Handler(writer http.ResponseWriter, request *http.Request) error {
	return Refresh() //@ diag a handler in the callee's own package
}

// Loop calls itself and never builds a context.
func Loop(depth int) error {
	if depth == 0 {
		return nil
	}
	return Ping(depth - 1)
}

// Ping calls back into Loop.
func Ping(depth int) error { return Loop(depth) }

type Cache[K comparable] struct{}

// Fill is generic and starts its own root context.
func (c *Cache[K]) Fill(key K) error { return Refresh() }
`,
		"zhelper/zhelper.go": `package zhelper

import "context"

func Refresh() error { return load(context.Background()) }

func load(context.Context) error { return nil }
`,
		"use/use.go": `package use

import (
	"context"
	"net/http"

	"example.com/annotated/store"
	"example.com/other"
)

type refresher interface{ Reload() error }

func Serve(ctx context.Context, s *store.Store, r refresher, c *store.Cache[string]) error {
	_ = store.Refresh() //@ diag direct Background
	_ = store.Pending() //@ diag TODO
	_ = store.Timed() //@ diag derived from a new root
	_ = store.Warm() //@ diag through a helper in another package
	_ = store.Wrap()
	_ = s.Reload() //@ diag method chain
	_ = c.Fill("k") //@ diag generic method
	_ = store.Detach(ctx)
	_ = s.Owned()
	store.Background()
	_ = store.NewContext()
	_ = store.Loop(3)
	_ = other.Refresh()
	_, _ = http.Get("http://example.com")
	_ = r.Reload()
	refresh := store.Refresh
	_ = refresh()
	func() {
		_ = store.Refresh() //@ diag captured context
	}()
	go func() {
		_ = store.Pending() //@ diag goroutine still has the context in scope
	}()
	return nil
}

func Handle(writer http.ResponseWriter, request *http.Request) {
	_ = store.Refresh() //@ diag request context in scope
}

func Batch() error {
	_ = store.Refresh()
	run := func(ctx context.Context) error {
		return store.Warm() //@ diag literal with its own context parameter
	}
	return run(context.Background())
}

var hook = func(ctx context.Context) error {
	return store.Refresh() //@ diag package-level literal
}

func main() {
	_ = store.Refresh()
}

func init() {
	_ = store.Refresh()
}
`,
	}
}

func TestCalleeDropsContextReportsCallsToRootingCallees(t *testing.T) {
	t.Parallel()

	got, want, messages := runAnnotatedRule(
		t,
		"callee-drops-context",
		calleeDropsContextFiles(),
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("callee-drops-context lines = %v, want %v (%v)", got, want, messages)
	}
	for key, message := range
		map[string]string{
			"use/use.go:14": "Refresh starts its own root context (Refresh -> context.Background), so this call drops the context in scope | store.Refresh()",
			"use/use.go:17": "Warm starts its own root context (Warm -> Refresh -> context.Background), so this call drops the context in scope | store.Warm()",
			"use/use.go:19": "Store.Reload starts its own root context (Store.Reload -> Store.reset -> Pending -> context.TODO), so this call drops the context in scope | s.Reload()",
			"use/use.go:20": "Cache.Fill starts its own root context (Cache.Fill -> Refresh -> context.Background), so this call drops the context in scope | c.Fill(\"k\")",
		} {
		if messages[key] != message {
			t.Fatalf(
				"callee-drops-context message %s = %q, want %q",
				key,
				messages[key],
				message,
			)
		}
	}
}

// TestCalleeDropsContextSkipsTestFilesWhenTestsLoad loads the fixture with
// its test variants, as the command line does, and checks that callers in
// test files are not reported and that each finding in an ordinary file is
// reported once.
func TestCalleeDropsContextSkipsTestFilesWhenTestsLoad(t *testing.T) {
	t.Parallel()

	files := calleeDropsContextFiles()
	files["store/store_test.go"] = `package store

import (
	"context"
	"testing"
)

func helper(ctx context.Context) error { return Refresh() }

func testOnly() error { return (&Store{}).Load(context.Background()) }

func useTestOnly(ctx context.Context) error { return testOnly() }

func TestRefresh(t *testing.T) { _ = helper(t.Context()) }
`
	files["use/use_test.go"] = `package use_test

import (
	"context"
	"testing"

	"example.com/annotated/store"
)

func refresh(ctx context.Context) error { return store.Refresh() }

func TestServe(t *testing.T) { _ = refresh(t.Context()) }
`
	root := t.TempDir()
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		t.Context(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"callee-drops-context": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 {
		t.Fatalf("callee-drops-context fixture does not load: %v", result.LoadDiagnostics)
	}
	got := make([]string, 0)
	for _, file := range result.Files {
		name := filepath.ToSlash(strings.TrimPrefix(file.Path, root + "/"))
		for _, diagnostic := range file.Diagnostics {
			got = append(
				got,
				fmt.Sprintf(
					"%s:%d",
					name,
					strings.Count(files[name][:diagnostic.Range.Start], "\n") +
						1,
				),
			)
		}
	}
	want := make([]string, 0)
	for name, content := range files {
		for index, line := range strings.Split(content, "\n") {
			if strings.Contains(line, "//@ diag") {
				want = append(want, fmt.Sprintf("%s:%d", name, index + 1))
			}
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("callee-drops-context with tests = %v, want %v", got, want)
	}
}
