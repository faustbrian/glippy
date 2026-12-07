package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const unsynchronizedGoroutineReadInput = `package sample

import (
	"fmt"
	"sync"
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
		[]string{"15:result", "23:count", "31:total", "40:ready", "50:name", "145:values"},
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
