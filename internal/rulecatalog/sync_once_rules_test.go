package rulecatalog_test

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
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
			"once-cached-error": rules.PresetRestriction,
			"once-cached-context-error": rules.PresetSuspicious,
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

func TestPanickingSyncOnceFollowsMustConventionsAndRecovery(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"sync"
	"testing"
)

type loader struct{}

func (loader) MustLoad() int { return 1 }

type pool struct{}

func (pool) MustAcquire(name string) int { return 1 }

func MustacheRender(template string) string { return template }

func MustPair[A, B any](a A, b B) (A, B) { return a, b }

func MustHelper(t *testing.T, value int) int { return value }

var (
	once     sync.Once
	recovery sync.Once
	config   loader
	db       pool
	value    int
	text     string
)

func load(t *testing.T, name string) {
	once.Do(func() {
		value = config.MustLoad() //@ diag zero-argument method
		value = db.MustAcquire("primary") //@ diag method with a constant argument
		text = MustacheRender(name)
		value, text = MustPair[int, string](value, name) //@ diag index list instantiation
		value = MustHelper(t, value)
	})
	recovery.Do(func() {
		defer func() { _ = recover() }()
		panic("recovered inside the function")
	})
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
}

func TestOnceCachedErrorsSplitContextCallsAndHonorResets(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"sync"
	"time"
)

type Client struct{}

func dial(string) (*Client, error) { return &Client{}, nil }

func dialContext(context.Context, string) (*Client, error) { return &Client{}, nil }

var (
	contextOnce sync.Once
	contextual  *Client
	contextErr  error
)

func ConnectContext(ctx context.Context, address string) (*Client, error) {
	contextOnce.Do(func() {
		contextual, contextErr = dialContext(ctx, address) //@ context
	})
	return contextual, contextErr
}

var (
	resetOnce sync.Once
	resetting *Client
	resetErr  error
)

func ConnectReset(address string) (*Client, error) {
	resetOnce.Do(func() { resetting, resetErr = dial(address) })
	if resetErr != nil {
		resetOnce = sync.Once{}
	}
	return resetting, resetErr
}

type embedded struct {
	sync.Once
	client *Client
}

var promoted embedded

var promotedErr error

func ConnectPromoted(address string) (*Client, error) {
	promoted.Do(func() { promoted.client, promotedErr = dial(address) }) //@ plain
	return promoted.client, promotedErr
}

type Once = sync.Once

var (
	aliasOnce Once
	aliased   *Client
	aliasErr  error
)

func ConnectAlias(address string) (*Client, error) {
	aliasOnce.Do(func() { aliased, aliasErr = dial(address) }) //@ plain
	return aliased, aliasErr
}

type runner struct{}

func (runner) Do(f func()) { f() }

type doer interface{ Do(func()) }

var (
	ownRunner  runner
	someDoer   doer
	own        *Client
	ownErr     error
	viaDoer    *Client
	viaDoerErr error
)

func ConnectOwn(address string) (*Client, error) {
	ownRunner.Do(func() { own, ownErr = dial(address) })
	someDoer.Do(func() { viaDoer, viaDoerErr = dial(address) })
	return own, ownErr
}

var (
	bgOnce        sync.Once
	bgClient      *Client
	bgErr         error
	detachedOnce  sync.Once
	detached      *Client
	detachedErr   error
	rootCtx       = context.Background()
	rootOnce      sync.Once
	rooted        *Client
	rootErr       error
	localBgOnce   sync.Once
	localBg       *Client
	localBgErr    error
	valuedOnce    sync.Once
	valued        *Client
	valuedErr     error
	nestedOnce    sync.Once
	nested        *Client
	nestedErr     error
	innerOnce     sync.Once
	inner         *Client
	innerErr      error
	reOnce        sync.Once
	reassigned    *Client
	reErr         error
	reInOnce      sync.Once
	reIn          *Client
	reInErr       error
	redeclOnce    sync.Once
	redeclared    *Client
	redeclErr     error
	shadowOnce    sync.Once
	shadowed      *Client
	shadowErr     error
	fieldReset    lazyField
	fieldErr      error
	pointerReset  pointerOnce
	pointerErr    error
	ctxResetOnce  sync.Once
	ctxReset      *Client
	ctxResetErr   error
	promotedReset lazy
	lazyErr       error
	wholeReset    lazy
	wholeErr      error
)

type lazy struct {
	sync.Once
	client *Client
}

type traceKey struct{}

type holder struct {
	ctx    context.Context
	once   sync.Once
	client *Client
}

var holderErr error

func Background(address string) (*Client, error) {
	bgOnce.Do(func() { bgClient, bgErr = dialContext(context.Background(), address) }) //@ plain
	return bgClient, bgErr
}

func Detached(ctx context.Context, address string) (*Client, error) {
	detachedOnce.Do(func() { detached, detachedErr = dialContext(context.WithoutCancel(ctx), address) }) //@ plain
	return detached, detachedErr
}

func Rooted(address string) (*Client, error) {
	rootOnce.Do(func() { rooted, rootErr = dialContext(rootCtx, address) }) //@ plain
	return rooted, rootErr
}

func (h *holder) Get(address string) (*Client, error) {
	h.once.Do(func() { h.client, holderErr = dialContext(h.ctx, address) }) //@ plain
	return h.client, holderErr
}

func newLazyClient(ctx context.Context, address string) func() (*Client, error) {
	var (
		once      sync.Once
		client    *Client
		clientErr error
	)
	return func() (*Client, error) {
		once.Do(func() { client, clientErr = dialContext(ctx, address) }) //@ plain
		return client, clientErr
	}
}

func LocalBackground(address string) (*Client, error) {
	background := context.Background()
	localBgOnce.Do(func() { localBg, localBgErr = dialContext(background, address) }) //@ plain
	return localBg, localBgErr
}

func Valued(ctx context.Context, address string) (*Client, error) {
	valuedOnce.Do(func() {
		valued, valuedErr = dialContext(context.WithValue(ctx, traceKey{}, address), address) //@ context
	})
	return valued, valuedErr
}

func NestedValue(ctx context.Context, address string) (*Client, error) {
	nestedOnce.Do(func() {
		nested, nestedErr = dialContext(context.WithValue(context.WithValue(ctx, traceKey{}, 1), traceKey{}, 2), address) //@ context
	})
	return nested, nestedErr
}

func Intermediate(address string) func(context.Context) (*Client, error) {
	return func(ctx context.Context) (*Client, error) {
		innerOnce.Do(func() { inner, innerErr = dialContext(ctx, address) }) //@ context
		return inner, innerErr
	}
}

func Reassigned(ctx context.Context, address string) (*Client, error) {
	ctx = context.WithoutCancel(ctx)
	reOnce.Do(func() { reassigned, reErr = dialContext(ctx, address) }) //@ plain
	return reassigned, reErr
}

func ReassignedInside(ctx context.Context, address string) (*Client, error) {
	reInOnce.Do(func() {
		ctx = context.Background()
		reIn, reInErr = dialContext(ctx, address) //@ plain
	})
	return reIn, reInErr
}

func Redeclared(ctx context.Context, address string, d time.Duration) (*Client, error) {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	redeclOnce.Do(func() { redeclared, redeclErr = dialContext(ctx, address) }) //@ plain
	return redeclared, redeclErr
}

func Shadowed(ctx context.Context, address string, d time.Duration) (*Client, error) {
	if d > 0 {
		ctx, cancel := context.WithTimeout(ctx, d)
		defer cancel()
		_ = ctx
	}
	shadowOnce.Do(func() { shadowed, shadowErr = dialContext(ctx, address) }) //@ context
	return shadowed, shadowErr
}

type lazyField struct {
	once   sync.Once
	client *Client
}

func FieldReset(address string) (*Client, error) {
	fieldReset.once.Do(func() { fieldReset.client, fieldErr = dial(address) })
	if fieldErr != nil {
		fieldReset = lazyField{}
	}
	return fieldReset.client, fieldErr
}

type svc struct {
	inner  lazyField
	client *Client
}

var svcErr error

func (s *svc) Get(address string) (*Client, error) {
	s.inner.once.Do(func() { s.client, svcErr = dial(address) })
	return s.client, svcErr
}

func (s *svc) Reset() { *s = svc{} }

type pointerOnce struct {
	once   *sync.Once
	client *Client
}

func PointerReset(address string) (*Client, error) {
	pointerReset.once.Do(func() { pointerReset.client, pointerErr = dial(address) })
	if pointerErr != nil {
		pointerReset.once = new(sync.Once)
	}
	return pointerReset.client, pointerErr
}

func ContextReset(ctx context.Context, address string) (*Client, error) {
	ctxResetOnce.Do(func() { ctxReset, ctxResetErr = dialContext(ctx, address) })
	if ctxResetErr != nil {
		ctxResetOnce = sync.Once{}
	}
	return ctxReset, ctxResetErr
}

func PromotedReset(address string) (*Client, error) {
	promotedReset.Do(func() { promotedReset.client, lazyErr = dial(address) })
	if lazyErr != nil {
		promotedReset.Once = sync.Once{}
	}
	return promotedReset.client, lazyErr
}

func WholeReset(address string) (*Client, error) {
	wholeReset.Do(func() { wholeReset.client, wholeErr = dial(address) })
	if wholeErr != nil {
		wholeReset = lazy{}
	}
	return wholeReset.client, wholeErr
}

type pointerHeld struct {
	once   sync.Once
	client *Client
}

var (
	current    = &pointerHeld{}
	currentErr error
)

func PointerHolderReset(ctx context.Context, address string) (*Client, error) {
	current.once.Do(func() { current.client, currentErr = dialContext(ctx, address) })
	if currentErr != nil {
		current = &pointerHeld{}
	}
	return current.client, currentErr
}

type initHeld struct {
	once   sync.Once
	client *Client
}

var (
	initCurrent *initHeld
	initErr     error
)

func init() { initCurrent = &initHeld{} }

func InitOnly(ctx context.Context, address string) (*Client, error) {
	initCurrent.once.Do(func() { initCurrent.client, initErr = dialContext(ctx, address) }) //@ context
	return initCurrent.client, initErr
}

type pointerField struct {
	once   sync.Once
	client *Client
}

type fieldHolder struct{ inner *pointerField }

var fieldHolderErr error

func (h *fieldHolder) Get(ctx context.Context, address string) (*Client, error) {
	h.inner.once.Do(func() { h.inner.client, fieldHolderErr = dialContext(ctx, address) })
	if fieldHolderErr != nil {
		h.inner = &pointerField{}
	}
	return h.inner.client, fieldHolderErr
}

func ContextLocalError(ctx context.Context, address string) (*Client, error) {
	var err error
	packageOnce.Do(func() { shared, err = dialContext(ctx, address) })
	return shared, err
}

var packageOnce sync.Once

var shared *Client

func ConnectLocalError(address string) (*Client, error) {
	var err error
	run := func() (*Client, error) {
		packageOnce.Do(func() { shared, err = dial(address) })
		return shared, err
	}
	return run()
}
`
	files := map[string]string{"sample.go": input}
	for rule, marker := range
		map[string]string{
			"once-cached-error": "//@ plain",
			"once-cached-context-error": "//@ context",
		} {
		got, _, messages := runAnnotatedRule(t, rule, files)
		want := make([]string, 0)
		for index, line := range strings.Split(input, "\n") {
			if strings.Contains(line, marker) {
				want = append(want, fmt.Sprintf("sample.go:%d", index + 1))
			}
		}
		sort.Strings(want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s lines = %v, want %v (%v)", rule, got, want, messages)
		}
	}
}
