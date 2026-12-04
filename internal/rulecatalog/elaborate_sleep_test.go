package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestElaborateSleepReportsTimeAfterSelectsWithSafeFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"time"
	clock "time"
)

func sleeps(d time.Duration, ch chan int) {
	select {
	case <-time.After(d):
	}
	select {
	case <-clock.After(2 * d): // waited
		fmt.Println("slept")
	}
	const pause = time.Millisecond
	select {
	case <-(time.After)(pause):
	}
	select {
	case (<-time.After(d * /* twice */ 2)):
	}
	for {
		select {
		case <-time.After(d):
			if len(ch) > 0 {
				return
			}
		}
	}
}
`
	assertSelectDiagnostics(
		t,
		"elaborate-sleep",
		input,
		[]string{
			"10:elaborate-sleep:fix",
			"13:elaborate-sleep:fix",
			"18:elaborate-sleep:fix",
			"21:elaborate-sleep:fix",
			"25:elaborate-sleep:fix",
		},
	)
	want := `package sample

import (
	"fmt"
	"time"
	clock "time"
)

func sleeps(d time.Duration, ch chan int) {
	time.Sleep(d)
	clock.Sleep(2 * d) // waited
	fmt.Println("slept")
	const pause = time.Millisecond
	time.Sleep(pause)
	time.Sleep(d * /* twice */ 2)
	for {
		time.Sleep(d)
		if len(ch) > 0 {
			return
		}
	}
}
`
	assertSelectFixes(t, "elaborate-sleep", "use-time-sleep", input, want)
}

func TestElaborateSleepHandlesDotImports(t *testing.T) {
	t.Parallel()

	input := `package sample

import . "time"

func sleeps(d Duration) {
	select {
	case <-After(d):
	}
	{
		Sleep := func(Duration) {}
		Sleep(d)
		select {
		case <-After(d):
		}
	}
}
`
	assertSelectDiagnostics(
		t,
		"elaborate-sleep",
		input,
		[]string{"6:elaborate-sleep:fix", "12:elaborate-sleep:none"},
	)
	want := `package sample

import . "time"

func sleeps(d Duration) {
	Sleep(d)
	{
		Sleep := func(Duration) {}
		Sleep(d)
		select {
		case <-After(d):
		}
	}
}
`
	assertSelectFixes(t, "elaborate-sleep", "use-time-sleep", input, want)
}

func TestElaborateSleepWithholdsFixesThatChangeBehaviourOrDropComments(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"time"
)

func run(d time.Duration, ready bool) {
wait:
	select {
	case <-time.After(d):
		if ready {
			break wait
		}
	}
	select {
	case <-time.After(d):
		if ready {
			break
		}
		fmt.Println()
	}
	select {
	case <-time.After(d):
		d := 2
		_ = d
	}
	select { // why
	case <-time.After(d):
	}
	select {
	case <-time.After(d):
		select {
		case <-time.After(d):
		}
	}
}

func timeout(d time.Duration, ready bool) (err error) {
	if ready {
		select {
		case <-time.After(d):
			err := fmt.Errorf("timed out after %v", d)
			fmt.Println(err)
		}
		return
	}
	return nil
}
`
	assertSelectDiagnostics(
		t,
		"elaborate-sleep",
		input,
		[]string{
			"10:elaborate-sleep:none",
			"16:elaborate-sleep:none",
			"23:elaborate-sleep:none",
			"28:elaborate-sleep:withheld",
			"31:elaborate-sleep:none",
			"33:elaborate-sleep:fix",
			"41:elaborate-sleep:none",
		},
	)
}

func TestElaborateSleepIgnoresOtherSelectsAndChannels(t *testing.T) {
	t.Parallel()

	input := `package sample

import "time"

func After(d time.Duration) <-chan time.Time { return nil }

func makeAfter() func(time.Duration) <-chan time.Time { return time.After }

func run(d time.Duration, ch chan int) {
	select {
	case <-time.After(d):
	case <-ch:
	}
	select {
	case <-time.After(d):
	default:
	}
	select {
	case at := <-time.After(d):
		_ = at
	}
	select {
	case <-time.Tick(d):
	}
	after := time.After
	select {
	case <-after(d):
	}
	select {
	case <-makeAfter()(d):
	}
	select {
	case <-After(d):
	}
	select {
	case ch <- 1:
	}
}
`
	assertSelectDiagnostics(t, "elaborate-sleep", input, nil)
}

func TestElaborateSleepMetadata(t *testing.T) {
	t.Parallel()

	assertSelectRuleMetadata(t, "elaborate-sleep", "use-time-sleep")
}

func TestElaborateSleepRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewElaborateSleepRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkElaborateSleepPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"elaborate-sleep",
		"package sample\nimport \"time\"\nfunc run(d time.Duration) {\n\tselect {\n\tcase <-time.After(d):\n\t}\n}\n",
	)
}
