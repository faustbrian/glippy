package rulecatalog_test

import "testing"

func TestRedundantLoopVariableCopyReportsCopiesLaterInTheBody(t *testing.T) {
	t.Parallel()

	input := `package sample

import "strings"

type record struct{ name string }

func run(items []string, records []record, handle func(string)) {
	for _, item := range items {
		handle(strings.ToUpper(item))
		item := item
		go handle(item)
	}
	for _, current := range records {
		handle(current.name)
		current := current
		current.name = "copy"
		handle(current.name)
	}
	for index := 0; index < 3; index++ {
		handle("start")
		index := index
		defer func() { _ = index }()
	}
	for key, value := range map[string]int{} {
		handle(key)
		if value > 0 {
			handle("positive")
		}
		key, value := key, value
		_, _ = key, value
	}
}
`
	result := runOnePedanticRule(t, "redundant-loop-variable-copy", input)
	assertRuleRanges(
		t,
		input,
		result,
		"redundant-loop-variable-copy",
		"redundant-loop-variable-copy",
		[]string{
			"item := item",
			"current := current",
			"index := index",
			"key, value := key, value",
		},
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		if len(diagnostic.Fixes) != 1 || diagnostic.Fixes[0].Edits[0].NewText != "" {
			t.Fatalf(
				"later redundant-loop-variable-copy fix[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestRedundantLoopVariableCopyIgnoresLaterCopiesAfterAliases(t *testing.T) {
	t.Parallel()

	input := `package sample

type counter struct{ value int }

func (c *counter) Inc() { c.value++ }

func run(items []string, counters []counter, handle func(string)) {
	for _, item := range items {
		defer func() { handle(item) }()
		item := item
		item = "changed"
		_ = item
	}
	for _, current := range counters {
		increment := current.Inc
		current := current
		increment()
		_ = current
	}
	for _, item := range items {
		window := item[:]
		item := item
		_, _ = window, item
	}
	for _, item := range items {
		handle(item)
		item := item
		item, err := item, error(nil)
		_, _ = item, err
	}
	for index := 0; index < 3; index++ {
		handle("start")
		index := index
		index++
	}
	for _, item := range items {
		tries := 0
	again:
		tries++
		item := item
		item += "!"
		handle(item)
		if tries < 2 {
			goto again
		}
	}
}
`
	result := runOnePedanticRule(t, "redundant-loop-variable-copy", input)
	assertRuleRanges(
		t,
		input,
		result,
		"redundant-loop-variable-copy",
		"redundant-loop-variable-copy",
		[]string{},
	)
}
