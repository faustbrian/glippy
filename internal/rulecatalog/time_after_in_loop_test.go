package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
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

func poll(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func leaving(ctx context.Context, done chan struct{}) {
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
	want := []struct {
		call string
		loop string
		message string
	}{
		{
			"time.After(timeout):\n\t\t\treturn",
			"for {\n\t\tselect {\n\t\tcase message",
			"time.After in a select loop allocates a new timer on every iteration",
		},
		{
			"time.After(timeout))",
			"for range 10",
			"time.After in a select loop allocates a new timer on every iteration",
		},
		{
			"time.Tick(time.Second)\n\t}",
			"for _, item := range items",
			"time.Tick in a loop allocates a new ticker on every iteration",
		},
		{
			"time.Tick(time.Second) {",
			"for _, group := range groups",
			"time.Tick in a loop allocates a new ticker on every iteration",
		},
		{
			"time.After(time.Second):\n\t\t\treturn\n\t\t}\n\t}\n}\n\nfunc poll",
			"for {\n\twait:",
			"time.After in a select loop allocates a new timer on every iteration",
		},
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

func TestTimeAfterInLoopExplainsLeaksBeforeGo123(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/timers\n\ngo 1.22\n")
	writeFixture(t, filepath.Join(root, "sample.go"), timeAfterInLoopSource)
	writeFixture(
		t,
		filepath.Join(root, "newer.go"),
		"//go:build go1.23\n\npackage sample\n\nimport \"time\"\n\n" +
			"func newer() {\n\tfor {\n\t\t<-time.Tick(time.Second)\n\t}\n}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "sample_test.go"),
		"package sample\n\nimport \"time\"\n\n" +
			"func tested() {\n\tfor {\n\t\t<-time.Tick(time.Second)\n\t}\n}\n",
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
				"time-after-in-loop": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.22",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	messages := make(map[string][]string)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			name := filepath.Base(file.Path)
			messages[name] = append(messages[name], diagnostic.Message)
		}
	}
	after := "time.After in a select loop leaves a timer on every iteration: before Go 1.23 it is not collected until it fires"
	tick := "time.Tick in a loop leaks a ticker on every iteration: before Go 1.23 a ticker is never stopped or collected"
	if len(messages) != 2 ||
		strings.Join(messages["sample.go"], "\n") !=
			strings.Join([]string{after, after, tick, tick, after}, "\n") ||
		strings.Join(messages["newer.go"], "\n") !=
			"time.Tick in a loop allocates a new ticker on every iteration" {
		t.Fatalf("time-after-in-loop messages = %#v", messages)
	}
}

func TestTimeAfterInLoopRequiresTypes(t *testing.T) {
	t.Parallel()

	rule := rules.NewTimeAfterInLoopRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil) = %#v, %v", findings, err)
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
