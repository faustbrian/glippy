package rules_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestOptionSetCanonicalBytesAreOrderedAndValueSensitive(t *testing.T) {
	t.Parallel()

	first := rules.NewOptionSet(
		map[string]rules.OptionValue{
			"boolean": rules.BooleanOption(true),
			"integer": rules.IntegerOption(-12),
			"string": rules.StringOption("value"),
			"strings": rules.StringsOption([]string{"first", "second"}),
		},
	)
	second := rules.NewOptionSet(
		map[string]rules.OptionValue{
			"strings": rules.StringsOption([]string{"first", "second"}),
			"string": rules.StringOption("value"),
			"integer": rules.IntegerOption(-12),
			"boolean": rules.BooleanOption(true),
		},
	)
	if !bytes.Equal(first.CanonicalBytes(), second.CanonicalBytes()) {
		t.Fatal("equivalent option maps have different canonical bytes")
	}
	changed := rules.NewOptionSet(
		map[string]rules.OptionValue{
			"boolean": rules.BooleanOption(false),
			"integer": rules.IntegerOption(-12),
			"string": rules.StringOption("value"),
			"strings": rules.StringsOption([]string{"first", "second"}),
		},
	)
	if bytes.Equal(first.CanonicalBytes(), changed.CanonicalBytes()) {
		t.Fatal("different option values have identical canonical bytes")
	}
}

func TestOptionSetOwnsStringLists(t *testing.T) {
	t.Parallel()

	input := []string{"first", "second"}
	values := map[string]rules.OptionValue{"strings": rules.StringsOption(input)}
	options := rules.NewOptionSet(values)
	input[0] = "mutated input"
	values["strings"] = rules.StringsOption([]string{"replaced"})

	first, found := options.Strings("strings")
	if !found || len(first) != 2 || first[0] != "first" {
		t.Fatalf("Strings() = %#v, %t", first, found)
	}
	first[0] = "mutated result"
	second, _ := options.Strings("strings")
	if second[0] != "first" {
		t.Fatalf("Strings() returned shared storage: %#v", second)
	}
}

func TestValidateOptionValueRestrictsStringListsToChoices(t *testing.T) {
	t.Parallel()

	metadata := rules.OptionMetadata{
		Name: "names",
		Summary: "select names",
		Kind: rules.OptionStrings,
		Choices: []string{"first", "second"},
	}
	if err := rules.ValidateOptionValue(
		metadata,
		rules.StringsOption([]string{"second", "first"}),
	);
		err != nil {
		t.Fatalf("ValidateOptionValue() known choices error = %v", err)
	}
	err := rules.ValidateOptionValue(metadata, rules.StringsOption([]string{"first", "third"}))
	if err == nil || err.Error() != "has unknown value \"third\"; want one of first, second" {
		t.Fatalf("ValidateOptionValue() unknown choice error = %v", err)
	}
	err = rules.ValidateOptionValue(
		metadata,
		rules.StringsOption([]string{"first", "second", "first"}),
	)
	if err == nil || err.Error() != "has duplicate value \"first\"" {
		t.Fatalf("ValidateOptionValue() duplicate choice error = %v", err)
	}
	metadata.Choices = nil
	if err := rules.ValidateOptionValue(metadata, rules.StringsOption([]string{"anything"}));
		err != nil {
		t.Fatalf("ValidateOptionValue() unrestricted list error = %v", err)
	}
}

func TestOptionSetJSONRoundTripsEveryKind(t *testing.T) {
	t.Parallel()

	options := rules.NewOptionSet(
		map[string]rules.OptionValue{
			"flag": rules.BooleanOption(true),
			"count": rules.IntegerOption(-3),
			"name": rules.StringOption("value"),
			"names": rules.StringsOption([]string{"a", "b"}),
		},
	)
	encoded, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	var decoded rules.OptionSet
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decoded.CanonicalBytes(), options.CanonicalBytes()) {
		t.Fatalf("round trip of %s changed the option set", encoded)
	}
	for _, malformed := range []string{`[`, `{"x":{"kind":"float"}}`} {
		if err := json.Unmarshal([]byte(malformed), &decoded); err == nil {
			t.Fatalf("decoded malformed options %s", malformed)
		}
	}
}
