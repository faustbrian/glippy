package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const changedWireTagInput = `package wire

import "time"

//glippy:wire
type Order struct {
	ID string ` +
	"`json:\"orderId\"`" +
	`
	Total int64 ` +
	"`json:\"total\" db:\"total_cents\"`" +
	`
	Note string ` +
	"`json:\"note\"`" +
	`
	At time.Time ` +
	"`json:\"at,omitempty\"`" +
	`
	Count int64 ` +
	"`json:\"count\"`" +
	`
	Fresh string ` +
	"`json:\"fresh\"`" +
	`
	hidden string ` +
	"`json:\"hidden\"`" +
	`
	Skipped string ` +
	"`json:\"-\"`" +
	`
	Plain string
}

// Shipment is new.
//
//glippy:wire
type Shipment struct {
	Code string ` +
	"`json:\"code\"`" +
	`
}

type Untracked struct {
	Name string ` +
	"`json:\"name\"`" +
	`
}

type Renamed int

//glippy:wired is not the directive
type Other struct {
	Name string ` +
	"`json:\"name\"`" +
	`
}
`

const changedWireTagContract = `version = 1

[[wire-types]]
symbol = "example.com/wire.Order"
fields = [
  { field = "ID", key = "json", name = "order_id", type = "string" },
  { field = "Total", key = "json", name = "total", type = "int64" },
  { field = "Total", key = "db", name = "total", type = "int64" },
  { field = "Note", key = "json", name = "note", options = ["omitempty"], type = "string" },
  { field = "At", key = "json", name = "at", options = ["omitempty"], type = "time.Time" },
  { field = "Count", key = "json", name = "count", type = "int32" },
  { field = "Gone", key = "json", name = "gone", type = "string" },
  { field = "Plain", key = "json", name = "plain", type = "string" },
]

[[wire-types]]
symbol = "example.com/wire.Deleted"
fields = []

[[wire-types]]
symbol = "example.com/wire.Renamed"
fields = []

[[wire-types]]
symbol = "example.com/other.Order"
fields = []
`

func TestChangedWireTagReportsDifferencesFromTheWireContract(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/wire\n\ngo 1.25.0\n")
	writeFixture(t, filepath.Join(root, "wire.go"), changedWireTagInput)
	writeFixture(
		t,
		filepath.Join(root, "wire_test.go"),
		"package wire\n\n//glippy:wire\ntype Fake struct {\n\tName string `json:\"name\"`\n}\n",
	)
	set, err := contracts.ParseFiles(
		[]contracts.File{{Path: "wire.toml", Bytes: []byte(changedWireTagContract)}},
	)
	if err != nil {
		t.Fatal(err)
	}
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
				"changed-wire-tag": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
			Contracts: set,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		key, text, message string
	}{
		{
			"removed-wire-type",
			"wire",
			"type Deleted, recorded in the wire contract, no longer exists",
		},
		{
			"removed-wire-field",
			"Order",
			`field Gone, encoded under its json tag as "gone" in the wire contract, was removed from Order`,
		},
		{
			"renamed-wire-field",
			"ID",
			`field ID is encoded under its json tag as "orderId", but the wire contract records "order_id"`,
		},
		{
			"renamed-wire-field",
			"Total",
			`field Total is encoded under its db tag as "total_cents", but the wire contract records "total"`,
		},
		{
			"changed-wire-options",
			"Note",
			"field Note has json tag options [], but the wire contract records [omitempty]",
		},
		{
			"changed-wire-type",
			"Count",
			"field Count has type int64, but the wire contract records int32",
		},
		{
			"unrecorded-wire-field",
			"Fresh",
			`field Fresh is encoded under its json tag as "fresh", but the wire contract does not record it`,
		},
		{
			"removed-wire-field",
			"Plain",
			`field Plain is no longer encoded under its json tag as "plain", as the wire contract records`,
		},
		{
			"unrecorded-wire-type",
			"Shipment",
			"type Shipment belongs in the wire contract, but the contract does not record it",
		},
		{
			"removed-wire-type",
			"Renamed",
			"type Renamed is recorded in the wire contract but is no longer an exported, non-generic struct marked //glippy:wire or matched by the packages option",
		},
	}
	var diagnostics []rules.Diagnostic
	for _, file := range result.Files {
		if filepath.Base(file.Path) == "wire.go" {
			diagnostics = append(diagnostics, file.Diagnostics...)
		} else if len(file.Diagnostics) != 0 {
			t.Fatalf("%s diagnostics = %#v", file.Path, file.Diagnostics)
		}
	}
	if len(diagnostics) != len(want) {
		for _, diagnostic := range diagnostics {
			t.Log(
				diagnostic.MessageKey,
				changedWireTagInput[diagnostic.Range.Start:diagnostic.Range.End],
				diagnostic.Message,
			)
		}
		t.Fatalf("changed-wire-tag diagnostics = %d, want %d", len(diagnostics), len(want))
	}
	for index, diagnostic := range diagnostics {
		reported := changedWireTagInput[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.RuleID != "changed-wire-tag" ||
			diagnostic.MessageKey != want[index].key ||
			reported != want[index].text ||
			diagnostic.Message != want[index].message ||
			!strings.Contains(diagnostic.Help, "wire contract") {
			t.Fatalf("diagnostic[%d] = %#v covering %q", index, diagnostic, reported)
		}
	}
}
