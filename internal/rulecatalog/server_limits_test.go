package rulecatalog_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func runServerLimits(t *testing.T, ruleID string, files map[string]string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/serverlimits\n\ngo 1.25.0\n\nrequire golang.org/x/sync v0.0.0\n\nreplace golang.org/x/sync => ./sync\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sync", "go.mod"),
		"module golang.org/x/sync\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sync", "errgroup", "errgroup.go"),
		`package errgroup

import "context"

type Group struct{}

func WithContext(ctx context.Context) (*Group, context.Context) { return &Group{}, ctx }

func (*Group) Go(func() error) {}

func (*Group) TryGo(func() error) bool { return true }

func (*Group) SetLimit(int) {}

func (*Group) Wait() error { return nil }
`,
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
			Patterns: []string{"./sample/..."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestHTTPServerTimeoutReportsServersWithoutReadTimeouts(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net"
	"net/http"
	"time"
)

var global = http.Server{Addr: ":8080"}

func serve(handler http.Handler, listener net.Listener) {
	server := &http.Server{Addr: ":8080", Handler: handler}
	_ = server
	zero := &http.Server{ReadHeaderTimeout: 0, WriteTimeout: time.Second}
	_ = zero
	var declared http.Server
	declared.Handler = handler
	allocated := new(http.Server)
	allocated.IdleTimeout = time.Minute
	_ = http.ListenAndServe(":8080", handler)
	_ = http.ListenAndServeTLS(":8443", "cert", "key", handler)
	_ = http.Serve(listener, handler)
	_ = http.ServeTLS(listener, handler, "cert", "key")
}
`
	result := runServerLimits(
		t,
		"http-server-timeout",
		map[string]string{"sample/sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"http-server-timeout",
		"http-server-timeout",
		[]string{
			`http.Server{Addr: ":8080"}`,
			`http.Server{Addr: ":8080", Handler: handler}`,
			"http.Server{ReadHeaderTimeout: 0, WriteTimeout: time.Second}",
			"declared",
			"new(http.Server)",
			`http.ListenAndServe(":8080", handler)`,
			`http.ListenAndServeTLS(":8443", "cert", "key", handler)`,
			"http.Serve(listener, handler)",
			`http.ServeTLS(listener, handler, "cert", "key")`,
		},
	)
	wantMessages := []string{
		"http.Server has no ReadHeaderTimeout or ReadTimeout",
		"http.Server has no ReadHeaderTimeout or ReadTimeout",
		"http.Server has no ReadHeaderTimeout or ReadTimeout",
		"http.Server has no ReadHeaderTimeout or ReadTimeout",
		"http.Server has no ReadHeaderTimeout or ReadTimeout",
		"http.ListenAndServe serves without read timeouts",
		"http.ListenAndServeTLS serves without read timeouts",
		"http.Serve serves without read timeouts",
		"http.ServeTLS serves without read timeouts",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] || len(diagnostic.Fixes) != 0 {
			t.Fatalf("http-server-timeout diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestHTTPServerTimeoutIgnoresConfiguredServers(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net"
	"net/http"
	"time"
)

type config struct{ readHeader time.Duration }

func serve(handler http.Handler, listener net.Listener, settings config) error {
	headers := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	reads := http.Server{Handler: handler, ReadTimeout: time.Minute}
	configured := &http.Server{Handler: handler, ReadHeaderTimeout: settings.readHeader}
	later := &http.Server{Handler: handler}
	later.ReadHeaderTimeout = settings.readHeader
	var declared http.Server
	declared.ReadTimeout = time.Minute
	allocated := new(http.Server)
	allocated.ReadHeaderTimeout = time.Second
	var pointer *http.Server
	_, _, _, _ = reads, configured, pointer, declared
	go func() { _ = headers.Serve(listener) }()
	return headers.ListenAndServe()
}
`
	testInput := `package sample

import "net/http"

func helper(handler http.Handler) { _ = http.ListenAndServe(":0", handler) }
`
	result := runServerLimits(
		t,
		"http-server-timeout",
		map[string]string{"sample/sample.go": input, "sample/sample_test.go": testInput},
	)
	if len(result.Files) != 2 {
		t.Fatalf("loaded %d files, want the source and test files", len(result.Files))
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("http-server-timeout negative result = %#v", file.Diagnostics)
		}
	}
}

func TestErrgroupWithoutLimitReportsUnlimitedLoops(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"golang.org/x/sync/errgroup"
)

func fetch(context.Context, string) error { return nil }

func fanOut(ctx context.Context, ids []string, stream <-chan string) error {
	group, ctx := errgroup.WithContext(ctx)
	for _, id := range ids {
		group.Go(func() error { return fetch(ctx, id) })
	}
	var other errgroup.Group
	for id := range stream {
		_ = other.TryGo(func() error { return fetch(ctx, id) })
	}
	counted := new(errgroup.Group)
	for index := 0; index < len(ids); index++ {
		for range 2 {
			counted.Go(func() error { return fetch(ctx, ids[index]) })
		}
	}
	_ = other.Wait()
	_ = counted.Wait()
	return group.Wait()
}
`
	result := runServerLimits(
		t,
		"errgroup-without-limit",
		map[string]string{"sample/sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"errgroup-without-limit",
		"errgroup-without-limit",
		[]string{
			"group.Go(func() error { return fetch(ctx, id) })",
			"other.TryGo(func() error { return fetch(ctx, id) })",
			"counted.Go(func() error { return fetch(ctx, ids[index]) })",
		},
	)
	wantMessages := []string{
		"errgroup.Group.Go starts a goroutine per loop iteration and the group has no limit",
		"errgroup.Group.TryGo starts a goroutine per loop iteration and the group has no limit",
		"errgroup.Group.Go starts a goroutine per loop iteration and the group has no limit",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] ||
			diagnostic.Help != "call SetLimit on the group before the loop" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("errgroup-without-limit diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestErrgroupWithoutLimitIgnoresLimitedAndStaticGroups(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"golang.org/x/sync/errgroup"
)

type worker struct{ group *errgroup.Group }

func fetch(context.Context, string) error { return nil }

func limited(ctx context.Context, ids []string) error {
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(4)
	for _, id := range ids {
		group.Go(func() error { return fetch(ctx, id) })
	}
	return group.Wait()
}

func static(ctx context.Context, ids []string) error {
	var group errgroup.Group
	for range min(8, len(ids)) {
		group.Go(func() error { return nil })
	}
	for _, id := range []string{"a", "b"} {
		group.Go(func() error { return fetch(ctx, id) })
	}
	for range 3 {
		group.Go(func() error { return nil })
	}
	var pair [2]string
	for _, id := range pair {
		group.Go(func() error { return fetch(ctx, id) })
	}
	group.Go(func() error { return nil })
	return group.Wait()
}

func parameter(ctx context.Context, group *errgroup.Group, ids []string) {
	for _, id := range ids {
		group.Go(func() error { return fetch(ctx, id) })
	}
}

func (w worker) field(ctx context.Context, ids []string) {
	for _, id := range ids {
		w.group.Go(func() error { return fetch(ctx, id) })
	}
}

func nested(ctx context.Context, ids []string) error {
	var group errgroup.Group
	for _, id := range ids {
		run := func() { group.Go(func() error { return fetch(ctx, id) }) }
		run()
	}
	return group.Wait()
}
`
	testInput := `package sample

import "golang.org/x/sync/errgroup"

func helper(ids []string) {
	var group errgroup.Group
	for range ids {
		group.Go(func() error { return nil })
	}
}
`
	result := runServerLimits(
		t,
		"errgroup-without-limit",
		map[string]string{"sample/sample.go": input, "sample/sample_test.go": testInput},
	)
	if len(result.Files) != 2 {
		t.Fatalf("loaded %d files, want the source and test files", len(result.Files))
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("errgroup-without-limit negative result = %#v", file.Diagnostics)
		}
	}
}

func TestHTTPServerTimeoutFollowsFieldPaths(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/http"
	"time"
)

type service struct{ srv *http.Server }

type app struct{ http.Server }

func configured(s *service, handler http.Handler) {
	s.srv = &http.Server{Handler: handler}
	s.srv.ReadHeaderTimeout = time.Second
	embedded := app{Server: http.Server{Handler: handler}}
	embedded.ReadHeaderTimeout = time.Second
	_ = embedded
}

func unconfigured(s *service, handler http.Handler) {
	s.srv = &http.Server{Handler: handler}
	other := &service{}
	other.srv = &http.Server{Handler: handler, ReadHeaderTimeout: -time.Second, ReadTimeout: time.Minute}
	s.srv.ReadTimeout = time.Minute
}
`
	result := runServerLimits(
		t,
		"http-server-timeout",
		map[string]string{"sample/sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"http-server-timeout",
		"http-server-timeout",
		[]string{
			"http.Server{Handler: handler, ReadHeaderTimeout: -time.Second, ReadTimeout: time.Minute}",
		},
	)
}

func TestErrgroupWithoutLimitIgnoresPerItemAndBorrowedGroups(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"golang.org/x/sync/errgroup"
)

type worker struct{ group *errgroup.Group }

func fetch(context.Context, string) error { return nil }

func newGroup() *errgroup.Group { return &errgroup.Group{} }

func perItem(ctx context.Context, ids []string) {
	for _, id := range ids {
		var group errgroup.Group
		group.Go(func() error { return fetch(ctx, id) })
		group.Go(func() error { return fetch(ctx, id+"-meta") })
		_ = group.Wait()
	}
}

func helper(ctx context.Context, ids []string) {
	group := newGroup()
	for _, id := range ids {
		group.Go(func() error { return fetch(ctx, id) })
	}
}

func copied(ctx context.Context, w worker, ids []string) {
	group := w.group
	for _, id := range ids {
		group.Go(func() error { return fetch(ctx, id) })
	}
}
`
	result := runServerLimits(
		t,
		"errgroup-without-limit",
		map[string]string{"sample/sample.go": input},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("errgroup-without-limit negative result = %#v", file.Diagnostics)
		}
	}
}

func TestServerLimitsIgnoreReplacedServersAndBorrowedPointers(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"net/http"
	"time"

	"golang.org/x/sync/errgroup"
)

type worker struct{ group *errgroup.Group }

func configure(*http.Server) {}

func fetch(context.Context, string) error { return nil }

func branches(secure bool, timeout time.Duration) *http.Server {
	var srv http.Server
	if secure {
		srv = http.Server{ReadHeaderTimeout: timeout}
	} else {
		srv = http.Server{ReadTimeout: timeout}
	}
	return &srv
}

func replaced(timeout time.Duration) *http.Server {
	srv := new(http.Server)
	*srv = http.Server{ReadHeaderTimeout: timeout}
	return srv
}

func handedOff() {
	var srv http.Server
	configure(&srv)
}

func borrowed(ctx context.Context, w worker, ids []string) {
	var group *errgroup.Group
	group = w.group
	for _, id := range ids {
		group.Go(func() error { return fetch(ctx, id) })
	}
}
`
	for _, ruleID := range []string{"http-server-timeout", "errgroup-without-limit"} {
		result := runServerLimits(t, ruleID, map[string]string{"sample/sample.go": input})
		for _, file := range result.Files {
			if len(file.Diagnostics) != 0 {
				t.Fatalf("%s negative result = %#v", ruleID, file.Diagnostics)
			}
		}
	}
}

func TestHTTPServerTimeoutAcceptsServersPassedAsPointers(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

func applyTimeouts(*http.Server) {}

func allocated(handler http.Handler) *http.Server {
	srv := new(http.Server)
	srv.Handler = handler
	applyTimeouts(srv)
	return srv
}

func literal(handler http.Handler) {
	applyTimeouts(&http.Server{Handler: handler})
}
`
	result := runServerLimits(
		t,
		"http-server-timeout",
		map[string]string{"sample/sample.go": input},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("http-server-timeout negative result = %#v", file.Diagnostics)
		}
	}
}

func TestErrgroupWithoutLimitReportsUnboundedWaitGroupGo(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"sync"
)

func fetch(string) {}

type semaphore struct{}

func (*semaphore) Acquire(context.Context, int64) error { return nil }

func (*semaphore) Release(int64) {}

func fanOut(ids []string, stream <-chan string) {
	var group sync.WaitGroup
	for _, id := range ids {
		group.Go(func() { fetch(id) })
	}
	literal := &sync.WaitGroup{}
	for id := range stream {
		literal.Go(func() { fetch(id) })
	}
	allocated := new(sync.WaitGroup)
	for index := 0; index < len(ids); index++ {
		allocated.Go(func() { fetch(ids[index]) })
	}
	group.Wait()
	literal.Wait()
	allocated.Wait()
}

func bounded(ctx context.Context, ids []string, weighted *semaphore) {
	var fixed sync.WaitGroup
	for _, id := range [3]string{"a", "b", "c"} {
		fixed.Go(func() { fetch(id) })
	}
	var permits sync.WaitGroup
	slots := make(chan struct{}, 8)
	for _, id := range ids {
		slots <- struct{}{}
		permits.Go(func() {
			defer func() { <-slots }()
			fetch(id)
		})
	}
	var weightedGroup sync.WaitGroup
	for _, id := range ids {
		_ = weighted.Acquire(ctx, 1)
		weightedGroup.Go(func() {
			defer weighted.Release(1)
			fetch(id)
		})
	}
	fixed.Wait()
	permits.Wait()
	weightedGroup.Wait()
}

func pool(ids []string, limit int) {
	workers := min(8, len(ids))
	var fixedPool sync.WaitGroup
	for range workers {
		fixedPool.Go(func() { fetch(ids[0]) })
	}
	var inline sync.WaitGroup
	for range min(len(ids), 4) {
		inline.Go(func() { fetch(ids[0]) })
	}
	fixedPool.Wait()
	inline.Wait()
}

func uncapped(ids []string, limit int, line string) {
	workers := min(limit, len(ids))
	var dynamic sync.WaitGroup
	for range workers {
		dynamic.Go(func() { fetch(ids[0]) })
	}
	grown := min(8, len(ids))
	grown++
	var raised sync.WaitGroup
	for range grown {
		raised.Go(func() { fetch(ids[0]) })
	}
	addressed := min(8, len(ids))
	counter := &addressed
	*counter = len(ids)
	var pointed sync.WaitGroup
	for range addressed {
		pointed.Go(func() { fetch(ids[0]) })
	}
	reassigned := min(8, len(ids))
	for reassigned = range len(ids) {
	}
	var rerun sync.WaitGroup
	for range reassigned {
		rerun.Go(func() { fetch(ids[0]) })
	}
	var textual sync.WaitGroup
	for range min("~", line) {
		textual.Go(func() { fetch(ids[0]) })
	}
	rerun.Wait()
	textual.Wait()
	settings := struct{ n int }{}
	settings.n = 2
	dynamic.Wait()
	raised.Wait()
	pointed.Wait()
}

func shadowedMin(ids []string) {
	min := func(a, b int) int { return a + b }
	var summed sync.WaitGroup
	for range min(8, len(ids)) {
		summed.Go(func() { fetch(ids[0]) })
	}
	summed.Wait()
}

func borrowed(ids []string, shared *sync.WaitGroup) {
	for _, id := range ids {
		shared.Go(func() { fetch(id) })
	}
}

func perItem(ids []string) {
	for _, id := range ids {
		var inner sync.WaitGroup
		inner.Go(func() { fetch(id) })
		inner.Wait()
	}
}

func nested(ids []string) {
	var outer sync.WaitGroup
	for _, id := range ids {
		go func() {
			outer.Go(func() { fetch(id) })
		}()
	}
	outer.Wait()
}

func plainAdd(ids []string) {
	var adder sync.WaitGroup
	for _, id := range ids {
		adder.Add(1)
		go func() {
			defer adder.Done()
			fetch(id)
		}()
	}
	adder.Wait()
}
`
	result := runServerLimits(
		t,
		"errgroup-without-limit",
		map[string]string{"sample/sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"errgroup-without-limit",
		"errgroup-without-limit",
		[]string{
			"group.Go(func() { fetch(id) })",
			"literal.Go(func() { fetch(id) })",
			"allocated.Go(func() { fetch(ids[index]) })",
			"dynamic.Go(func() { fetch(ids[0]) })",
			"raised.Go(func() { fetch(ids[0]) })",
			"pointed.Go(func() { fetch(ids[0]) })",
			"rerun.Go(func() { fetch(ids[0]) })",
			"textual.Go(func() { fetch(ids[0]) })",
			"summed.Go(func() { fetch(ids[0]) })",
		},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"sync.WaitGroup.Go starts a goroutine per loop iteration and nothing limits how many run at once" ||
			diagnostic.Help !=
				"send on a buffered channel or call Acquire in the loop before Go, or range over min(constant, n) workers, or use an errgroup with SetLimit" {
			t.Fatalf("errgroup-without-limit WaitGroup diagnostic = %#v", diagnostic)
		}
	}
}
