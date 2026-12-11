package rulecatalog_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const timeAfterInLoopSource = `package sample

import (
	"context"
	"log"
	"os"
	"time"
)

func idle(messages <-chan string, timeout time.Duration) {
	for {
		select {
		case message := <-messages:
			_ = message
		case <-time.After(timeout):
			return
		}
	}
}

func busy(timeout time.Duration) {
	for range 10 {
		select {
		case value := <-(time.After(timeout)):
			_ = value
		default:
		}
	}
}

func ticking(items []int) {
	for _, item := range items {
		_ = item
		<-time.Tick(time.Second)
	}
}

func selectTick(messages <-chan string) {
	for {
		select {
		case <-messages:
		case <-time.Tick(time.Second):
		}
	}
}

func nestedHeader(groups [][]int) {
	for _, group := range groups {
		for range time.Tick(time.Second) {
			_ = group
			break
		}
	}
}

func labelledSelect(messages <-chan string) {
	for {
	wait:
		select {
		case <-messages:
			break wait
		case <-time.After(time.Second):
			return
		}
	}
}

func inner(rounds int, messages <-chan string) {
	for range rounds {
		for {
			select {
			case <-messages:
				continue
			case <-time.After(time.Second):
				return
			}
		}
	}
}

func inLoopLabels(messages <-chan string, mode int) {
	for {
	retry:
		switch mode {
		case 1:
			select {
			case <-messages:
				break retry
			case <-time.After(time.Second):
				return
			}
		}
		select {
		case <-messages:
			goto retry
		case <-time.After(time.Second):
			return
		}
	}
}

func twoTimers(short, long time.Duration) {
	for {
		select {
		case <-time.After(short):
		case <-time.After(long):
			return
		}
	}
}

func poll(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func leaving(ctx context.Context, done chan struct{}, logger *log.Logger) {
outer:
	for {
		select {
		case <-ctx.Done():
			panic("stopped")
		case <-done:
			break outer
		case <-time.After(time.Second):
		}
		select {
		case <-ctx.Done():
			os.Exit(1)
		case <-time.After(time.Second):
		}
		select {
		case <-ctx.Done():
			log.Fatal("stopped")
		case <-time.After(time.Second):
		}
		select {
		case <-ctx.Done():
			logger.Fatalf("stopped")
		case <-time.After(time.Second):
		}
		select {
		case <-ctx.Done():
			goto end
		case <-time.After(time.Second):
		}
	}
end:
}

func sleeping(items []int) {
	for range items {
		<-time.After(time.Second)
		select {
		case <-time.After(time.Second):
		}
	}
}

func deadline(messages <-chan string) {
	for {
		timeout := time.After(time.Second)
		select {
		case <-messages:
		case <-timeout:
			return
		}
	}
}

func literal(messages <-chan string) {
	for range 3 {
		go func() {
			select {
			case <-messages:
			case <-time.After(time.Second):
			}
		}()
	}
}

type worker struct{ tick <-chan time.Time }

func workers(pool []worker, run func(<-chan time.Time)) {
	for index := range pool {
		go run(time.Tick(time.Second))
		pool[index].tick = time.Tick(time.Minute)
	}
}

func outside(messages <-chan string) {
	ticker := time.Tick(time.Second)
	select {
	case <-messages:
	case <-time.After(time.Second):
	case <-ticker:
	}
	for range ticker {
	}
	for range time.Tick(time.Second) {
		break
	}
}
`

func TestTimeAfterInLoopReportsTimersCreatedPerIteration(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "time-after-in-loop", timeAfterInLoopSource)
	after := "time.After in a select loop allocates a new timer on every iteration"
	tick := "time.Tick in a loop allocates a new ticker on every iteration"
	want := []struct {
		call string
		loop string
		message string
	}{
		{
			"time.After(timeout):\n\t\t\treturn",
			"for {\n\t\tselect {\n\t\tcase message",
			after,
		},
		{"time.After(timeout))", "for range 10", after},
		{"time.Tick(time.Second)\n\t}", "for _, item := range items", tick},
		{
			"time.Tick(time.Second):",
			"for {\n\t\tselect {\n\t\tcase <-messages:\n\t\tcase <-time.Tick",
			tick,
		},
		{"time.Tick(time.Second) {\n\t\t\t_ = group", "for _, group := range groups", tick},
		{
			"time.After(time.Second):\n\t\t\treturn\n\t\t}\n\t}\n}\n\nfunc inner",
			"for {\n\twait:",
			after,
		},
		{
			"time.After(time.Second):\n\t\t\t\treturn\n\t\t\t}\n\t\t}\n\t}\n}\n\nfunc inLoopLabels",
			"for {\n\t\t\tselect {\n\t\t\tcase <-messages:\n\t\t\t\tcontinue",
			after,
		},
		{
			"time.After(time.Second):\n\t\t\t\treturn\n\t\t\t}\n\t\t}\n\t\tselect",
			"for {\n\tretry:",
			after,
		},
		{
			"time.After(time.Second):\n\t\t\treturn\n\t\t}\n\t}\n}\n\nfunc twoTimers",
			"for {\n\tretry:",
			after,
		},
		{"time.After(long)", "for {\n\t\tselect {\n\t\tcase <-time.After(short)", after},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("time-after-in-loop result = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(timeAfterInLoopSource, want[index].call)
		end := start + strings.Index(want[index].call, ")") + 1
		loop := strings.Index(timeAfterInLoopSource, want[index].loop)
		if start < 0 ||
			loop < 0 ||
			diagnostic.RuleID != "time-after-in-loop" ||
			diagnostic.MessageKey != "time-after-in-loop" ||
			diagnostic.Message != want[index].message ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != end ||
			len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Label != "loop" ||
			diagnostic.Related[0].Range.Start != loop ||
			diagnostic.Related[0].Range.End != loop + len("for") {
			t.Fatalf("time-after-in-loop diagnostic[%d] = %#v", index, diagnostic)
		}
	}
	if diagnostics[0].Label != "new timer on every iteration" ||
		diagnostics[0].Help !=
			"create one time.Timer before the loop and Reset it when the loop goes round" ||
		diagnostics[2].Label != "new ticker on every iteration" ||
		diagnostics[2].Help !=
			"create one time.Ticker with time.NewTicker before the loop and stop it after the loop" {
		t.Fatalf("time-after-in-loop labels = %#v", diagnostics)
	}
}

func TestTimeAfterInLoopHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/timers\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		"package sample\n\nimport \"time\"\n\nfunc suppressed() {\n\tfor {\n" +
			"\t\t//glippy:ignore time-after-in-loop -- runs a handful of times\n" +
			"\t\t<-time.Tick(time.Second)\n\t}\n}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage sample\n\nimport \"time\"\n\n" +
			"func generated() {\n\tfor {\n\t\t<-time.Tick(time.Second)\n\t}\n}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		"package invalid\n\nimport \"time\"\n\nfunc invalid() {\n\tvar broken string = 1\n" +
			"\t_ = broken\n\tfor {\n\t\t<-time.Tick(time.Second)\n\t}\n}\n",
	)
	result := runOneRulePackages(t, root, "time-after-in-loop")
	requirePolicyFiles(t, "time-after-in-loop", result)
}

func TestTimeAfterInLoopSkipsTestFiles(t *testing.T) {
	t.Parallel()

	result := runRuleWithOptions(
		t,
		"time-after-in-loop",
		map[string]string{
			"sample.go": "package sample\n",
			"sample_test.go": "package sample\n\nimport \"time\"\n\n" +
				"func tested() {\n\tfor {\n\t\t<-time.Tick(time.Second)\n\t}\n}\n",
		},
		nil,
	)
	loaded := false
	for _, file := range result.Files {
		loaded = loaded || filepath.Base(file.Path) == "sample_test.go"
	}
	if !loaded {
		t.Fatalf("time-after-in-loop did not load sample_test.go: %#v", result.Files)
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("time-after-in-loop test file result = %#v", file.Diagnostics)
		}
	}
}

func TestTimeAfterInLoopRequiresTypes(t *testing.T) {
	t.Parallel()

	rule := rules.NewTimeAfterInLoopRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil) = %#v, %v", findings, err)
	}
}
