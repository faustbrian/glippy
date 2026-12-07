package rulecatalog_test

import "testing"

func TestEmptyBranchReportsEmptyLoopSwitchAndPlainBlocks(t *testing.T) {
	t.Parallel()

	input := `package sample

func run(items []int, table map[string]int, value any, ch chan int) {
	for index := 0; index < 3; index++ {}
	for index := 0; index < 3; {}
	for _, item := range items {}
	for key := range table {;}
	switch len(items) {}
	switch value.(type) {}
	{}
	label:
	{}
	switch {
	case len(items) > 0:
		{}
	}
	select {
	case <-ch:
		{}
	default:
	}
	func() {
		{}
	}()
	if len(items) > 0 {
		for index := range items {}
	}
	goto label
}
`
	result := runSyntaxFixture(t, "empty-branch", "sample.go", input)
	want := []struct {
		text, key string
	}{
		{"{}", "empty-loop-body"},
		{"{}", "empty-loop-body"},
		{"{}", "empty-loop-body"},
		{"{;}", "empty-loop-body"},
		{"{}", "empty-switch-body"},
		{"{}", "empty-switch-body"},
		{"{}", "empty-block"},
		{"{}", "empty-block"},
		{"{}", "empty-block"},
		{"{}", "empty-block"},
		{"{}", "empty-block"},
		{"{}", "empty-loop-body"},
	}
	if len(result.Diagnostics) != len(want) {
		t.Fatalf("empty-branch diagnostics = %#v", result.Diagnostics)
	}
	messages := map[string]string{
		"empty-loop-body": "loop body is empty and has no explanatory comment",
		"empty-switch-body": "switch statement has no cases and no explanatory comment",
		"empty-block": "block is empty and has no explanatory comment",
	}
	starts := []int{}
	searchFrom := 0
	for _, item := range want {
		start := searchFrom + indexOf(input[searchFrom:], item.text)
		starts = append(starts, start)
		searchFrom = start + len(item.text)
	}
	for index, diagnostic := range result.Diagnostics {
		if diagnostic.RuleID != "empty-branch" ||
			diagnostic.MessageKey != want[index].key ||
			diagnostic.Message != messages[want[index].key] ||
			diagnostic.Help !=
				"remove the block, implement it, or document why it is intentionally empty" ||
			diagnostic.Range.Start != starts[index] ||
			diagnostic.Range.End != starts[index] + len(want[index].text) ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("empty-branch diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestEmptyBranchIgnoresDeliberateEmptyBlocks(t *testing.T) {
	t.Parallel()

	input := `package sample

func noop() {}

var callback = func() {}

func run(items []int, ch chan int, ready func() bool, value int) {
	for {}
	for ready() {}
	for value < 3 {}
	for range ch {}
	for index := 0; index < 3; index++ { /* warm the cache */ }
	for _, item := range items {
		// nothing to do yet
	}
	switch value {
	// no cases yet
	}
	switch value {
	case 1:
	default:
	}
	select {}
	{
		value++
	}
	{ /* scope for later */ }
	callback()
	noop()
}
`
	result := runSyntaxFixture(t, "empty-branch", "sample.go", input)
	if len(result.Diagnostics) != 0 {
		t.Fatalf("empty-branch negative diagnostics = %#v", result.Diagnostics)
	}
}

func indexOf(text, part string) int {
	for index := 0; index + len(part) <= len(text); index++ {
		if text[index:index + len(part)] == part {
			return index
		}
	}
	return -1
}
