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

func dotted(at time.Time) string {
	return at.Format("15.01")
}

func lettered(at time.Time) string {
	return at.Format("15h01")
}

func compact(at time.Time) string {
	return at.Format("150105")
}

func afterYear(at time.Time) string {
	return at.Format("200615:01")
}

type stamped struct{ time.Time }

func embedded(at stamped) string {
	return at.Format("15:01")
}

func concatenated(at time.Time) string {
	return at.Format("15" + ":01")
}

func pointerExpression(at time.Time) string {
	return (*time.Time).Format(&at, "3:01")
}

func methodExpression(at time.Time) string {
	return time.Time.Format(at, "15:01")
}

func spacedDate(at time.Time) string {
	return at.Format("15 01/02/2006")
}

func dashedDate(at time.Time) string {
	return at.Format("15-01-02")
}

func fraction(at time.Time) string {
	return at.Format("15:04:05.000")
}

func underscored(at time.Time) string {
	return at.Format("_2 Jan 15:04") + at.Format("__2 _2006 3:04")
}

func numbered(at time.Time) string {
	return at.Format("02 05 06 002 4 5 2 1 15 04")
}

func zoned(at time.Time) string {
	return at.Format("15:04 -07:00 Z0700 Monday January PM")
}

func twoValue(at time.Time, both func() ([]byte, string)) []byte {
	return at.AppendFormat(both())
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

const readyLayout = "15:01:05"

func methodValue(at time.Time) string {
	format := at.Format
	return format("15:01")
}

func functionValue(value string) (time.Time, error) {
	parse := time.Parse
	return parse("15:01", value)
}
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
			"\"13:01\"",
			"\"15.01\"",
			"\"15h01\"",
			"\"150105\"",
			"\"200615:01\"",
			"\"15:01\"",
			"\"15\" + \":01\"",
			"\"3:01\"",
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
