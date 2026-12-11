package nilability

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"slices"
	"strings"
	"testing"
)

func sampleSummary() Summary {
	return Summary{
		Results: []Result{
			{State: ResultNilWithError, Guards: 1 << 2, Reason: ReturnsGuardedByError},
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

// Element parameters belong on a collection's element entry only.
func TestFactRejectsMisplacedElementParameters(t *testing.T) {
	topLevel := sampleSummary()
	topLevel.Results[1].ElementParams = 0b10
	if _, err := NewFact(topLevel); err == nil {
		t.Error("element parameters on a result were accepted")
	}
	field := sampleSummary()
	field.Shapes = []Shape{
		nil,
		nil,
		{
			{
				Path: FieldPath{Len: 1},
				Result: Result{
					State: ResultNilWithError,
					Guards: 1 << 2,
					ElementParams: 0b10,
				},
			},
		},
	}
	if _, err := NewFact(field); err == nil {
		t.Error("element parameters on a field entry were accepted")
	}
	outside := sampleSummary()
	outside.Shapes = []Shape{
		nil,
		nil,
		{
			{
				Path: elementPath,
				Result: Result{
					State: ResultFromParams,
					ElementParams: 1 << 9,
					Floor: NonNil,
				},
			},
		},
	}
	if _, err := NewFact(outside); err == nil {
		t.Error("element parameters past the parameter list were accepted")
	}
}

// A result's element entry that follows a parameter's elements survives a
// fact's encoding.
func TestFactKeepsElementParameters(t *testing.T) {
	summary := sampleSummary()
	summary.Shapes = []Shape{
		nil,
		nil,
		{
			{
				Path: elementPath,
				Result: Result{
					State: ResultFromParams,
					ElementParams: 0b10,
					Floor: NonNil,
				},
			},
		},
	}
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
	entry, found := decoded.Summary().Shapes[2].entry(elementPath)
	if !found || entry.ElementParams != 0b10 || entry.State != ResultFromParams {
		t.Errorf("element entry = %+v, %v", entry, found)
	}
}

func TestFactRejectsInvalidSummaries(t *testing.T) {
	tests := map[string]Summary{
		"guard out of range": {
			Results: []Result{{State: ResultNilWithError, Guards: 1 << 4}},
		},
		"guard on itself": {Results: []Result{{State: ResultNilWithError, Guards: 1 << 0}}},
		"guard without nil-with-error": {
			Results: []Result{{State: ResultMayNil, Guards: 1 << 1}, {}},
		},
		"empty parameter set": {
			Results: []Result{{State: ResultFromParams, Floor: NonNil}},
		},
		"no guard": {Results: []Result{{State: ResultNonNil}, {State: ResultNilWithError}}},
		"too many guards": {
			Results: []Result{
				{State: ResultNilWithError, Guards: 0b111110},
				{},
				{},
				{},
				{},
				{},
			},
		},
		"guard past the last bit": {
			Results: append(
				[]Result{{State: ResultNilWithError, Guards: 1 << 63 | 1 << 1}},
				make([]Result, 63)...,
			),
		},
		"inverted without guard": {
			Results: []Result{
				{State: ResultNilWithError, Guards: 0b10, Inverted: 0b100},
				{},
				{},
			},
		},
		"floor without parameters": {
			Results: []Result{{State: ResultNonNil, Floor: Unknown}},
		},
		"bad parameter reason": {Params: []Param{{Reason: maxReason}}},
		"bad receiver demand": {Receiver: Param{Demands: 1 << maxSinkKind}},
		"parameter 62 missing": {
			Results: []Result{
				{State: ResultFromParams, Params: 1 << 63, Floor: NonNil},
			},
			Params: make([]Param, 62),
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

func TestFactKeepsTheLastParameterBit(t *testing.T) {
	summary := Summary{
		Results: []Result{{State: ResultFromParams, Params: 1 << 63, Floor: NonNil}},
		Params: make([]Param, 63),
	}
	fact, err := NewFact(summary)
	if err != nil {
		t.Fatalf("parameter 62 has a summary bit: %v", err)
	}
	encoded, err := fact.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var decoded FunctionNilability
	if err := decoded.UnmarshalBinary(encoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Results[0].Params != 1 << 63 {
		t.Errorf("decoded parameters %b", decoded.Results[0].Params)
	}
}

// TestFactGobRoundTrip checks the path the analyzer fact snapshot takes:
// facts are gob-encoded, and gob uses the canonical binary encoding.
func TestFactGobRoundTrip(t *testing.T) {
	fact, err := NewFact(sampleSummary())
	if err != nil {
		t.Fatal(err)
	}
	encode := func() []byte {
		var buffer bytes.Buffer
		if err := gob.NewEncoder(&buffer).Encode(&fact); err != nil {
			t.Fatal(err)
		}
		return buffer.Bytes()
	}
	first := encode()
	if !bytes.Equal(first, encode()) {
		t.Fatal("gob encoding is not deterministic")
	}
	var decoded FunctionNilability
	if err := gob.NewDecoder(bytes.NewReader(first)).Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(decoded.Results, fact.Results) ||
		decoded.Receiver != fact.Receiver ||
		!slices.Equal(decoded.Params, fact.Params) {
		t.Errorf("gob round trip changed the fact: %+v", decoded)
	}
}

func TestFactDecodingRejectsOversizedDemands(t *testing.T) {
	data := []byte{FactSchema, 0}
	data = binary.AppendUvarint(data, 1 << 16)
	data = append(data, 0, 0)
	var decoded FunctionNilability
	if err := decoded.UnmarshalBinary(data);
		err == nil || !strings.Contains(err.Error(), "demands overflow") {
		t.Errorf("decoded receiver demands past 16 bits: %v", err)
	}
}

// FuzzFactDecode checks that decoding never panics and that every accepted
// input is the canonical encoding of what it decodes to.
func FuzzFactDecode(f *testing.F) {
	fact, err := NewFact(sampleSummary())
	if err != nil {
		f.Fatal(err)
	}
	encoded, err := fact.MarshalBinary()
	if err != nil {
		f.Fatal(err)
	}
	f.Add(encoded)
	f.Add([]byte{FactSchema, 0, 0, 0, 0})
	shaped := sampleSummary()
	shaped.Shapes = []Shape{
		nil,
		nil,
		{{Path: FieldPath{Len: 1}, Result: Result{State: ResultMayNil}}},
	}
	shapedFact, err := NewFact(shaped)
	if err != nil {
		f.Fatal(err)
	}
	shapedEncoded, err := shapedFact.MarshalBinary()
	if err != nil {
		f.Fatal(err)
	}
	f.Add(shapedEncoded)
	f.Fuzz(
		func(t *testing.T, data []byte) {
			var decoded FunctionNilability
			if err := decoded.UnmarshalBinary(data); err != nil {
				return
			}
			again, err := decoded.MarshalBinary()
			if err != nil {
				t.Fatalf("accepted fact does not encode: %v", err)
			}
			if !bytes.Equal(again, data) {
				t.Fatalf("accepted %x but encodes as %x", data, again)
			}
		},
	)
}
