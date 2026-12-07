package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const unsynchronizedGoroutineReadInput = `package sample

import (
	"fmt"
	"sync"
	"sync/atomic"
)

func compute() int { return 1 }

func direct() int {
	result := 0
	go func() {
		result = compute()
	}()
	return result
}

func argument() {
	var count int
	go func() {
		count++
	}()
	fmt.Println(count)
}

func assigned() int {
	total := 0
	go func() {
		total += compute()
	}()
	copy := total
	return copy
}

func condition() {
	ready := false
	go func() {
		ready = true
	}()
	if ready {
		fmt.Println("ready")
	}
}

func nestedArgument() {
	var name string
	go func() {
		name = "worker"
	}()
	fmt.Println(fmt.Sprint(name))
}

func waited() int {
	result := 0
	var wait sync.WaitGroup
	wait.Add(1)
	go func() {
		defer wait.Done()
		result = compute()
	}()
	wait.Wait()
	return result
}

func received() int {
	result := 0
	done := make(chan struct{})
	go func() {
		result = compute()
		close(done)
	}()
	<-done
	return result
}

func callFirst() int {
	result := 0
	go func() {
		result = compute()
	}()
	value := compute() + result
	return value
}

func callBeforeInArguments() {
	result := 0
	go func() {
		result = compute()
	}()
	fmt.Println(compute(), result)
}

func localInGoroutine() int {
	go func() {
		result := compute()
		_ = result
	}()
	result := 0
	return result
}

func readBeforeGo() int {
	result := 0
	value := result
	go func() {
		result = compute()
	}()
	_ = len("x")
	return value
}

func notWritten() int {
	result := 0
	go func() {
		fmt.Println(result)
	}()
	return result
}

func afterLoop(items []int) int {
	sum := 0
	go func() {
		sum = 1
	}()
	for _, item := range items {
		sum += item
	}
	return sum
}

func deferred() int {
	result := 0
	go func() {
		result = 1
	}()
	defer fmt.Println("done")
	return result
}

var counter int

func sent(results chan int) {
	result := 0
	go compute()
	go func() {
		result = 1
		counter = 2
		_ = compute()
	}()
	results <- result
}

func inCase(mode int, results chan int) int {
	result := 0
	switch mode {
	case 1:
		go func() {
			result = 1
		}()
		switch result {
		}
	}
	select {
	case <-results:
		go func() {
			result = 2
		}()
		switch value := any(result).(type) {
		default:
			_ = value
		}
	}
	return 0
}

func loopHeader() {
	start := 0
	go func() {
		start = 1
	}()
	for index := start; index < 3; index++ {
	}
}

func unordered() int {
	result := 0
	go func() {
		result = 1
	}()
	read := func() int { return result }
	value := result + compute()
	return read() + value
}

func innerCall() {
	result := 0
	go func() {
		items := []int{0}
		items[0] = 1
		result = 1
	}()
	fmt.Println(result, compute())
}

func lockedWrite() int {
	var mutex sync.Mutex
	result := 0
	go func() {
		mutex.Lock()
		result = 1
		mutex.Unlock()
	}()
	mutex.Lock()
	defer mutex.Unlock()
	return result
}

func gatedWrite() int {
	start := make(chan struct{})
	result := 0
	go func() {
		<-start
		result = 1
	}()
	old := result
	close(start)
	return old
}

func receivedWrite(values chan int) int {
	result := 0
	go func() {
		result = <-values
	}()
	return result
}

func writeBeforeLock() int {
	var mutex sync.Mutex
	result := 0
	go func() {
		result = 1
		mutex.Lock()
		result = 2
		mutex.Unlock()
	}()
	return result
}

func selectedWrite(start chan struct{}) int {
	result := 0
	go func() {
		select {
		case <-start:
		}
		result = 1
	}()
	return result
}

func polledWrite(ready *atomic.Bool) int {
	result := 0
	go func() {
		for !ready.Load() {
		}
		result = 1
	}()
	return result
}

func sentWrite(handoff chan int) int {
	result := 0
	go func() {
		handoff <- 1
		result = 1
	}()
	return result
}

type semaphore struct{}

func (semaphore) Acquire() {}

func acquiredWrite(gate semaphore) int {
	result := 0
	go func() {
		gate.Acquire()
		result = 1
	}()
	return result
}

func swappedWrite(state *atomic.Int32) int {
	result := 0
	go func() {
		if state.CompareAndSwap(0, 1) {
			result = 1
		}
	}()
	return result
}

func register(func()) {}

func callbackWrite() int {
	result := 0
	go func() {
		register(func() { result = 1 })
	}()
	return result
}

func waitErr(*sync.WaitGroup, *error) {}

func addressed() error {
	var wait sync.WaitGroup
	var err error
	wait.Add(1)
	go func() {
		defer wait.Done()
		err = nil
	}()
	waitErr(&wait, &err)
	return err
}

func builtinOnly() int {
	values := []int{}
	go func() {
		values = append(values, 1)
	}()
	return len(values)
}
`

func TestUnsynchronizedGoroutineReadReportsRacingReads(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(
		t,
		"unsynchronized-goroutine-read",
		unsynchronizedGoroutineReadInput,
	)
	assertLineTexts(
		t,
		unsynchronizedGoroutineReadInput,
		result,
		"unsynchronized-goroutine-read",
		[]string{
			"16:result",
			"24:count",
			"32:total",
			"41:ready",
			"51:name",
			"151:result",
			"161:result",
			"169:result",
			"182:start",
			"248:result",
			"333:values",
		},
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].Message !=
		"result is read while the goroutine that writes it may still be running" ||
		len(diagnostics[0].Related) != 1 ||
		diagnostics[0].Related[0].Label != "goroutine writes it here" {
		t.Fatalf("unsynchronized-goroutine-read diagnostics = %#v", diagnostics)
	}
}

func TestUnsynchronizedGoroutineReadRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	assertFunctionRuleInputs(t, rules.NewUnsynchronizedGoroutineReadRule().(rules.TypesRule))
}
