package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const closedChannelSpinInput = `package sample

import (
	"context"
	"log"
	"os"
)

func handle(int) {}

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
			"18:value, ok := <-values",
			"33:value, ok := <-values",
			"48:value, ok = <-s.events",
			"190:_, ok := <-values",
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
