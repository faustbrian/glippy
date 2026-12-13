package rules

import "testing"

func TestEnumIgnoresFactRendersItsNames(t *testing.T) {
	t.Parallel()

	fact := &enumIgnoresFact{Types: []string{"Mode", "Kind"}, Members: []string{"ModeB"}}
	fact.AFact()
	if got, want := fact.String(), "exhaustive-ignore(types Mode,Kind; members ModeB)";
		got != want {
		t.Fatalf("fact = %q, want %q", got, want)
	}
}
