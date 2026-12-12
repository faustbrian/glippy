package analysis

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// TestDiagnosticForFindingKeepsOneFormWithoutRelatedLocations covers a
// finding built without related locations, as go vet's are, and one built
// with an empty list, as in-process analyzers' are: both give the same
// diagnostic, so a target matrix merges them into one.
func TestDiagnosticForFindingKeepsOneFormWithoutRelatedLocations(t *testing.T) {
	t.Parallel()

	file, err := source.Load("/m/p.go", []byte("package p\n"))
	if err != nil {
		t.Fatal(err)
	}
	range_ := source.Range{Start: len("package "), End: len("package p")}
	metadata := rules.Metadata{ID: "related-form"}
	build := func(related []rules.Related) rules.Diagnostic {
		t.Helper()
		diagnostic, err := diagnosticForFinding(
			file,
			metadata,
			rules.SeverityWarn,
			rules.Finding{
				MessageKey: "finding",
				Message: "finding",
				Range: range_,
				Related: related,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return diagnostic
	}
	external, inProcess := build(nil), build([]rules.Related{})
	if !reflect.DeepEqual(external, inProcess) {
		t.Fatalf("diagnostics differ:\n%#v\n%#v", external, inProcess)
	}
	if external.Related != nil {
		t.Fatalf("related = %#v, want nil", external.Related)
	}
}
