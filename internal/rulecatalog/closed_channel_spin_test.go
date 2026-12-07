package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const closedChannelSpinInput = `package sample

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"
)

func handle(int) {}

func check(bool) bool { return true }

type server struct {
	events chan int
}

func logged(ctx context.Context, values chan int) {
	for {
		select {
		case value, ok := <-values:
			if !ok {
				log.Println("closed")
				continue
			}
			handle(value)
		case <-ctx.Done():
			return
		}
	}
}

func ignored(ctx context.Context, values <-chan int) {
	for {
		select {
		case value, ok := <-values:
			if ok {
				handle(value)
			}
		case <-ctx.Done():
			return
		}
	}
}

func assignForm(ctx context.Context, s *server) {
	var value int
	var ok bool
	for {
		select {
		case value, ok = <-s.events:
			if !ok {
				break
			}
			_ = value
		case <-ctx.Done():
			return
		}
	}
}

func setsNil(ctx context.Context, values chan int) {
	for {
		select {
		case value, ok := <-values:
			if !ok {
				values = nil
				continue
			}
			handle(value)
		case <-ctx.Done():
			return
		}
	}
}

func returns(values chan int) {
	for {
		select {
		case value, ok := <-values:
			if !ok {
				return
			}
			handle(value)
		}
	}
}

func labeledBreak(values chan int) {
loop:
	for {
		select {
		case value, ok := <-values:
			if !ok {
				break loop
			}
			handle(value)
		}
	}
}

func gotoOut(values chan int) {
	for {
		select {
		case _, ok := <-values:
			if !ok {
				goto done
			}
		}
	}
done:
}

func panics(values chan int) {
	for {
		select {
		case _, ok := <-values:
			if !ok {
				panic("closed")
			}
		}
	}
}

func exits(values chan int) {
	for {
		select {
		case _, ok := <-values:
			if !ok {
				os.Exit(1)
			}
		}
	}
}

func flag(values chan int) {
	open := true
	for {
		select {
		case _, ok := <-values:
			if !ok {
				open = false
			}
		}
		if !open {
			return
		}
	}
}

func conditionLoop(values chan int) {
	open := true
	for open {
		select {
		case _, ok := <-values:
			open = ok
		}
	}
}

func callsOther(values chan int, cancel context.CancelFunc) {
	for {
		select {
		case _, ok := <-values:
			if !ok {
				cancel()
			}
		}
	}
}

func notLoop(values chan int) {
	select {
	case _, ok := <-values:
		if !ok {
			log.Println("closed")
		}
	}
}

func singleValue(values chan int) {
	for {
		select {
		case value := <-values:
			handle(value)
		}
	}
}

func emptyBranch(values chan int) {
	for {
		select {
		case _, ok := <-values:
			if !ok {
			}
		}
	}
}

func variety(values chan int, other chan int) {
	for {
		select {
		case _, _ = <-values:
		case value, ok := <-other:
			if value > 0 {
			}
			if x := value; !ok {
				_ = x
			}
			if ok == false {
				_ = fmt.Sprint(int64(value))
				_ = func() {}
				continue
			}
		}
	}
}

func wholeBody(values chan int) {
	for {
		select {
		case value, ok := <-values:
			log.Println(value, ok)
		}
	}
}

func reversed(values chan int, other chan int, s *server) {
	count := 0
	_ = count
	for {
		select {
		case _, ok := <-values:
			if false == ok {
				s.events = nil
			}
		case _, ok := <-s.events:
			if ok {
			} else {
				count++
			}
		case value, ok := <-values:
			if check(ok) {
			}
			_ = value
		case _, ok := <-other:
			if !ok {
				<-values
			}
		}
	}
}

func limited(values chan int, limiter chan struct{}) {
	for {
		select {
		case _, ok := <-values:
			<-limiter
			if !ok {
				log.Println("closed")
			}
		}
	}
}

func initReturn(values chan int) {
	for {
		select {
		case _, ok := <-values:
			if err := check(true); err {
				return
			}
			if !ok {
				log.Println("closed")
			}
		}
	}
}

func initOnFlag(values chan int) {
	for {
		select {
		case value, ok := <-values:
			if limit := value; !ok {
				_ = limit
			}
		}
	}
}

func fatal(values chan int) {
	for {
		select {
		case _, ok := <-values:
			if !ok {
				log.Fatalf("closed %v", ok)
			}
		}
	}
}

func closes(values chan int, done chan struct{}) {
	for {
		select {
		case _, ok := <-values:
			if !ok {
				close(done)
			}
		}
	}
}

func ticked(updates chan int, tick *time.Ticker) {
	for {
		<-tick.C
		select {
		case value, ok := <-updates:
			if !ok {
				continue
			}
			handle(value)
		default:
		}
	}
}

func fallsToTick(updates chan int, tick *time.Ticker) {
	for {
		<-tick.C
		select {
		case _, ok := <-updates:
			if !ok {
				log.Println("closed")
			}
		}
	}
}

func posted(updates chan int, tick *time.Ticker) {
	for ; ; <-tick.C {
		select {
		case _, ok := <-updates:
			if !ok {
				continue
			}
		}
	}
}

func goroutine(values chan int) {
	for {
		select {
		case _, ok := <-values:
			if !ok {
				go func() { return }()
			}
		}
	}
}
`

func TestClosedChannelSpinReportsReceivesThatKeepSelecting(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "closed-channel-spin", closedChannelSpinInput)
	assertLineTexts(
		t,
		closedChannelSpinInput,
		result,
		"closed-channel-spin",
		[]string{
			"22:value, ok := <-values",
			"37:value, ok := <-values",
			"52:value, ok = <-s.events",
			"194:_, ok := <-values",
			"205:value, ok := <-other",
			"223:value, ok := <-values",
			"284:value, ok := <-values",
		},
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].Message !=
		"once values is closed this receive is always ready, so the loop spins" ||
		len(diagnostics[0].Related) != 1 ||
		diagnostics[0].Related[0].Label != "loop keeps selecting" {
		t.Fatalf("closed-channel-spin diagnostics = %#v", diagnostics)
	}
}

func TestClosedChannelSpinRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	assertFunctionRuleInputs(t, rules.NewClosedChannelSpinRule().(rules.TypesRule))
}
