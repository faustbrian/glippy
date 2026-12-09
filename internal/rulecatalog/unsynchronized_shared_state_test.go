package rulecatalog_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

const unsynchronizedSharedStateInput = `package sample

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
)

type server struct {
	mutex sync.Mutex
	hits int
	inner struct{ total int }
	items []int
	count atomic.Int64
}

func (s *server) work() {}

var processed int

func work() {}

func loopCounter(items []int) {
	var wait sync.WaitGroup
	count := 0
	for range items {
		wait.Go(func() {
			count++
		})
	}
	wait.Wait()
}

func twoGoroutines(s *server) {
	go func() {
		s.hits++
	}()
	go func() {
		_ = s.hits
	}()
}

func packageState() {
	go func() {
		processed = 1
	}()
	processed = 2
}

func parentRead(s *server) int {
	go func() {
		s.inner.total = 3
	}()
	return s.inner.total
}

func readerAndParentWrite(s *server) {
	go func() {
		_ = (s).hits
	}()
	s.hits = 4
}

func appendInLoop(s *server, group *errgroup) {
	for index := range 3 {
		go func() {
			s.items = append(s.items, index)
		}()
	}
}

type errgroup struct{}

func mutexEverywhere(s *server) {
	var wait sync.WaitGroup
	for range 3 {
		wait.Go(func() {
			s.mutex.Lock()
			defer s.mutex.Unlock()
			s.hits++
		})
	}
	wait.Wait()
	s.mutex.Lock()
	_ = s.hits
	s.mutex.Unlock()
}

func channelHandoff() int {
	result := 0
	done := make(chan struct{})
	go func() {
		result = 1
		close(done)
	}()
	<-done
	return result
}

func atomics(s *server) {
	var total int64
	for range 3 {
		go func() {
			atomic.AddInt64(&total, 1)
			s.count.Add(1)
		}()
	}
}

func joinedBeforeNext(s *server) {
	var wait sync.WaitGroup
	wait.Go(func() {
		s.hits = 1
	})
	wait.Wait()
	wait.Go(func() {
		_ = s.hits
	})
	wait.Wait()
}

func joinedEachIteration(items []int) {
	total := 0
	for range items {
		var wait sync.WaitGroup
		wait.Go(func() {
			total++
		})
		wait.Wait()
	}
}

func once(s *server, guard *sync.Once) {
	for range 3 {
		go func() {
			guard.Do(func() { s.hits = 1 })
		}()
	}
}

func perIteration(servers []*server) {
	for _, s := range servers {
		go func() {
			s.hits++
			s.work()
		}()
	}
}

func elements(results []int) {
	for index := range results {
		go func() {
			results[index] = index
		}()
	}
}

func goroutineLocal() {
	for range 3 {
		go func() {
			local := 0
			local++
			ptr := &local
			_ = ptr
		}()
	}
}

func parentPlainRead() int {
	result := 0
	go func() {
		result = 1
	}()
	return result
}

func parentAfterCall(s *server) int {
	go func() {
		s.hits = 1
	}()
	work()
	return s.hits
}

func parentAfterBlock(s *server) {
	go func() {
		s.hits = 1
	}()
	if true {
		_ = s.hits
	}
}

func readersOnly(s *server) {
	for range 3 {
		go func() {
			_ = s.hits
		}()
	}
	_ = s.hits
}

func waitsOnContext(ctx context.Context, s *server) {
	for range 3 {
		go func() {
			select {
			case <-ctx.Done():
			}
			s.hits++
		}()
	}
}

func rangesChannel(jobs chan int, s *server) {
	for range 3 {
		go func() {
			for range jobs {
				s.hits++
			}
		}()
	}
}

func notAGoroutine(s *server, client *http.Client) {
	var wait sync.WaitGroup
	wait.Add(1)
	go work()
	go func() {
		defer wait.Done()
		_, _ = client.Do(nil)
	}()
	s.work()
}

type pool struct{}

func (pool) Go(func()) {}

func Go(func()) {}

func otherGoMethods(s *server, choice int, ch chan int) {
	var workers pool
	workers.Go(func() { s.hits++ })
	Go(func() { s.hits++ })
	switch choice {
	case 1:
		go func() {
			_ = http.DefaultClient
			s.inner.total = 1
		}()
		run := func() {}
		_ = <-ch
		_ = s.inner.total
		run()
	}
}

func parentIncrement() int {
	count := 0
	go func() {
		count++
	}()
	count++
	return count
}

func parentReplace() {
	count := 0
	go func() {
		count++
	}()
	count = 5
}

func readAfterHTTPDo(client *http.Client) error {
	var err error
	go func() {
		_, err = client.Do(nil)
	}()
	return err
}

func enclosing() func() int {
	result := 0
	return func() int {
		go func() {
			result = 1
		}()
		return result
	}
}

func dispatch(jobs chan int) {
	handled := 0
	for job := range jobs {
		go func() {
			handled += job
		}()
	}
}

func threeClause() {
	handled := 0
	for index := 0; index < 3; index++ {
		go func() {
			handled += index
		}()
	}
}

func selected(ch chan int, s *server) {
	select {
	case <-ch:
		go func() {
			s.inner.total++
		}()
		go func() {
			s.inner.total++
		}()
	}
}

type counter struct{ n int64 }

func (c *counter) add() { atomic.AddInt64(&c.n, 1) }

func atomicElsewhere(c *counter) {
	go func() {
		c.n++
	}()
	go func() {
		c.n++
	}()
}

func valueCounter() {
	var c counter
	go func() {
		c.n++
	}()
	go func() {
		c.n++
	}()
}

func genericChannel[C ~chan int](jobs C, s *server) {
	for range 3 {
		go func() {
			for range jobs {
				s.hits++
			}
		}()
	}
}

var cache = map[string]int{}

func packageMap(keys []string) {
	var wait sync.WaitGroup
	for _, key := range keys {
		wait.Go(func() {
			cache[key] = len(key)
		})
	}
	wait.Wait()
}

type registry struct {
	entries map[string]int
	order []string
}

func fieldMap(r *registry, key string) int {
	go func() {
		delete(r.entries, key)
		clear(r.order)
	}()
	return len(r.entries)
}

func localMap(keys []string) {
	seen := map[string]bool{}
	for _, key := range keys {
		go func() {
			seen[key] = true
		}()
	}
}

func waitGroupLocalMap(keys []string) {
	seen := map[string]bool{}
	var wait sync.WaitGroup
	for _, key := range keys {
		wait.Go(func() {
			seen[key] = true
		})
	}
	wait.Wait()
}

func parentLen() int {
	seen := map[string]bool{}
	go func() {
		seen["a"] = true
	}()
	return len(seen)
}

func nestedLiteral(s *server) {
	go func() {
		defer func() { s.hits = 2 }()
		s.hits = 1
	}()
	go func() {
		s.hits = 3
	}()
}
`

func TestUnsynchronizedSharedStateReportsRaces(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(
		t,
		"unsynchronized-shared-state",
		unsynchronizedSharedStateInput,
	)
	assertLineTexts(
		t,
		unsynchronizedSharedStateInput,
		result,
		"unsynchronized-shared-state",
		[]string{
			"29:count",
			"37:s.hits",
			"46:processed",
			"53:s.inner.total",
			"60:(s).hits",
			"68:s.items",
			"271:count",
			"279:err",
			"288:result",
			"298:handled",
			"307:handled",
			"316:s.inner.total",
			"340:c.n",
			"363:cache",
			"376:r.entries",
			"396:seen",
			"405:seen",
			"413:s.hits",
		},
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].Message != "count is shared between goroutines without synchronization" ||
		len(diagnostics[0].Related) != 1 ||
		diagnostics[0].Related[0].Label !=
			"the goroutine is started on every iteration of this loop" ||
		diagnostics[1].Related[0].Label != "another goroutine accesses it here" ||
		diagnostics[2].Related[0].Label != "the starting function accesses it here" {
		t.Fatalf("unsynchronized-shared-state diagnostics = %#v", diagnostics)
	}
	related := func(index int) string {
		span := diagnostics[index].Related[0].Range
		return strings.SplitN(
			unsynchronizedSharedStateInput[span.Start:span.End],
			"\n",
			2,
		)[0]
	}
	if related(0) != "for range items {" ||
		related(1) != "s.hits" ||
		related(2) != "processed" ||
		related(6) != "count" ||
		related(9) != "for job := range jobs {" {
		t.Fatalf(
			"unsynchronized-shared-state related = %q %q %q %q %q",
			related(0),
			related(1),
			related(2),
			related(6),
			related(9),
		)
	}
}

func TestUnsynchronizedSharedStateRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	assertFunctionRuleInputs(t, rules.NewUnsynchronizedSharedStateRule().(rules.TypesRule))
}

func TestUnsynchronizedSharedStateReportsRangeFailures(t *testing.T) {
	t.Parallel()

	input := "package p\n\nfunc f() {\n\tcount := 0\n\tfor range 2 {\n\t\tgo func() { count++ }()\n\t}\n}\n\n" +
		"func g() int {\n\tcount := 0\n\tgo func() { count++ }()\n\treturn count\n}\n"
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "a.go", input, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}
	package_, err := (&types.Config{}).Check("example.com/p", fileSet, []*ast.File{file}, info)
	if err != nil {
		t.Fatal(err)
	}
	// A context whose source file is another path cannot map the access.
	loaded, err := source.Load("b.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	context := rules.NewTypesContext(
		loaded,
		file,
		fileSet,
		"example.com/p",
		package_,
		info,
		false,
		rules.OptionSet{},
		nil,
	)
	rule := rules.NewUnsynchronizedSharedStateRule().(rules.TypesRule)
	// f fails at its own finding, g at the goroutine read analysis.
	for _, declaration := range file.Decls {
		if findings, err := rule.RunTypes(context, declaration); err == nil {
			t.Fatalf("RunTypes() = %#v, want a range error", findings)
		}
	}
}

func TestUnsynchronizedSharedStateFollowsErrgroup(t *testing.T) {
	t.Parallel()

	input := `package sample

import "golang.org/x/sync/errgroup"

func racing(ids []int) error {
	var group errgroup.Group
	total := 0
	for range ids {
		group.Go(func() error {
			total++ //@ diag errgroup functions run at the same time
			return nil
		})
	}
	return group.Wait()
}

func joined() error {
	var group errgroup.Group
	total := 0
	group.Go(func() error {
		total = 1
		return nil
	})
	if err := group.Wait(); err != nil {
		return err
	}
	group.Go(func() error {
		_ = total
		return nil
	})
	return group.Wait()
}

func waiting(group *errgroup.Group, ids []int) {
	total := 0
	for range ids {
		go func() {
			_ = group.Wait()
			total++
		}()
	}
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"unsynchronized-shared-state",
		errgroupFixture(map[string]string{"sample.go": input}),
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"unsynchronized-shared-state lines = %v, want %v (%v)",
			got,
			want,
			messages,
		)
	}
}

func TestUnsynchronizedSharedStateReportsEachRaceOnceWithOtherRules(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
)

func collect(values []int) []int {
	var results []int
	go func() {
		results = append(results, 1)
	}()
	results = append(results, values...)
	return results
}

func plusOne() int {
	count := 0
	go func() {
		count++
	}()
	count = count + 1
	return count
}

func increment() {
	count := 0
	go func() {
		count++
	}()
	count++
}

func replaced() {
	count := 0
	go func() {
		count++
	}()
	count = 5
}

func afterDo(client *http.Client) error {
	var err error
	go func() {
		_, err = client.Do(nil)
	}()
	return err
}

func goLoopMap(keys []string) {
	seen := map[string]bool{}
	for _, key := range keys {
		go func() {
			seen[key] = true
		}()
	}
}

func twoGoMap() {
	seen := map[string]bool{}
	go func() {
		seen["a"] = true
	}()
	go func() {
		_ = seen["a"]
	}()
}

func waitGoMap(keys []string) {
	seen := map[string]bool{}
	var wait sync.WaitGroup
	for _, key := range keys {
		wait.Go(func() {
			seen[key] = true
		})
	}
	wait.Wait()
}

func parentLen() int {
	seen := map[string]bool{}
	go func() {
		seen["a"] = true
	}()
	return len(seen)
}

func replacedThenPrinted() {
	count := 0
	go func() {
		count++
	}()
	count = 5
	fmt.Println(count)
}

func replacedThenTested() {
	count := 0
	go func() {
		count++
	}()
	count = 0
	if count > 0 {
		return
	}
}
func enclosingMap(t *testing.T, keys []string) {
	seen := map[string]bool{}
	t.Run("all", func(t *testing.T) {
		for _, key := range keys {
			go func() {
				seen[key] = true
			}()
		}
	})
}

func genericMap[M ~map[string]bool](seen M, keys []string) {
	for _, key := range keys {
		go func() {
			seen[key] = true
		}()
	}
}
func twoWrites() (int, error) {
	var result int
	var err error
	go func() {
		result, err = 1, nil
	}()
	err = nil
	_ = result
	fmt.Println()
	return result, err
}
`
	got := make([]string, 0)
	for _, ruleID := range
		[]string{
			"unsynchronized-goroutine-read",
			"shared-unsafe-value-in-goroutines",
			"unsynchronized-shared-state",
		} {
		result := runOnePedanticRule(t, ruleID, input)
		for _, diagnostic := range result.Files[0].Diagnostics {
			line := strings.Count(input[:diagnostic.Range.Start], "\n") + 1
			got = append(got, fmt.Sprintf("%s:%d", diagnostic.RuleID, line))
		}
	}
	// Each function has one race, so the three rules together report it once.
	want := []string{
		"unsynchronized-goroutine-read:15",
		"unsynchronized-goroutine-read:24",
		"unsynchronized-goroutine-read:33",
		"unsynchronized-goroutine-read:96",
		"unsynchronized-goroutine-read:105",
		"unsynchronized-goroutine-read:134",
		"shared-unsafe-value-in-goroutines:56",
		"shared-unsafe-value-in-goroutines:64",
		"unsynchronized-shared-state:39",
		"unsynchronized-shared-state:47",
		"unsynchronized-shared-state:76",
		"unsynchronized-shared-state:85",
		"unsynchronized-shared-state:114",
		"unsynchronized-shared-state:123",
		// The goroutine writes both; the other rule reports the read of
		// result, this rule the write-write race on err.
		"unsynchronized-shared-state:131",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("findings = %v, want %v", got, want)
	}
}
