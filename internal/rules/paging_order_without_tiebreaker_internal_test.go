package rules

import "testing"

func TestPagingOrderWithoutTiebreakerRejectsMissingAndEmptyKeyColumns(t *testing.T) {
	t.Parallel()

	rule := NewPagingOrderWithoutTiebreakerRule()
	if _, err := rule.(pagingOrderWithoutTiebreakerRule).RunTypes(&TypesContext{}, nil);
		err == nil ||
			err.Error() !=
				"paging-order-without-tiebreaker requires the key-columns option" {
		t.Fatalf("missing option error = %v", err)
	}
	ctx := &TypesContext{
		options: NewOptionSet(
			map[string]OptionValue{"key-columns": StringsOption([]string{"id", ""})},
		),
	}
	if _, err := rule.(pagingOrderWithoutTiebreakerRule).RunTypes(ctx, nil);
		err == nil ||
			err.Error() !=
				"paging-order-without-tiebreaker key-columns has an empty entry" {
		t.Fatalf("empty entry error = %v", err)
	}
}
