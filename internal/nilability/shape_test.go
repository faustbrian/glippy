package nilability

import (
	"slices"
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
		// Only an element path may be nil only through parameters.
		"from parameters on a field path": {
			{
				Path: valid.Path,
				State: ResultSummary{
					State: uint8(ResultFromParams),
					Params: 1 << 1,
				},
			},
		},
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

func path(fields ...uint16) FieldPath {
	var built FieldPath
	for _, field := range fields {
		built.Fields[built.Len] = field
		built.Len++
	}
	return built
}

func TestShapeJoinsAreSortedPointwiseAndOrderFree(t *testing.T) {
	mayNil := Result{State: ResultMayNil, Reason: ReturnsZeroField}
	guarded := Result{State: ResultNilWithError, Guards: 1 << 1, Reason: ReturnsGuardedByError}
	left := Shape{{Path: path(0), Result: guarded}, {Path: path(1), Result: mayNil}}
	right := Shape{{Path: path(0), Result: mayNil}, {Path: path(0, 2), Result: guarded}}
	joined := joinShapes(left, right, JoinResult)
	want := Shape{
		{Path: path(0), Result: JoinResult(guarded, mayNil)},
		{Path: path(0, 2), Result: guarded},
		{Path: path(1), Result: mayNil},
	}
	if !slices.Equal(joined, want) {
		t.Errorf("joined %+v, want %+v", joined, want)
	}
	if reversed := joinShapes(right, left, JoinResult); !slices.Equal(reversed, joined) {
		t.Errorf("join depends on order: %+v", reversed)
	}
	for _, operand := range []Shape{left, right} {
		for _, entry := range operand {
			got, _ := joined.entry(entry.Path)
			if JoinResult(got, entry.Result).State != got.State {
				t.Errorf("join %+v is below operand entry %+v", got, entry)
			}
		}
	}
	alone := joinShapes(nil, left, JoinResult)
	alone[0].Result.Reason = ReasonNone
	if left[0].Result.Reason == ReasonNone {
		t.Error("a join shares its operand's entries")
	}
}

func TestShapesTakePartInSummaryEqualityReasonsAndVariants(t *testing.T) {
	base := Summary{Results: make([]Result, 2)}
	withShape := base
	withShape.Shapes = []Shape{nil, {{Path: path(0), Result: Result{State: ResultMayNil}}}}
	if summariesEqual(base, withShape) {
		t.Error("a shape change is not a summary change")
	}
	empty := base
	empty.Shapes = []Shape{nil, nil}
	if !summariesEqual(base, empty) {
		t.Error("no shapes and empty shapes differ")
	}

	picked := pickReasons(
		Summary{
			Results: make([]Result, 1),
			Shapes: []Shape{
				{
					{
						Path: path(0),
						Result: Result{
							State: ResultMayNil,
							reasons: reasonSet(
								0,
							).with(ReturnsZeroField),
						},
					},
				},
			},
		},
	)
	if reason := picked.Shapes[0][0].Result.Reason; reason != ReturnsZeroField {
		t.Errorf("shape entry reason %s, want %s", reason, ReturnsZeroField)
	}

	first := Summary{
		Results: make([]Result, 1),
		Shapes: []Shape{
			{
				{
					Path: path(0),
					Result: Result{
						State: ResultMayNil,
						Reason: ReturnsNilLiteral,
					},
				},
			},
		},
	}
	second := Summary{
		Results: make([]Result, 1),
		Shapes: []Shape{
			{
				{
					Path: path(0),
					Result: Result{
						State: ResultMayNil,
						Reason: ReturnsZeroField,
					},
				},
				{
					Path: path(1),
					Result: Result{
						State: ResultMayNil,
						Reason: ReturnsZeroField,
					},
				},
			},
		},
	}
	key := FieldPath{Fields: [maxFieldDepth]uint16{0}, Len: 1}
	first.FieldEffects = []FieldEffect{
		{Path: key, Result: Result{State: ResultMayNil, Reason: ReturnsDiscardedResult}},
	}
	second.FieldEffects = []FieldEffect{
		{Path: key, Result: Result{State: ResultMayNil, Reason: ReturnsNilLiteral}},
	}
	forward, backward := JoinSummaries(first, second), JoinSummaries(second, first)
	if !shapesEqual(forward.Shapes, backward.Shapes) {
		t.Errorf(
			"variant join depends on order:\n%+v\n%+v",
			forward.Shapes,
			backward.Shapes,
		)
	}
	if _, kept := forward.Shapes[0].entry(path(1)); !kept {
		t.Error("variant join dropped a one-sided entry")
	}
	if forward.FieldEffects[0].Result.Reason != backward.FieldEffects[0].Result.Reason {
		t.Errorf(
			"variant join of field effects depends on order: %s, %s",
			forward.FieldEffects[0].Result.Reason,
			backward.FieldEffects[0].Result.Reason,
		)
	}
	if reason := forward.Shapes[0][0].Result.Reason; reason != ReturnsNilLiteral {
		t.Errorf("variant join picked %s, want %s", reason, ReturnsNilLiteral)
	}
}

func TestDeclaredResultDropsItsShape(t *testing.T) {
	entry := ShapeEntry{Path: path(0), Result: Result{State: ResultMayNil}}
	base := Summary{Results: make([]Result, 2), Shapes: []Shape{{entry}, {entry}}}
	applied := Declared{Results: map[int]Result{0: {State: ResultNonNil}}}.apply(base)
	if len(applied.Shapes[0]) != 0 || len(applied.Shapes[1]) != 1 {
		t.Errorf("declared shapes %+v, want only result 1's", applied.Shapes)
	}
	if len(base.Shapes[0]) != 1 {
		t.Error("applying a declaration changed the base summary")
	}
}

func TestFactShapeLimitsAreExact(t *testing.T) {
	entries := func(result uint8, count int) []ShapeSummary {
		var built []ShapeSummary
		for index := range count {
			built = append(
				built,
				ShapeSummary{
					Result: result,
					Path: path(uint16(index)),
					State: ResultSummary{State: uint8(ResultMayNil)},
				},
			)
		}
		return built
	}
	accepted := map[string][]ShapeSummary{
		"full": entries(0, maxShapePaths),
		"split": append(entries(0, maxShapePaths), entries(1, 1)...),
	}
	for name, shapes := range accepted {
		fact := FunctionNilability{
			Schema: FactSchema,
			Results: make([]ResultSummary, 2),
			Shapes: shapes,
		}
		if _, err := fact.MarshalBinary(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	outOfOrder := append(entries(1, 1), entries(0, 1)...)
	fact := FunctionNilability{
		Schema: FactSchema,
		Results: make([]ResultSummary, 2),
		Shapes: outOfOrder,
	}
	if _, err := fact.MarshalBinary(); err == nil {
		t.Error("shapes out of result order were accepted")
	}
	if _, err := NewFact(
		Summary{
			Results: make([]Result, 257),
			Shapes: append(
				make([]Shape, 256),
				Shape{{Path: path(0), Result: Result{State: ResultMayNil}}},
			),
		},
	);
		err == nil {
		t.Error("a shape of result 256 was accepted")
	}
}

func TestFactShapeDecodingIsStrict(t *testing.T) {
	fact := FunctionNilability{
		Schema: FactSchema,
		Results: make([]ResultSummary, 1),
		Shapes: []ShapeSummary{
			{Path: path(0), State: ResultSummary{State: uint8(ResultMayNil)}},
		},
	}
	encoded, err := fact.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	bare := fact
	bare.Shapes = nil
	prefix, err := bare.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	// The bare encoding ends with the shape, field demand and field
	// effect counts, the complete effects, the result alias count, the
	// sentinel relation count and the two may-leave-nil sets.
	prefix = prefix[:len(prefix) - 8]
	state := encoded[len(prefix) + 4:len(encoded) - 7]
	shape := func(entry ...byte) []byte {
		encoded := append(append(append(slices.Clone(prefix), 1), entry...), state...)
		return append(encoded, 0, 0, 0, 0, 0, 0, 0)
	}
	if !slices.Equal(shape(0, 1, 0), encoded) {
		t.Fatalf("test layout %x does not match %x", shape(0, 1, 0), encoded)
	}
	cases := map[string][]byte{
		"path too long": shape(0, 4, 0, 0, 0, 0),
		"field overflow": shape(0, 1, 0x80, 0x80, 0x04),
		"non-minimal field": shape(0, 1, 0x80, 0x00),
		"truncated entry": encoded[:len(prefix) + 3],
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
