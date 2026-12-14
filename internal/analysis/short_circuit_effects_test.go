package analysis_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// TestReceiverSummariesReadShortCircuitEndsAsConditional covers a call on
// the right of && or || in a plain expression, which runs only on some
// paths: an end of the value there, direct or through a method, helper or
// parameter summary, does not end every path. A call on the left still
// runs on every path, and ends it before the right operand is read, and a
// hand-off on the right still hands the value off, as an unknown use
// would. A partial end on the left stays partial, and an end behind the
// value's own nil guard ends every path.
func TestReceiverSummariesReadShortCircuitEndsAsConditional(t *testing.T) {
	t.Parallel()

	source := `package project

type conn struct{}

func (*conn) Close() error { return nil }

var sink *conn

func (c *conn) Shut() bool { return c.Close() == nil }

func keep(c *conn) bool {
	sink = c
	return true
}

func closeWhen(c *conn, flag bool) bool { return flag && c.Close() == nil }

func (c *conn) AndClose(flag bool) bool { return flag && c.Close() == nil }

func (c *conn) OrClose(flag bool) bool { return flag || c.Close() == nil }

func (c *conn) NestedClose(flag, other bool) bool {
	return (flag || other) && c.Close() == nil
}

func (c *conn) AssignedClose(flag bool) bool {
	_ = flag && c.Close() == nil
	return true
}

func (c *conn) LeftClose(flag bool) bool { return c.Close() == nil && flag }

func (c *conn) GuardClose() bool { return c != nil && c.Close() == nil }

func (c *conn) LeftCloseKeep() bool { return c.Close() == nil && keep(c) }

func (c *conn) LeftWhen(flag bool) bool { return closeWhen(c, flag) || flag }

func (c *conn) AndShut(flag bool) bool { return flag && c.Shut() }

func (c *conn) LeftShut(flag bool) bool { return c.Shut() || flag }

func (c *conn) ViaWhen(flag bool) bool { return closeWhen(c, flag) }

func (c *conn) AndKeep(flag bool) bool { return flag && keep(c) }

func (c *conn) AndLiteral(flag bool) bool {
	return flag && func() bool { return c.Close() == nil }()
}

func inspect(c *conn) {
	c.AndClose(true)
	c.OrClose(true)
	c.NestedClose(true, true)
	c.AssignedClose(true)
	c.LeftClose(true)
	c.LeftCloseKeep()
	c.GuardClose()
	c.LeftWhen(true)
	c.AndShut(true)
	c.LeftShut(true)
	c.ViaWhen(true)
	c.AndKeep(true)
	c.AndLiteral(true)
}
`
	partial := rules.ParameterEffectSummary{Known: true, Kinds: rules.ParameterEffectClose}
	closes := rules.ParameterEffectSummary{
		Known: true,
		Always: true,
		Kinds: rules.ParameterEffectClose,
		GuaranteedKinds: rules.ParameterEffectClose,
	}
	handOff := rules.ParameterEffectSummary{
		Known: true,
		Always: true,
		Kinds: rules.ParameterEffectTransfer,
		GuaranteedKinds: rules.ParameterEffectTransfer,
	}
	want := map[string]rules.ParameterEffectSummary{
		"AndClose": partial,
		"OrClose": partial,
		"NestedClose": partial,
		"AssignedClose": partial,
		"LeftClose": closes,
		"LeftCloseKeep": closes,
		"GuardClose": closes,
		"LeftWhen": partial,
		"AndShut": partial,
		"LeftShut": closes,
		"ViaWhen": partial,
		"AndKeep": handOff,
		"AndLiteral": handOff,
	}
	summaries := receiverEffects(t, source)
	for name, expected := range want {
		if summary := summaries[name]; summary != expected {
			t.Errorf("%s summary = %#v, want %#v", name, summary, expected)
		}
	}
}
