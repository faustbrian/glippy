package nilability

import (
	"slices"
	"strings"
	"testing"
)

func sampleSummary() Summary {
	return Summary{
		Results: []Result{
			{State: ResultNilWithError, Guard: 2, Reason: ReturnsGuardedByError},
			{
				State: ResultFromParams,
				Params: 0b101,
				Floor: Unknown,
				Reason: ReturnsParameter,
			},
			{State: ResultMayNil, Reason: ReturnsNilLiteral},
		},
		Receiver: Param{
			Demands: Demands(0).With(SinkInvoke),
			Reason: DereferencesParameter,
		},
		Params: []Param{
			{},
			{
				Demands: Demands(0).With(SinkLoad).With(SinkDemandedParam),
				Reason: PassesToDemandedParameter,
			},
		},
	}
}

func TestFactRoundTrip(t *testing.T) {
	summary := sampleSummary()
	fact, err := NewFact(summary)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := fact.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var decoded FunctionNilability
	if err := decoded.UnmarshalBinary(encoded); err != nil {
		t.Fatal(err)
	}
	restored := decoded.Summary()
	if !slices.Equal(restored.Results, summary.Results) ||
		restored.Receiver != summary.Receiver ||
		!slices.Equal(restored.Params, summary.Params) {
		t.Errorf("round trip changed the summary:\n%+v\n%+v", restored, summary)
	}
}

func TestFactRejectsInvalidSummaries(t *testing.T) {
	tests := map[string]Summary{
		"guard out of range": {Results: []Result{{State: ResultNilWithError, Guard: 4}}},
		"guard on itself": {Results: []Result{{State: ResultNilWithError, Guard: 0}}},
		"guard without nil-with-error": {
			Results: []Result{{State: ResultMayNil, Guard: 1}, {}},
		},
		"empty parameter set": {
			Results: []Result{{State: ResultFromParams, Floor: NonNil}},
		},
		"overflowing parameter set": {
			Results: []Result{
				{State: ResultFromParams, Params: paramOverflow, Floor: NonNil},
			},
		},
		"missing parameter": {
			Results: []Result{{State: ResultFromParams, Params: 0b100, Floor: NonNil}},
			Params: []Param{{}},
		},
		"bad floor": {
			Results: []Result{{State: ResultFromParams, Params: 1, Floor: MayNil}},
		},
		"stray parameters": {Results: []Result{{State: ResultNonNil, Params: 1}}},
		"bad state": {Results: []Result{{State: ResultMayNil + 1}}},
		"bad reason": {Results: []Result{{State: ResultNonNil, Reason: maxReason}}},
		"bad demand": {Params: []Param{{Demands: 1}}},
	}
	for name, summary := range tests {
		t.Run(
			name,
			func(t *testing.T) {
				if _, err := NewFact(summary); err == nil {
					t.Error("NewFact accepted an invalid summary")
				}
			},
		)
	}
}

func TestFactDecodingIsStrict(t *testing.T) {
	fact, err := NewFact(sampleSummary())
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := fact.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string][]byte{
		"empty": nil,
		"unknown schema": append([]byte{FactSchema + 1}, encoded[1:]...),
		"truncated": encoded[:len(encoded) - 1],
		"trailing": append(slices.Clone(encoded), 0),
		"huge count": {FactSchema, 0xff, 0xff, 0xff, 0xff, 0x0f},
		"non-canonical varint": {FactSchema, 0x80, 0x00, 0x00, 0x00, 0x00},
	}
	for name, data := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				var decoded FunctionNilability
				if err := decoded.UnmarshalBinary(data); err == nil {
					t.Errorf("decoded %x", data)
				}
			},
		)
	}
}

func TestSnapshotRoundTripIsCanonical(t *testing.T) {
	fact, err := NewFact(sampleSummary())
	if err != nil {
		t.Fatal(err)
	}
	empty, err := NewFact(Summary{Results: []Result{{State: ResultNonNil}}})
	if err != nil {
		t.Fatal(err)
	}
	records := []FactRecord{{Path: "T.m1.M", Fact: fact}, {Path: "F", Fact: empty}}
	first, err := EncodeSnapshot("example.com/p", records)
	if err != nil {
		t.Fatal(err)
	}
	second, err := EncodeSnapshot("example.com/p", []FactRecord{records[1], records[0]})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(first, second) || SnapshotDigest(first) != SnapshotDigest(second) {
		t.Fatal("snapshot depends on record order")
	}
	path, decoded, err := DecodeSnapshot(first)
	if err != nil {
		t.Fatal(err)
	}
	if path != "example.com/p" || len(decoded) != 2 || decoded[0].Path != "F" {
		t.Fatalf("decoded %q %+v", path, decoded)
	}
	again, err := EncodeSnapshot(path, decoded)
	if err != nil || !slices.Equal(again, first) {
		t.Fatalf("re-encoding differs: %v", err)
	}
	changed, err := NewFact(Summary{Results: []Result{{State: ResultMayNil}}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := EncodeSnapshot(
		"example.com/p",
		[]FactRecord{records[0], {Path: "F", Fact: changed}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if SnapshotDigest(other) == SnapshotDigest(first) {
		t.Error("a changed summary kept the digest")
	}
	for name, data := range
		map[string][]byte{
			"trailing": append(slices.Clone(first), 0),
			"truncated": first[:len(first) - 2],
		} {
		if _, _, err := DecodeSnapshot(data); err == nil {
			t.Errorf("%s snapshot decoded", name)
		}
	}
}

func TestSnapshotRejectsDuplicatePaths(t *testing.T) {
	fact, err := NewFact(Summary{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = EncodeSnapshot("p", []FactRecord{{Path: "F", Fact: fact}, {Path: "F", Fact: fact}})
	if err == nil || !strings.Contains(err.Error(), "repeats") {
		t.Errorf("got %v", err)
	}
	if _, err := EncodeSnapshot("p", []FactRecord{{Fact: fact}}); err == nil {
		t.Error("accepted an empty objectpath")
	}
}
