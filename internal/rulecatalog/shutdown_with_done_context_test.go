package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestShutdownWithDoneContextReportsCanceledContexts(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"net/http"
	"time"
)

type provider struct{}

func (provider) Shutdown(ctx context.Context) error { return nil }

func selectCase(ctx context.Context, server *http.Server, errs chan error) error {
	select {
	case <-ctx.Done():
		return server.Shutdown(ctx)
	case err := <-errs:
		return err
	}
}

func afterReceive(ctx context.Context, server *http.Server) error {
	<-ctx.Done()
	return server.Shutdown(ctx)
}

func goroutine(ctx context.Context, server *http.Server) {
	go func() {
		<-ctx.Done()
		_ = server.Shutdown((ctx))
	}()
}

func derived(ctx context.Context, server *http.Server, telemetry provider) {
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_ = server.Shutdown(shutdownCtx)
	var valued = context.WithValue(shutdownCtx, key{}, 1)
	_ = telemetry.Shutdown(valued)
	ctx, cancel = context.WithCancel(ctx)
	if true {
		_ = telemetry.Shutdown(ctx)
	}
}

type key struct{}

func causes(ctx context.Context, server *http.Server, deadline time.Time) {
	<-ctx.Done()
	byDeadline, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	_ = server.Shutdown(byDeadline)
	byCause, stop := context.WithTimeoutCause(ctx, time.Second, nil)
	defer stop()
	_ = server.Shutdown(byCause)
	var (
		base context.Context
		child = context.WithValue(ctx, key{}, 2)
	)
	_ = base
	_ = server.Shutdown(child)
}

func received(ctx context.Context, server *http.Server) {
	_, ok := <-ctx.Done()
	_ = ok
	for range 1 {
		_ = server.Shutdown(ctx)
	}
}

var stopLater = func(ctx context.Context, server *http.Server) {
	<-ctx.Done()
	_ = server.Shutdown(ctx)
}

func switched(ctx context.Context, server *http.Server) {
	switch <-ctx.Done(); {
	default:
		_ = server.Shutdown(ctx)
	}
}

func typeSwitched(ctx context.Context, server *http.Server) {
	switch <-ctx.Done(); any(nil).(type) {
	default:
		_ = server.Shutdown(ctx)
	}
}

func checked(ctx context.Context, server *http.Server) {
	if _, ok := <-ctx.Done(); !ok {
		_ = server.Shutdown(ctx)
	}
}

func initialized(ctx context.Context, server *http.Server) {
	for <-ctx.Done(); ; {
		_ = server.Shutdown(ctx)
		return
	}
}

func moreCauses(ctx context.Context, server *http.Server, deadline time.Time) {
	<-ctx.Done()
	withCause, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	_ = server.Shutdown(withCause)
	byDeadlineCause, stop := context.WithDeadlineCause(ctx, deadline, nil)
	defer stop()
	_ = server.Shutdown(byDeadlineCause)
}

func postCall(ctx context.Context, server *http.Server) {
	<-ctx.Done()
	for i := 0; i < 1; i, _ = i+1, server.Shutdown(ctx) {
	}
}
`
	result := runOnePedanticRule(t, "shutdown-with-done-context", input)
	if len(result.Files) != 1 {
		t.Fatalf("shutdown-with-done-context result = %#v", result)
	}
	got := make([]string, 0)
	for _, diagnostic := range result.Files[0].Diagnostics {
		got = append(got, input[diagnostic.Range.Start:diagnostic.Range.End])
		if diagnostic.MessageKey != "shutdown-with-done-context" ||
			diagnostic.Message !=
				input[diagnostic.Range.Start:diagnostic.Range.End] +
					" is already canceled here, so Shutdown returns before draining" ||
			diagnostic.Help !=
				"pass a fresh context, such as context.WithTimeout(context.WithoutCancel(ctx), timeout)" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("shutdown-with-done-context diagnostic = %#v", diagnostic)
		}
	}
	offsets := make([]int, 0)
	for _, diagnostic := range result.Files[0].Diagnostics {
		offsets = append(offsets, diagnostic.Range.Start)
	}
	wantText := []string{
		"ctx",
		"ctx",
		"ctx",
		"shutdownCtx",
		"valued",
		"ctx",
		"byDeadline",
		"byCause",
		"child",
		"ctx",
		"ctx",
		"ctx",
		"ctx",
		"ctx",
		"ctx",
		"withCause",
		"byDeadlineCause",
		"ctx",
	}
	if !reflect.DeepEqual(got, wantText) {
		t.Fatalf(
			"shutdown-with-done-context reported %#v at %v, want %#v",
			got,
			offsets,
			wantText,
		)
	}
}

func TestShutdownWithDoneContextIgnoresFreshAndUnprovenContexts(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"net/http"
	"time"
)

func postAssign(ctx context.Context, server *http.Server, next func() context.Context) {
	<-ctx.Done()
	for i := 0; i < 3; i, ctx = i+1, next() {
		_ = server.Shutdown(ctx)
	}
}

type pool struct{ ctx context.Context }

func (pool) Shutdown() error { return nil }

type drainer struct{}

func (drainer) Shutdown(timeout time.Duration) error { return nil }

func Shutdown(ctx context.Context) error { return nil }

func fresh(ctx context.Context, server *http.Server) {
	<-ctx.Done()
	_ = server.Shutdown(context.Background())
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_ = server.Shutdown(shutdownCtx)
	_ = pool{}.Shutdown()
	_ = drainer{}.Shutdown(time.Second)
}

func before(ctx context.Context, server *http.Server) {
	_ = server.Shutdown(ctx)
	<-ctx.Done()
}

func otherCase(ctx context.Context, server *http.Server, stop chan struct{}) {
	select {
	case <-stop:
		_ = server.Shutdown(ctx)
	case <-ctx.Done():
	}
	_ = Shutdown(ctx)
}

func conditional(ctx context.Context, server *http.Server, wait bool) {
	if wait {
		<-ctx.Done()
	}
	_ = server.Shutdown(ctx)
}

func reassigned(ctx context.Context, server *http.Server) {
	<-ctx.Done()
	ctx = context.Background()
	_ = server.Shutdown(ctx)
}

func reassignedInBranch(ctx context.Context, server *http.Server, reset bool) {
	<-ctx.Done()
	if reset {
		ctx = context.Background()
	}
	_ = server.Shutdown(ctx)
}

func otherContext(ctx, other context.Context, server *http.Server) {
	<-other.Done()
	_ = server.Shutdown(ctx)
}

func field(p pool, server *http.Server) {
	<-p.ctx.Done()
	_ = server.Shutdown(p.ctx)
}

func errChecked(ctx context.Context, server *http.Server) {
	if ctx.Err() != nil {
		_ = server.Shutdown(ctx)
	}
}

var appCtx context.Context

func reset() { appCtx = context.Background() }

func packageVariable(server *http.Server) {
	<-appCtx.Done()
	reset()
	_ = server.Shutdown(appCtx)
}

func deferredAfterReassign(ctx context.Context, server *http.Server) {
	<-ctx.Done()
	defer func() { _ = server.Shutdown(ctx) }()
	ctx = context.Background()
}

func jumped(ctx context.Context, server *http.Server, now bool) error {
	if now {
		goto stop
	}
	<-ctx.Done()
stop:
	return server.Shutdown(ctx)
}

func selectAssign(ctx context.Context, server *http.Server, next chan context.Context) {
	<-ctx.Done()
	select {
	case ctx = <-next:
		_ = server.Shutdown(ctx)
	}
}

func rangeAssign(ctx context.Context, server *http.Server, list []context.Context) {
	<-ctx.Done()
	for _, ctx = range list {
		_ = server.Shutdown(ctx)
	}
	_ = server.Shutdown(ctx)
}

func closureReset(ctx context.Context, server *http.Server) {
	renew := func() { ctx = context.Background() }
	<-ctx.Done()
	renew()
	_ = server.Shutdown(ctx)
}

func addressTaken(ctx context.Context, server *http.Server) {
	<-ctx.Done()
	replace(&ctx)
	_ = server.Shutdown(ctx)
}

func replace(target *context.Context) { *target = context.Background() }

func shadowed(ctx context.Context, server *http.Server) {
	<-ctx.Done()
	func(ctx context.Context) {
		_ = server.Shutdown(ctx)
	}(context.Background())
}
`
	result := runOnePedanticRule(t, "shutdown-with-done-context", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf(
			"shutdown-with-done-context negative result = %#v",
			result.Files[0].Diagnostics,
		)
	}
}

func TestShutdownWithDoneContextHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/shutdowncontext\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import (
	"context"
	"net/http"
)

func suppressed(ctx context.Context, server *http.Server) {
	<-ctx.Done()
	//glippy:ignore shutdown-with-done-context -- this server has no in-flight requests to drain
	_ = server.Shutdown(ctx)
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import (
	"context"
	"net/http"
)

func generated(ctx context.Context, server *http.Server) {
	<-ctx.Done()
	_ = server.Shutdown(ctx)
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import (
	"context"
	"net/http"
)

func invalid(ctx context.Context, server *http.Server) {
	<-ctx.Done()
	_ = server.Shutdown(ctx)
}

var broken string = 1
`,
	)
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
				"shutdown-with-done-context": rules.SeverityError,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("shutdown-with-done-context policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID !=
					"shutdown-with-done-context" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed shutdown-with-done-context result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded shutdown-with-done-context result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestShutdownWithDoneContextMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"shutdown-with-done-context": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 shutdown-with-done-context selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("shutdown-with-done-context")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(
			metadata.Presets,
			[]rules.Preset{rules.PresetCorrectness, rules.PresetSuspicious},
		) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeFile}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("shutdown-with-done-context metadata = %#v, found = %v", metadata, found)
	}
}

func TestShutdownWithDoneContextRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewShutdownWithDoneContextRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkShutdownWithDoneContextPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"shutdown-with-done-context",
		"package sample\nimport (\n\t\"context\"\n\t\"net/http\"\n)\nfunc run(ctx context.Context, server *http.Server) error { <-ctx.Done(); return server.Shutdown(ctx) }\n",
	)
}
