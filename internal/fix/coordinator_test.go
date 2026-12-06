package fix_test

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	fixengine "github.com/faustbrian/glippy/internal/fix"
	glippyformat "github.com/faustbrian/glippy/internal/format"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestCoordinateAppliesSafeNonOverlappingFixesAndFormatsResult(t *testing.T) {
	t.Parallel()

	input := "package sample\nfunc run(){first();second()}\n"
	file := loadSource(t, input)
	selections := []fixengine.Selection{
		selection(
			file,
			"rename-first",
			"rename",
			rules.FixSafe,
			edit(input, "first", "primary"),
		),
		selection(
			file,
			"rename-second",
			"rename",
			rules.FixSafe,
			edit(input, "second", "secondary"),
		),
	}
	result, err := fixengine.Coordinate(file, selections, fixOptions())
	if err != nil {
		t.Fatal(err)
	}
	want := "package sample\n\nfunc run() {\n\tprimary()\n\tsecondary()\n}\n"
	if string(result.Bytes) != want {
		t.Fatalf("Coordinate() bytes = %q, want %q", result.Bytes, want)
	}
	if len(result.Applied) != 2 || len(result.Rejected) != 0 {
		t.Fatalf("Coordinate() result = %#v", result)
	}
}

func TestCoordinateReportsDerivedImportRemovalsInStableOrder(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"strings"
	"fmt"
)

func run(text string) {
	_ = fmt.Sprintf("%s", text)
	_ = strings.TrimSpace(text)
}
`
	file := loadSource(t, input)
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"remove-strings-use",
				"rewrite",
				rules.FixSafe,
				edit(input, `strings.TrimSpace(text)`, "text"),
			),
			selection(
				file,
				"remove-fmt-use",
				"rewrite",
				rules.FixSafe,
				edit(input, `fmt.Sprintf("%s", text)`, "text"),
			),
		},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []fixengine.ImportChange{
		{Action: fixengine.ImportRemove, Path: "fmt", Name: "fmt"},
		{Action: fixengine.ImportRemove, Path: "strings", Name: "strings"},
	}
	if !reflect.DeepEqual(result.ImportChanges, want) ||
		bytes.Contains(result.Bytes, []byte("import")) ||
		len(result.Applied) != 2 ||
		len(result.Rejected) != 0 {
		t.Fatalf("Coordinate() import result = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinateAddsAnExactImportRequiredByAFix(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() { _ = 0 }\n"
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-net-constant",
		"replace-zero",
		rules.FixSafe,
		edit(input, "0", "net.IPv4len"),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "net", Name: "net"},
	}
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, fixOptions())
	if err != nil {
		t.Fatal(err)
	}
	want := "package sample\n\nimport \"net\"\n\nfunc run() {\n\t_ = net.IPv4len\n}\n"
	wantChanges := []fixengine.ImportChange{
		{Action: fixengine.ImportAdd, Path: "net", Name: "net"},
	}
	if string(result.Bytes) != want ||
		!reflect.DeepEqual(result.ImportChanges, wantChanges) ||
		len(result.Applied) != 1 ||
		len(result.Rejected) != 0 {
		t.Fatalf("Coordinate() import addition = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinateReusesAnExistingExactRequiredImport(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nimport \"net\"\n\nfunc run() { _ = 0 }\n"
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-net-constant",
		"replace-zero",
		rules.FixSafe,
		edit(input, "0", "net.IPv4len"),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "net", Name: "net"},
	}
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, fixOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.ImportChanges) != 0 ||
		len(result.Applied) != 1 ||
		!bytes.Contains(result.Bytes, []byte("net.IPv4len")) {
		t.Fatalf(
			"Coordinate() existing import result = %#v, bytes %q",
			result,
			result.Bytes,
		)
	}
}

func TestCoordinateAppendsRequiredImportsWithoutChangingAGroupedImport(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	// formatting owns strings
	"strings"

	"time" // retained group
)

func run() { _ = 0 }
`
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-net-constant",
		"replace-zero",
		rules.FixSafe,
		edit(input, "0", "network.IPv4len"),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "net", Name: "network"},
	}
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, fixOptions())
	if err != nil {
		t.Fatal(err)
	}
	wantImports := "import (\n\t// formatting owns strings\n\t\"strings\"\n\n\t\"time\" // retained group\n\tnetwork \"net\"\n)"
	if !bytes.Contains(result.Bytes, []byte(wantImports)) ||
		len(result.ImportChanges) != 1 ||
		result.ImportChanges[0] !=
			(fixengine.ImportChange{
				Action: fixengine.ImportAdd,
				Path: "net",
				Name: "network",
			}) {
		t.Fatalf("Coordinate() grouped import result = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinateUsesASeparateDeclarationAfterAGroupedImportFooterComment(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"strings"

	// keep this footer with the existing group
)

func run() { _ = strings.TrimSpace(""); _ = 0 }
`
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-net-constant",
		"replace-zero",
		rules.FixSafe,
		edit(input, "_ = 0", "_ = net.IPv4len"),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "net", Name: "net"},
	}
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, fixOptions())
	if err != nil {
		t.Fatal(err)
	}
	wantImports := "import (\n\t\"strings\"\n\n\t// keep this footer with the existing group\n)\n\nimport \"net\""
	if len(result.Applied) != 1 ||
		len(result.Rejected) != 0 ||
		len(result.ImportChanges) != 1 ||
		!bytes.Contains(result.Bytes, []byte(wantImports)) {
		t.Fatalf(
			"Coordinate() footer comment import result = %#v, bytes %q",
			result,
			result.Bytes,
		)
	}
}

func TestCoordinateRejectsIncompatibleRequiredImportBindings(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() { first(); second() }\n"
	file := loadSource(t, input)
	first := selection(
		file,
		"first-rule",
		"rewrite-first",
		rules.FixSafe,
		edit(input, "first()", "shared.First()"),
	)
	first.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "example.com/first", Name: "shared"},
	}
	second := selection(
		file,
		"second-rule",
		"rewrite-second",
		rules.FixSafe,
		edit(input, "second()", "shared.Second()"),
	)
	second.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "example.com/second", Name: "shared"},
	}
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{first, second},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 0 ||
		len(result.Rejected) != 2 ||
		result.Rejected[0].Reason != fixengine.RejectionConflict ||
		result.Rejected[1].Reason != fixengine.RejectionConflict ||
		!bytes.Equal(result.Bytes, file.Bytes()) {
		t.Fatalf("Coordinate() conflicting import requirements = %#v", result)
	}
}

func TestCoordinateRejectsEveryParticipantInAnImportBindingConflict(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() { first(); second(); third() }\n"
	file := loadSource(t, input)
	first := selection(
		file,
		"a-first-rule",
		"rewrite-first",
		rules.FixSafe,
		edit(input, "first()", "shared.First()"),
	)
	first.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "example.com/first", Name: "shared"},
	}
	second := selection(
		file,
		"b-second-rule",
		"rewrite-second",
		rules.FixSafe,
		edit(input, "second()", "shared.Second()"),
	)
	second.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "example.com/second", Name: "shared"},
	}
	third := selection(
		file,
		"c-third-rule",
		"rewrite-third",
		rules.FixSafe,
		edit(input, "third()", "shared.Third()"),
	)
	third.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "example.com/first", Name: "shared"},
	}
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{first, second, third},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 0 ||
		len(result.Rejected) != 3 ||
		!bytes.Equal(result.Bytes, file.Bytes()) {
		t.Fatalf("Coordinate() import conflict participants = %#v", result)
	}
	for _, rejected := range result.Rejected {
		if rejected.Reason != fixengine.RejectionConflict {
			t.Fatalf("Coordinate() rejection = %#v", rejected)
		}
	}
}

func TestCoordinateRejectsARequiredImportThatConflictsWithASourceBinding(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() { net := 0; _ = net }\n"
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-net-constant",
		"replace-zero",
		rules.FixSafe,
		edit(input, "_ = net", "_ = net.IPv4len"),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "net", Name: "net"},
	}
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, fixOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		result.Rejected[0].Reason != fixengine.RejectionValidation ||
		!strings.Contains(
			result.Rejected[0].Message,
			"resolves to a local source binding",
		) ||
		!bytes.Equal(result.Bytes, file.Bytes()) {
		t.Fatalf("Coordinate() source binding conflict = %#v", result)
	}
}

func TestCoordinateAllowsAnUnrelatedLocalWithARequiredImportName(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc unrelated() { net := 0; _ = net }\n\nfunc run() { _ = 0 }\n"
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-net-constant",
		"replace-zero",
		rules.FixSafe,
		edit(input, "func run() { _ = 0 }", "func run() { _ = net.IPv4len }"),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "net", Name: "net"},
	}
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, fixOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 1 ||
		len(result.Rejected) != 0 ||
		len(result.ImportChanges) != 1 ||
		!bytes.Contains(result.Bytes, []byte("import \"net\"")) ||
		!bytes.Contains(result.Bytes, []byte("net.IPv4len")) {
		t.Fatalf(
			"Coordinate() unrelated local binding = %#v, bytes %q",
			result,
			result.Bytes,
		)
	}
}

func TestCoordinateRejectsARequiredImportWithAnExistingInexactBinding(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nimport network \"net\"\n\nfunc run() { _ = network.IPv4len; _ = 0 }\n"
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-net-constant",
		"replace-zero",
		rules.FixSafe,
		edit(input, "_ = 0", "_ = net.IPv6len"),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "net", Name: "net"},
	}
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, fixOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		result.Rejected[0].Reason != fixengine.RejectionValidation ||
		!strings.Contains(result.Rejected[0].Message, "already uses name") ||
		!bytes.Equal(result.Bytes, file.Bytes()) {
		t.Fatalf("Coordinate() existing inexact import = %#v", result)
	}
}

func TestCoordinateRejectsARequiredImportAlreadyPresentAsBlank(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nimport _ \"net/http/pprof\"\n\nfunc run() { _ = 0 }\n"
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-pprof",
		"replace-zero",
		rules.FixSafe,
		edit(input, "0", "pprof.Handler(\"index\")"),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "net/http/pprof", Name: "pprof"},
	}
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, fixOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		result.Rejected[0].Reason != fixengine.RejectionValidation ||
		!strings.Contains(result.Rejected[0].Message, "already uses name") ||
		!bytes.Equal(result.Bytes, file.Bytes()) {
		t.Fatalf("Coordinate() blank required import = %#v", result)
	}
}

func TestCoordinateRejectsDuplicateRequiredImports(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() { _ = 0 }\n"
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-net-constant",
		"replace-zero",
		rules.FixSafe,
		edit(input, "0", "net.IPv4len"),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "net", Name: "net"},
		{Path: "net", Name: "net"},
	}
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, fixOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		result.Rejected[0].Reason != fixengine.RejectionValidation ||
		!strings.Contains(result.Rejected[0].Message, "duplicated") ||
		!bytes.Equal(result.Bytes, file.Bytes()) {
		t.Fatalf("Coordinate() duplicate required imports = %#v", result)
	}
}

func TestCoordinateOrdersMultipleRequiredImportAdditions(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() { _ = 0 }\n"
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-imports",
		"replace-zero",
		rules.FixSafe,
		edit(input, "0", "alpha.Value + zeta.Value"),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "example.com/zeta", Name: "zeta"},
		{Path: "example.com/alpha", Name: "alpha"},
	}
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, fixOptions())
	if err != nil {
		t.Fatal(err)
	}
	wantChanges := []fixengine.ImportChange{
		{Action: fixengine.ImportAdd, Path: "example.com/alpha", Name: "alpha"},
		{Action: fixengine.ImportAdd, Path: "example.com/zeta", Name: "zeta"},
	}
	if !reflect.DeepEqual(result.ImportChanges, wantChanges) ||
		bytes.Index(result.Bytes, []byte(`"example.com/alpha"`)) >
			bytes.Index(result.Bytes, []byte(`"example.com/zeta"`)) {
		t.Fatalf("Coordinate() ordered imports = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinatePreservesOriginalBytesWhenRequiredImportValidationFails(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() { _ = 0 }\n"
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-net-constant",
		"replace-zero",
		rules.FixSafe,
		edit(input, "0", "net.IPv4len"),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "net", Name: "net"},
	}
	options := fixOptions()
	options.Validate = func(*source.File) error {
		return errors.New("typed validation failed")
	}
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, options)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 0 ||
		len(result.ImportChanges) != 0 ||
		len(result.Rejected) != 1 ||
		result.Rejected[0].Reason != fixengine.RejectionValidation ||
		!strings.Contains(result.Rejected[0].Message, "typed validation failed") ||
		!bytes.Equal(result.Bytes, file.Bytes()) {
		t.Fatalf("Coordinate() required import rollback = %#v", result)
	}
}

func TestCoordinateDoesNotPruneAnImportRequiredByAnotherAcceptedFix(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nimport \"fmt\"\n\nfunc run(text string) { _ = fmt.Sprintf(\"%s\", text); _ = 0 }\n"
	file := loadSource(t, input)
	removeUse := selection(
		file,
		"remove-format-use",
		"use-text",
		rules.FixSafe,
		edit(input, "fmt.Sprintf(\"%s\", text)", "text"),
	)
	addUse := selection(
		file,
		"add-format-use",
		"format-number",
		rules.FixSafe,
		edit(input, "_ = 0", "_ = fmt.Sprint(0)"),
	)
	addUse.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "fmt", Name: "fmt"},
	}
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{removeUse, addUse},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 2 ||
		len(result.ImportChanges) != 0 ||
		!bytes.Contains(result.Bytes, []byte("import \"fmt\"")) ||
		!bytes.Contains(result.Bytes, []byte("fmt.Sprint(0)")) {
		t.Fatalf(
			"Coordinate() retained required import = %#v, bytes %q",
			result,
			result.Bytes,
		)
	}
}

func TestCoordinateRejectsEveryConflictingFixButAppliesIndependentFixes(t *testing.T) {
	t.Parallel()

	input := "package sample\nfunc run(){target()}\n"
	file := loadSource(t, input)
	selections := []fixengine.Selection{
		selection(
			file,
			"replace-target-a",
			"replace",
			rules.FixSafe,
			edit(input, "target", "first"),
		),
		selection(
			file,
			"replace-target-b",
			"replace",
			rules.FixSafe,
			edit(input, "target", "second"),
		),
		selection(
			file,
			"rename-function",
			"rename",
			rules.FixSafe,
			edit(input, "run", "execute"),
		),
	}
	result, err := fixengine.Coordinate(file, selections, fixOptions())
	if err != nil {
		t.Fatal(err)
	}
	want := "package sample\n\nfunc execute() {\n\ttarget()\n}\n"
	if string(result.Bytes) != want {
		t.Fatalf("Coordinate() bytes = %q, want %q", result.Bytes, want)
	}
	if len(result.Applied) != 1 || result.Applied[0].RuleID != "rename-function" {
		t.Fatalf("Coordinate() applied = %#v", result.Applied)
	}
	if len(result.Rejected) != 2 {
		t.Fatalf("Coordinate() rejected = %#v", result.Rejected)
	}
	for _, rejected := range result.Rejected {
		if rejected.Reason != fixengine.RejectionConflict {
			t.Fatalf("rejection = %#v, want conflict", rejected)
		}
	}
}

func TestCoordinateRejectsACompleteMultiEditFixWhenOneEditConflicts(t *testing.T) {
	t.Parallel()

	input := "package sample\nfunc run(){target()}\n"
	file := loadSource(t, input)
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"multi-edit",
				"rewrite",
				rules.FixSafe,
				edit(input, "target", "primary"),
				edit(input, "run", "execute"),
			),
			selection(
				file,
				"overlap",
				"rewrite",
				rules.FixSafe,
				edit(input, "target", "secondary"),
			),
		},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 0 ||
		len(result.Rejected) != 2 ||
		!bytes.Equal(result.Bytes, file.Bytes()) {
		t.Fatalf("Coordinate() result = %#v", result)
	}
}

func TestCoordinateRejectsStaleUnsafeAndInvalidSelections(t *testing.T) {
	t.Parallel()

	input := "package sample\nfunc run(){café()}\n"
	file := loadSource(t, input)
	stale := selection(
		file,
		"stale-rule",
		"rename",
		rules.FixSafe,
		edit(input, "run", "execute"),
	)
	stale.Diagnostic.Digest = source.Digest{}
	unsafe := selection(
		file,
		"unsafe-rule",
		"rename",
		rules.FixUnsafe,
		edit(input, "run", "execute"),
	)
	cafe := strings.Index(input, "café")
	invalid := selection(
		file,
		"invalid-range",
		"rename",
		rules.FixSafe,
		rules.Edit{
			Range: source.Range{Start: cafe + len("caf") + 1, End: cafe + len("café")},
			NewText: "e",
		},
	)

	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{stale, unsafe, invalid},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(result.Bytes, file.Bytes()) ||
		len(result.Applied) != 0 ||
		len(result.Rejected) != 3 {
		t.Fatalf("Coordinate() result = %#v", result)
	}
	wantReasons := map[fixengine.RejectionReason]bool{
		fixengine.RejectionStaleSource: false,
		fixengine.RejectionUnsafe: false,
		fixengine.RejectionInvalidRange: false,
	}
	for _, rejected := range result.Rejected {
		if _, found := wantReasons[rejected.Reason]; !found {
			t.Fatalf("unexpected rejection = %#v", rejected)
		}
		wantReasons[rejected.Reason] = true
	}
	for reason, found := range wantReasons {
		if !found {
			t.Fatalf("missing rejection reason %q", reason)
		}
	}
}

func TestCoordinateRollsBackEveryAcceptedFixWhenValidationFails(t *testing.T) {
	t.Parallel()

	input := "package sample\nfunc run(){target()}\n"
	file := loadSource(t, input)
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"break-syntax",
				"rewrite",
				rules.FixSafe,
				edit(input, "target()", "("),
			),
		},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(result.Bytes, file.Bytes()) ||
		len(result.Applied) != 0 ||
		len(result.Rejected) != 1 {
		t.Fatalf("Coordinate() result = %#v", result)
	}
	if result.Rejected[0].Reason != fixengine.RejectionValidation {
		t.Fatalf("rejection = %#v, want validation", result.Rejected[0])
	}
}

func TestCoordinateRollsBackFixWhenFormatterWouldChangeSuppressionOwnership(t *testing.T) {
	t.Parallel()

	input := "package sample\nfunc run(ready bool) {\n" +
		"//glippy:ignore duplicate-condition -- legacy branch\n" +
		"if ready { use() } else if ready { retry() }\n}\nfunc use(){}\nfunc retry(){}\n"
	file := loadSource(t, input)
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"rename",
				"rewrite",
				rules.FixSafe,
				edit(input, "use", "primary"),
			),
		},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(result.Bytes, file.Bytes()) ||
		len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		result.Rejected[0].Reason != fixengine.RejectionValidation ||
		!strings.Contains(result.Rejected[0].Message, "suppression ownership changed") {
		t.Fatalf("Coordinate() result = %#v", result)
	}
}

func TestCoordinateRunsPostFormatValidationBeforeAcceptingFixes(t *testing.T) {
	t.Parallel()

	input := "package sample\nfunc run(){target()}\n"
	file := loadSource(t, input)
	options := fixOptions()
	var validated []byte
	options.Validate = func(formatted *source.File) error {
		validated = formatted.Bytes()
		return nil
	}

	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"rename",
				"rewrite",
				rules.FixSafe,
				edit(input, "target", "primary"),
			),
		},
		options,
	)

	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 1 || !bytes.Equal(validated, result.Bytes) {
		t.Fatalf("Coordinate() result = %#v, validated = %q", result, validated)
	}
}

func TestCoordinateRollsBackFixesRejectedByPostFormatValidation(t *testing.T) {
	t.Parallel()

	input := "package sample\nfunc run(){target()}\n"
	file := loadSource(t, input)
	options := fixOptions()
	options.Validate = func(*source.File) error {
		return errors.New("analysis failed")
	}

	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"rename",
				"rewrite",
				rules.FixSafe,
				edit(input, "target", "primary"),
			),
		},
		options,
	)

	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(result.Bytes, file.Bytes()) ||
		len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		result.Rejected[0].Reason != fixengine.RejectionValidation ||
		!strings.Contains(result.Rejected[0].Message, "analysis failed") {
		t.Fatalf("Coordinate() result = %#v", result)
	}
}

func TestCoordinateAllowsBoundaryInsertionsButRejectsSameOffsetInsertions(t *testing.T) {
	t.Parallel()

	input := "package sample\nfunc run(){target()}\n"
	file := loadSource(t, input)
	target := strings.Index(input, "target")
	boundary, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"replace",
				"rewrite",
				rules.FixSafe,
				rules.Edit{
					Range: source.Range{
						Start: target,
						End: target + len("target"),
					},
					NewText: "primary",
				},
			),
			selection(
				file,
				"suffix",
				"insert",
				rules.FixSafe,
				rules.Edit{
					Range: source.Range{
						Start: target + len("target"),
						End: target + len("target"),
					},
					NewText: "Suffix",
				},
			),
		},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(boundary.Rejected) != 0 ||
		!strings.Contains(string(boundary.Bytes), "primarySuffix()") {
		t.Fatalf("boundary insert result = %#v", boundary)
	}

	conflicting, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"insert-a",
				"insert",
				rules.FixSafe,
				rules.Edit{
					Range: source.Range{Start: target, End: target},
					NewText: "first",
				},
			),
			selection(
				file,
				"insert-b",
				"insert",
				rules.FixSafe,
				rules.Edit{
					Range: source.Range{Start: target, End: target},
					NewText: "second",
				},
			),
		},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicting.Applied) != 0 ||
		len(conflicting.Rejected) != 2 ||
		!bytes.Equal(conflicting.Bytes, file.Bytes()) {
		t.Fatalf("same-offset insertion result = %#v", conflicting)
	}
}

func TestCoordinateRequiresExplicitSuggestionAuthorization(t *testing.T) {
	t.Parallel()

	input := "package sample\nfunc run(){target()}\n"
	file := loadSource(t, input)
	selected := selection(
		file,
		"suggestion",
		"rename",
		rules.FixSuggestion,
		edit(input, "target", "primary"),
	)
	rejected, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, fixOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(rejected.Rejected) != 1 ||
		rejected.Rejected[0].Reason != fixengine.RejectionSuggestion {
		t.Fatalf("default suggestion result = %#v", rejected)
	}
	options := fixOptions()
	options.AllowSuggestion = true
	applied, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, options)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied.Applied) != 1 || !strings.Contains(string(applied.Bytes), "primary()") {
		t.Fatalf("authorized suggestion result = %#v", applied)
	}
}

func TestCoordinateRefusesAnInvalidInputFile(t *testing.T) {
	t.Parallel()

	file, loadErr := source.Load("invalid.go", []byte("package sample\nfunc run(\n"))
	if loadErr == nil || file == nil {
		t.Fatalf("source.Load() = %#v, %v", file, loadErr)
	}
	if _, err := fixengine.Coordinate(file, nil, fixOptions()); err == nil {
		t.Fatal("Coordinate() error = nil, want invalid-source refusal")
	}
}

func TestCoordinateIsIndependentOfSelectionOrder(t *testing.T) {
	t.Parallel()

	input := "package sample\nfunc run(){first();second()}\n"
	file := loadSource(t, input)
	first := selection(file, "z-rule", "rename", rules.FixSafe, edit(input, "first", "primary"))
	second := selection(
		file,
		"a-rule",
		"rename",
		rules.FixSafe,
		edit(input, "second", "secondary"),
	)
	forward, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{first, second},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	reverse, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{second, first},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(forward, reverse) {
		t.Fatalf(
			"selection order changed result:\nforward: %#v\nreverse: %#v",
			forward,
			reverse,
		)
	}
}

func FuzzCoordinate(f *testing.F) {
	f.Add(26, 29, "primary", 34, 40, "secondary")
	f.Add(26, 32, "(", 26, 26, "prefix")
	f.Add(28, 28, "first", 28, 28, "second")
	f.Fuzz(
		func(
			t *testing.T,
			firstStart, firstEnd int,
			firstText string,
			secondStart, secondEnd int,
			secondText string,
		) {
			input := "package sample\nfunc run(){first();second()}\n"
			file := loadSource(t, input)
			selections := []fixengine.Selection{
				selection(
					file,
					"first-rule",
					"rewrite",
					rules.FixSafe,
					rules.Edit{
						Range: source.Range{
							Start: firstStart,
							End: firstEnd,
						},
						NewText: firstText,
					},
				),
				selection(
					file,
					"second-rule",
					"rewrite",
					rules.FixSafe,
					rules.Edit{
						Range: source.Range{
							Start: secondStart,
							End: secondEnd,
						},
						NewText: secondText,
					},
				),
			}
			first, err := fixengine.Coordinate(file, selections, fixOptions())
			if err != nil {
				t.Fatal(err)
			}
			second, err := fixengine.Coordinate(file, selections, fixOptions())
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(first, second) {
				t.Fatal("Coordinate() is nondeterministic")
			}
			if _, err := source.Load("result.go", first.Bytes); err != nil {
				t.Fatalf("Coordinate() returned invalid Go: %v", err)
			}
		},
	)
}

func loadSource(t *testing.T, input string) *source.File {
	t.Helper()
	file, err := source.Load("sample.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func selection(
	file *source.File,
	ruleID string,
	fixName string,
	safety rules.FixSafety,
	edits ...rules.Edit,
) fixengine.Selection {
	return fixengine.Selection{
		Diagnostic: rules.Diagnostic{
			RuleID: ruleID,
			Path: file.Path(),
			Digest: file.Digest(),
			Range: edits[0].Range,
			Fixes: []rules.Fix{{Name: fixName, Safety: safety, Edits: edits}},
		},
		FixName: fixName,
	}
}

func edit(input, old, replacement string) rules.Edit {
	start := strings.Index(input, old)
	return rules.Edit{
		Range: source.Range{Start: start, End: start + len(old)},
		NewText: replacement,
	}
}

func fixOptions() fixengine.Options {
	return fixengine.Options{
		Format: glippyformat.Options{Width: 100, TabWidth: 8, FitBudget: 1_000},
	}
}

func TestCoordinatePrunesAnImportWhoseNameALocalShadows(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"net/http"
	web "net/http"
)

func shadow(header http.Header) string {
	return header.Get(web.CanonicalHeaderKey("x"))
}

func other() int {
	web := struct{ X int }{}
	return web.X
}
`
	file := loadSource(t, input)
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"remove-web-use",
				"rewrite",
				rules.FixSafe,
				edit(input, `web.CanonicalHeaderKey("x")`, `"X"`),
			),
		},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []fixengine.ImportChange{
		{Action: fixengine.ImportRemove, Path: "net/http", Name: "web"},
	}
	if !reflect.DeepEqual(result.ImportChanges, want) ||
		bytes.Contains(result.Bytes, []byte(`web "net/http"`)) ||
		!bytes.Contains(result.Bytes, []byte(`"net/http"`)) ||
		len(result.Applied) != 1 ||
		len(result.Rejected) != 0 {
		t.Fatalf(
			"Coordinate() shadowed import result = %#v, bytes %q",
			result,
			result.Bytes,
		)
	}
}

func TestCoordinateKeepsAnImportUsedOnlyWhereALocalDoesNotShadowIt(t *testing.T) {
	t.Parallel()

	input := `package sample

import "strings"

func run(text string) string {
	if strings := []string{text}; len(strings) > 0 {
		return strings[0]
	}
	return strings.TrimSpace(text) + strings.ToUpper(text)
}
`
	file := loadSource(t, input)
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"remove-one-use",
				"rewrite",
				rules.FixSafe,
				edit(input, `strings.TrimSpace(text)`, "text"),
			),
		},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.ImportChanges) != 0 ||
		!bytes.Contains(result.Bytes, []byte(`import "strings"`)) ||
		len(result.Applied) != 1 {
		t.Fatalf("Coordinate() kept import result = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinateKeepsImportsUsedWhereTheTypeCheckerCannotResolve(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"type argument": "var client atomic.Pointer[http.Client]\n",
		"literal key": "var table = routeTable{http.MethodGet: 1}\n",
		"sibling generic": "var headers Set[http.Header]\n",
	}
	for name, kept := range tests {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				input := "package sample\n\nimport (\n\t\"net/http\"\n\t\"sync/atomic\"\n)\n\n" +
					"var _ atomic.Int64\n\n" +
					kept +
					"\nfunc run() string { return http.CanonicalHeaderKey(\"x\") }\n"
				file := loadSource(t, input)
				result, err := fixengine.Coordinate(
					file,
					[]fixengine.Selection{
						selection(
							file,
							"remove-call",
							"rewrite",
							rules.FixSafe,
							edit(
								input,
								`http.CanonicalHeaderKey("x")`,
								`"X"`,
							),
						),
					},
					fixOptions(),
				)
				if err != nil {
					t.Fatal(err)
				}
				if len(result.ImportChanges) != 0 ||
					!bytes.Contains(result.Bytes, []byte(`"net/http"`)) ||
					len(result.Applied) != 1 {
					t.Fatalf(
						"Coordinate() result = %#v, bytes %q",
						result,
						result.Bytes,
					)
				}
			},
		)
	}
}

func TestCoordinatePrunesImportsShadowedByParametersAndBindings(t *testing.T) {
	t.Parallel()

	input := `package sample

import "strings"

type box struct{ Builder int }

func run(text string) string {
	return strings.TrimSpace(text)
}

func parameter(strings box) int { return strings.Builder }

func ranged(values []box) int {
	for _, strings := range values {
		return strings.Builder
	}
	return 0
}

func switched(value any) int {
	switch strings := value.(type) {
	case box:
		return strings.Builder
	}
	return 0
}
`
	file := loadSource(t, input)
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"remove-strings-use",
				"rewrite",
				rules.FixSafe,
				edit(input, `strings.TrimSpace(text)`, "text"),
			),
		},
		typedFixOptions(map[string]string{"strings": "strings"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []fixengine.ImportChange{
		{Action: fixengine.ImportRemove, Path: "strings", Name: "strings"},
	}
	if !reflect.DeepEqual(result.ImportChanges, want) ||
		bytes.Contains(result.Bytes, []byte(`import "strings"`)) ||
		len(result.Applied) != 1 {
		t.Fatalf("Coordinate() shadowed result = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinatePrunesAssumedImportsShadowedByParametersAndBindings(t *testing.T) {
	t.Parallel()

	input := `package sample

import "strings"

type box struct{ Builder int }

func run(text string) string {
	return strings.TrimSpace(text)
}

func parameter(strings box) int { return strings.Builder }

func ranged(values []box) int {
	for _, strings := range values {
		return strings.Builder
	}
	return 0
}

func switched(value any) int {
	switch strings := value.(type) {
	case box:
		return strings.Builder
	}
	return 0
}
`
	file := loadSource(t, input)
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"remove-strings-use",
				"rewrite",
				rules.FixSafe,
				edit(input, `strings.TrimSpace(text)`, "text"),
			),
		},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []fixengine.ImportChange{
		{Action: fixengine.ImportRemove, Path: "strings", Name: "strings"},
	}
	if !reflect.DeepEqual(result.ImportChanges, want) ||
		bytes.Contains(result.Bytes, []byte(`import "strings"`)) ||
		len(result.Applied) != 1 {
		t.Fatalf("Coordinate() shadowed result = %#v, bytes %q", result, result.Bytes)
	}
}

func typedFixOptions(names map[string]string) fixengine.Options {
	options := fixOptions()
	options.PackageNames = names
	return options
}

// coordinateRejection asserts that, without type information, removing use
// rejects the fix because an import whose name is assumed may now be unused.
func coordinateRejection(t *testing.T, input string, use string, path string) {
	t.Helper()
	file := loadSource(t, input)
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"remove-use",
				"rewrite",
				rules.FixSafe,
				edit(input, use, "4"),
			),
		},
		fixOptions(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		result.Rejected[0].Reason != fixengine.RejectionValidation ||
		!strings.Contains(
			result.Rejected[0].Message,
			fmt.Sprintf("cannot prove whether import %q is still used", path),
		) ||
		string(result.Bytes) != input {
		t.Fatalf("Coordinate() result = %#v", result)
	}
}

// coordinateRemoval applies one fix that replaces use with "4" and returns
// the import changes and the fixed bytes.
func coordinateRemoval(
	t *testing.T,
	input string,
	use string,
	options fixengine.Options,
) fixengine.Result {
	t.Helper()
	file := loadSource(t, input)
	result, err := fixengine.Coordinate(
		file,
		[]fixengine.Selection{
			selection(
				file,
				"remove-use",
				"rewrite",
				rules.FixSafe,
				edit(input, use, "4"),
			),
		},
		options,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 1 {
		t.Fatalf("Coordinate() result = %#v", result)
	}
	return result
}

func TestCoordinatePrunesImportsWithRecordedPackageNames(t *testing.T) {
	t.Parallel()

	// math/rand/v2 is in the standard library table, which names it rand,
	// so it is pruned without recorded names too; the other paths need
	// them, and without them the fix is rejected.
	tests := []struct {
		path string
		use string
		name string
		standard bool
	}{
		{path: "math/rand/v2", use: "rand.IntN(6)", name: "rand", standard: true},
		{path: "gopkg.in/yaml.v3", use: "yaml.Marshal(nil)", name: "yaml"},
		{path: "github.com/example/go-dice", use: "dice.Roll()", name: "dice"},
	}
	for _, test := range tests {
		input := "package sample\n\nimport \"" +
			test.path +
			"\"\n\nfunc roll() any {\n\treturn " +
			test.use +
			"\n}\n"
		typed := coordinateRemoval(
			t,
			input,
			test.use,
			typedFixOptions(map[string]string{test.path: test.name}),
		)
		want := []fixengine.ImportChange{
			{Action: fixengine.ImportRemove, Path: test.path, Name: test.name},
		}
		if !reflect.DeepEqual(typed.ImportChanges, want) ||
			bytes.Contains(typed.Bytes, []byte(test.path)) {
			t.Errorf(
				"typed Coordinate(%s) = %#v, bytes %q",
				test.path,
				typed.ImportChanges,
				typed.Bytes,
			)
		}
		if !test.standard {
			// Without types the removed qualifier may be the import's real
			// name, so the fix is rejected rather than leave it unused.
			coordinateRejection(t, input, test.use, test.path)
			continue
		}
		untyped := coordinateRemoval(t, input, test.use, fixOptions())
		if !reflect.DeepEqual(untyped.ImportChanges, want) {
			t.Errorf(
				"untyped Coordinate(%s) = %#v, bytes %q",
				test.path,
				untyped.ImportChanges,
				untyped.Bytes,
			)
		}
	}
}

func TestCoordinateLeavesAnUnprovenTypedImportToValidation(t *testing.T) {
	t.Parallel()

	// Typed analysis recorded no name for gin, and prefix stays unresolved,
	// so gin is kept; typed validation of the fixed file decides whether it
	// is still used.
	input := `package sample

import "github.com/gin-gonic/gin"

func setup() any {
	_ = prefix.Value
	return gin.Default()
}
`
	result := coordinateRemoval(t, input, "gin.Default()", typedFixOptions(map[string]string{}))
	if len(result.ImportChanges) != 0 ||
		!bytes.Contains(result.Bytes, []byte("gin-gonic/gin")) {
		t.Fatalf("Coordinate() = %#v, bytes %q", result.ImportChanges, result.Bytes)
	}
}

func TestCoordinateResolvesAnImportWhoseUnrecordedNameCollides(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"github.com/gin-gonic/gin"
	"github.com/zsais/go-gin-prometheus"
)

func setup() any {
	_ = ginprometheus.NewPrometheus("app")
	return gin.Default()
}
`
	// ginprometheus stays unresolved against the assumed names, and it could
	// be the real name of either import, so gin cannot be pruned; without
	// type information nothing proves it is still used, so the fix is
	// rejected.
	coordinateRejection(t, input, "gin.Default()", "github.com/gin-gonic/gin")
	typed := coordinateRemoval(
		t,
		input,
		"gin.Default()",
		typedFixOptions(
			map[string]string{
				"github.com/gin-gonic/gin": "gin",
				"github.com/zsais/go-gin-prometheus": "ginprometheus",
			},
		),
	)
	want := []fixengine.ImportChange{
		{Action: fixengine.ImportRemove, Path: "github.com/gin-gonic/gin", Name: "gin"},
	}
	if !reflect.DeepEqual(typed.ImportChanges, want) ||
		!bytes.Contains(typed.Bytes, []byte("go-gin-prometheus")) {
		t.Fatalf("typed Coordinate() = %#v, bytes %q", typed.ImportChanges, typed.Bytes)
	}
}

func TestCoordinateKeepsAnAssumedImportWhenAQualifierStaysUnresolved(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"declared in another file": `package sample

import "math/rand/v2"

func roll() int {
	return v2.Offset + rand.IntN(6)
}
`,
		"declared in the same file": `package sample

import "math/rand/v2"

var v2 = struct{ Offset int }{}

func roll() int {
	return v2.Offset + rand.IntN(6)
}
`,
	}
	for name, input := range tests {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				result := coordinateRemoval(t, input, "v2.Offset", fixOptions())
				if len(result.ImportChanges) != 0 ||
					!bytes.Contains(result.Bytes, []byte(`"math/rand/v2"`)) ||
					!bytes.Contains(result.Bytes, []byte("rand.IntN(6)")) {
					t.Fatalf(
						"Coordinate() = %#v, bytes %q",
						result.ImportChanges,
						result.Bytes,
					)
				}
			},
		)
	}
}

func TestCoordinateRejectsAnAssumedImportWhenAQualifierMayBeItsRealName(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		input string
		use string
		path string
	}{
		"another assumed import's name": {
			use: "v5.Offset",
			path: "github.com/go-git/go-git/v5",
			input: `package sample

import (
	"example.com/tools/git"
	"github.com/go-git/go-git/v5"
)

func open() any {
	return v5.Offset + git.PlainOpen(".")
}
`,
		},
		"a predeclared name": {
			use: "v2.Offset",
			path: "example.com/max/v2",
			input: `package sample

import "example.com/max/v2"

func largest() int {
	return v2.Offset + max.Of(1, 2)
}
`,
		},
	}
	for name, test := range tests {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				coordinateRejection(t, test.input, test.use, test.path)
			},
		)
	}
}

func TestCoordinatePrunesAStandardLibraryImportBesideAnUnresolvedQualifier(t *testing.T) {
	t.Parallel()

	// A package-less file: prefix is declared in another file and stays
	// unresolved, and fmt and strings are in the standard library table,
	// so both names are certain without type information.
	input := `package sample

import (
	"fmt"
	"strings"
)

func value(text string) string {
	return fmt.Sprint(prefix.Value) + strings.TrimSpace(text)
}
`
	result := coordinateRemoval(t, input, "strings.TrimSpace(text)", fixOptions())
	want := []fixengine.ImportChange{
		{Action: fixengine.ImportRemove, Path: "strings", Name: "strings"},
	}
	if !reflect.DeepEqual(result.ImportChanges, want) ||
		bytes.Contains(result.Bytes, []byte(`"strings"`)) ||
		!bytes.Contains(result.Bytes, []byte(`"fmt"`)) {
		t.Fatalf("Coordinate() = %#v, bytes %q", result.ImportChanges, result.Bytes)
	}
}

func TestCoordinateRejectsPruningADotlessImportOfTheFilesOwnModule(t *testing.T) {
	t.Parallel()

	// Module app has dotless import paths of its own: app/models declares
	// package model, so model.Load is its use, and models.Count reads a
	// package variable declared in another file. Guessing the name models
	// would take the removed models.Count for the import's last use.
	input := `package sample

import "app/models"

func count() int {
	return models.Count
}

func other() any {
	return model.Load()
}
`
	coordinateRejection(t, input, "models.Count", "app/models")
}

func TestCoordinateKeepsAnUnrecordedImportBesideALocalOfItsName(t *testing.T) {
	t.Parallel()

	input := `package sample

import "github.com/example/go-bar"

func use() any {
	return bar.Do()
}

func other() int {
	bar := struct{ X int }{}
	return bar.X
}
`
	untyped := coordinateRemoval(t, input, "bar.Do()", fixOptions())
	if len(untyped.ImportChanges) != 0 || !bytes.Contains(untyped.Bytes, []byte("go-bar")) {
		t.Fatalf(
			"untyped Coordinate() = %#v, bytes %q",
			untyped.ImportChanges,
			untyped.Bytes,
		)
	}
	typed := coordinateRemoval(
		t,
		input,
		"bar.Do()",
		typedFixOptions(map[string]string{"github.com/example/go-bar": "bar"}),
	)
	want := []fixengine.ImportChange{
		{Action: fixengine.ImportRemove, Path: "github.com/example/go-bar", Name: "bar"},
	}
	if !reflect.DeepEqual(typed.ImportChanges, want) ||
		bytes.Contains(typed.Bytes, []byte("go-bar")) {
		t.Fatalf("typed Coordinate() = %#v, bytes %q", typed.ImportChanges, typed.Bytes)
	}
}

func TestCoordinateTreatsAVersionElementAsTheNameWhenItIs(t *testing.T) {
	t.Parallel()

	input := `package sample

import "k8s.io/api/core/v1"

func pod() any {
	return v1.Pod{}
}

func keep() any {
	return v1.Service{}
}
`
	kept := coordinateRemoval(t, input, "v1.Pod{}", fixOptions())
	if len(kept.ImportChanges) != 0 || !bytes.Contains(kept.Bytes, []byte("core/v1")) {
		t.Fatalf(
			"Coordinate() with a remaining use = %#v, bytes %q",
			kept.ImportChanges,
			kept.Bytes,
		)
	}
	only := strings.Replace(input, "return v1.Service{}", "return nil", 1)
	pruned := coordinateRemoval(t, only, "v1.Pod{}", fixOptions())
	want := []fixengine.ImportChange{
		{Action: fixengine.ImportRemove, Path: "k8s.io/api/core/v1", Name: "v1"},
	}
	if !reflect.DeepEqual(pruned.ImportChanges, want) ||
		bytes.Contains(pruned.Bytes, []byte("core/v1")) {
		t.Fatalf(
			"Coordinate() of the last use = %#v, bytes %q",
			pruned.ImportChanges,
			pruned.Bytes,
		)
	}
	beside := `package sample

import (
	"fmt"

	"k8s.io/api/core/v1"
)

func pod() any {
	return v1.Pod{}
}

func keep() string {
	return fmt.Sprint(1)
}
`
	besideStandard := coordinateRemoval(t, beside, "v1.Pod{}", fixOptions())
	if !reflect.DeepEqual(besideStandard.ImportChanges, want) ||
		bytes.Contains(besideStandard.Bytes, []byte("core/v1")) ||
		!bytes.Contains(besideStandard.Bytes, []byte(`"fmt"`)) {
		t.Fatalf(
			"Coordinate() beside fmt.Sprint = %#v, bytes %q",
			besideStandard.ImportChanges,
			besideStandard.Bytes,
		)
	}
}

// coordinateRequiredImport applies one fix that replaces 0 with use and
// requires requirement, and returns the coordinated result.
func coordinateRequiredImport(
	t *testing.T,
	input string,
	use string,
	requirement rules.ImportRequirement,
	options fixengine.Options,
) fixengine.Result {
	t.Helper()
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-required-import",
		"replace-zero",
		rules.FixSafe,
		edit(input, "_ = 0", "_ = " + use),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{requirement}
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, options)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestCoordinateRejectsReusingAnImportWhoseNameIsGuessed(t *testing.T) {
	t.Parallel()

	// example.com/foo/v2 may declare package foo, so the import may not
	// bind v2, and a second import named v2 may redeclare it.
	input := "package sample\n\nimport \"example.com/foo/v2\"\n\nfunc run() { _ = foo.X; _ = 0 }\n"
	result := coordinateRequiredImport(
		t,
		input,
		"v2.Y",
		rules.ImportRequirement{Path: "example.com/foo/v2", Name: "v2"},
		fixOptions(),
	)
	if len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		result.Rejected[0].Reason != fixengine.RejectionValidation ||
		!strings.Contains(result.Rejected[0].Message, "cannot tell which name it binds") ||
		string(result.Bytes) != input {
		t.Fatalf("Coordinate() guessed import = %#v, bytes %q", result, result.Bytes)
	}
	other := strings.Replace(
		input,
		"import \"example.com/foo/v2\"",
		"import \"example.com/bar\"",
		1,
	)
	other = strings.Replace(other, "foo.X", "bar.X", 1)
	differentName := coordinateRequiredImport(
		t,
		other,
		"baz.Y",
		rules.ImportRequirement{Path: "example.com/bar", Name: "baz"},
		fixOptions(),
	)
	if len(differentName.Applied) != 0 ||
		len(differentName.Rejected) != 1 ||
		!strings.Contains(differentName.Rejected[0].Message, "cannot tell which name") {
		t.Fatalf("Coordinate() guessed import with another name = %#v", differentName)
	}
}

func TestCoordinateNamesARequiredImportWhoseNameIsGuessed(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run() { _ = 0 }\n"
	result := coordinateRequiredImport(
		t,
		input,
		"v2.Y",
		rules.ImportRequirement{Path: "example.com/foo/v2", Name: "v2"},
		fixOptions(),
	)
	if len(result.Applied) != 1 ||
		!bytes.Contains(result.Bytes, []byte("import v2 \"example.com/foo/v2\"")) {
		t.Fatalf("Coordinate() guessed addition = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinateReusesARequiredImportWhoseNameIsCertain(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		input string
		use string
		requirement rules.ImportRequirement
		options fixengine.Options
	}{
		{
			name: "standard library table",
			input: "package sample\n\nimport \"math/rand/v2\"\n\nfunc run() { _ = rand.N(2); _ = 0 }\n",
			use: "rand.IntN(6)",
			requirement: rules.ImportRequirement{Path: "math/rand/v2", Name: "rand"},
			options: fixOptions(),
		},
		{
			name: "typed name",
			input: "package sample\n\nimport \"example.com/foo/v2\"\n\nfunc run() { _ = foo.X; _ = 0 }\n",
			use: "foo.Y",
			requirement: rules.ImportRequirement{
				Path: "example.com/foo/v2",
				Name: "foo",
			},
			options: typedFixOptions(map[string]string{"example.com/foo/v2": "foo"}),
		},
		{
			name: "explicit name",
			input: "package sample\n\nimport v2 \"example.com/foo/v2\"\n\nfunc run() { _ = v2.X; _ = 0 }\n",
			use: "v2.Y",
			requirement: rules.ImportRequirement{
				Path: "example.com/foo/v2",
				Name: "v2",
			},
			options: fixOptions(),
		},
	}
	for _, test := range cases {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				result := coordinateRequiredImport(
					t,
					test.input,
					test.use,
					test.requirement,
					test.options,
				)
				if len(result.Applied) != 1 ||
					len(result.ImportChanges) != 0 ||
					!bytes.Contains(result.Bytes, []byte(test.use)) {
					t.Fatalf(
						"Coordinate() = %#v, bytes %q",
						result,
						result.Bytes,
					)
				}
			},
		)
	}
}

func TestCoordinateRejectsAFixThatImportsARequiredPathUnderAGuessedName(t *testing.T) {
	t.Parallel()

	// The fix writes the unnamed import itself, so only the edited file
	// shows that the required path's name is guessed.
	input := "package sample\n\nfunc run() { _ = 0 }\n"
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-required-import",
		"replace-zero",
		rules.FixSafe,
		edit(
			input,
			"package sample\n",
			"package sample\n\nimport \"example.com/foo/v2\"\n",
		),
		edit(input, "_ = 0", "_ = v2.Y"),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "example.com/foo/v2", Name: "v2"},
	}
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, fixOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		!strings.Contains(result.Rejected[0].Message, "cannot tell which name it binds") ||
		string(result.Bytes) != input {
		t.Fatalf("Coordinate() fix-written guessed import = %#v", result)
	}
}

func TestCoordinateRejectsARequiredNameAGuessedImportMayBind(t *testing.T) {
	t.Parallel()

	// github.com/x/go-errors may declare package errors, so adding the
	// standard library errors could bind errors twice.
	input := "package sample\n\nimport \"github.com/x/go-errors\"\n\nfunc run() { _ = errors.Wrap; _ = 0 }\n"
	requirement := rules.ImportRequirement{Path: "errors", Name: "errors"}
	result := coordinateRequiredImport(t, input, "errors.New(\"x\")", requirement, fixOptions())
	if len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		result.Rejected[0].Reason != fixengine.RejectionValidation ||
		!strings.Contains(result.Rejected[0].Message, "github.com/x/go-errors") ||
		string(result.Bytes) != input {
		t.Fatalf("Coordinate() guessed collision = %#v, bytes %q", result, result.Bytes)
	}
}

func TestCoordinateAddsARequiredImportBesideImportsWithCertainNames(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		input string
		options fixengine.Options
	}{
		{
			name: "typed name",
			input: "package sample\n\nimport \"github.com/x/go-errors\"\n\nfunc run() { _ = goerrors.Wrap; _ = 0 }\n",
			options: typedFixOptions(
				map[string]string{"github.com/x/go-errors": "goerrors"},
			),
		},
		{
			name: "standard library table",
			input: "package sample\n\nimport \"math/rand/v2\"\n\nfunc run() { _ = rand.N(2); _ = 0 }\n",
			options: fixOptions(),
		},
		{
			name: "explicit name",
			input: "package sample\n\nimport goerrors \"github.com/x/go-errors\"\n\nfunc run() { _ = goerrors.Wrap; _ = 0 }\n",
			options: fixOptions(),
		},
	}
	for _, test := range cases {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				result := coordinateRequiredImport(
					t,
					test.input,
					"errors.New(\"x\")",
					rules.ImportRequirement{Path: "errors", Name: "errors"},
					test.options,
				)
				want := []fixengine.ImportChange{
					{
						Action: fixengine.ImportAdd,
						Path: "errors",
						Name: "errors",
					},
				}
				if len(result.Applied) != 1 ||
					!reflect.DeepEqual(result.ImportChanges, want) ||
					!bytes.Contains(result.Bytes, []byte(`"errors"`)) {
					t.Fatalf(
						"Coordinate() = %#v, bytes %q",
						result,
						result.Bytes,
					)
				}
			},
		)
	}
}

func TestCoordinateRejectsAFixThatImportsAGuessedPathBesideARequiredName(t *testing.T) {
	t.Parallel()

	// The fix writes the guessed import itself, so only the edited file
	// shows that it may bind the required name.
	input := "package sample\n\nfunc run() { _ = 0 }\n"
	file := loadSource(t, input)
	selected := selection(
		file,
		"use-required-import",
		"replace-zero",
		rules.FixSafe,
		edit(
			input,
			"package sample\n",
			"package sample\n\nimport \"github.com/x/go-errors\"\n",
		),
		edit(input, "_ = 0", "_ = errors.New(\"x\")"),
	)
	selected.Diagnostic.Fixes[0].RequiredImports = []rules.ImportRequirement{
		{Path: "errors", Name: "errors"},
	}
	result, err := fixengine.Coordinate(file, []fixengine.Selection{selected}, fixOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 0 ||
		len(result.Rejected) != 1 ||
		!strings.Contains(result.Rejected[0].Message, "github.com/x/go-errors") ||
		string(result.Bytes) != input {
		t.Fatalf("Coordinate() fix-written guessed collision = %#v", result)
	}
}

func TestCoordinateAddsARequiredImportBesideAGuessedImportThatCannotBindIt(t *testing.T) {
	t.Parallel()

	// The file uses its guessed import as yaml and never uses errors, so
	// that import cannot bind errors.
	input := "package sample\n\nimport \"gopkg.in/yaml.v3\"\n\nfunc run() { _ = yaml.Marshal; _ = 0 }\n"
	result := coordinateRequiredImport(
		t,
		input,
		"errors.New(\"x\")",
		rules.ImportRequirement{Path: "errors", Name: "errors"},
		fixOptions(),
	)
	want := []fixengine.ImportChange{
		{Action: fixengine.ImportAdd, Path: "errors", Name: "errors"},
	}
	if len(result.Applied) != 1 ||
		!reflect.DeepEqual(result.ImportChanges, want) ||
		!bytes.Contains(result.Bytes, []byte(`"errors"`)) ||
		!bytes.Contains(result.Bytes, []byte(`"gopkg.in/yaml.v3"`)) {
		t.Fatalf(
			"Coordinate() beside an unrelated guessed import = %#v, bytes %q",
			result,
			result.Bytes,
		)
	}
}

func TestCoordinateLeavesAGuessedImportCollisionToTypedValidation(t *testing.T) {
	t.Parallel()

	// Typed analysis recorded no name for go-errors; validation of the
	// fixed file decides whether errors is bound twice.
	input := "package sample\n\nimport \"github.com/x/go-errors\"\n\nfunc run() { _ = errors.Wrap; _ = 0 }\n"
	result := coordinateRequiredImport(
		t,
		input,
		"errors.New(\"x\")",
		rules.ImportRequirement{Path: "errors", Name: "errors"},
		typedFixOptions(map[string]string{}),
	)
	want := []fixengine.ImportChange{
		{Action: fixengine.ImportAdd, Path: "errors", Name: "errors"},
	}
	if len(result.Applied) != 1 || !reflect.DeepEqual(result.ImportChanges, want) {
		t.Fatalf(
			"Coordinate() typed guessed collision = %#v, bytes %q",
			result,
			result.Bytes,
		)
	}
}
