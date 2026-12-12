package corpus

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/report"
)

func TestAddProfileMeasurementRejectsAggregateOverflow(t *testing.T) {
	t.Parallel()

	maximumInt := int(^uint(0) >> 1)
	maximumInt64 := int64(^uint64(0) >> 1)
	maximumUint64 := ^uint64(0)
	tests := []struct {
		name string
		aggregate profileReport
		measurement profileMeasurement
		want string
	}{
		{
			name: "file count",
			aggregate: profileReport{Files: maximumInt},
			measurement: profileMeasurement{Files: 1},
			want: "files",
		},
		{
			name: "duration",
			aggregate: profileReport{DurationNanoseconds: maximumInt64},
			measurement: profileMeasurement{DurationNanoseconds: 1},
			want: "duration",
		},
		{
			name: "allocated bytes",
			aggregate: profileReport{AllocatedBytes: maximumUint64},
			measurement: profileMeasurement{AllocatedBytes: 1},
			want: "allocated bytes",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				err := addProfileMeasurement(&test.aggregate, test.measurement)
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf(
						"addProfileMeasurement() error = %v, want %q",
						err,
						test.want,
					)
				}
			},
		)
	}
}

// TestRecordedStatisticsShapeAcceptsCurrentStatistics covers the statistics
// document glippy writes now, including the whole-run cache reasons, and an
// older one without them.
func TestRecordedStatisticsShapeAcceptsCurrentStatistics(t *testing.T) {
	t.Parallel()

	statistics := report.NewLintStatistics(
		"lint",
		"findings",
		1,
		analysis.StatisticsSnapshot{
			Cache: analysis.StatisticsCache{
				WholeRunUnkeyed: map[string]uint64{
					"recent-or-unreadable-source": 1,
				},
				WholeRunSkipped: map[string]uint64{"oversized": 2},
			},
		},
		nil,
	)
	encoded, err := report.MarshalLintStatisticsJSON(statistics)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateJSONShape(encoded, recordedStatisticsShape, "statistics"); err != nil {
		t.Fatalf("current statistics: %v", err)
	}
	var document map[string]any
	if err := json.Unmarshal(encoded, &document); err != nil {
		t.Fatal(err)
	}
	delete(document["cache"].(map[string]any), "whole_run")
	older, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateJSONShape(older, recordedStatisticsShape, "statistics"); err != nil {
		t.Fatalf("statistics without whole-run reasons: %v", err)
	}
}
