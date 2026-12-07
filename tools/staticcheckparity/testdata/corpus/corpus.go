// Package corpus holds findings of a few compared checks that Staticcheck and
// Glippy both report on the same line, and lines neither reports.
package corpus

import (
	"context"
	"strings"
)

// Contains reports a strings.Index comparison (S1003).
func Contains(s string) bool {
	return strings.Index(s, "x") != -1
}

// Positive returns a boolean through an if statement (S1008).
func Positive(n int) bool {
	if n > 0 {
		return true
	}
	return false
}

// Overwritten assigns a value that is never read (SA4006).
func Overwritten(s string) int {
	n := len(s)
	n = strings.Count(s, "x")
	return n
}

// Length compares a length with a negative number (SA4024).
func Length(s []int) bool {
	return len(s) < 0
}

// Store writes to a nil map (SA5000).
func Store() {
	var m map[string]int
	m["a"] = 1
}

// StoreEach writes to a nil map inside a loop and a switch (SA5000).
func StoreEach(keys []string) {
	var m map[string]int
	for _, key := range keys {
		switch key {
		case "":
			m["empty"] = 1
		default:
			m[key] = 1
		}
	}
}

// Call passes a nil context (SA1012).
func Call() {
	use(nil)
}

func use(ctx context.Context) {
	_ = ctx
}

func unused() {}

// Clean has nothing to report.
func Clean(s string) bool {
	return strings.Contains(s, "x")
}
