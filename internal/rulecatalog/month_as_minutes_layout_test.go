package rulecatalog_test

import "testing"

const monthAsMinutesLayoutInput = `package sample

import "time"

func ready(at time.Time) string {
	return at.Format("15:01:05")
}

func named(at time.Time) string {
	return at.Format(readyLayout)
}

func twelveHour(at time.Time) string {
	return at.Format("3:01 PM")
}

func padded(at time.Time, buffer []byte) []byte {
	return at.AppendFormat(buffer, "2006-01-02 03:01")
}

func parsed(value string) (time.Time, error) {
	return time.Parse("2006-01-02T15:01", value)
}

func located(value string, zone *time.Location) (time.Time, error) {
	return time.ParseInLocation("15:01", value, zone)
}

func correct(at time.Time) string {
	return at.Format("15:04:05")
}

func dateOnly(at time.Time) string {
	return at.Format("2006-01-02")
}

func dayHour(at time.Time) string {
	return at.Format("02 15h")
}

func preceded(at time.Time) string {
	return at.Format("13:01")
}

func dynamic(at time.Time, layout string) string {
	return at.Format(layout)
}

func other(value string) string {
	return fmtLike("15:01", value)
}

func fmtLike(layout, value string) string { return layout + value }

func duration(d time.Duration) string {
	_ = time.Now()
	return d.String()
}

func methodExpression(at time.Time) string {
	return time.Time.Format(at, "15:01")
}

const readyLayout = "15:01:05"
`

func TestMonthAsMinutesLayoutReportsMonthAfterHour(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "month-as-minutes-layout", monthAsMinutesLayoutInput)
	assertRuleRanges(
		t,
		monthAsMinutesLayoutInput,
		result,
		"month-as-minutes-layout",
		"month-as-minutes-layout",
		[]string{
			"\"15:01:05\"",
			"readyLayout",
			"\"3:01 PM\"",
			"\"2006-01-02 03:01\"",
			"\"2006-01-02T15:01\"",
			"\"15:01\"",
		},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"layout \"15:01:05\" writes 01, the month, after the hour where the minutes 04 belong" {
		t.Fatalf(
			"month-as-minutes-layout message = %q",
			result.Files[0].Diagnostics[0].Message,
		)
	}
}
