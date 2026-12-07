package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const sharedUnsafeValueInput = `package sample

import (
	"bytes"
	"fmt"
	"math/rand"
	randv2 "math/rand/v2"
	"strings"
	"sync"
)

func loopBuilder(items []string) string {
	var builder strings.Builder
	var wait sync.WaitGroup
	for _, item := range items {
		wait.Add(1)
		go func() {
			defer wait.Done()
			builder.WriteString(item)
		}()
	}
	wait.Wait()
	return builder.String()
}

func twoGoroutinesMap() map[string]int {
	counts := map[string]int{}
	done := make(chan struct{}, 2)
	go func() {
		counts["a"]++
		done <- struct{}{}
	}()
	go func() {
		counts["b"] = 1
		done <- struct{}{}
	}()
	<-done
	<-done
	return counts
}

func loopRand(source *rand.Rand, count int) {
	for range count {
		go func() {
			_ = source.Intn(10)
		}()
	}
}

func loopBufferArgument(count int) {
	buffer := &bytes.Buffer{}
	for index := range count {
		go fmt.Fprintf(buffer, "%d", index)
		go func() {
			fmt.Fprint(buffer, index)
			_ = buffer.Len()
		}()
	}
}

func loopDelete(table map[int]bool, count int) {
	for index := range count {
		go func() {
			delete(table, index)
		}()
	}
}

func countedLoop(table map[int]bool, count int) {
	for index := 0; index < count; index++ {
		go func() {
			table[index] = true
		}()
	}
}

func addressed(items []string) {
	var builder strings.Builder
	for _, item := range items {
		go func() {
			fmt.Fprint(&builder, item)
		}()
	}
}

func otherUses(source *rand.Rand, builder *strings.Builder, count int) {
	for range count {
		go func() {
			write := builder.WriteString
			_ = write
			copied := source
			_ = copied
		}()
	}
}

func locked(items []string) {
	var builder strings.Builder
	var mutex sync.Mutex
	for _, item := range items {
		go func() {
			mutex.Lock()
			defer mutex.Unlock()
			builder.WriteString(item)
		}()
	}
}

func perIteration(items []string) {
	for _, item := range items {
		var builder strings.Builder
		go func() {
			builder.WriteString(item)
		}()
	}
}

func once(items []string) {
	var builder strings.Builder
	go func() {
		builder.WriteString(items[0])
	}()
}

func readOnlyMap(table map[int]bool, count int) {
	for index := range count {
		go func() {
			_ = table[index]
		}()
	}
}

func readOnlyBuilder(builder *strings.Builder, count int) {
	for range count {
		go func() {
			_ = builder.Len()
		}()
	}
}

func syncMap(table *sync.Map, count int) {
	for index := range count {
		go func() {
			table.Store(index, true)
		}()
	}
}

func notGoroutine(items []string) {
	var builder strings.Builder
	for _, item := range items {
		func() {
			builder.WriteString(item)
		}()
	}
}

func bytesOnly(buffer *bytes.Buffer, count int) {
	for range count {
		go func() {
			_ = buffer.Bytes()
		}()
	}
}

type registry map[string]int

func namedMap(table registry, count int) {
	for range count {
		go func() {
			table["x"] = 1
		}()
	}
}

func cleared(table map[int]bool, count int) {
	for range count {
		go func() {
			clear(table)
		}()
	}
}

func readLocked(table map[int]bool, guard *sync.RWMutex, count int) {
	for index := range count {
		go func() {
			guard.RLock()
			defer guard.RUnlock()
			table[index] = true
		}()
	}
}

func randomV2(source *randv2.Rand, count int) {
	for range count {
		go func() {
			_ = source.IntN(10)
		}()
	}
}

func passedMap(table map[int]bool, count int) {
	for range count {
		go func() {
			fmt.Println(table)
		}()
	}
}

func nestedFunction(items []string) {
	for range items {
		go func() {
			var builder strings.Builder
			builder.WriteString("x")
		}()
	}
}
`

func TestSharedUnsafeValueInGoroutinesReportsConcurrentUse(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "shared-unsafe-value-in-goroutines", sharedUnsafeValueInput)
	assertLineTexts(
		t,
		sharedUnsafeValueInput,
		result,
		"shared-unsafe-value-in-goroutines",
		[]string{
			"19:builder.WriteString(item)",
			`30:counts["a"]++`,
			`34:counts["b"] = 1`,
			"45:source.Intn(10)",
			"55:fmt.Fprint(buffer, index)",
			"64:delete(table, index)",
			"72:table[index] = true",
			"81:fmt.Fprint(&builder, item)",
			`171:table["x"] = 1`,
			"179:clear(table)",
			"197:source.IntN(10)",
		},
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].Message !=
		"strings.Builder builder is used by goroutines that can run at the same time, with no lock" ||
		len(diagnostics[0].Related) != 1 ||
		diagnostics[0].Related[0].Label != "goroutine started in a loop" ||
		len(diagnostics[1].Related) != 1 ||
		diagnostics[1].Related[0].Label != "another goroutine uses it" {
		t.Fatalf("shared-unsafe-value-in-goroutines diagnostics = %#v", diagnostics)
	}
}

func TestSharedUnsafeValueInGoroutinesRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	assertFunctionRuleInputs(t, rules.NewSharedUnsafeValueInGoroutinesRule().(rules.TypesRule))
}
