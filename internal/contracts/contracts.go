// Package contracts owns strict, versioned project semantic contracts.
package contracts

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"go/token"
	"go/types"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
	"golang.org/x/mod/module"

	"github.com/faustbrian/glippy/internal/tomlkeys"
)

const (
	// Version is the only accepted semantic-contract schema version.
	Version = 1
	// MaxFiles bounds one project contract snapshot.
	MaxFiles = 32
	// MaxFunctions bounds declarations across one project contract snapshot.
	MaxFunctions = 4096
	// MaxIndices bounds one indexed effect list.
	MaxIndices = 64
	// MaxFileBytes bounds one contract file before decoding.
	MaxFileBytes = 1 << 20
	// MaxTotalBytes bounds all contract files before decoding.
	MaxTotalBytes = 4 << 20
	// MaxWireTypes bounds wire-type declarations across one snapshot.
	MaxWireTypes = 4096
	// MaxFields bounds field declarations across one snapshot.
	MaxFields = 4096
	// MaxWireFields bounds the encoded fields of one wire type.
	MaxWireFields = 1024
)

// WireKeys lists the struct tag keys a wire contract records, in order.
var WireKeys = []string{"json", "xml", "yaml", "toml", "db", "bson", "msgpack"}

// NilState is one explicitly configured nilness state.
type NilState uint8

const (
	NilStateUnknown NilState = iota
	NilStateNil
	NilStateNonNil
)

// File is one exact contract-file version.
type File struct {
	Path string
	Bytes []byte
}

// Source identifies one declaration in a contract file.
type Source struct {
	Path string
	// Function is the one-based index of the declaration in its file: of
	// the [[functions]] tables, or of the [[wire-types]] tables when
	// WireType is set.
	Function int
	WireType bool
	// Field marks the index as one of the [[fields]] tables.
	Field bool
	Line int
	Column int
}

// SentinelRelation states that result Result is non-nil whenever error
// result Error is the package variable Sentinel, as a function that
// returns its current state beside a rejection error does (DEVELOP-7123).
type SentinelRelation struct {
	Result int
	Error int
	// Sentinel names the error variable as package/path.Name.
	Sentinel string
}

// NilErrorRelation describes a result state conditional on an error result.
type NilErrorRelation struct {
	Value int
	Error int
	WhenErrorNil NilState
	WhenErrorNonNil NilState
}

// ResultState is a configured nilability state for one result.
type ResultState uint8

const (
	// ResultNonNil states that the result is never nil.
	ResultNonNil ResultState = iota + 1
	// ResultMayNil states that the result may be nil on any return.
	ResultMayNil
	// ResultUnknown states that nothing is known about the result.
	ResultUnknown
	// ResultFromParams states that the result is nil only when one of the
	// listed parameters is nil.
	ResultFromParams
	// ResultFromAllParams states that the result is nil only when every
	// listed parameter is nil; a variadic parameter counts each element.
	ResultFromAllParams
)

// NilResult states the nilability of one nil-capable result.
type NilResult struct {
	Result int
	State ResultState
	// Params lists the parameters a ResultFromParams result follows, sorted.
	Params []int
}

// Condition is the state of an argument that a call establishes.
type Condition uint8

const (
	ConditionNil Condition = iota + 1
	ConditionNonNil
	ConditionTrue
	ConditionFalse
	// ConditionPointeeNonNil means the value the parameter points to is not
	// nil, as for an out-parameter the call fills.
	ConditionPointeeNonNil
	// ConditionEqual means the argument equals the Other argument, as
	// testify's ObjectsAreEqual compares them; ConditionNotEqual means it
	// does not.
	ConditionEqual
	ConditionNotEqual
	// ConditionGreater means the argument is greater than the Other
	// argument, and ConditionAtLeast that it is at least it.
	ConditionGreater
	ConditionAtLeast
	// ConditionLength means the argument's length is the Other argument.
	ConditionLength
	// ConditionNonEmpty means the argument is not empty as testify's
	// ObjectsAreEqual-based isEmpty sees it: not nil, and not false.
	ConditionNonEmpty
	// ConditionPasses means the argument is a gotest.tools comparison that
	// passes: true when it holds a bool, nil when it holds an error.
	ConditionPasses
)

// Compared reports whether the condition relates the argument to the Other
// argument.
func (c Condition) Compared() bool {
	switch c {
	case ConditionEqual, ConditionNotEqual, ConditionGreater, ConditionAtLeast, ConditionLength:
		return true
	}
	return false
}

// ParamCondition states that one parameter holds one condition. When
// WhenNonNil is set, the condition holds unless that parameter is known to
// be nil at the call (N37), as for errors.Is, which is true for a nil error
// and a nil target.
type ParamCondition struct {
	Param int
	State Condition
	WhenNonNil *int
	// Other is the parameter a compared condition relates the argument to,
	// or the one When names the value of.
	Other *int
	// When, with Other, makes the condition hold only when the argument for
	// Other is the package-level variable or function the symbol names, as
	// for goconvey's So(actual, ShouldBeNil).
	When string
}

// ReturnAlias states that one result aliases one argument.
type ReturnAlias struct {
	Result int
	Argument int
}

// Function describes configured semantics for one exact function or method.
type Function struct {
	Symbol string
	NoReturn bool
	MustUse []int
	Closes []int
	TakesOwnership []int
	CompletesTransaction []int
	InvokesCancellation []int
	Blocking bool
	NilError []NilErrorRelation
	// NonNilBeside lists results that are non-nil beside a named sentinel
	// error.
	NonNilBeside []SentinelRelation
	ReturnsAlias []ReturnAlias
	// NilResults states result nilability, ordered by result index.
	NilResults []NilResult
	// RequiresNonNil lists parameters the call demands non-nil.
	RequiresNonNil []int
	// ReceiverRequiresNonNil demands a non-nil receiver.
	ReceiverRequiresNonNil bool
	// MayLeaveNil lists parameters whose pointee the call may leave nil
	// even when it succeeds, as json.Unmarshal does for a JSON null.
	MayLeaveNil []int
	// ReturnsOnlyIf lists conditions that hold whenever the call returns.
	ReturnsOnlyIf []ParamCondition
	// TrueOnlyIf lists conditions that hold whenever the bool result is true.
	TrueOnlyIf []ParamCondition
	// NilErrorOnlyIf lists conditions that hold whenever the call's final
	// error result is nil.
	NilErrorOnlyIf []ParamCondition
	// AssumesOnlyIf lists conditions assumed after a call whose result is
	// discarded, although the call continues when they fail.
	AssumesOnlyIf []ParamCondition
	// WritesNothing states that the call writes no memory its caller can
	// reach, as for an assertion that only reads its arguments.
	WritesNothing bool
	// Returns states that the call returns normally, overriding a library
	// model's noreturn, as for zap's Fatal with a hook that returns.
	Returns bool
	Source Source
}

// HasNilability reports whether the declaration states any nilability
// effect: nil-error, nil-results, a demand, a condition, noreturn,
// returns or writes-nothing.
func (f Function) HasNilability() bool {
	return f.NoReturn ||
		f.Returns ||
		len(f.NilError) != 0 ||
		len(f.NonNilBeside) != 0 ||
		len(f.NilResults) != 0 ||
		len(f.RequiresNonNil) != 0 ||
		f.ReceiverRequiresNonNil ||
		len(f.MayLeaveNil) != 0 ||
		len(f.ReturnsOnlyIf) != 0 ||
		len(f.TrueOnlyIf) != 0 ||
		len(f.NilErrorOnlyIf) != 0 ||
		len(f.AssumesOnlyIf) != 0 ||
		f.WritesNothing
}

// WireField is the encoded shape of one struct field under one tag key.
type WireField struct {
	// Field is the Go field name.
	Field string
	// Key is the struct tag key, such as json or db.
	Key string
	// Name is the encoded name: the tag's name, or the field name when the
	// tag gives none.
	Name string
	// Options are the tag's options after the name, sorted.
	Options []string
	// Type is the field's type as types.TypeString writes it with package
	// paths.
	Type string
}

// WireType is the recorded encoded shape of one struct type.
type WireType struct {
	Symbol string
	Fields []WireField
	Source Source
}

// FieldState is the nilability a contract declares for a struct field.
type FieldState uint8

const (
	// FieldNilable declares that the field may hold nil, so a read of it
	// may be nil.
	FieldNilable FieldState = iota + 1
	// FieldNonNil declares that the field never holds nil, so storing a
	// value that may be nil into it is reported.
	FieldNonNil
)

// Field is one struct field's declared nilability (DEVELOP-7093).
type Field struct {
	// Symbol names the field as package.Type.field.
	Symbol string
	State FieldState
	Source Source
}

// Set is one immutable, canonical collection of project contracts.
type Set struct {
	functions []Function
	wireTypes []WireType
	fields []Field
	canonical []byte
}

// WireTypes returns independently owned wire-type declarations in symbol
// order, with fields ordered by field name and key.
func (s Set) WireTypes() []WireType {
	result := make([]WireType, len(s.wireTypes))
	for index, wire := range s.wireTypes {
		result[index] = wire
		result[index].Fields = make([]WireField, len(wire.Fields))
		for field, value := range wire.Fields {
			value.Options = slices.Clone(value.Options)
			result[index].Fields[field] = value
		}
	}
	return result
}

// Functions returns independently owned declarations in symbol order.
func (s Set) Functions() []Function {
	return cloneFunctions(s.functions)
}

// CanonicalBytes returns a declaration-order and file-order independent identity.
func (s Set) CanonicalBytes() []byte {
	return slices.Clone(s.canonical)
}

// HasResolvedDeclarations reports whether the set declares any function or
// struct field, which resolving against loaded packages can reject.
func (s Set) HasResolvedDeclarations() bool {
	return len(s.functions) > 0 || len(s.fields) > 0
}

// Empty reports whether the snapshot contains no declarations.
func (s Set) Empty() bool {
	return len(s.functions) == 0
}

type document struct {
	Version *int `toml:"version"`
	Functions []functionDocument `toml:"functions"`
	WireTypes []wireTypeDocument `toml:"wire-types"`
	Fields []fieldDocument `toml:"fields"`
}

type fieldDocument struct {
	Symbol string `toml:"symbol"`
	State string `toml:"state"`
}

type wireTypeDocument struct {
	Symbol string `toml:"symbol"`
	Fields []wireFieldDocument `toml:"fields"`
}

type wireFieldDocument struct {
	Field string `toml:"field"`
	Key string `toml:"key"`
	Name string `toml:"name"`
	Options []string `toml:"options"`
	Type string `toml:"type"`
}

type functionDocument struct {
	Symbol string `toml:"symbol"`
	NoReturn bool `toml:"noreturn"`
	Returns bool `toml:"returns"`
	WritesNothing bool `toml:"writes-nothing"`
	MustUse []int `toml:"must-use"`
	Closes []int `toml:"closes"`
	TakesOwnership []int `toml:"takes-ownership"`
	CompletesTransaction []int `toml:"completes-transaction"`
	InvokesCancellation []int `toml:"invokes-cancellation"`
	Blocking bool `toml:"blocking"`
	NilError []NilErrorDeclaration `toml:"nil-error"`
	NonNilBeside []NonNilBesideDeclaration `toml:"non-nil-beside"`
	ReturnsAlias []returnAliasDocument `toml:"returns-alias"`
	NilResults []NilResultDeclaration `toml:"nil-results"`
	RequiresNonNil []int `toml:"requires-non-nil"`
	ReceiverRequiresNonNil bool `toml:"receiver-requires-non-nil"`
	MayLeaveNil []int `toml:"may-leave-nil"`
	ReturnsOnlyIf []ConditionDeclaration `toml:"returns-only-if"`
	TrueOnlyIf []ConditionDeclaration `toml:"true-only-if"`
	NilErrorOnlyIf []ConditionDeclaration `toml:"nil-error-only-if"`
	AssumesOnlyIf []ConditionDeclaration `toml:"assumes-only-if"`
}

// NilabilityDeclaration is the nilability subset of a function declaration,
// as written in TOML. Library models decode their entries into it, so a
// model entry and a contract entry share one spelling and one validation.
type NilabilityDeclaration struct {
	Symbol string `toml:"symbol"`
	NoReturn bool `toml:"noreturn"`
	WritesNothing bool `toml:"writes-nothing"`
	NilError []NilErrorDeclaration `toml:"nil-error"`
	NilResults []NilResultDeclaration `toml:"nil-results"`
	NonNilBeside []NonNilBesideDeclaration `toml:"non-nil-beside"`
	RequiresNonNil []int `toml:"requires-non-nil"`
	ReceiverRequiresNonNil bool `toml:"receiver-requires-non-nil"`
	MayLeaveNil []int `toml:"may-leave-nil"`
	ReturnsOnlyIf []ConditionDeclaration `toml:"returns-only-if"`
	TrueOnlyIf []ConditionDeclaration `toml:"true-only-if"`
	NilErrorOnlyIf []ConditionDeclaration `toml:"nil-error-only-if"`
	AssumesOnlyIf []ConditionDeclaration `toml:"assumes-only-if"`
}

// NilResultDeclaration is one nil-results entry as written in TOML.
type NilResultDeclaration struct {
	Result int `toml:"result"`
	State string `toml:"state"`
	Params []int `toml:"params"`
}

// ConditionDeclaration is one returns-only-if, true-only-if,
// nil-error-only-if or assumes-only-if entry as written in TOML.
type ConditionDeclaration struct {
	Param int `toml:"param"`
	State string `toml:"state"`
	WhenNonNil *int `toml:"when-non-nil"`
	Other *int `toml:"other"`
	When string `toml:"when"`
}

// NonNilBesideDeclaration is one non-nil-beside relation as written in
// TOML.
type NonNilBesideDeclaration struct {
	Result int `toml:"result"`
	Error int `toml:"error"`
	Sentinel string `toml:"sentinel"`
}

// NilErrorDeclaration is one nil-error relationship as written in TOML.
type NilErrorDeclaration struct {
	Value int `toml:"value"`
	Error int `toml:"error"`
	WhenErrorNil string `toml:"when-error-nil"`
	WhenErrorNonNil string `toml:"when-error-non-nil"`
}

type returnAliasDocument struct {
	Result int `toml:"result"`
	Argument int `toml:"argument"`
}

// Error is one contract-file diagnostic.
type Error struct {
	Path string
	Line int
	Column int
	Message string
	cause error
}

func (e *Error) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("%s:%d:%d: %s", e.Path, e.Line, e.Column, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Path, e.Message)
}

func (e *Error) Unwrap() error {
	return e.cause
}

// ParseFiles strictly decodes and canonicalizes one complete contract snapshot.
func ParseFiles(files []File) (Set, error) {
	if len(files) > MaxFiles {
		return Set{}, fmt.Errorf(
			"too many contract files: got %d, maximum is %d",
			len(files),
			MaxFiles,
		)
	}
	ordered := make([]File, len(files))
	seenPaths := make(map[string]struct{}, len(files))
	var totalBytes int
	for index, file := range files {
		if strings.TrimSpace(file.Path) == "" {
			return Set{}, fmt.Errorf("contract file %d has an empty path", index + 1)
		}
		if _, duplicate := seenPaths[file.Path]; duplicate {
			return Set{}, fmt.Errorf("duplicate contract file %q", file.Path)
		}
		seenPaths[file.Path] = struct{}{}
		if len(file.Bytes) > MaxFileBytes {
			return Set{}, fmt.Errorf(
				"contract file %q exceeds %d-byte limit",
				file.Path,
				MaxFileBytes,
			)
		}
		totalBytes += len(file.Bytes)
		if totalBytes > MaxTotalBytes {
			return Set{}, fmt.Errorf(
				"contract files exceed %d-byte total limit",
				MaxTotalBytes,
			)
		}
		ordered[index] = File{Path: file.Path, Bytes: slices.Clone(file.Bytes)}
	}
	sort.Slice(
		ordered,
		func(left, right int) bool {
			return ordered[left].Path < ordered[right].Path
		},
	)

	functions := make([]Function, 0)
	wireTypes := make([]WireType, 0)
	seenSymbols := make(map[string]Source)
	seenWireTypes := make(map[string]Source)
	fields := make([]Field, 0)
	seenFields := make(map[string]Source)
	for _, file := range ordered {
		var decoded document
		if err := toml.
			NewDecoder(bytes.NewReader(file.Bytes)).
			DisallowUnknownFields().
			Decode(&decoded);
			err != nil {
			return Set{}, decodeError(file.Path, err)
		}
		if err := exactKeys(file.Path, file.Bytes); err != nil {
			return Set{}, err
		}
		if decoded.Version == nil {
			return Set{}, contractError(file.Path, "version is required")
		}
		if *decoded.Version != Version {
			return Set{}, contractError(
				file.Path,
				"unsupported contract version %d",
				*decoded.Version,
			)
		}
		if len(functions) + len(decoded.Functions) > MaxFunctions {
			return Set{}, contractError(
				file.Path,
				"contract snapshot exceeds %d-function limit",
				MaxFunctions,
			)
		}
		locations := functionLocations(file.Bytes)
		for index, raw := range decoded.Functions {
			source := Source{Path: file.Path, Function: index + 1}
			if index < len(locations) {
				source.Line = locations[index].Line
				source.Column = locations[index].Column
			}
			function, err := normalizeFunction(raw, source)
			if err != nil {
				return Set{}, err
			}
			if previous, duplicate := seenSymbols[function.Symbol]; duplicate {
				return Set{}, sourceError(
					source,
					"duplicate function contract %q; first declared in %s function %d",
					function.Symbol,
					previous.Path,
					previous.Function,
				)
			}
			seenSymbols[function.Symbol] = source
			functions = append(functions, function)
		}
		if len(wireTypes) + len(decoded.WireTypes) > MaxWireTypes {
			return Set{}, contractError(
				file.Path,
				"contract snapshot exceeds %d-wire-type limit",
				MaxWireTypes,
			)
		}
		for index, raw := range decoded.WireTypes {
			source := Source{Path: file.Path, Function: index + 1, WireType: true}
			wire, err := normalizeWireType(raw, source)
			if err != nil {
				return Set{}, err
			}
			if previous, duplicate := seenWireTypes[wire.Symbol]; duplicate {
				return Set{}, sourceError(
					source,
					"duplicate wire type contract %q; first declared in %s wire type %d",
					wire.Symbol,
					previous.Path,
					previous.Function,
				)
			}
			seenWireTypes[wire.Symbol] = source
			wireTypes = append(wireTypes, wire)
		}
		if len(fields) + len(decoded.Fields) > MaxFields {
			return Set{}, contractError(
				file.Path,
				"contract snapshot exceeds %d-field limit",
				MaxFields,
			)
		}
		for index, raw := range decoded.Fields {
			source := Source{Path: file.Path, Function: index + 1, Field: true}
			field, err := normalizeField(raw, source)
			if err != nil {
				return Set{}, err
			}
			if previous, duplicate := seenFields[field.Symbol]; duplicate {
				return Set{}, sourceError(
					source,
					"duplicate field contract %q; first declared in %s field %d",
					field.Symbol,
					previous.Path,
					previous.Function,
				)
			}
			seenFields[field.Symbol] = source
			fields = append(fields, field)
		}
	}
	sort.Slice(
		fields,
		func(left, right int) bool {
			return fields[left].Symbol < fields[right].Symbol
		},
	)
	sort.Slice(
		wireTypes,
		func(left, right int) bool {
			return wireTypes[left].Symbol < wireTypes[right].Symbol
		},
	)
	sort.Slice(
		functions,
		func(left, right int) bool {
			return functions[left].Symbol < functions[right].Symbol
		},
	)
	return Set{
		functions: functions,
		wireTypes: wireTypes,
		fields: fields,
		canonical: appendFields(
			appendWireTypes(
				appendNonNilBeside(
					appendNilability(canonicalFunctions(functions), functions),
					functions,
				),
				wireTypes,
			),
			fields,
		),
	}, nil
}

// normalizeField validates one field declaration.
func normalizeField(raw fieldDocument, source Source) (Field, error) {
	if !validSymbol(raw.Symbol) {
		return Field{}, sourceError(source, "invalid field symbol %q", raw.Symbol)
	}
	field := Field{Symbol: raw.Symbol, Source: source}
	switch raw.State {
	case "nilable":
		field.State = FieldNilable
	case "non-nil":
		field.State = FieldNonNil
	default:
		return Field{}, sourceError(
			source,
			"field state %q is not nilable or non-nil",
			raw.State,
		)
	}
	return field, nil
}

// appendFields extends the canonical identity with field declarations. A
// snapshot without them keeps the identity it had before they existed.
func appendFields(encoded []byte, fields []Field) []byte {
	if len(fields) == 0 {
		return encoded
	}
	encoded = append(encoded, "fields-v1"...)
	encoded = binary.AppendUvarint(encoded, uint64(len(fields)))
	for _, field := range fields {
		encoded = appendString(encoded, field.Symbol)
		encoded = append(encoded, byte(field.State))
	}
	return encoded
}

// normalizeWireType validates one wire-type declaration and orders its
// fields by field name and key and its options by name.
func normalizeWireType(raw wireTypeDocument, source Source) (WireType, error) {
	if !validSymbol(raw.Symbol) {
		return WireType{}, sourceError(source, "invalid wire type symbol %q", raw.Symbol)
	}
	if len(raw.Fields) > MaxWireFields {
		return WireType{}, sourceError(
			source,
			"wire type %q exceeds %d-field limit",
			raw.Symbol,
			MaxWireFields,
		)
	}
	fields := make([]WireField, 0, len(raw.Fields))
	seen := make(map[[2]string]struct{}, len(raw.Fields))
	for _, field := range raw.Fields {
		if !validWireFieldPath(field.Field) {
			return WireType{}, sourceError(
				source,
				"wire type %q has invalid field name %q",
				raw.Symbol,
				field.Field,
			)
		}
		if !slices.Contains(WireKeys, field.Key) {
			return WireType{}, sourceError(
				source,
				"wire type %q field %s has unsupported key %q",
				raw.Symbol,
				field.Field,
				field.Key,
			)
		}
		if field.Name == "" || field.Type == "" {
			return WireType{}, sourceError(
				source,
				"wire type %q field %s needs a name and a type",
				raw.Symbol,
				field.Field,
			)
		}
		identity := [2]string{field.Field, field.Key}
		if _, duplicate := seen[identity]; duplicate {
			return WireType{}, sourceError(
				source,
				"wire type %q declares field %s under %s twice",
				raw.Symbol,
				field.Field,
				field.Key,
			)
		}
		seen[identity] = struct{}{}
		options := slices.Clone(field.Options)
		slices.Sort(options)
		if len(slices.Compact(slices.Clone(options))) != len(options) {
			return WireType{}, sourceError(
				source,
				"wire type %q field %s repeats an option",
				raw.Symbol,
				field.Field,
			)
		}
		fields = append(
			fields,
			WireField{
				Field: field.Field,
				Key: field.Key,
				Name: field.Name,
				Options: options,
				Type: field.Type,
			},
		)
	}
	sort.Slice(
		fields,
		func(left, right int) bool {
			if fields[left].Field != fields[right].Field {
				return fields[left].Field < fields[right].Field
			}
			return slices.Index(WireKeys, fields[left].Key) <
				slices.Index(WireKeys, fields[right].Key)
		},
	)
	return WireType{Symbol: raw.Symbol, Fields: fields, Source: source}, nil
}

// validWireFieldPath reports whether a field is a Go field name or the path
// of a promoted field, such as Base.ID, whose last element is exported.
func validWireFieldPath(path string) bool {
	elements := strings.Split(path, ".")
	for _, element := range elements {
		if !token.IsIdentifier(element) {
			return false
		}
	}
	return token.IsExported(elements[len(elements) - 1])
}

// appendWireTypes extends the canonical identity with wire types. A
// snapshot without wire types keeps the identity it had before they
// existed.
func appendWireTypes(encoded []byte, wireTypes []WireType) []byte {
	if len(wireTypes) == 0 {
		return encoded
	}
	encoded = append(encoded, "wire-types-v1"...)
	encoded = binary.AppendUvarint(encoded, uint64(len(wireTypes)))
	for _, wire := range wireTypes {
		encoded = appendString(encoded, wire.Symbol)
		encoded = binary.AppendUvarint(encoded, uint64(len(wire.Fields)))
		for _, field := range wire.Fields {
			encoded = appendString(encoded, field.Field)
			encoded = appendString(encoded, field.Key)
			encoded = appendString(encoded, field.Name)
			encoded = binary.AppendUvarint(encoded, uint64(len(field.Options)))
			for _, option := range field.Options {
				encoded = appendString(encoded, option)
			}
			encoded = appendString(encoded, field.Type)
		}
	}
	return encoded
}

func normalizeFunction(raw functionDocument, source Source) (Function, error) {
	if !validSymbol(raw.Symbol) {
		return Function{}, sourceError(source, "invalid function symbol %q", raw.Symbol)
	}
	if raw.NoReturn && raw.Returns {
		return Function{}, sourceError(
			source,
			"function %q cannot declare both noreturn and returns",
			raw.Symbol,
		)
	}
	function := Function{
		Symbol: raw.Symbol,
		NoReturn: raw.NoReturn,
		Returns: raw.Returns,
		Blocking: raw.Blocking,
		Source: source,
	}
	var err error
	for _, indexed := range
		[]struct {
			name string
			input []int
		}{
			{name: "must-use", input: raw.MustUse},
			{name: "closes", input: raw.Closes},
			{name: "takes-ownership", input: raw.TakesOwnership},
			{name: "completes-transaction", input: raw.CompletesTransaction},
			{name: "invokes-cancellation", input: raw.InvokesCancellation},
		} {
		name := indexed.name
		input := indexed.input
		normalized, normalizeErr := normalizeIndices(name, input, source)
		if normalizeErr != nil {
			return Function{}, normalizeErr
		}
		switch name {
		case "must-use":
			function.MustUse = normalized
		case "closes":
			function.Closes = normalized
		case "takes-ownership":
			function.TakesOwnership = normalized
		case "completes-transaction":
			function.CompletesTransaction = normalized
		case "invokes-cancellation":
			function.InvokesCancellation = normalized
		}
	}
	function.NilError, err = normalizeNilError(raw.NilError, source)
	if err != nil {
		return Function{}, err
	}
	function.ReturnsAlias, err = normalizeAliases(raw.ReturnsAlias, source)
	if err != nil {
		return Function{}, err
	}
	if err := normalizeNilability(
		&function,
		NilabilityDeclaration{
			NilResults: raw.NilResults,
			NonNilBeside: raw.NonNilBeside,
			RequiresNonNil: raw.RequiresNonNil,
			ReceiverRequiresNonNil: raw.ReceiverRequiresNonNil,
			MayLeaveNil: raw.MayLeaveNil,
			ReturnsOnlyIf: raw.ReturnsOnlyIf,
			TrueOnlyIf: raw.TrueOnlyIf,
			NilErrorOnlyIf: raw.NilErrorOnlyIf,
			AssumesOnlyIf: raw.AssumesOnlyIf,
			WritesNothing: raw.WritesNothing,
		},
		source,
	);
		err != nil {
		return Function{}, err
	}
	if !function.HasNilability() &&
		!function.Blocking &&
		len(function.MustUse) == 0 &&
		len(function.Closes) == 0 &&
		len(function.TakesOwnership) == 0 &&
		len(function.CompletesTransaction) == 0 &&
		len(function.InvokesCancellation) == 0 &&
		len(function.ReturnsAlias) == 0 {
		return Function{}, sourceError(
			source,
			"function contract %q does not declare an effect",
			function.Symbol,
		)
	}
	return function, nil
}

func normalizeIndices(name string, input []int, source Source) ([]int, error) {
	if len(input) > MaxIndices {
		return nil, sourceError(
			source,
			"%s contains more than %d indices",
			name,
			MaxIndices,
		)
	}
	result := slices.Clone(input)
	sort.Ints(result)
	for index, value := range result {
		if value < 0 {
			return nil, sourceError(
				source,
				"%s contains negative index %d",
				name,
				value,
			)
		}
		if index > 0 && result[index - 1] == value {
			return nil, sourceError(
				source,
				"%s contains duplicate index %d",
				name,
				value,
			)
		}
	}
	return result, nil
}

func normalizeNilError(input []NilErrorDeclaration, source Source) ([]NilErrorRelation, error) {
	if len(input) > MaxIndices {
		return nil, sourceError(
			source,
			"nil-error contains more than %d relationships",
			MaxIndices,
		)
	}
	result := make([]NilErrorRelation, len(input))
	for index, raw := range input {
		if raw.Value < 0 || raw.Error < 0 {
			return nil, sourceError(
				source,
				"nil-error relationship %d contains a negative result index",
				index + 1,
			)
		}
		if raw.Value == raw.Error {
			return nil, sourceError(
				source,
				"nil-error relationship %d must use distinct value and error results",
				index + 1,
			)
		}
		whenNil, err := parseNilState(raw.WhenErrorNil)
		if err != nil {
			return nil, sourceError(
				source,
				"nil-error relationship %d when-error-nil %s",
				index + 1,
				err,
			)
		}
		whenNonNil, err := parseNilState(raw.WhenErrorNonNil)
		if err != nil {
			return nil, sourceError(
				source,
				"nil-error relationship %d when-error-non-nil %s",
				index + 1,
				err,
			)
		}
		if whenNil == NilStateUnknown && whenNonNil == NilStateUnknown {
			return nil, sourceError(
				source,
				"nil-error relationship %d must declare at least one state",
				index + 1,
			)
		}
		result[index] = NilErrorRelation{
			Value: raw.Value,
			Error: raw.Error,
			WhenErrorNil: whenNil,
			WhenErrorNonNil: whenNonNil,
		}
	}
	sort.Slice(
		result,
		func(left, right int) bool {
			if result[left].Value != result[right].Value {
				return result[left].Value < result[right].Value
			}
			return result[left].Error < result[right].Error
		},
	)
	for index := 1; index < len(result); index++ {
		if result[index - 1].Value == result[index].Value &&
			result[index - 1].Error == result[index].Error {
			return nil, sourceError(
				source,
				"function contract repeats nil-error relationship for results %d and %d",
				result[index].Value,
				result[index].Error,
			)
		}
	}
	return result, nil
}

func normalizeAliases(input []returnAliasDocument, source Source) ([]ReturnAlias, error) {
	if len(input) > MaxIndices {
		return nil, sourceError(
			source,
			"returns-alias contains more than %d relationships",
			MaxIndices,
		)
	}
	result := make([]ReturnAlias, len(input))
	for index, raw := range input {
		if raw.Result < 0 || raw.Argument < 0 {
			return nil, sourceError(
				source,
				"returns-alias relationship %d contains a negative index",
				index + 1,
			)
		}
		result[index] = ReturnAlias{Result: raw.Result, Argument: raw.Argument}
	}
	sort.Slice(
		result,
		func(left, right int) bool {
			if result[left].Result != result[right].Result {
				return result[left].Result < result[right].Result
			}
			return result[left].Argument < result[right].Argument
		},
	)
	for index := 1; index < len(result); index++ {
		if result[index - 1] == result[index] {
			return nil, sourceError(
				source,
				"function contract repeats returns-alias relationship for result %d and argument %d",
				result[index].Result,
				result[index].Argument,
			)
		}
	}
	return result, nil
}

func parseNilState(value string) (NilState, error) {
	switch value {
	case "":
		return NilStateUnknown, nil
	case "nil":
		return NilStateNil, nil
	case "non-nil":
		return NilStateNonNil, nil
	default:
		return NilStateUnknown, fmt.Errorf("must be nil or non-nil")
	}
}

func validSymbol(symbol string) bool {
	if symbol == "" || symbol != strings.TrimSpace(symbol) || strings.Contains(symbol, "..") {
		return false
	}
	separator := strings.LastIndexByte(symbol, '.')
	if separator <= 0 ||
		separator == len(symbol) - 1 ||
		!token.IsIdentifier(symbol[separator + 1:]) {
		return false
	}
	prefix := symbol[:separator]
	if strings.HasPrefix(prefix, "/") || strings.HasSuffix(prefix, "/") {
		return false
	}
	return module.CheckImportPath(prefix) == nil
}

func canonicalFunctions(functions []Function) []byte {
	encoded := []byte("glippy-project-contracts-v1")
	encoded = binary.AppendUvarint(encoded, uint64(len(functions)))
	for _, function := range functions {
		encoded = appendString(encoded, function.Symbol)
		encoded = appendBool(encoded, function.NoReturn)
		encoded = appendIndices(encoded, function.MustUse)
		encoded = appendIndices(encoded, function.Closes)
		encoded = appendIndices(encoded, function.TakesOwnership)
		encoded = appendIndices(encoded, function.CompletesTransaction)
		encoded = appendIndices(encoded, function.InvokesCancellation)
		encoded = appendBool(encoded, function.Blocking)
		encoded = binary.AppendUvarint(encoded, uint64(len(function.NilError)))
		for _, relation := range function.NilError {
			encoded = binary.AppendUvarint(encoded, uint64(relation.Value))
			encoded = binary.AppendUvarint(encoded, uint64(relation.Error))
			encoded = append(
				encoded,
				byte(relation.WhenErrorNil),
				byte(relation.WhenErrorNonNil),
			)
		}
		encoded = binary.AppendUvarint(encoded, uint64(len(function.ReturnsAlias)))
		for _, relation := range function.ReturnsAlias {
			encoded = binary.AppendUvarint(encoded, uint64(relation.Result))
			encoded = binary.AppendUvarint(encoded, uint64(relation.Argument))
		}
	}
	return encoded
}

func appendString(encoded []byte, value string) []byte {
	encoded = binary.AppendUvarint(encoded, uint64(len(value)))
	return append(encoded, value...)
}

func appendBool(encoded []byte, value bool) []byte {
	if value {
		return append(encoded, 1)
	}
	return append(encoded, 0)
}

func appendIndices(encoded []byte, values []int) []byte {
	encoded = binary.AppendUvarint(encoded, uint64(len(values)))
	for _, value := range values {
		encoded = binary.AppendUvarint(encoded, uint64(value))
	}
	return encoded
}

func cloneFunctions(input []Function) []Function {
	result := make([]Function, len(input))
	for index, function := range input {
		result[index] = function
		result[index].MustUse = slices.Clone(function.MustUse)
		result[index].Closes = slices.Clone(function.Closes)
		result[index].TakesOwnership = slices.Clone(function.TakesOwnership)
		result[index].CompletesTransaction = slices.Clone(function.CompletesTransaction)
		result[index].InvokesCancellation = slices.Clone(function.InvokesCancellation)
		result[index].NilError = slices.Clone(function.NilError)
		result[index].NonNilBeside = slices.Clone(function.NonNilBeside)
		result[index].ReturnsAlias = slices.Clone(function.ReturnsAlias)
		cloneNilability(&result[index])
	}
	return result
}

func sourceError(source Source, format string, arguments ...any) error {
	kind := "function"
	switch {
	case source.WireType:
		kind = "wire type"
	case source.Field:
		kind = "field"
	}
	return &Error{
		Path: source.Path,
		Line: source.Line,
		Column: source.Column,
		Message: fmt.Sprintf(
			"%s %d: %s",
			kind,
			source.Function,
			fmt.Sprintf(format, arguments...),
		),
	}
}

func contractError(path, format string, arguments ...any) error {
	return &Error{Path: path, Message: fmt.Sprintf(format, arguments...)}
}

// exactKeys rejects a key whose spelling differs from the contract schema
// only in letter case, which the decoder otherwise accepts.
func exactKeys(path string, input []byte) error {
	err := tomlkeys.Check(input, reflect.TypeFor[document]())
	var keyErr *tomlkeys.KeyError
	if errors.As(err, &keyErr) {
		return &Error{
			Path: path,
			Line: keyErr.Line,
			Column: keyErr.Column,
			Message: fmt.Sprintf("unknown field %q", strings.Join(keyErr.Key, ".")),
		}
	}
	var syntaxErr *tomlkeys.SyntaxError
	if errors.As(err, &syntaxErr) {
		return &Error{
			Path: path,
			Line: syntaxErr.Line,
			Column: syntaxErr.Column,
			Message: syntaxErr.Error(),
			cause: syntaxErr.Err,
		}
	}
	return err
}

func decodeError(path string, cause error) error {
	result := &Error{Path: path, Message: cause.Error(), cause: cause}
	var decoded *toml.DecodeError
	if errors.As(cause, &decoded) {
		result.Line, result.Column = decoded.Position()
		result.Message = strings.TrimPrefix(decoded.Error(), "toml: ")
	}
	return result
}

// FunctionLocations returns, in order, where each [[functions]] entry of a
// TOML document starts, as functionLocations does for contract files.
func FunctionLocations(input []byte) []Source {
	return functionLocations(input)
}

// functionLocations returns, in order, where each function contract
// starts: each [[functions]] array table header, taken from the TOML parser
// so that spaced and quoted forms such as [[ functions ]] and
// [["functions"]] count too, and each inline table of a top-level
// functions = [...] array. Lines are counted once, from the previous
// location onwards. An input the parser rejects yields the locations before
// the error, which the decoder reports.
func functionLocations(input []byte) []Source {
	var parser unstable.Parser
	parser.Reset(input)
	result := make([]Source, 0)
	line, scanned := 1, 0
	locate := func(offset int) Source {
		line += bytes.Count(input[scanned:offset], []byte{'\n'})
		scanned = offset
		lineStart := bytes.LastIndexByte(input[:offset], '\n') + 1
		return Source{Line: line, Column: offset - lineStart + 1}
	}
	tableDepth := 0
	for parser.NextExpression() {
		expression := parser.Expression()
		switch expression.Kind {
		case unstable.ArrayTable, unstable.Table:
			tableDepth++
			keys := expression.Key()
			if expression.Kind != unstable.ArrayTable ||
				!keys.Next() ||
				string(keys.Node().Data) != "functions" {
				continue
			}
			key := keys.Node()
			if keys.Next() {
				continue
			}
			offset := int(key.Raw.Offset)
			header := bytes.LastIndex(input[:offset], []byte("[["))
			result = append(result, locate(header))
		case unstable.KeyValue:
			if tableDepth != 0 {
				continue
			}
			keys := expression.Key()
			if !keys.Next() || string(keys.Node().Data) != "functions" || keys.Next() {
				continue
			}
			value := expression.Value()
			if value.Kind != unstable.Array {
				continue
			}
			elements := value.Children()
			for elements.Next() {
				element := elements.Node()
				if element.Kind != unstable.InlineTable {
					continue
				}
				offset := int(element.Raw.Offset)
				result = append(result, locate(offset))
			}
		}
	}
	return result
}

// Resolved is an immutable, stateless lookup keyed by stable
// package-qualified identity.
type Resolved struct {
	functions map[string]Function
	objects map[string]*types.Func
	// fields holds field declarations by their symbol, package.Type.field,
	// so a field from any type-check of its package finds its declaration
	// through the named types that own it, a test copy's added ones
	// included.
	fields map[string]FieldState
	// fieldPaths holds the package paths with a field declaration, so a
	// lookup elsewhere returns at once.
	fieldPaths map[string]bool
}

// Field returns the declared nilability of one struct field. Resolved
// keeps no state; owners holds the run's index of which named types own
// each field, so a caller that asks about many fields of one package walks
// that package's scope once (DEVELOP-7389).
func (r Resolved) Field(owners *FieldOwners, field *types.Var) (FieldState, bool) {
	if owners == nil {
		panic("contracts: field lookup without a field owner index")
	}
	if field == nil || len(r.fields) == 0 {
		return 0, false
	}
	if field.Pkg() == nil || !r.fieldPaths[field.Pkg().Path()] {
		return 0, false
	}
	// A field of an instantiated generic, such as G[int]'s, is owned by the
	// types defined from that instance, such as type A G[int]; a
	// declaration on the generic type G covers every instance through the
	// field's origin.
	candidates := []*types.Var{field}
	if origin := field.Origin(); origin != field {
		candidates = append(candidates, origin)
	}
	for _, candidate := range candidates {
		for _, owner := range owners.owners(candidate) {
			if state, declared := r.fields[candidate.Pkg().Path() +
				"." +
				owner +
				"." +
				candidate.Name()];
				declared {
				return state, true
			}
		}
	}
	return 0, false
}

// FieldOwners indexes, for each package it is asked about, the named
// struct types that own each of the package's fields. A caller creates one
// for a run and lets it go with the run, never storing it in facts that
// outlive the run, so it keeps no package copy alive past an editor
// reload. It is safe for concurrent use.
type FieldOwners struct {
	mutex sync.Mutex
	packages map[*types.Package]map[*types.Var][]string
	// walks counts the package scopes walked, for tests.
	walks int
}

// Walks reports how many package scopes the index has walked.
func (o *FieldOwners) Walks() int {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	return o.walks
}

// NewFieldOwners returns an empty index.
func NewFieldOwners() *FieldOwners {
	return &FieldOwners{packages: make(map[*types.Package]map[*types.Var][]string)}
}

// owners lists, in name order, the named struct types of field's package
// that own field. The first lookup in a package walks its scope and
// indexes every field of its named struct types.
func (o *FieldOwners) owners(field *types.Var) []string {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	index, built := o.packages[field.Pkg()]
	if !built {
		index = fieldOwnerIndex(field.Pkg())
		o.packages[field.Pkg()] = index
		o.walks++
	}
	return index[field]
}

// fieldOwnerIndex maps each field of the package's named struct types to
// the names, in name order, of the types that own it.
func fieldOwnerIndex(package_ *types.Package) map[*types.Var][]string {
	index := make(map[*types.Var][]string)
	scope := package_.Scope()
	for _, name := range scope.Names() {
		typeName, isType := scope.Lookup(name).(*types.TypeName)
		if !isType {
			continue
		}
		structure, isStruct := typeName.Type().Underlying().(*types.Struct)
		if !isStruct {
			continue
		}
		for field := range structure.Fields() {
			index[field] = append(index[field], name)
		}
	}
	return index
}

// Merge returns the declarations of r and other together, as resolved
// against two loads of overlapping package graphs. Entries are keyed by
// stable identity, so one in both is the same contract and r's is kept
// (DEVELOP-7388).
func (r Resolved) Merge(other Resolved) Resolved {
	merged := Resolved{
		functions: make(map[string]Function, len(r.functions) + len(other.functions)),
		objects: make(map[string]*types.Func, len(r.objects) + len(other.objects)),
		fields: make(map[string]FieldState, len(r.fields) + len(other.fields)),
		fieldPaths: make(map[string]bool, len(r.fieldPaths) + len(other.fieldPaths)),
	}
	for _, source := range []Resolved{other, r} {
		for identity, function := range source.functions {
			merged.functions[identity] = function
			merged.objects[identity] = source.objects[identity]
		}
		for symbol, state := range source.fields {
			merged.fields[symbol] = state
		}
		for path := range source.fieldPaths {
			merged.fieldPaths[path] = true
		}
	}
	return merged
}

// Binding associates one loaded type object with its immutable contract.
type Binding struct {
	Function *types.Func
	Contract Function
}

// Len returns the number of contracts resolved against loaded packages.
func (r Resolved) Len() int {
	return len(r.functions)
}

// Lookup returns an independently owned contract for one exact function.
func (r Resolved) Lookup(function *types.Func) (Function, bool) {
	if function == nil {
		return Function{}, false
	}
	contract, found := r.functions[functionIdentity(function)]
	if !found {
		return Function{}, false
	}
	return cloneFunctions([]Function{contract})[0], true
}

// Bindings returns resolved functions in stable identity order.
func (r Resolved) Bindings() []Binding {
	identities := make([]string, 0, len(r.functions))
	for identity := range r.functions {
		identities = append(identities, identity)
	}
	sort.Strings(identities)
	result := make([]Binding, len(identities))
	for index, identity := range identities {
		result[index] = Binding{
			Function: r.objects[identity],
			Contract: cloneFunctions([]Function{r.functions[identity]})[0],
		}
	}
	return result
}

// resolveField finds the struct field a declaration names as
// package.Type.field in every loaded copy of its package that declares the
// type. A declaration for a package that is not loaded stays deferred, and
// one whose package is loaded but whose type or field is missing from
// every copy is invalid.
func resolveField(declaration Field, packages []*types.Package) ([]*types.Var, error) {
	// Every loaded copy of the package with the longest matching path is
	// searched, so a struct type only a test copy declares resolves too,
	// and two declarations naming one field meet in whichever copy holds
	// both owning types (DEVELOP-7390).
	longest := ""
	for _, candidate := range packages {
		if candidate != nil &&
			strings.HasPrefix(declaration.Symbol, candidate.Path() + ".") &&
			len(candidate.Path()) > len(longest) {
			longest = candidate.Path()
		}
	}
	if longest == "" {
		return nil, nil
	}
	typeName, fieldName, split := strings.Cut(
		strings.TrimPrefix(declaration.Symbol, longest + "."),
		".",
	)
	var fields []*types.Var
	for _, package_ := range packages {
		if package_ == nil || package_.Path() != longest || !split {
			continue
		}
		object, isType := package_.Scope().Lookup(typeName).(*types.TypeName)
		if !isType {
			continue
		}
		structure, isStruct := object.Type().Underlying().(*types.Struct)
		if !isStruct {
			continue
		}
		for index := range structure.NumFields() {
			field := structure.Field(index)
			if field.Name() != fieldName {
				continue
			}
			// A type defined from or aliased to another package's struct
			// shares that package's fields, which only a declaration
			// naming that package's type can reach.
			if field.Pkg().Path() != longest {
				return nil, sourceError(
					declaration.Source,
					"field symbol %q names a field of package %q; declare it on that package's type",
					declaration.Symbol,
					field.Pkg().Path(),
				)
			}
			// A generic type defined from or aliased to an instance over
			// its own type parameters, as type A[T any] G[T], gets fresh
			// fields in each instance, whose origin is the generic
			// type's, so only a declaration on that type can apply.
			if field.Origin() != field &&
				genericOwner(object) &&
				mentionsTypeParameter(field.Type()) {
				return nil, instanceFieldError(declaration, field.Origin())
			}
			fields = append(fields, field)
			break
		}
	}
	if len(fields) != 0 {
		return fields, nil
	}
	return nil, sourceError(
		declaration.Source,
		"field symbol %q does not resolve in loaded package",
		declaration.Symbol,
	)
}

// Resolve binds declarations to exact functions available in a loaded type graph.
// Declarations for packages absent from the graph, or present only as an
// incomplete package that an import's export data filled in part way, remain
// deferred. A declaration whose package is present and complete but whose
// function or method is absent is invalid.
func Resolve(set Set, packages []*types.Package) (Resolved, error) {
	bySymbol := make(map[string][]*types.Func)
	// declarers maps an interface method symbol spelled through a type that
	// does not declare the method to the interface that does.
	declarers := make(map[string]string)
	packagePaths := make([]string, 0, len(packages))
	seenPackages := make(map[string]struct{})
	for _, package_ := range packages {
		if package_ == nil || package_.Path() == "" {
			continue
		}
		// Only a complete package proves a symbol it lacks is wrong. An
		// incomplete one, which an import's export data filled in part
		// way, may simply not mention the function.
		if _, seen := seenPackages[package_.Path()]; !seen && package_.Complete() {
			seenPackages[package_.Path()] = struct{}{}
			packagePaths = append(packagePaths, package_.Path())
		}
		sharedMethods := make(map[token.Pos][]interfaceMethod)
		for _, name := range package_.Scope().Names() {
			object := package_.Scope().Lookup(name)
			switch object := object.(type) {
			case *types.Func:
				symbol := package_.Path() + "." + object.Name()
				bySymbol[symbol] = append(bySymbol[symbol], object)
			case *types.TypeName:
				named, _ := object.Type().(*types.Named)
				if named == nil {
					continue
				}
				for methodIndex := 0;
					methodIndex < named.NumMethods();
					methodIndex++ {
					method := named.Method(methodIndex)
					symbol := package_.Path() +
						"." +
						object.Name() +
						"." +
						method.Name()
					bySymbol[symbol] = append(bySymbol[symbol], method)
				}
				// An interface's methods resolve under the interface that
				// declares them, as library models name testing.TB.FailNow
				// (DEVELOP-7019).
				declared, _ := named.Underlying().(*types.Interface)
				if declared == nil {
					continue
				}
				for methodIndex := 0;
					methodIndex < declared.NumMethods();
					methodIndex++ {
					method := declared.Method(methodIndex)
					symbol := package_.Path() +
						"." +
						object.Name() +
						"." +
						method.Name()
					recv := method.Signature().Recv()
					if recv == nil {
						continue
					}
					receiver, _ := types.Unalias(recv.Type()).(*types.Named)
					if receiver == nil {
						continue
					}
					// A method an embedded interface, or the interface a
					// type is defined from, as type Again TB, declares
					// keeps that interface as its receiver in source.
					if receiver.Obj() != object {
						declarers[symbol] = qualifiedTypeName(
							receiver.Obj(),
						)
						continue
					}
					sharedMethods[method.Pos()] = append(
						sharedMethods[method.Pos()],
						interfaceMethod{
							object: object,
							method: method,
							symbol: symbol,
						},
					)
				}
			}
		}
		// Export data gives a type defined from an interface its own copy
		// of each method, positioned where the interface declares it, so
		// the copy that the nearest type declared before that position
		// owns is the declared one and the others belong to defined types,
		// which a source load leaves unresolved.
		for position, shared := range sharedMethods {
			var owner *types.TypeName
			if position.IsValid() && len(shared) > 1 {
				owner = methodOwner(position, shared)
			}
			for _, entry := range shared {
				if owner != nil && entry.object != owner {
					declarers[entry.symbol] = qualifiedTypeName(owner)
					continue
				}
				bySymbol[entry.symbol] = append(
					bySymbol[entry.symbol],
					entry.method,
				)
			}
		}
	}
	sort.Strings(packagePaths)
	resolved := Resolved{
		functions: make(map[string]Function),
		objects: make(map[string]*types.Func),
	}
	resolved.fields = make(map[string]FieldState, len(set.fields))
	resolved.fieldPaths = make(map[string]bool)
	declaredStates := make(map[*types.Var]FieldState, len(set.fields))
	// instanceStates holds, by generic field, the states declared on its
	// instances' fields, which a declaration on the generic field also
	// covers.
	instanceStates := make(map[*types.Var]map[FieldState]bool)
	for _, declaration := range set.fields {
		fields, err := resolveField(declaration, packages)
		if err != nil {
			return Resolved{}, err
		}
		for _, field := range fields {
			if !nilabilityCapable(field.Type()) {
				return Resolved{}, sourceError(
					declaration.Source,
					"field %q cannot be nil",
					declaration.Symbol,
				)
			}
			// Two declarations can name one field, as through a defined
			// type whose underlying type is another's struct, in any one
			// loaded copy of the package.
			// A declaration on a generic type's field also covers the field
			// of each of its instances.
			conflict := false
			if previous, seen := declaredStates[field];
				seen && previous != declaration.State {
				conflict = true
			}
			if origin := field.Origin(); origin != field {
				previous, seen := declaredStates[origin]
				conflict = conflict || seen && previous != declaration.State
				if instanceStates[origin] == nil {
					instanceStates[origin] = make(map[FieldState]bool)
				}
				instanceStates[origin][declaration.State] = true
			}
			for state := range instanceStates[field] {
				conflict = conflict || state != declaration.State
			}
			if conflict {
				return Resolved{}, sourceError(
					declaration.Source,
					"field %q is declared both nilable and non-nil",
					declaration.Symbol,
				)
			}
			declaredStates[field] = declaration.State
			resolved.fields[declaration.Symbol] = declaration.State
			resolved.fieldPaths[field.Pkg().Path()] = true
		}
	}
	for _, contract := range set.functions {
		if declarer, found := declarers[contract.Symbol]; found {
			return Resolved{}, sourceError(
				contract.Source,
				"function symbol %q names a method that interface %q declares; name it through %q",
				contract.Symbol,
				declarer,
				declarer +
					contract.Symbol[strings.LastIndex(contract.Symbol, "."):],
			)
		}
		candidates := bySymbol[contract.Symbol]
		sort.Slice(
			candidates,
			func(left, right int) bool {
				return functionIdentity(candidates[left]) <
					functionIdentity(candidates[right])
			},
		)
		found := len(candidates) != 0
		if !found {
			loadedPackage := false
			for _, packagePath := range packagePaths {
				if strings.HasPrefix(contract.Symbol, packagePath + ".") {
					loadedPackage = true
					break
				}
			}
			if loadedPackage {
				return Resolved{}, sourceError(
					contract.Source,
					"function symbol %q does not resolve in loaded package",
					contract.Symbol,
				)
			}
			continue
		}
		for _, function := range candidates {
			if err := validateSignature(contract, function); err != nil {
				return Resolved{}, err
			}
			if err := validateInterfaceMethod(contract, function); err != nil {
				return Resolved{}, err
			}
		}
		for _, relation := range contract.NonNilBeside {
			if err := resolveSentinel(contract, relation, packages); err != nil {
				return Resolved{}, err
			}
		}
		for _, function := range candidates {
			identity := functionIdentity(function)
			resolved.functions[identity] = contract
			resolved.objects[identity] = function
		}
	}
	return resolved, nil
}

// resolveSentinel checks that a non-nil-beside sentinel names a package
// variable assignable to error in every loaded copy of its package. A
// sentinel missing from an incomplete copy, which export data filled only
// as far as another package's API needs, says nothing, as for functions;
// one whose package has no complete copy stays deferred.
func resolveSentinel(
	contract Function,
	relation SentinelRelation,
	packages []*types.Package,
) error {
	longest := ""
	for _, candidate := range packages {
		if candidate != nil &&
			strings.HasPrefix(relation.Sentinel, candidate.Path() + ".") &&
			len(candidate.Path()) > len(longest) {
			longest = candidate.Path()
		}
	}
	if longest == "" {
		return nil
	}
	name := strings.TrimPrefix(relation.Sentinel, longest + ".")
	errorType := types.Universe.Lookup("error").Type()
	for _, candidate := range packages {
		if candidate == nil || candidate.Path() != longest {
			continue
		}
		variable, isVar := candidate.Scope().Lookup(name).(*types.Var)
		if !isVar && !candidate.Complete() {
			continue
		}
		if !isVar {
			return sourceError(
				contract.Source,
				"non-nil-beside sentinel %q does not resolve to a package variable",
				relation.Sentinel,
			)
		}
		if !types.AssignableTo(variable.Type(), errorType) {
			return sourceError(
				contract.Source,
				"non-nil-beside sentinel %q is not an error",
				relation.Sentinel,
			)
		}
	}
	return nil
}

func validateSignature(contract Function, function *types.Func) error {
	signature, _ := function.Type().(*types.Signature)
	if signature == nil {
		return sourceError(
			contract.Source,
			"function symbol %q has no signature",
			contract.Symbol,
		)
	}
	resultCount := signature.Results().Len()
	parameterCount := signature.Params().Len()
	for _, index := range contract.MustUse {
		if index >= resultCount {
			return sourceError(
				contract.Source,
				"function symbol %q result index %d exceeds %d results",
				contract.Symbol,
				index,
				resultCount,
			)
		}
	}
	for _, indexed := range
		[]struct {
			name string
			indices []int
		}{
			{name: "closes", indices: contract.Closes},
			{name: "takes-ownership", indices: contract.TakesOwnership},
			{name: "completes-transaction", indices: contract.CompletesTransaction},
			{name: "invokes-cancellation", indices: contract.InvokesCancellation},
		} {
		name := indexed.name
		indices := indexed.indices
		for _, index := range indices {
			if index >= parameterCount {
				return sourceError(
					contract.Source,
					"function symbol %q %s parameter index %d exceeds %d parameters",
					contract.Symbol,
					name,
					index,
					parameterCount,
				)
			}
		}
	}
	if err := validateNilErrorSignature(contract, signature); err != nil {
		return err
	}
	if err := validateNilabilitySignature(contract, signature); err != nil {
		return err
	}
	for _, relation := range contract.ReturnsAlias {
		if relation.Result >= resultCount {
			return sourceError(
				contract.Source,
				"function symbol %q result index %d exceeds %d results",
				contract.Symbol,
				relation.Result,
				resultCount,
			)
		}
		if relation.Argument >= parameterCount {
			return sourceError(
				contract.Source,
				"function symbol %q argument index %d exceeds %d parameters",
				contract.Symbol,
				relation.Argument,
				parameterCount,
			)
		}
		resultType := signature.Results().At(relation.Result).Type()
		argumentType := signature.Params().At(relation.Argument).Type()
		if !types.AssignableTo(resultType, argumentType) &&
			!types.AssignableTo(argumentType, resultType) {
			return sourceError(
				contract.Source,
				"function symbol %q alias result %d and argument %d have incompatible types",
				contract.Symbol,
				relation.Result,
				relation.Argument,
			)
		}
	}
	return nil
}

// interfaceMethod is one method that a named interface type lists, under
// the symbol that spells it through that type.
type interfaceMethod struct {
	object *types.TypeName
	method *types.Func
	symbol string
}

// methodOwner returns the type whose declaration holds a method position
// that several interface types share: the one declared nearest before it.
// It returns nil when no type, or more than one, is nearest.
func methodOwner(position token.Pos, shared []interfaceMethod) *types.TypeName {
	var owner *types.TypeName
	tied := false
	for _, entry := range shared {
		declared := entry.object.Pos()
		switch {
		case declared > position:
		case owner == nil || declared > owner.Pos():
			owner, tied = entry.object, false
		case declared == owner.Pos() && entry.object != owner:
			tied = true
		}
	}
	if tied {
		return nil
	}
	return owner
}

func qualifiedTypeName(object *types.TypeName) string {
	if object.Pkg() == nil {
		return object.Name()
	}
	return object.Pkg().Path() + "." + object.Name()
}

// validateInterfaceMethod rejects the effects that rules read only from a
// statically resolved callee, which a call through an interface never has,
// on a method an interface declares. Calls through the interface still
// honor noreturn, returns and the nilability fields other than nil-error
// and writes-nothing.
func validateInterfaceMethod(contract Function, function *types.Func) error {
	recv := function.Signature().Recv()
	if recv == nil || !types.IsInterface(recv.Type()) {
		return nil
	}
	for _, field := range
		[]struct {
			name string
			set bool
		}{
			{name: "blocking", set: contract.Blocking},
			{name: "must-use", set: len(contract.MustUse) != 0},
			{name: "closes", set: len(contract.Closes) != 0},
			{name: "takes-ownership", set: len(contract.TakesOwnership) != 0},
			{
				name: "completes-transaction",
				set: len(contract.CompletesTransaction) != 0,
			},
			{name: "invokes-cancellation", set: len(contract.InvokesCancellation) != 0},
			{name: "returns-alias", set: len(contract.ReturnsAlias) != 0},
			{name: "nil-error", set: len(contract.NilError) != 0},
			{name: "writes-nothing", set: contract.WritesNothing},
		} {
		if field.set {
			return sourceError(
				contract.Source,
				"function symbol %q is an interface method, which %s does not apply to",
				contract.Symbol,
				field.name,
			)
		}
	}
	return nil
}

func nilCapable(type_ types.Type) bool {
	switch type_.Underlying().(type) {
	case *types.Chan,
		*types.Interface,
		*types.Map,
		*types.Pointer,
		*types.Signature,
		*types.Slice:
		return true
	default:
		return false
	}
}

func functionIdentity(function *types.Func) string {
	if function == nil || function.Pkg() == nil {
		return ""
	}
	return types.ObjectString(
		function,
		func(package_ *types.Package) string {
			if package_ == nil {
				return ""
			}
			return package_.Path()
		},
	)
}

// WireEntry is one encoded field of a struct and the struct's own field
// that holds it: the field itself, or the embedded field that promotes it.
type WireEntry struct {
	WireField
	// Anchor is the struct's own field that holds the entry: the field
	// itself, or the embedded or inline field that promotes it.
	Anchor *types.Var
	// Var is the field the entry encodes.
	Var *types.Var
}

// WireShape returns the encoded shape of a struct, ordered by field path
// and key.
func WireShape(structure *types.Struct) []WireField {
	entries := WireEntries(structure)
	fields := make([]WireField, len(entries))
	for index, entry := range entries {
		fields[index] = entry.WireField
	}
	return fields
}

// WireEntries returns the encoded fields of a struct with the fields that
// hold them, ordered by field path and key.
//
// Under json the fields follow encoding/json: an exported field is encoded
// under its tag name or, without one, its Go name; a field tagged "-" is
// not; an embedded struct, or pointer to one, without a tag name promotes
// its fields, where the shallowest field of a name wins, a tagged field
// wins a tie, and other ties drop the name. Promoted fields are named by
// their path, such as Base.ID. Under the other keys only the struct's own
// exported fields with a tag for the key, other than "-", are recorded.
func WireEntries(structure *types.Struct) []WireEntry {
	entries := jsonEntries(structure)
	for _, key := range WireKeys[1:] {
		entries = append(
			entries,
			taggedEntries(structure, key, "", nil, make(map[*types.Struct]bool))...,
		)
	}
	sort.SliceStable(
		entries,
		func(left, right int) bool {
			if entries[left].Field != entries[right].Field {
				return entries[left].Field < entries[right].Field
			}
			return slices.Index(WireKeys, entries[left].Key) <
				slices.Index(WireKeys, entries[right].Key)
		},
	)
	return entries
}

// taggedEntries returns the fields of a struct tagged for a key other than
// json: its own exported fields with a tag for the key other than "-", and
// the fields of a struct field tagged ",inline", which has no key of its
// own, by path.
func taggedEntries(
	structure *types.Struct,
	key string,
	prefix string,
	anchor *types.Var,
	visiting map[*types.Struct]bool,
) []WireEntry {
	visiting[structure] = true
	defer delete(visiting, structure)
	entries := make([]WireEntry, 0)
	for index := range structure.NumFields() {
		field := structure.Field(index)
		holder := anchor
		if holder == nil {
			holder = field
		}
		value, present := reflect.StructTag(structure.Tag(index)).Lookup(key)
		if !present || value == "-" {
			continue
		}
		name, options := splitWireTag(value)
		if slices.Contains(options, "inline") {
			if inner, ok := structOf(field.Type()); ok && !visiting[inner] {
				entries = append(
					entries,
					taggedEntries(
						inner,
						key,
						prefix + field.Name() + ".",
						holder,
						visiting,
					)...,
				)
			}
			continue
		}
		if !field.Exported() {
			continue
		}
		if name == "" {
			name = field.Name()
		}
		entries = append(
			entries,
			WireEntry{
				WireField: WireField{
					Field: prefix + field.Name(),
					Key: key,
					Name: name,
					Options: NormalizeWireOptions(key, options, field.Type()),
					Type: WireTypeString(field.Type()),
				},
				Anchor: holder,
				Var: field,
			},
		)
	}
	return entries
}

// structOf returns the struct a type or a pointer to it names.
func structOf(type_ types.Type) (*types.Struct, bool) {
	if pointer, ok := types.Unalias(type_).(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	structure, ok := type_.Underlying().(*types.Struct)
	return structure, ok
}

// knownWireOptions lists the tag options that change how the json and xml
// encoders write a field.
var knownWireOptions = map[string]map[string]bool{
	"json": {"omitempty": true, "omitzero": true, "string": true},
	"xml": {
		"attr": true,
		"chardata": true,
		"cdata": true,
		"innerxml": true,
		"comment": true,
		"any": true,
		"omitempty": true,
	},
}

// NormalizeWireOptions returns the options of a json or xml tag that change
// the encoding of a field of the given type: unknown options are dropped,
// omitempty is dropped on a struct that is not a pointer, which is never
// empty, and json's string is dropped unless the field, or the pointer it
// is, holds a bool, number or string. Options of other keys are returned
// sorted and unchanged.
func NormalizeWireOptions(key string, options []string, type_ types.Type) []string {
	known, filtered := knownWireOptions[key]
	result := make([]string, 0, len(options))
	for _, option := range options {
		if filtered && !known[option] {
			continue
		}
		if filtered && option == "omitempty" {
			if _, isStruct := types.Unalias(type_).Underlying().(*types.Struct);
				isStruct {
				continue
			}
		}
		if key == "json" && option == "string" && !quotable(type_) {
			continue
		}
		result = append(result, option)
	}
	slices.Sort(result)
	return slices.Compact(result)
}

// quotable reports whether encoding/json's string option applies to a
// type: a bool, number or string, or an unnamed pointer to one.
func quotable(type_ types.Type) bool {
	if pointer, ok := types.Unalias(type_).(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	basic, ok := type_.Underlying().(*types.Basic)
	return ok &&
		basic.Info() & (types.IsBoolean | types.IsNumeric | types.IsString) != 0 &&
		basic.Info() & types.IsComplex == 0
}

// validJSONName reports whether encoding/json accepts a tag name; it falls
// back to the Go field name for any other.
func validJSONName(name string) bool {
	if name == "" {
		return false
	}
	for _, character := range name {
		switch {
		case strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", character):
		case !unicode.IsLetter(character) && !unicode.IsDigit(character):
			return false
		}
	}
	return true
}

type jsonCandidate struct {
	entry WireEntry
	depth int
	tagged bool
}

// jsonEntries resolves a struct's json fields as encoding/json does.
func jsonEntries(structure *types.Struct) []WireEntry {
	candidates := make([]jsonCandidate, 0)
	var walk func(*types.Struct, int, string, *types.Var, map[*types.Struct]bool)
	walk = func(
		current *types.Struct,
		depth int,
		prefix string,
		anchor *types.Var,
		visiting map[*types.Struct]bool,
	) {
		visiting[current] = true
		defer delete(visiting, current)
		for index := range current.NumFields() {
			field := current.Field(index)
			value := reflect.StructTag(current.Tag(index)).Get("json")
			if value == "-" {
				continue
			}
			name, options := splitWireTag(value)
			if !validJSONName(name) {
				name = ""
			}
			holder := anchor
			if depth == 0 {
				holder = field
			}
			inner, embeddedStruct := structOf(field.Type())
			embeddedStruct = embeddedStruct && field.Embedded()
			// encoding/json skips unexported fields, except embedded
			// structs, whose exported fields it promotes or, with a tag
			// name, encodes as a named field.
			if !field.Exported() && !embeddedStruct {
				continue
			}
			if embeddedStruct && name == "" {
				if !visiting[inner] {
					walk(
						inner,
						depth + 1,
						prefix + field.Name() + ".",
						holder,
						visiting,
					)
				}
				continue
			}
			encoded := name
			if encoded == "" {
				encoded = field.Name()
			}
			candidates = append(
				candidates,
				jsonCandidate{
					entry: WireEntry{
						WireField: WireField{
							Field: prefix + field.Name(),
							Key: "json",
							Name: encoded,
							Options: NormalizeWireOptions(
								"json",
								options,
								field.Type(),
							),
							Type: WireTypeString(field.Type()),
						},
						Anchor: holder,
						Var: field,
					},
					depth: depth,
					tagged: name != "",
				},
			)
		}
	}
	walk(structure, 0, "", nil, make(map[*types.Struct]bool))
	byName := make(map[string][]jsonCandidate)
	names := make([]string, 0)
	for _, candidate := range candidates {
		if _, seen := byName[candidate.entry.Name]; !seen {
			names = append(names, candidate.entry.Name)
		}
		byName[candidate.entry.Name] = append(byName[candidate.entry.Name], candidate)
	}
	entries := make([]WireEntry, 0, len(names))
	for _, name := range names {
		group := byName[name]
		shallowest := group[0].depth
		for _, candidate := range group {
			shallowest = min(shallowest, candidate.depth)
		}
		var kept []jsonCandidate
		var tagged []jsonCandidate
		for _, candidate := range group {
			if candidate.depth == shallowest {
				kept = append(kept, candidate)
				if candidate.tagged {
					tagged = append(tagged, candidate)
				}
			}
		}
		switch {
		case len(kept) == 1:
			entries = append(entries, kept[0].entry)
		case len(tagged) == 1:
			entries = append(entries, tagged[0].entry)
		}
	}
	return entries
}

// splitWireTag splits a tag value into its name and its sorted, distinct
// options.
func splitWireTag(value string) (string, []string) {
	name, rest, _ := strings.Cut(value, ",")
	options := make([]string, 0)
	for option := range strings.SplitSeq(rest, ",") {
		if option != "" {
			options = append(options, option)
		}
	}
	slices.Sort(options)
	return name, slices.Compact(options)
}

// WireTypeString writes a field type as a wire contract records it: with
// package paths, aliases resolved at the top level, and interface{} written
// as any.
func WireTypeString(type_ types.Type) string {
	return NormalizeWireType(types.TypeString(types.Unalias(type_), nil))
}

// NormalizeWireType rewrites interface{} as any, so a recorded type compares
// equal whichever spelling wrote it.
func NormalizeWireType(text string) string {
	return strings.ReplaceAll(text, "interface{}", "any")
}

// genericOwner reports whether a type name declares type parameters.
func genericOwner(object *types.TypeName) bool {
	// Both *types.Named and *types.Alias carry their own type parameters.
	generic, _ := object.Type().(interface {
		TypeParams() *types.TypeParamList
	})
	return generic != nil && generic.TypeParams().Len() > 0
}

// mentionsTypeParameter reports whether type_ refers to a type parameter.
func mentionsTypeParameter(type_ types.Type) bool {
	switch type_ := type_.(type) {
	case *types.TypeParam:
		return true
	case *types.Pointer:
		return mentionsTypeParameter(type_.Elem())
	case *types.Slice:
		return mentionsTypeParameter(type_.Elem())
	case *types.Array:
		return mentionsTypeParameter(type_.Elem())
	case *types.Chan:
		return mentionsTypeParameter(type_.Elem())
	case *types.Map:
		return mentionsTypeParameter(type_.Key()) || mentionsTypeParameter(type_.Elem())
	case *types.Named:
		for index := range type_.TypeArgs().Len() {
			if mentionsTypeParameter(type_.TypeArgs().At(index)) {
				return true
			}
		}
	case *types.Alias:
		for index := range type_.TypeArgs().Len() {
			if mentionsTypeParameter(type_.TypeArgs().At(index)) {
				return true
			}
		}
		return mentionsTypeParameter(type_.Rhs())
	case *types.Signature:
		for _, tuple := range []*types.Tuple{type_.Params(), type_.Results()} {
			for index := range tuple.Len() {
				if mentionsTypeParameter(tuple.At(index).Type()) {
					return true
				}
			}
		}
	case *types.Struct:
		for index := range type_.NumFields() {
			if mentionsTypeParameter(type_.Field(index).Type()) {
				return true
			}
		}
	case *types.Interface:
		for index := range type_.NumMethods() {
			if mentionsTypeParameter(type_.Method(index).Type()) {
				return true
			}
		}
	}
	return false
}

// instanceFieldError rejects a declaration of a field of an instance over
// its owner's type parameters, naming the generic type's field, origin,
// through the first type of its package that owns it.
func instanceFieldError(declaration Field, origin *types.Var) error {
	// An error path walks the package once on its own index.
	owners := NewFieldOwners().owners(origin)
	if len(owners) == 0 {
		return sourceError(
			declaration.Source,
			"field symbol %q names a field of an instance whose generic field no type of package %q owns",
			declaration.Symbol,
			origin.Pkg().Path(),
		)
	}
	return sourceError(
		declaration.Source,
		"field symbol %q names a field of an instance over its type parameters; declare %q instead",
		declaration.Symbol,
		origin.Pkg().Path() + "." + owners[0] + "." + origin.Name(),
	)
}
