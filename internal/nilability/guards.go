package nilability

import (
	"cmp"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// maxGuards bounds the guards a value is nil-with-error under. A set that
// would grow past it makes the value MayNil, the top, so the bound keeps
// the order and the lattice finite.
const maxGuards = 4

// guardLiteral is one guard of a nil-with-error value: an error that fails
// when it is not nil, or a bool that fails when it is false, or, inverted,
// when it is true, as the wait result of
// `func try() (p *Permit, err error, wait bool)` that returns nil, nil, true.
type guardLiteral struct {
	value ssa.Value
	inverted bool
	// besides lists, comma-separated and sorted, the sentinel errors the
	// guard may also be while the value is not nil, as a callee that
	// returns its state beside a rejection error declares (DEVELOP-7123).
	besides string
}

// guardSet is the guards of a nil-with-error value: it is nil only where at
// least one of them failed, so every one must pass to clear it. A set is
// sorted, holds 1 to maxGuards literals, and never holds a bool in both
// polarities.
type guardSet []guardLiteral

// guardOf returns the set of one guard in its usual polarity.
func guardOf(value ssa.Value) guardSet {
	if value == nil {
		return nil
	}
	return guardSet{{value: value}}
}

// union returns the guards of both sets, and reports false when the union
// is too large or holds a bool in both polarities, which make the value
// MayNil.
func (s guardSet) union(other guardSet) (guardSet, bool) {
	joined := slices.Clone(s)
	for _, literal := range other {
		// The same guard keeps only the sentinels both sides allow.
		index := slices.IndexFunc(
			joined,
			func(existing guardLiteral) bool {
				return existing.value == literal.value &&
					existing.inverted == literal.inverted
			},
		)
		if index < 0 {
			joined = append(joined, literal)
			continue
		}
		joined[index].besides = intersectSentinels(joined[index].besides, literal.besides)
	}
	return joined.normalize()
}

// withoutBesides returns the set with no sentinel marks.
func (s guardSet) withoutBesides() guardSet {
	if !slices.ContainsFunc(
		s,
		func(literal guardLiteral) bool {
			return literal.besides != ""
		},
	) {
		return s
	}
	stripped := slices.Clone(s)
	for index := range stripped {
		stripped[index].besides = ""
	}
	return stripped
}

// intersectSentinels returns the sentinels two comma-separated sorted
// lists share.
func intersectSentinels(left, right string) string {
	if left == "" || right == "" {
		return ""
	}
	shared := make([]string, 0)
	for _, sentinel := range strings.Split(left, ",") {
		if slices.Contains(strings.Split(right, ","), sentinel) {
			shared = append(shared, sentinel)
		}
	}
	return strings.Join(shared, ",")
}

// unionSentinels returns the sorted union of two comma-separated sentinel
// lists.
func unionSentinels(left, right string) string {
	all := make([]string, 0)
	for _, list := range []string{left, right} {
		if list != "" {
			all = append(all, strings.Split(list, ",")...)
		}
	}
	slices.Sort(all)
	return strings.Join(slices.Compact(all), ",")
}

// coversSentinels reports whether every sentinel of the first list is in
// the second.
func coversSentinels(sentinels, besides string) bool {
	if sentinels == "" || besides == "" {
		return false
	}
	for _, sentinel := range strings.Split(sentinels, ",") {
		if !slices.Contains(strings.Split(besides, ","), sentinel) {
			return false
		}
	}
	return true
}

// normalize sorts the set and reports false when it is too large or holds
// a bool in both polarities.
func (s guardSet) normalize() (guardSet, bool) {
	slices.SortFunc(s, compareLiterals)
	s = slices.Compact(s)
	if len(s) == 0 || len(s) > maxGuards {
		return nil, false
	}
	for index := 1; index < len(s); index++ {
		if s[index].value == s[index - 1].value {
			return nil, false
		}
	}
	return s, true
}

// compareLiterals orders literals by their value's position, then name,
// then polarity, so a set's order does not depend on pointers.
func compareLiterals(left, right guardLiteral) int {
	if order := cmp.Compare(left.value.Pos(), right.value.Pos()); order != 0 {
		return order
	}
	if order := cmp.Compare(left.value.Name(), right.value.Name()); order != 0 {
		return order
	}
	switch {
	case left.inverted == right.inverted:
		return 0
	case left.inverted:
		return 1
	}
	return -1
}

// equal reports whether two sets hold the same literals.
func (s guardSet) equal(other guardSet) bool {
	return slices.Equal(s, other)
}

// subsetOf reports whether every literal of s is in other, where a literal
// of other may list fewer sentinels the value is not nil beside, as a
// merge that keeps only those every operand allows (DEVELOP-7123).
func (s guardSet) subsetOf(other guardSet) bool {
	for _, literal := range s {
		if !slices.ContainsFunc(
			other,
			func(candidate guardLiteral) bool {
				return candidate.value == literal.value &&
					candidate.inverted == literal.inverted &&
					(candidate.besides == "" ||
						coversSentinels(candidate.besides, literal.besides))
			},
		) {
			return false
		}
	}
	return true
}

// first returns the set's first guard value, or nil for an empty set, for
// an explanation's position.
func (s guardSet) first() ssa.Value {
	if len(s) == 0 {
		return nil
	}
	return s[0].value
}
