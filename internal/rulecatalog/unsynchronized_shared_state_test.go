package rulecatalog_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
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
			"262:s.hits",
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
}

func TestUnsynchronizedSharedStateRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	assertFunctionRuleInputs(t, rules.NewUnsynchronizedSharedStateRule().(rules.TypesRule))
}

func TestUnsynchronizedSharedStateReportsRangeFailures(t *testing.T) {
	t.Parallel()

	input := "package p\n\nfunc f() {\n\tcount := 0\n\tfor range 2 {\n\t\tgo func() { count++ }()\n\t}\n}\n"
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
	if findings, err := rule.RunTypes(context, file.Decls[0]); err == nil {
		t.Fatalf("RunTypes() = %#v, want a range error", findings)
	}
}
