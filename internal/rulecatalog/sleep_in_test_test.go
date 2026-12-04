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

func TestSleepInTestReportsTestsThatSleep(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"testing"
	clock "time"
)

func TestWorker(t *testing.T) {
	clock.Sleep(100 * clock.Millisecond)
	t.Run("sub", func(sub *testing.T) {
		clock.Sleep(clock.Second)
	})
	(clock.Sleep)(clock.Millisecond)
	for _, name := range []string{"a"} {
		t.Run(name, func(t *testing.T) { clock.Sleep(clock.Microsecond) })
		clock.Sleep(clock.Nanosecond)
	}
	for range 3 {
		clock.Sleep(clock.Hour)
	}
	for _, name := range []string{"a", ""} {
		clock.Sleep(2 * clock.Hour)
		for _, part := range name {
			if part == ' ' {
				break
			}
		}
		switch name {
		case "":
			break
		}
	inner:
		for range 2 {
			break inner
		}
	}
cases:
	for _, name := range []string{"b"} {
		clock.Sleep(3 * clock.Hour)
		for _, part := range name {
			if part == 'x' {
				continue cases
			}
		}
	}
}

func FuzzWorker(f *testing.F) {
	clock.Sleep(clock.Minute)
	f.Fuzz(func(t *testing.T, input string) { clock.Sleep(clock.Millisecond) })
}

func waitReady(tb testing.TB) {
	clock.Sleep(clock.Millisecond)
}

func TestBlank(_ *testing.T) {
	clock.Sleep(clock.Millisecond)
}

type T = *testing.T

func aliased(t T) { clock.Sleep(clock.Millisecond) }
`
	result := runSleepInTest(t, map[string]string{"sample_test.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"sleep-in-test",
		"sleep-in-test",
		[]string{
			"clock.Sleep(100 * clock.Millisecond)",
			"clock.Sleep(clock.Second)",
			"(clock.Sleep)(clock.Millisecond)",
			"clock.Sleep(clock.Microsecond)",
			"clock.Sleep(clock.Nanosecond)",
			"clock.Sleep(clock.Hour)",
			"clock.Sleep(2 * clock.Hour)",
			"clock.Sleep(3 * clock.Hour)",
			"clock.Sleep(clock.Minute)",
			"clock.Sleep(clock.Millisecond)",
			"clock.Sleep(clock.Millisecond)",
			"clock.Sleep(clock.Millisecond)",
			"clock.Sleep(clock.Millisecond)",
		},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"test waits with time.Sleep, which is flaky under load and slows every run" ||
			diagnostic.Help !=
				"wait for the event itself through a channel, a sync.WaitGroup, or a polled condition with a deadline, or run the test in testing/synctest" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("sleep-in-test diagnostic = %#v", diagnostic)
		}
	}
}

func TestSleepInTestIgnoresSimulatedWorkAndOtherWaits(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

type fakeClock struct{}

func (fakeClock) Sleep(time.Duration) {}

func TestSimulated(t *testing.T) {
	done := make(chan struct{})
	go func() {
		time.Sleep(time.Millisecond)
		close(done)
	}()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(time.Millisecond)
	}))
	defer server.Close()
	slow := func() { time.Sleep(time.Millisecond) }
	slow()
	var clock fakeClock
	clock.Sleep(time.Second)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timeout")
	}
}

func TestBubble(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Second)
		t.Run("nested", func(t *testing.T) { time.Sleep(time.Second) })
	})
}

func BenchmarkSetup(b *testing.B) {
	time.Sleep(time.Millisecond)
	for b.Loop() {
	}
}

func TestStarted(t *testing.T) {
	go time.Sleep(time.Millisecond)
}

func BenchmarkSlow(b *testing.B) {
	for b.Loop() {
		time.Sleep(time.Nanosecond)
	}
}

func notATest() { time.Sleep(time.Millisecond) }

func TestPolls(t *testing.T) {
	deadline := time.Now().Add(time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("not ready")
		}
		time.Sleep(time.Millisecond)
	}
	for {
		if ready() {
			break
		}
		time.Sleep(time.Millisecond)
	}
	for range 3 {
		if ready() {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

func TestLabelledPoll(t *testing.T) {
poll:
	for {
		if ready() {
			break poll
		}
		time.Sleep(time.Millisecond)
	}
}

func ready() bool { return true }

func TestTable(t *testing.T) {
outer:
	for _, name := range []string{"a"} {
		for range 10 {
			if name != "" {
				continue outer
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("not ready")
	}
}
`
	result := runSleepInTest(
		t,
		map[string]string{
			"sample_test.go": input,
			"sample.go": "package sample\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc Wait(t *testing.T) { time.Sleep(time.Millisecond) }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("sleep-in-test negative result = %#v", result)
		}
	}
	if len(result.Files) != 2 {
		t.Fatalf("sleep-in-test files = %#v", result.Files)
	}
}

func TestSleepInTestHonorsSuppressionsAndGeneratedFiles(t *testing.T) {
	t.Parallel()

	result := runSleepInTest(
		t,
		map[string]string{
			"suppressed_test.go": "package sample\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestSuppressed(t *testing.T) {\n\t//glippy:ignore sleep-in-test -- the stub has no ready signal\n\ttime.Sleep(time.Millisecond)\n}\n",
			"generated_test.go": "// Code generated by tool; DO NOT EDIT.\n\npackage sample\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestGenerated(t *testing.T) { time.Sleep(time.Millisecond) }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("sleep-in-test suppressed or generated result = %#v", result)
		}
	}
	suppressed := 0
	for _, file := range result.Files {
		suppressed += len(file.Suppressed)
	}
	if suppressed != 1 {
		t.Fatalf("sleep-in-test suppressed = %d, result = %#v", suppressed, result)
	}
}

func TestSleepInTestMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("sleep-in-test")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetPedantic}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeFile}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryMaintainability, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 ||
		len(metadata.KnownLimitations) != 4 {
		t.Fatalf("sleep-in-test metadata = %#v, found = %v", metadata, found)
	}
}

func TestSleepInTestRejectsMissingInputs(t *testing.T) {
	t.Parallel()

	rule := rules.NewSleepInTestRule()
	typed, ok := rule.(rules.TypesRule)
	if !ok {
		t.Fatal("sleep-in-test is not a types rule")
	}
	if _, err := typed.RunTypes(nil, nil); err == nil {
		t.Fatal("sleep-in-test accepted a missing context")
	}
}

func runSleepInTest(t *testing.T, files map[string]string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sleepintest\n\ngo 1.25.0\n",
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
			Overrides: map[string]rules.Severity{"sleep-in-test": rules.SeverityWarn},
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
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"sleep-in-test package load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}

func BenchmarkSleepInTestPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/sleepintestbenchmark\n\ngo 1.25.0\n",
	)
	writeFixture(
		b,
		filepath.Join(root, "sample_test.go"),
		"package sample\nimport (\n\t\"testing\"\n\t\"time\"\n)\nfunc TestRun(t *testing.T) { time.Sleep(time.Nanosecond) }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	benchmarkPackageRuns(
		b,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{"sleep-in-test": rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
		1,
	)
}
