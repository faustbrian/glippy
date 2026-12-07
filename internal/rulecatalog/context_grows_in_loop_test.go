package rulecatalog_test

import (
	"strings"
	"testing"
)

func TestContextGrowsInLoopReportsSelfDerivedContexts(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"time"
)

type key struct{}

type tracer struct{}

func (tracer) Start(ctx context.Context, name string) (context.Context, func()) {
	return ctx, func() {}
}

func run(ctx context.Context, items []string, trace tracer, stop bool) error {
	for _, item := range items {
		ctx = context.WithValue(ctx, key{}, item)
	}
	var cancel context.CancelFunc
	for range 3 {
		ctx, cancel = context.WithTimeout((ctx), time.Second)
		cancel()
	}
	var end func()
	for index := 0; index < 3; index++ {
		ctx, end = trace.Start(ctx, "step")
		end()
	}
	for {
		for range items {
			ctx = context.WithoutCancel(ctx)
		}
		ctx = (context.WithValue)(context.Background(), key{}, ctx)
		if stop {
			break
		}
	}
	for range items {
		if stop {
			ctx = context.WithValue(ctx, key{}, 1)
		}
		switch {
		case stop:
			ctx = context.WithValue(ctx, key{}, 2)
			break
		}
		select {
		default:
			ctx = context.WithValue(ctx, key{}, 3)
		}
	inner:
		for range items {
			break inner
		}
	}
	for range items {
		ctx = context.WithValue(ctx, key{}, 17)
		if stop {
			goto next
		}
	next:
		switch {
		case stop:
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		if stop {
			return nil
		} else if !stop {
			return nil
		}
	}
loop:
	for {
		ctx = context.WithValue(ctx, key{}, 30)
		select {
		case <-ctx.Done():
			continue loop
		}
	}
	return nil
}
`
	result := runOnePedanticRule(t, "context-grows-in-loop", input)
	want := []string{
		"ctx = context.WithValue(ctx, key{}, item)",
		"ctx, cancel = context.WithTimeout((ctx), time.Second)",
		`ctx, end = trace.Start(ctx, "step")`,
		"ctx = context.WithoutCancel(ctx)",
		"ctx = (context.WithValue)(context.Background(), key{}, ctx)",
		"ctx = context.WithValue(ctx, key{}, 1)",
		"ctx = context.WithValue(ctx, key{}, 2)",
		"ctx = context.WithValue(ctx, key{}, 3)",
		"ctx = context.WithValue(ctx, key{}, 17)",
		"ctx = context.WithValue(ctx, key{}, 30)",
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("context-grows-in-loop diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index])
		if diagnostic.RuleID != "context-grows-in-loop" ||
			diagnostic.MessageKey != "context-grows-in-loop" ||
			diagnostic.Message !=
				"ctx is derived from itself on every iteration, so its chain grows with the loop" ||
			diagnostic.Help !=
				"derive the context into a variable declared inside the loop" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index]) {
			t.Fatalf("context-grows-in-loop diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestContextGrowsInLoopKeepsLoopLocalAndUnrelatedContexts(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"errors"
	"log"
	"os"
	"runtime"
	"testing"
)

type key struct{}

type holder struct{ ctx context.Context }

var g holder

func derive(context.Context) context.Context { return context.Background() }

func count(context.Context) int { return 0 }

type custom struct{ context.Context }

func wrap(ctx context.Context) *custom { return &custom{ctx} }

func run(ctx context.Context, base context.Context, items []string, h *holder, stop bool, logger *log.Logger, test *testing.T) error {
	for _, item := range items {
		itemCtx := context.WithValue(ctx, key{}, item)
		itemCtx = context.WithValue(itemCtx, key{}, item)
		_ = itemCtx
	}
	for range items {
		ctx = wrap(ctx)
	}
	for range items {
		ctx = derive(base)
	}
	for range items {
		ctx = context.WithValue(base, key{}, 1)
		ctx = derive(base)
		h.ctx = context.WithValue(g.ctx, key{}, 1)
		total := 0
		total = count(ctx)
		_ = total
		var other context.Context
		other, ctx = ctx, ctx
		_ = other
	}
	for range items {
		ctx = base
		ctx = context.WithValue(ctx, key{}, 4)
		ctx, _ = context.WithCancel(context.Background())
		ctx = context.WithValue(ctx, key{}, 5)
	}
	for range items {
		ctx = context.WithValue(ctx, key{}, 16)
		goto done
	}
	for range items {
		{
			ctx = context.WithValue(ctx, key{}, 11)
			return nil
		}
	}
	for range items {
		if ctx = context.WithValue(ctx, key{}, 12); stop {
			return nil
		} else {
			ctx = context.WithValue(ctx, key{}, 13)
		}
		return nil
	}
	for range items {
		switch ctx = context.WithValue(ctx, key{}, 14); {
		}
		switch any(ctx).(type) {
		case string:
			ctx = context.WithValue(ctx, key{}, 15)
		}
		<-ctx.Done()
		ctx.Err()
		return nil
	}
	for range items {
		if stop {
			ctx = context.WithValue(ctx, key{}, 6)
			return nil
		}
		if stop {
			ctx = context.WithValue(ctx, key{}, 7)
			panic(ctx)
		}
		if stop {
			ctx = context.WithValue(ctx, key{}, 8)
			goto done
		}
		ctx = context.WithValue(ctx, key{}, 9)
		break
	}
outer:
	for {
		for range items {
			switch {
			default:
				ctx = context.WithValue(ctx, key{}, 10)
				break outer
			}
		}
	}
	for range items {
		ctx = base
		ctx = context.WithValue(ctx, key{}, 18)
		ctx = context.WithValue(ctx, key{}, 19)
	}
	for range items {
		ctx = context.WithValue(ctx, key{}, 20)
		_ = ctx
		ctx = base
	}
	for range items {
		ctx = context.WithValue(ctx, key{}, 21)
		if stop {
			return nil
		} else {
			return errors.New("stop")
		}
	}
	for range items {
		ctx = context.WithValue(ctx, key{}, 22)
		switch {
		case stop:
			return nil
		default:
			panic(ctx)
		}
	}
	for range items {
		ctx = context.WithValue(ctx, key{}, 23)
		select {
		case <-ctx.Done():
			return nil
		}
	}
	for range items {
		ctx = context.WithValue(ctx, key{}, 24)
		{
			os.Exit(1)
		}
	}
	for range items {
		ctx = context.WithValue(ctx, key{}, 25)
		log.Fatal(ctx)
	}
	for range items {
		ctx = context.WithValue(ctx, key{}, 26)
		runtime.Goexit()
	}
	for range items {
		ctx = context.WithValue(ctx, key{}, 27)
		logger.Fatalf("stop")
	}
	for range items {
		ctx = context.WithValue(ctx, key{}, 31)
		test.FailNow()
	}
	for range items {
		switch any(ctx).(type) {
		default:
			ctx = context.WithValue(ctx, key{}, 28)
			return nil
		}
	}
next:
	for range items {
		for range items {
			ctx = context.WithValue(ctx, key{}, 29)
			continue next
		}
	}
done:
	ctx = context.WithValue(ctx, key{}, 3)
	return nil
}
`
	result := runOnePedanticRule(t, "context-grows-in-loop", input)
	if diagnostics := result.Files[0].Diagnostics; len(diagnostics) != 0 {
		t.Fatalf("context-grows-in-loop near misses = %#v", diagnostics)
	}
}

func BenchmarkContextGrowsInLoopPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"context-grows-in-loop",
		"package sample\nimport \"context\"\ntype key struct{}\nfunc run(ctx context.Context, items []int) {\n\tfor _, item := range items {\n\t\tctx = context.WithValue(ctx, key{}, item)\n\t}\n}\n",
	)
}

func TestContextGrowsInLoopReportsFieldsAndFunctionLiterals(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"sync"
	"testing"
)

type key struct{}

type server struct {
	ctx  context.Context
	root context.Context
}

type node struct {
	ctx  context.Context
	next *node
}

func wrapServer(s *server) context.Context { return s.root }

var global = context.Background()

var _ = func() context.Context {
	global = context.WithValue(global, key{}, 19)
	return global
}()

func run(ctx context.Context, base context.Context, s *server, items []string, head *node, once *sync.Once, test *testing.T) func() {
	for range items {
		s.ctx = context.WithValue(s.ctx, key{}, 1)
	}
	for range items {
		s.ctx = base
		s.ctx = context.WithValue(s.ctx, key{}, 2)
	}
	middleware := func() {
		ctx = context.WithValue(ctx, key{}, 3)
	}
	middleware()
	handler := func() error {
		s.ctx = context.WithValue(s.ctx, key{}, 4)
		return nil
	}
	_ = handler
	func() {
		ctx = context.WithValue(ctx, key{}, 5)
	}()
	defer func() {
		ctx = context.WithValue(ctx, key{}, 6)
	}()
	go func() {
		ctx = context.WithValue(ctx, key{}, 7)
	}()
	reset := func() {
		ctx = base
		ctx = context.WithValue(ctx, key{}, 8)
	}
	local := func() {
		derived := ctx
		derived = context.WithValue(derived, key{}, 9)
		_ = derived
	}
	_, _ = reset, local
	for range items {
		s.ctx = s.root
		s.ctx = context.WithValue(s.ctx, key{}, 11)
	}
	for range items {
		s.ctx = wrapServer(s)
		s.ctx = context.WithValue(s.ctx, key{}, 18)
	}
	current := head
	for range items {
		current = current.next
		current.ctx = context.WithValue(current.ctx, key{}, 12)
	}
	for range items {
		once.Do(func() {
			ctx = context.WithValue(ctx, key{}, 13)
		})
		_ = sync.OnceFunc(func() {
			ctx = context.WithValue(ctx, key{}, 14)
		})
		test.Cleanup(func() {
			ctx = context.WithValue(ctx, key{}, 15)
		})
		func() {
			ctx = context.WithValue(ctx, key{}, 16)
		}()
		func() {
			inner := ctx
			for range items {
				func() {
					inner = context.WithValue(inner, key{}, 17)
				}()
			}
		}()
	}
	return func() {
		for range items {
			ctx = context.WithValue(ctx, key{}, 10)
		}
	}
}
`
	result := runOnePedanticRule(t, "context-grows-in-loop", input)
	want := []struct {
		text string
		message string
	}{
		{
			"s.ctx = context.WithValue(s.ctx, key{}, 1)",
			"s.ctx is derived from itself on every iteration, so its chain grows with the loop",
		},
		{
			"ctx = context.WithValue(ctx, key{}, 3)",
			"ctx is derived from itself on every call of the function literal, so its chain grows with each call",
		},
		{
			"s.ctx = context.WithValue(s.ctx, key{}, 4)",
			"s.ctx is derived from itself on every call of the function literal, so its chain grows with each call",
		},
		{
			"s.ctx = context.WithValue(s.ctx, key{}, 18)",
			"s.ctx is derived from itself on every iteration, so its chain grows with the loop",
		},
		{
			"ctx = context.WithValue(ctx, key{}, 16)",
			"ctx is derived from itself on every iteration, so its chain grows with the loop",
		},
		{
			"inner = context.WithValue(inner, key{}, 17)",
			"inner is derived from itself on every iteration, so its chain grows with the loop",
		},
		{
			"ctx = context.WithValue(ctx, key{}, 10)",
			"ctx is derived from itself on every iteration, so its chain grows with the loop",
		},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("context-grows-in-loop diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(input, want[index].text)
		if diagnostic.Message != want[index].message ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index].text) {
			t.Fatalf("context-grows-in-loop diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	if diagnostics[1].Help !=
		"derive the context into a variable declared inside the function literal" {
		t.Fatalf("closure help = %q", diagnostics[1].Help)
	}
}
