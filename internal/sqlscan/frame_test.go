package sqlscan_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

func TestWindowRecordsAFrameClause(t *testing.T) {
	t.Parallel()

	script := sqlscan.Scan(
		"SELECT last_value(x) OVER (ORDER BY a), last_value(x) OVER (ORDER BY a ROWS UNBOUNDED PRECEDING), " +
			"last_value(x) OVER (RANGE BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW), last_value(x) OVER (w GROUPS CURRENT ROW) FROM t",
	)
	calls := script.Statements[0].Query.Calls
	want := []bool{false, true, true, true}
	if len(calls) != len(want) {
		t.Fatalf("calls = %d, want %d", len(calls), len(want))
	}
	for index, call := range calls {
		if call.Over == nil || call.Over.Framed != want[index] {
			t.Fatalf(
				"call %d window = %#v, want framed %v",
				index,
				call.Over,
				want[index],
			)
		}
	}
}
