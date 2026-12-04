package rulecatalog_test

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestStaticWorkerPoolReportsFixedPools(t *testing.T) {
	t.Parallel()

	input := `package sample

import "context"

type job struct{ id int }

func process(job) {}

func rangeWorkers(workers int, jobs chan job) {
	for range workers {
		go func() {
			for current := range jobs {
				process(current)
			}
		}()
	}
}

func selectWorkers(ctx context.Context, jobs <-chan job) {
	for i := 0; i < 4; i++ {
		go func() {
			for {
				select {
				case current, ok := <-jobs:
					if !ok {
						return
					}
					process(current)
				case <-ctx.Done():
					return
				}
			}
		}()
	}
}

func worker(id int, queue <-chan job) {
	for current := range queue {
		process(current)
	}
}

func namedWorkers(limit, items int) {
	jobs := make(chan job)
	for index := range min(limit, items) {
		go worker(index, jobs)
	}
	close(jobs)
}

type pool struct{ jobs chan job }

var shared = make(chan job)

func fieldAndPackageWorkers(p *pool) {
	for i := 8; i > 0; i-- {
		go func() {
			for current := range p.jobs {
				process(current)
			}
		}()
		go func() {
			for {
				process(<-shared)
			}
		}()
	}
}

type count int

func generic[T any](queue <-chan T, options ...int) {
	for value := range queue {
		_ = value
	}
}

func moreShapes(n count, quit chan struct{}, jobs chan job) {
	for i := count(0); n > i; i += 2 {
		go func() {
			for {
				select {
				case <-quit:
					return
				case current := <-jobs:
					process(current)
				}
			}
		}()
	}
	for range n {
		go generic(jobs)
	}
	for i := 0; i != 3; i++ {
		go func(in <-chan job) {
			for current := range in {
				process(current)
			}
		}(jobs)
	}
	for range n {
		go func() {
			for range jobs {
				process(job{})
			}
		}()
	}
	for range 2 {
		for range 3 {
			go func() {
				for current := range jobs {
					process(current)
				}
			}()
		}
	}
}
`
	result := runOnePedanticRule(t, "static-worker-pool", input)
	assertRuleRanges(
		t,
		input,
		result,
		"static-worker-pool",
		"static-worker-pool",
		[]string{
			"go func()",
			"go func()",
			"go worker",
			"go func()",
			"go func()",
			"go func()",
			"go generic",
			"go func(in <-chan job)",
			"go func()",
			"go func()",
		},
	)
	messages := []string{
		"jobs",
		"jobs",
		"jobs",
		"p.jobs",
		"shared",
		"jobs",
		"jobs",
		"jobs",
		"jobs",
		"jobs",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"loop starts a fixed pool of workers that pull from " + messages[index] ||
			diagnostic.Help !=
				"start one goroutine per item under a bound instead, with errgroup.Group and SetLimit or a semaphore" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("static-worker-pool diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestStaticWorkerPoolIgnoresSpawnPerItemAndOtherShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import "time"

type job struct{ id int }

func process(job) {}

func perItem(items []job) {
	for _, item := range items {
		go func() { process(item) }()
	}
}

func barrier(start chan struct{}, items []job) {
	for i := 0; i < len(items); i++ {
		go func() {
			<-start
			process(items[i])
		}()
	}
}

func ownChannel(workers int) {
	for range workers {
		jobs := make(chan job)
		go func() {
			for current := range jobs {
				process(current)
			}
		}()
		close(jobs)
	}
}

func producers(workers int, results chan<- job) {
	for range workers {
		go func() { results <- job{} }()
	}
}

type pool struct{ jobs chan job }

func (p *pool) run() {
	for current := range p.jobs {
		process(current)
	}
}

func methodWorkers(p *pool, start func(chan job), jobs chan job) {
	for range 4 {
		go p.run()
		go start(jobs)
		go func() {
			func() {
				for current := range jobs {
					process(current)
				}
			}()
		}()
	}
}

func untilDone(done func() bool, jobs chan job) {
	for !done() {
		go func() {
			for current := range jobs {
				process(current)
			}
		}()
	}
}

func onceEach(workers int, jobs chan job) {
	for range workers {
		go func() { process(<-jobs) }()
	}
}

func gates(items []job, n int, ratio float64, p *pool, stop chan struct{}, jobs chan job) {
	for range items {
		go func() {
			for current := range jobs {
				process(current)
			}
		}()
	}
	j := 0
	for i := 0; j < n; i++ {
		go func() {
			for current := range jobs {
				process(current)
			}
		}()
	}
	for i := 0; i < n; i = next(i) {
		go func() {
			for current := range jobs {
				process(current)
			}
		}()
	}
	for f := 0.0; f < ratio; f++ {
		go func() {
			for current := range jobs {
				process(current)
			}
		}()
	}
	for range n {
		go p.drain(jobs)
		local := make(chan job)
		go drain(local)
		go func() {
			for _, item := range items {
				process(item)
			}
		}()
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(time.Second):
					poll()
				}
			}
		}()
		go func() {
			for current := <-jobs; current.id > 0; current.id-- {
				process(current)
			}
		}()
		for _, item := range items {
			go func() {
				process(item)
				for current := range jobs {
					process(current)
				}
			}()
		}
	}
}

func next(i int) int { return i + 1 }

func poll() {}

func (p *pool) drain(queue chan job) {
	for current := range queue {
		process(current)
	}
}

func drain(queue chan job) {
	for current := range queue {
		process(current)
	}
}

func nestedLiteral(workers int, jobs chan job) {
	for range workers {
		func() {
			go func() {
				for current := range jobs {
					process(current)
				}
			}()
		}()
	}
}
`
	result := runOnePedanticRule(t, "static-worker-pool", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("static-worker-pool negative result = %#v", result)
	}
}

func TestStaticWorkerPoolMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("static-worker-pool")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{rules.NodeForStmt, rules.NodeRangeStmt},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryMaintainability, rules.CategoryStyle},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 ||
		len(metadata.KnownLimitations) != 3 {
		t.Fatalf("static-worker-pool metadata = %#v, found = %v", metadata, found)
	}
}

func TestStaticWorkerPoolRejectsMissingInputs(t *testing.T) {
	t.Parallel()

	rule := rules.NewStaticWorkerPoolRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkStaticWorkerPoolPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(
		b,
		filepath.Join(root, "go.mod"),
		"module example.com/staticworkerpoolbenchmark\n\ngo 1.25.0\n",
	)
	writeFixture(
		b,
		filepath.Join(root, "sample.go"),
		"package sample\nfunc run(jobs chan int) {\n\tfor range 4 {\n\t\tgo func() {\n\t\t\tfor job := range jobs {\n\t\t\t\t_ = job\n\t\t\t}\n\t\t}()\n\t}\n}\n",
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
			Overrides: map[string]rules.Severity{
				"static-worker-pool": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
		1,
	)
}
