package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	fixengine "github.com/faustbrian/glippy/internal/fix"
	glippyformat "github.com/faustbrian/glippy/internal/format"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestObsoleteTimerDrainReportsDrainsWithFixes(t *testing.T) {
	t.Parallel()

	input := `package sample

import "time"

type worker struct {
	timer *time.Timer
}

func reset(timer *time.Timer, w *worker, value time.Timer) {
	if !timer.Stop() {
		<-timer.C
	}
	timer.Reset(time.Second)
	if !(w.timer.Stop()) {
		select {
		case <-w.timer.C:
		default:
		}
	}
	if !value.Stop() {
		select {
		default:
		case <-(value.C):
		}
	}
}
`
	result := runOnePedanticRule(t, "obsolete-timer-drain", input)
	blockingMessage := "the drain after Stop never receives a stale value since Go 1.23 and blocks forever if it runs"
	selectMessage := "the non-blocking drain after Stop never receives since Go 1.23"
	want := []struct {
		text string
		message string
		fix string
		safety rules.FixSafety
		replacement string
	}{
		{
			"if !timer.Stop() {\n\t\t<-timer.C\n\t}",
			blockingMessage,
			"remove-timer-drain",
			rules.FixSuggestion,
			"timer.Stop()",
		},
		{
			"if !(w.timer.Stop()) {\n\t\tselect {\n\t\tcase <-w.timer.C:\n\t\tdefault:\n\t\t}\n\t}",
			selectMessage,
			"remove-timer-drain",
			rules.FixSuggestion,
			"w.timer.Stop()",
		},
		{
			"if !value.Stop() {\n\t\tselect {\n\t\tdefault:\n\t\tcase <-(value.C):\n\t\t}\n\t}",
			selectMessage,
			"remove-timer-drain",
			rules.FixSuggestion,
			"value.Stop()",
		},
	}
	texts := make([]string, 0, len(want))
	for _, expected := range want {
		texts = append(texts, expected.text)
	}
	assertRuleRanges(t, input, result, "obsolete-timer-drain", "obsolete-timer-drain", texts)
	for index, diagnostic := range result.Files[0].Diagnostics {
		expected := want[index]
		if diagnostic.Message != expected.message ||
			diagnostic.Help != "call Stop without draining the channel" ||
			len(diagnostic.Fixes) != 1 ||
			diagnostic.Fixes[0].Name != expected.fix ||
			diagnostic.Fixes[0].Safety != expected.safety ||
			len(diagnostic.Fixes[0].Edits) != 1 ||
			diagnostic.Fixes[0].Edits[0].NewText != expected.replacement ||
			diagnostic.Fixes[0].Edits[0].Range != diagnostic.Range {
			t.Fatalf("obsolete-timer-drain diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestObsoleteTimerDrainIgnoresOtherShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import "time"

type fake struct{ C chan time.Time }

func (fake) Stop() bool { return true }

func timers() (*time.Timer, *time.Timer) { return nil, nil }

func one() *time.Timer { return nil }

func fresh() {
	if !one().Stop() {
		<-one().C
	}
}

type ownStop struct{ *time.Timer }

func (ownStop) Stop() bool { return false }

type ownChannel struct {
	*time.Timer
	C chan time.Time
}

func embedded(o ownStop, c ownChannel) {
	if !o.Stop() {
		<-o.C
	}
	if !c.Stop() {
		<-c.C
	}
}

func shapes(timer, other *time.Timer, ticker *time.Ticker, f fake, events chan time.Time) {
	if !timer.Stop() {
		<-other.C
	}
	if !timer.Stop() {
		<-timer.C
		timer.Reset(time.Second)
	}
	if !timer.Stop() {
		<-timer.C
	} else {
		timer.Reset(time.Second)
	}
	if stopped := timer.Stop(); !stopped {
		<-timer.C
	}
	if timer.Stop() {
		<-timer.C
	}
	if !f.Stop() {
		<-f.C
	}
	if !timer.Stop() {
		<-events
	}
	if !timer.Stop() {
		select {
		case <-timer.C:
			println("drained")
		default:
		}
	}
	if !timer.Stop() {
		select {
		case <-timer.C:
		}
	}
	if !timer.Stop() {
		select {
		case <-timer.C:
		case <-events:
		}
	}
	first, _ := timers()
	if !first.Stop() {
		<-first.C
	}
	ticker.Stop()
}
`
	result := runOnePedanticRule(t, "obsolete-timer-drain", input)
	// Only first, a plain local variable, is the canonical shape.
	assertRuleRanges(
		t,
		input,
		result,
		"obsolete-timer-drain",
		"obsolete-timer-drain",
		[]string{"if !first.Stop() {\n\t\t<-first.C\n\t}"},
	)
}

func TestObsoleteTimerDrainSuggestionAppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()

	input := `package sample

import "time"

type holder struct{ *time.Timer }

func reset(timer **time.Timer, h holder, ready bool) {
	if ready {
		return
	} else if !(*timer).Stop() {
		select {
		case <-(*timer).C:
		default:
		}
	}
	if !h.Stop() {
		<-h.C
	}
	h.Reset(time.Second)
}
`
	result := runOnePedanticRule(t, "obsolete-timer-drain", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 2 {
		t.Fatalf("obsolete-timer-drain fix result = %#v", result)
	}
	file, found := result.Sources.Lookup(result.Files[0].Path)
	if !found {
		t.Fatal("obsolete-timer-drain source is missing")
	}
	selections := make([]fixengine.Selection, 0, 2)
	for _, diagnostic := range result.Files[0].Diagnostics {
		selections = append(
			selections,
			fixengine.Selection{Diagnostic: diagnostic, FixName: "remove-timer-drain"},
		)
	}
	options := fixengine.Options{
		Format: glippyformat.Options{Width: 100, TabWidth: 8, FitBudget: 10_000},
	}
	rejected, err := fixengine.Coordinate(file, selections, options)
	if err != nil {
		t.Fatal(err)
	}
	if len(rejected.Applied) != 0 || len(rejected.Rejected) != 2 {
		t.Fatalf("default obsolete-timer-drain suggestion result = %#v", rejected)
	}
	options.AllowSuggestion = true
	applied, err := fixengine.Coordinate(file, selections, options)
	if err != nil {
		t.Fatal(err)
	}
	want := `package sample

import "time"

type holder struct {
	*time.Timer
}

func reset(timer **time.Timer, h holder, ready bool) {
	if ready {
		return
	} else {
		(*timer).Stop()
	}
	h.Stop()
	h.Reset(time.Second)
}
`
	if string(applied.Bytes) != want ||
		len(applied.Applied) != 2 ||
		len(applied.Rejected) != 0 {
		t.Fatalf(
			"applied obsolete-timer-drain result = %#v, bytes = %q",
			applied,
			applied.Bytes,
		)
	}
	second := runOnePedanticRule(t, "obsolete-timer-drain", string(applied.Bytes))
	if len(second.Files) != 1 || len(second.Files[0].Diagnostics) != 0 {
		t.Fatalf("fixed obsolete-timer-drain result = %#v", second)
	}
}

func TestObsoleteTimerDrainWithholdsFixThatWouldDropComments(t *testing.T) {
	t.Parallel()

	input := `package sample

import "time"

func reset(timer *time.Timer) {
	if !timer.Stop() {
		// drain the stale value
		<-timer.C
	}
}
`
	result := runOnePedanticRule(t, "obsolete-timer-drain", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("obsolete-timer-drain comment result = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	if len(diagnostic.Fixes) != 0 ||
		len(diagnostic.WithheldFixes) != 1 ||
		diagnostic.WithheldFixes[0].Name != "remove-timer-drain" ||
		diagnostic.WithheldFixes[0].Reason != rules.FixWithheldComments {
		t.Fatalf("obsolete-timer-drain comment diagnostic = %#v", diagnostic)
	}
}

func TestObsoleteTimerDrainHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/obsoletetimerdrain\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import "time"

func suppressed(timer *time.Timer) int {
	//glippy:ignore obsolete-timer-drain -- built with asynctimerchan=1 for a legacy deployment
	if !timer.Stop() {
		<-timer.C
	}
	return 0
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import "time"

func generated(timer *time.Timer) int {
	if !timer.Stop() {
		<-timer.C
	}
	return 0
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import "time"

func invalid(timer *time.Timer) int {
	if !timer.Stop() {
		<-timer.C
	}
	return 0
}

var broken string = 1
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"obsolete-timer-drain": rules.SeverityError,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("obsolete-timer-drain policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != "obsolete-timer-drain" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed obsolete-timer-drain result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded obsolete-timer-drain result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestObsoleteTimerDrainMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"obsolete-timer-drain": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 obsolete-timer-drain selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("obsolete-timer-drain")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(metadata.NodeInterests, []rules.NodeKind{rules.NodeIfStmt}) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryStyle, rules.CategoryComplexity},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != "remove-timer-drain" ||
		metadata.Fixes[0].Safety != rules.FixSuggestion {
		t.Fatalf("obsolete-timer-drain metadata = %#v, found = %v", metadata, found)
	}
}

func TestObsoleteTimerDrainRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewObsoleteTimerDrainRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkObsoleteTimerDrainPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"obsolete-timer-drain",
		"package sample\nimport \"time\"\nfunc run(timer *time.Timer) {\n\tif !timer.Stop() {\n\t\t<-timer.C\n\t}\n}\n",
	)
}
