package nilability

import (
	"testing"
)

func TestFactRoundTripsShapes(t *testing.T) {
	summary := sampleSummary()
	summary.Shapes = []Shape{
		{
			{
				Path: FieldPath{Fields: [3]uint16{1, 300}, Len: 2},
				Result: Result{
					State: ResultNilWithError,
					Guards: 1 << 2,
					Reason: ReturnsZeroField,
				},
			},
		},
		nil,
		{
			{
				Path: FieldPath{Len: 1},
				Result: Result{State: ResultMayNil, Reason: ReturnsNilLiteral},
			},
			{
				Path: FieldPath{Fields: [3]uint16{2}, Len: 1},
				Result: Result{State: ResultMayNil},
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
	if restored := decoded.Summary(); !shapesEqual(restored.Shapes, summary.Shapes) {
		t.Errorf(
			"round trip changed the shapes:\n%+v\n%+v",
			restored.Shapes,
			summary.Shapes,
		)
	}
}

func TestFactRejectsInvalidShapes(t *testing.T) {
	valid := ShapeSummary{
		Path: FieldPath{Len: 1},
		State: ResultSummary{State: uint8(ResultMayNil)},
	}
	tests := map[string][]ShapeSummary{
		"unknown result": {{Result: 3, Path: valid.Path, State: valid.State}},
		"empty path": {{State: valid.State}},
		"long path": {{Path: FieldPath{Len: maxFieldDepth + 1}, State: valid.State}},
		"stray step": {
			{Path: FieldPath{Fields: [3]uint16{0, 0, 1}, Len: 1}, State: valid.State},
		},
		"not nilable": {
			{Path: valid.Path, State: ResultSummary{State: uint8(ResultUnknown)}},
		},
		"unsorted": {
			{Path: FieldPath{Fields: [3]uint16{1}, Len: 1}, State: valid.State},
			valid,
		},
		"duplicate": {valid, valid},
		"guard on itself": {
			{
				Path: valid.Path,
				State: ResultSummary{State: uint8(ResultNilWithError), Guards: 1},
			},
		},
	}
	for name, shapes := range tests {
		t.Run(
			name,
			func(t *testing.T) {
				fact := FunctionNilability{
					Schema: FactSchema,
					Results: make([]ResultSummary, 3),
					Shapes: shapes,
				}
				if _, err := fact.MarshalBinary(); err == nil {
					t.Error("an invalid shape was accepted")
				}
			},
		)
	}
	var many []ShapeSummary
	for index := range maxShapePaths + 1 {
		many = append(
			many,
			ShapeSummary{
				Path: FieldPath{Fields: [3]uint16{uint16(index)}, Len: 1},
				State: valid.State,
			},
		)
	}
	fact := FunctionNilability{
		Schema: FactSchema,
		Results: make([]ResultSummary, 1),
		Shapes: many,
	}
	if _, err := fact.MarshalBinary(); err == nil {
		t.Error("a shape past the path limit was accepted")
	}
}
