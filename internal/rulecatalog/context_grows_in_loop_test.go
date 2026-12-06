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

func run(ctx context.Context, items []string, trace tracer) {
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
		break
	}
}
`
	result := runOnePedanticRule(t, "context-grows-in-loop", input)
	want := []string{
		"ctx = context.WithValue(ctx, key{}, item)",
		"ctx, cancel = context.WithTimeout((ctx), time.Second)",
		`ctx, end = trace.Start(ctx, "step")`,
		"ctx = context.WithoutCancel(ctx)",
		"ctx = (context.WithValue)(context.Background(), key{}, ctx)",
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

import "context"

type key struct{}

type holder struct{ ctx context.Context }

func derive(context.Context) context.Context { return context.Background() }

func count(context.Context) int { return 0 }

type custom struct{ context.Context }

func wrap(ctx context.Context) *custom { return &custom{ctx} }

func run(ctx context.Context, base context.Context, items []string, h *holder) {
	for _, item := range items {
		itemCtx := context.WithValue(ctx, key{}, item)
		itemCtx = context.WithValue(itemCtx, key{}, item)
		_ = itemCtx
	}
	for range items {
		ctx = context.WithValue(base, key{}, 1)
		ctx = derive(base)
		ctx = wrap(ctx)
		h.ctx = context.WithValue(h.ctx, key{}, 1)
		total := 0
		total = count(ctx)
		_ = total
		var other context.Context
		other, ctx = ctx, ctx
		_ = other
		go func() {
			ctx = context.WithValue(ctx, key{}, 2)
		}()
	}
	ctx = context.WithValue(ctx, key{}, 3)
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
