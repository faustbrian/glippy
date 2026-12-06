package rulecatalog_test

import (
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestParseWithoutLocationReportsZonelessDateLayouts(t *testing.T) {
	t.Parallel()

	input := `package pkg

import (
	clock "time"
)

const dayLayout = "2006-01-02"

func parse(input, layout string, helsinki *clock.Location) {
	_ = must(clock.Parse("2006-01-02", input)) //@ diag
	_ = must(clock.Parse(dayLayout, input)) //@ diag named constant
	_ = must(clock.Parse("02.01.2006 15:04", input)) //@ diag
	_ = must(clock.Parse(clock.DateTime, input)) //@ diag
	_ = must(clock.Parse("Jan 2", input)) //@ diag month name
	_ = must(clock.Parse(clock.RFC3339, input))
	_ = must(clock.Parse("2006-01-02 15:04:05 MST", input))
	_ = must(clock.Parse("2006-01-02T15:04:05-0700", input))
	_ = must(clock.Parse("2006-01-02T15:04:05Z07:00", input))
	_ = must(clock.Parse("20060102T150405Z", input)) // literal UTC marker
	_ = must(clock.Parse("2006-01-02 15:04 UTC", input))
	_ = must(clock.Parse("2006-01-02 15:04 GMT", input))
	_ = must(clock.Parse("15:04", input))
	_ = must(clock.Parse(layout, input))
	_ = must(clock.ParseInLocation("2006-01-02", input, helsinki))
	_, _ = clock.ParseDuration("1h")
	if _, err := clock.Parse("2006-01-02", input); err != nil { // validation only
		return
	}
	var _, err = clock.Parse("2006-01-02", input)
	_ = err
	day, _ := clock.Parse("2006-01-02", input) //@ diag
	_ = day
	first, second := input, layout
	_, _ = first, second
}

func must(value clock.Time, _ error) clock.Time { return value }
`
	got, want, messages := runAnnotatedRule(
		t,
		"parse-without-location",
		map[string]string{"pkg.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parse-without-location lines = %v, want %v (%v)", got, want, messages)
	}
	if message := messages["pkg.go:10"];
		message !=
			"time.Parse reads layout \"2006-01-02\", which has no zone, as UTC | clock.Parse(\"2006-01-02\", input)" {
		t.Fatalf("parse-without-location message = %q", message)
	}
}

func TestDateFormatInServerZoneReportsUnconvertedTimes(t *testing.T) {
	t.Parallel()

	input := `package pkg

import (
	"time"
)

type stamp struct{ At time.Time }

func format(t time.Time, s stamp, helsinki *time.Location, items []time.Time, input string, buffer []byte) {
	_ = time.Now().Format("2006-01-02") //@ diag
	_ = t.Format("2006-01") //@ diag parameter
	_ = s.At.Format("02.01.2006") //@ diag field
	_ = time.Now().Local().Format("2006-01-02") //@ diag Local is the server zone
	_ = time.Date(2024, 1, 31, 0, 0, 0, 0, time.Local).Format("2006-01-02") //@ diag
	_ = time.Now().AppendFormat(buffer, "2006-01-02") //@ diag
	_ = time.Now().In(helsinki).Format("2006-01-02")
	_ = t.UTC().Format("2006-01-02")
	_ = time.Date(2024, 1, 31, 0, 0, 0, 0, helsinki).Format("2006-01-02")
	_ = time.Date(2024, 1, 31, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	_ = time.Date(2024, 1, 31, 0, 0, 0, 0, locations()[0]).Format("2006-01-02")
	_ = t.In(helsinki).AddDate(0, 0, 1).Truncate(time.Hour).Format("2006-01-02")
	_ = t.Add(time.Hour).Format("2006-01-02") //@ diag through Add
	parsed, _ := time.ParseInLocation("2006-01-02", input, helsinki)
	if valid, err := time.Parse("2006-01-02", input); err == nil {
		_ = valid.Format("2006-01-02") // round trip in the input's own zone
	}
	_ = parsed.Format("2006-01-02")
	local := t.In(helsinki)
	local = local.Add(time.Hour)
	_ = local.Format("2006-01-02")
	var declared = t.In(helsinki)
	_ = declared.Format("2006-01-02")
	mixed := t.In(helsinki)
	mixed = time.Now()
	_ = mixed.Format("2006-01-02") //@ diag one assignment is unconverted
	var unknown, other = pair()
	_ = unknown.Format("2006-01-02") //@ diag multi-value
	_ = other
	for _, item := range items {
		_ = item.Format("2006-01-02") //@ diag range variable
	}
	loop := t.In(helsinki)
	loop = loop.Add(time.Hour)
	_ = loop.Format("2006-01-02")
	_ = t.Format(time.RFC3339)
	_ = t.Format("15:04")
	_ = t.Format("2006-01-02 MST")
	_ = t.Format("2006-01-02T15:04:05.000000000Z") //@ diag a Z suffix does not convert
	_ = t.String()
	layout := "2006-01-02"
	_ = t.Format(layout)
	_ = time.Now().Round(0).Format("2006-01-02") //@ diag
	_ = time.Since(t).String()
	s.At = t
	_ = s
	_ = t.AppendFormat(appendParts())
	_ = started.Format("2006-01-02") //@ diag assigned in another file
	_ = format
}

func reassigned(t time.Time, helsinki *time.Location) (named time.Time) {
	t = t.In(helsinki)
	_ = t.Format("2006-01-02") //@ diag the parameter also holds the caller's value
	named = named.In(helsinki)
	_ = named.Format("2006-01-02") //@ diag named result
	return named
}

func locations() []*time.Location { return nil }

func pair() (time.Time, time.Time) { return time.Time{}, time.Time{} }

func appendParts() ([]byte, string) { return nil, "2006-01-02" }
`
	got, want, messages := runAnnotatedRule(
		t,
		"date-format-in-server-zone",
		map[string]string{
			"pkg.go": input,
			"other.go": "package pkg\n\nimport \"time\"\n\nvar started = time.Now().In(time.UTC)\n",
		},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("date-format-in-server-zone lines = %v, want %v (%v)", got, want, messages)
	}
	if message := messages["pkg.go:15"];
		message !=
			"AppendFormat formats date layout \"2006-01-02\" in the time's own location, which is the server's zone unless converted | time.Now().AppendFormat(buffer, \"2006-01-02\")" {
		t.Fatalf("date-format-in-server-zone message = %q", message)
	}
}

func TestBusinessLocalPackagesOptionScopesZoneRules(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/zones\n\ngo 1.25.0\n")
	source := func(name string) string {
		return "package " +
			name +
			"\n\nimport \"time\"\n\nfunc Run(input string) string {\n\tparsed, _ := time.Parse(\"2006-01-02\", input)\n\t_ = parsed\n\treturn time.Now().Format(\"2006-01-02\")\n}\n"
	}
	for _, directory := range
		[]string{"billing", "billing/invoice", "billingextra", "transport", "pickup"} {
		name := filepath.Base(directory)
		writeFixture(t, filepath.Join(root, directory, name + ".go"), source(name))
	}
	writeFixture(t, filepath.Join(root, "pickup", "external_test.go"), source("pickup_test"))
	// A regular package whose import path happens to end in _test is not
	// the external test package of pickup.
	writeFixture(t, filepath.Join(root, "pickup_test", "lookalike.go"), source("lookalike"))
	writeFixture(
		t,
		filepath.Join(root, "transport", "external_test.go"),
		source("transport_test"),
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	packages := rules.StringsOption(
		[]string{"example.com/zones/billing/...", "example.com/zones/pickup"},
	)
	result, err := analysis.RunPackages(
		t.Context(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"parse-without-location": rules.SeverityWarn,
				"date-format-in-server-zone": rules.SeverityWarn,
			},
			RuleOptions: map[string]rules.OptionSet{
				"parse-without-location": rules.NewOptionSet(
					map[string]rules.OptionValue{"packages": packages},
				),
				"date-format-in-server-zone": rules.NewOptionSet(
					map[string]rules.OptionValue{"packages": packages},
				),
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, file := range result.Files {
		relative, err := filepath.Rel(root, file.Path)
		if err != nil {
			t.Fatal(err)
		}
		for _, diagnostic := range file.Diagnostics {
			got = append(got, filepath.ToSlash(relative) + " " + diagnostic.RuleID)
		}
	}
	sort.Strings(got)
	want := []string{
		"billing/billing.go date-format-in-server-zone",
		"billing/billing.go parse-without-location",
		"billing/invoice/invoice.go date-format-in-server-zone",
		"billing/invoice/invoice.go parse-without-location",
		"pickup/external_test.go date-format-in-server-zone",
		"pickup/external_test.go parse-without-location",
		"pickup/pickup.go date-format-in-server-zone",
		"pickup/pickup.go parse-without-location",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("scoped zone diagnostics = %v, want %v", got, want)
	}
}

func TestBusinessLocalPackagesOptionRejectsInvalidEntries(t *testing.T) {
	t.Parallel()

	for _, entry := range
		[]string{
			"",
			"./billing",
			"/billing",
			"example.com/zones/",
			"example.com/.../billing",
			"example.com//billing",
			"...",
		} {
		for _, ruleID := range
			[]string{"parse-without-location", "date-format-in-server-zone"} {
			root := t.TempDir()
			writeFixture(
				t,
				filepath.Join(root, "go.mod"),
				"module example.com/zones\n\ngo 1.25.0\n",
			)
			writeFixture(
				t,
				filepath.Join(root, "billing", "billing.go"),
				"package billing\n\nimport \"time\"\n\nfunc Run(input string) string {\n\tparsed, _ := time.Parse(\"2006-01-02\", input)\n\t_ = parsed\n\treturn time.Now().Format(\"2006-01-02\")\n}\n",
			)
			registry, err := rulecatalog.NewRegistry()
			if err != nil {
				t.Fatal(err)
			}
			_, err = analysis.RunPackages(
				t.Context(),
				registry,
				analysis.RunOptions{
					Presets: []rules.Preset{},
					Overrides: map[string]rules.Severity{
						ruleID: rules.SeverityWarn,
					},
					RuleOptions: map[string]rules.OptionSet{
						ruleID: rules.NewOptionSet(
							map[string]rules.OptionValue{
								"packages": rules.StringsOption(
									[]string{entry},
								),
							},
						),
					},
					SourceGoVersion: "go1.25",
				},
				analysis.PackageLoadOptions{
					Dir: root,
					Patterns: []string{"./..."},
					ModuleMode: analysis.ModuleReadonly,
				},
			)
			if err == nil || !strings.Contains(err.Error(), "is not an import path") {
				t.Fatalf("%s packages %q error = %v", ruleID, entry, err)
			}
		}
	}
}

func TestAddDateMonthOverflowReportsMonthAndYearOffsets(t *testing.T) {
	t.Parallel()

	input := `package pkg

import "time"

type period struct{ start time.Time }

func (p period) AddDate(years, months, days int) period { return p }

func offsets() (int, int, int) { return 0, 1, 0 }

func shift(t time.Time, p period, months int) {
	_ = t.AddDate(0, 1, 0) //@ diag
	_ = t.AddDate(1, 0, 0) //@ diag
	_ = t.AddDate(0, months, 0) //@ diag
	_ = t.AddDate(0, -1, 1) //@ diag
	_ = p.start.AddDate(0, 3, 0) //@ diag
	_ = t.AddDate(0, 0, 1)
	_ = t.AddDate(0, 0, -months)
	_ = t.AddDate(0x0, 0, 7)
	_ = p.AddDate(0, 1, 0)
	_ = t.AddDate(offsets())
	_ = t.Add(time.Hour)
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"add-date-month-overflow",
		map[string]string{"pkg.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("add-date-month-overflow lines = %v, want %v (%v)", got, want, messages)
	}
	if message := messages["pkg.go:12"];
		!strings.HasPrefix(
			message,
			"AddDate with a month or year offset normalizes a day past the month end",
		) {
		t.Fatalf("add-date-month-overflow message = %q", message)
	}
}

func TestTimeZoneRulesMetadataAndContracts(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			id string
			options int
		}{
			{id: "parse-without-location", options: 1},
			{id: "date-format-in-server-zone", options: 1},
			{id: "add-date-month-overflow"},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetRestriction},
			) ||
			metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(
				metadata.NodeInterests,
				[]rules.NodeKind{rules.NodeCallExpr},
			) ||
			metadata.RunOnGenerated ||
			len(metadata.Fixes) != 0 ||
			len(metadata.Options) != test.options {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
		if test.options == 1 &&
			(metadata.Options[0].Name != "packages" ||
				metadata.Options[0].Kind != rules.OptionStrings) {
			t.Fatalf("%s options = %#v", test.id, metadata.Options)
		}
	}
	for _, rule := range
		[]rules.Rule{
			rules.NewParseWithoutLocationRule(),
			rules.NewDateFormatInServerZoneRule(),
			rules.NewAddDateMonthOverflowRule(),
		} {
		typed := rule.(rules.TypesRule)
		if findings, err := typed.RunTypes(nil, nil); err == nil || findings != nil {
			t.Fatalf("%s RunTypes(nil) = %v, %v", rule.Metadata().ID, findings, err)
		}
	}
}

func BenchmarkDateFormatInServerZonePackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"date-format-in-server-zone",
		"package sample\nimport \"time\"\nfunc Run() string { day := time.Now(); return day.Format(\"2006-01-02\") }\n",
	)
}
