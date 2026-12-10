package nilability

import (
	"slices"
	"testing"
)

func TestGuardedResultWithParameters(t *testing.T) {
	resolver := testResolver{
		"g": {
			Results: []Result{
				{State: ResultNilWithError, Guards: 1 << 1, Params: 0b10},
				{State: ResultMayNil},
			},
			Params: []Param{{}},
		},
	}
	decls := "func g(p *T) (*T, error) { return p, nil }\n"
	cases := map[string][]string{
		`func f() int { x, err := g(nil); if err != nil { return 0 }; return x.f }`: {
			accessed + ":may-nil",
		},
		`func f() int { x, err := g(&T{}); if err != nil { return 0 }; return x.f }`: nil,
		`func f() (int, error) { x, err := g(&T{}); return x.f, err }`: {
			accessed + ":nil-with-error",
		},
	}
	for body, want := range cases {
		if got := sinkLabels(analyzeFunction(t, decls + body, resolver).Sinks());
			!slices.Equal(got, want) {
			t.Errorf("%s: sinks = %v, want %v", body, got, want)
		}
	}
	fact, err := NewFact(resolver["g"])
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := fact.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var decoded FunctionNilability
	if err := decoded.UnmarshalBinary(encoded);
		err != nil || decoded.Results[0].Params != 0b10 {
		t.Errorf(
			"a guarded result with parameters does not round-trip: %v %+v",
			err,
			decoded,
		)
	}
	if _, err := NewFact(
		Summary{
			Results: []Result{
				{State: ResultNilWithError, Guards: 1 << 1, Floor: Unknown},
				{},
			},
		},
	);
		err == nil {
		t.Error("a guarded result accepted a floor")
	}
}

func TestMixedOriginsDemandAndReport(t *testing.T) {
	resolver := testResolver{"mk": {Results: []Result{{State: ResultMayNil}}}}
	result := analyzeFunction(
		t,
		`func mk() *T { return nil }
func f(p *T, n int) int { x := p; if n > 0 { x = mk() }; return x.f }`,
		resolver,
	)
	if !result.demands[0].Has(SinkFieldAddr) || !result.direct[0] {
		t.Errorf(
			"a parameter that reaches a sink with another nil source has demands %v",
			result.demands,
		)
	}
	sinks := result.Sinks()
	if got := sinkLabels(sinks); !slices.Equal(got, []string{accessed + ":may-nil"}) {
		t.Fatalf("sinks = %v", got)
	}
	if sinkHasOrigin(sinks[0], Parameter) {
		t.Errorf(
			"the finding names the parameter, which got a demand instead: %v",
			sinks[0].Value.Origins,
		)
	}
}
