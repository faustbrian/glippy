package rules

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// OptionValue is one immutable typed rule configuration value.
type OptionValue struct {
	kind OptionKind
	boolean bool
	integer int64
	text string
	strings_ []string
}

// Kind returns the declared scalar kind of this value.
func (v OptionValue) Kind() OptionKind {
	return v.kind
}

// String renders one deterministic human-readable option value.
func (v OptionValue) String() string {
	switch v.kind {
	case OptionBoolean:
		return strconv.FormatBool(v.boolean)
	case OptionInteger:
		return strconv.FormatInt(v.integer, 10)
	case OptionString:
		return strconv.Quote(v.text)
	case OptionStrings:
		quoted := make([]string, len(v.strings_))
		for index, item := range v.strings_ {
			quoted[index] = strconv.Quote(item)
		}
		return "[" + strings.Join(quoted, ", ") + "]"
	default:
		return "<invalid>"
	}
}

// BooleanOption constructs one boolean rule option value.
func BooleanOption(value bool) OptionValue {
	return OptionValue{kind: OptionBoolean, boolean: value}
}

// IntegerOption constructs one integer rule option value.
func IntegerOption(value int64) OptionValue {
	return OptionValue{kind: OptionInteger, integer: value}
}

// ValidateOptionValue checks one value against its declared kind and bounds.
func ValidateOptionValue(metadata OptionMetadata, value OptionValue) error {
	if value.kind != metadata.Kind {
		return fmt.Errorf("has kind %q; want %q", value.kind, metadata.Kind)
	}
	if metadata.Kind == OptionStrings && len(metadata.Choices) != 0 {
		seen := make(map[string]struct{}, len(value.strings_))
		for _, item := range value.strings_ {
			if _, duplicate := seen[item]; duplicate {
				return fmt.Errorf("has duplicate value %q", item)
			}
			seen[item] = struct{}{}
			if !slices.Contains(metadata.Choices, item) {
				return fmt.Errorf(
					"has unknown value %q; want one of %s",
					item,
					strings.Join(metadata.Choices, ", "),
				)
			}
		}
	}
	if metadata.Kind != OptionInteger {
		return nil
	}
	if metadata.Minimum != nil && value.integer < *metadata.Minimum {
		return fmt.Errorf("must be at least %d", *metadata.Minimum)
	}
	if metadata.Maximum != nil && value.integer > *metadata.Maximum {
		return fmt.Errorf("must be at most %d", *metadata.Maximum)
	}
	return nil
}

// StringOption constructs one string rule option value.
func StringOption(value string) OptionValue {
	return OptionValue{kind: OptionString, text: value}
}

// StringsOption constructs one independently owned string-list rule option.
func StringsOption(value []string) OptionValue {
	return OptionValue{kind: OptionStrings, strings_: slices.Clone(value)}
}

// OptionSet is one immutable name-indexed rule configuration snapshot.
type OptionSet struct {
	values map[string]OptionValue
}

// NewOptionSet snapshots independently owned rule option values.
func NewOptionSet(values map[string]OptionValue) OptionSet {
	if len(values) == 0 {
		return OptionSet{}
	}
	result := OptionSet{values: make(map[string]OptionValue, len(values))}
	for name, value := range values {
		value.strings_ = slices.Clone(value.strings_)
		result.values[name] = value
	}
	return result
}

// Boolean returns one configured boolean value.
func (s OptionSet) Boolean(name string) (bool, bool) {
	value, found := s.values[name]
	return value.boolean, found && value.kind == OptionBoolean
}

// Integer returns one configured integer value.
func (s OptionSet) Integer(name string) (int64, bool) {
	value, found := s.values[name]
	return value.integer, found && value.kind == OptionInteger
}

// String returns one configured string value.
func (s OptionSet) String(name string) (string, bool) {
	value, found := s.values[name]
	return value.text, found && value.kind == OptionString
}

// Strings returns one independently owned configured string list.
func (s OptionSet) Strings(name string) ([]string, bool) {
	value, found := s.values[name]
	if !found || value.kind != OptionStrings {
		return nil, false
	}
	return slices.Clone(value.strings_), true
}

// CanonicalBytes returns one deterministic cache identity for this option set.
func (s OptionSet) CanonicalBytes() []byte {
	encoded := []byte("glippy-rule-options-v1")
	names := make([]string, 0, len(s.values))
	for name := range s.values {
		names = append(names, name)
	}
	sort.Strings(names)
	encoded = binary.AppendUvarint(encoded, uint64(len(names)))
	for _, name := range names {
		value := s.values[name]
		encoded = appendOptionString(encoded, name)
		encoded = appendOptionString(encoded, string(value.kind))
		switch value.kind {
		case OptionBoolean:
			if value.boolean {
				encoded = append(encoded, 1)
			} else {
				encoded = append(encoded, 0)
			}
		case OptionInteger:
			encoded = binary.AppendVarint(encoded, value.integer)
		case OptionString:
			encoded = appendOptionString(encoded, value.text)
		case OptionStrings:
			encoded = binary.AppendUvarint(encoded, uint64(len(value.strings_)))
			for _, item := range value.strings_ {
				encoded = appendOptionString(encoded, item)
			}
		}
	}
	return encoded
}

func appendOptionString(encoded []byte, value string) []byte {
	encoded = binary.AppendUvarint(encoded, uint64(len(value)))
	return append(encoded, value...)
}

func cloneOptionValue(value OptionValue) OptionValue {
	value.strings_ = slices.Clone(value.strings_)
	return value
}

func cloneOptionMetadata(options []OptionMetadata) []OptionMetadata {
	result := make([]OptionMetadata, len(options))
	for index, option := range options {
		result[index] = option
		result[index].Choices = slices.Clone(option.Choices)
		if option.Default != nil {
			value := cloneOptionValue(*option.Default)
			result[index].Default = &value
		}
		if option.Minimum != nil {
			minimum := *option.Minimum
			result[index].Minimum = &minimum
		}
		if option.Maximum != nil {
			maximum := *option.Maximum
			result[index].Maximum = &maximum
		}
	}
	return result
}

type encodedOptionValue struct {
	Kind OptionKind `json:"kind"`
	Boolean bool `json:"boolean,omitempty"`
	Integer int64 `json:"integer,omitempty"`
	Text string `json:"text,omitempty"`
	Strings []string `json:"strings,omitempty"`
}

// MarshalJSON encodes the option set with each value's kind, so a separate
// process can rebuild exactly the same set.
func (s OptionSet) MarshalJSON() ([]byte, error) {
	encoded := make(map[string]encodedOptionValue, len(s.values))
	for name, value := range s.values {
		encoded[name] = encodedOptionValue{
			Kind: value.kind,
			Boolean: value.boolean,
			Integer: value.integer,
			Text: value.text,
			Strings: value.strings_,
		}
	}
	return json.Marshal(encoded)
}

// UnmarshalJSON decodes an option set that MarshalJSON encoded.
func (s *OptionSet) UnmarshalJSON(input []byte) error {
	var encoded map[string]encodedOptionValue
	if err := json.Unmarshal(input, &encoded); err != nil {
		return fmt.Errorf("decode rule options: %w", err)
	}
	values := make(map[string]OptionValue, len(encoded))
	for name, value := range encoded {
		switch value.Kind {
		case OptionBoolean, OptionInteger, OptionString, OptionStrings:
		default:
			return fmt.Errorf(
				"decode rule option %q: unknown kind %q",
				name,
				value.Kind,
			)
		}
		values[name] = OptionValue{
			kind: value.Kind,
			boolean: value.Boolean,
			integer: value.Integer,
			text: value.Text,
			strings_: value.Strings,
		}
	}
	*s = NewOptionSet(values)
	return nil
}
