package rules_test

import (
	"slices"
	"testing"
)

// TestNilFlowReportsValuesJSONMayLeaveNil checks, with the standard-library
// model, that a map or pointer encoding/json fills through its address is
// reported where it is written or dereferenced, since a JSON null sets it
// to nil without an error, and that a nil check or a read stays silent
// (DEVELOP-7742).
func TestNilFlowReportsValuesJSONMayLeaveNil(t *testing.T) {
	t.Parallel()

	got := runNilFlowFile(
		t,
		"sample.go",
		`package sample

import (
	"encoding/json"
	"io"
)

type T struct{ F int }

func mapWrite(data []byte, raw json.RawMessage) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return
	}
	fields["summary"] = raw
}

func pointerRead(data []byte) int {
	var value *T
	if err := json.Unmarshal(data, &value); err != nil {
		return 0
	}
	return value.F
}

func decoded(r io.Reader) {
	var fields map[string]int
	if json.NewDecoder(r).Decode(&fields) != nil {
		return
	}
	fields["decoded"] = 1
}

func checked(data []byte) {
	var fields map[string]int
	if json.Unmarshal(data, &fields) != nil || fields == nil {
		return
	}
	fields["checked"] = 1
}

func readOnly(data []byte) int {
	var fields map[string]int
	if json.Unmarshal(data, &fields) != nil {
		return 0
	}
	return fields["read"] + len(fields)
}

func structTarget(data []byte) int {
	var value T
	if json.Unmarshal(data, &value) != nil {
		return 0
	}
	return value.F
}
`,
		nil,
	)
	want := []string{
		"nil-flow nil-map-write:[",
		"nil-flow nil-field-access:F",
		"nil-flow nil-map-write:[",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("diagnostics = %q, want %q", got, want)
	}
}

// TestNilFlowAcceptsALengthGuardAfterJSONDecode checks that a positive
// length proves a decoded map is not nil, since a nil map has length zero
// (DEVELOP-7794).
func TestNilFlowAcceptsALengthGuardAfterJSONDecode(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			body string
			want []string
		}{
			{
				`func run(data []byte) {
	var fields map[string]int
	if json.Unmarshal(data, &fields) != nil || len(fields) == 0 {
		return
	}
	fields["guarded"] = 1
}`,
				nil,
			},
			{
				`func run(data []byte) {
	var fields map[string]int
	if json.Unmarshal(data, &fields) == nil && len(fields) == 0 {
		fields["empty"] = 1
	}
}`,
				[]string{"nil-flow nil-map-write:["},
			},
		} {
		got := runNilFlowFile(
			t,
			"sample.go",
			"package sample\n\nimport \"encoding/json\"\n\n" + test.body + "\n",
			nil,
		)
		if !slices.Equal(got, test.want) {
			t.Errorf("diagnostics for\n%s\n= %q, want %q", test.body, got, test.want)
		}
	}
}

// TestNilFlowKeepsAJSONTargetOnTheErrorPath checks, with the standard
// library model, that a map made before a decode that fails is not reported
// on the error path, while a zero map there still is (DEVELOP-7795).
func TestNilFlowKeepsAJSONTargetOnTheErrorPath(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			body string
			want []string
		}{
			{
				`func run(data []byte) {
	fields := map[string]int{}
	if err := json.Unmarshal(data, &fields); err != nil {
		fields["error"] = 1
	}
}`,
				nil,
			},
			{
				`func run(data []byte) {
	var fields map[string]int
	if err := json.Unmarshal(data, &fields); err != nil {
		fields["error"] = 1
	}
}`,
				[]string{"nil-flow nil-map-write:["},
			},
		} {
		got := runNilFlowFile(
			t,
			"sample.go",
			"package sample\n\nimport \"encoding/json\"\n\n" + test.body + "\n",
			nil,
		)
		if !slices.Equal(got, test.want) {
			t.Errorf("diagnostics for\n%s\n= %q, want %q", test.body, got, test.want)
		}
	}
}

// TestNilFlowReportsAJSONFieldTarget checks, with the standard library
// model, that a struct field json.Unmarshal filled through its address is
// reported where it is written, and stays silent after a nil check
// (DEVELOP-7796).
func TestNilFlowReportsAJSONFieldTarget(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			body string
			want []string
		}{
			{
				`func run(data []byte) {
	var cfg struct{ Fields map[string]int }
	if json.Unmarshal(data, &cfg.Fields) != nil {
		return
	}
	cfg.Fields["k"] = 1
}`,
				[]string{"nil-flow nil-map-write:["},
			},
			{
				`func run(data []byte) {
	var cfg struct{ Fields map[string]int }
	if json.Unmarshal(data, &cfg.Fields) != nil || cfg.Fields == nil {
		return
	}
	cfg.Fields["k"] = 1
}`,
				nil,
			},
		} {
		got := runNilFlowFile(
			t,
			"sample.go",
			"package sample\n\nimport \"encoding/json\"\n\n" + test.body + "\n",
			nil,
		)
		if !slices.Equal(got, test.want) {
			t.Errorf("diagnostics for\n%s\n= %q, want %q", test.body, got, test.want)
		}
	}
}
