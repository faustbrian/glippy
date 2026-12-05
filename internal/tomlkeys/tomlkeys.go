// Package tomlkeys checks the spelling of TOML keys against a Go schema.
// go-toml matches struct fields without regard to letter case when no field
// matches exactly, and DisallowUnknownFields does not stop it, so a decoder
// alone accepts Version for version and lets two spellings of one key
// overwrite each other.
package tomlkeys

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2/unstable"
)

// KeyError is a key that names no field of the schema with exactly its
// spelling. Line and Column locate the start of the whole key.
type KeyError struct {
	Key []string
	Line int
	Column int
}

func (e *KeyError) Error() string {
	return fmt.Sprintf("%d:%d: unknown field %q", e.Line, e.Column, strings.Join(e.Key, "."))
}

// SyntaxError is a TOML syntax error, located when the parser highlights it.
type SyntaxError struct {
	Line int
	Column int
	Err error
}

func (e *SyntaxError) Error() string {
	return e.Err.Error()
}

func (e *SyntaxError) Unwrap() error {
	return e.Err
}

// Check reports the first key of input whose spelling differs from the toml
// tags of schema, the type the document decodes into, as a *KeyError. It
// reports a syntax error the parser finds as a *SyntaxError. Keys of
// map-typed tables are data and keep any spelling, and the keys below a value
// whose type is not a struct or map are not checked.
func Check(input []byte, schema reflect.Type) error {
	var parser unstable.Parser
	parser.Reset(input)
	root := schema
	var tableNames []string
	tableType := root
	for parser.NextExpression() {
		expression := parser.Expression()
		switch expression.Kind {
		case unstable.Table, unstable.ArrayTable:
			names, current, err := exactKeyPath(&parser, nil, root, expression.Key())
			if err != nil {
				return err
			}
			tableNames, tableType = names, current
		case unstable.KeyValue:
			if err := exactKeyValue(&parser, tableNames, tableType, expression);
				err != nil {
				return err
			}
		}
	}
	if err := parser.Error(); err != nil {
		result := &SyntaxError{Err: err}
		var parseErr *unstable.ParserError
		if errors.As(err, &parseErr) && len(parseErr.Highlight) != 0 {
			start := parser.Shape(parser.Range(parseErr.Highlight)).Start
			result.Line, result.Column = start.Line, start.Column
		}
		return result
	}
	return nil
}

// exactKeyValue checks a key-value pair's key and the keys of any inline
// table it holds, relative to the table that holds the pair.
func exactKeyValue(
	parser *unstable.Parser,
	prefix []string,
	tableType reflect.Type,
	keyValue *unstable.Node,
) error {
	names, valueType, err := exactKeyPath(parser, prefix, tableType, keyValue.Key())
	if err != nil {
		return err
	}
	return exactValueKeys(parser, names, valueType, keyValue.Value())
}

// exactValueKeys checks the keys of inline tables in a value, including
// inline tables inside arrays.
func exactValueKeys(
	parser *unstable.Parser,
	prefix []string,
	valueType reflect.Type,
	value *unstable.Node,
) error {
	if valueType == nil || value == nil {
		return nil
	}
	switch value.Kind {
	case unstable.InlineTable:
		children := value.Children()
		for children.Next() {
			if err := exactKeyValue(parser, prefix, valueType, children.Node());
				err != nil {
				return err
			}
		}
	case unstable.Array:
		elements := value.Children()
		for elements.Next() {
			elementType := schemaElement(valueType)
			if err := exactValueKeys(parser, prefix, elementType, elements.Node());
				err != nil {
				return err
			}
		}
	}
	return nil
}

// exactKeyPath walks a dotted key through the schema from current and returns
// the full key path and the type it names. It returns a nil type once the
// key enters a value whose keys the schema does not constrain.
func exactKeyPath(
	parser *unstable.Parser,
	prefix []string,
	current reflect.Type,
	keys unstable.Iterator,
) ([]string, reflect.Type, error) {
	names := slices.Clone(prefix)
	var anchor *unstable.Node
	for keys.Next() {
		key := keys.Node()
		if anchor == nil {
			anchor = key
		}
		name := string(key.Data)
		names = append(names, name)
		current = schemaElement(current)
		if current == nil {
			continue
		}
		switch current.Kind() {
		case reflect.Struct:
			field, found := exactSchemaField(current, name)
			if !found {
				// Like the decoder, report the start of the whole key.
				start := parser.Shape(anchor.Raw).Start
				return nil, nil, &KeyError{
					Key: names,
					Line: start.Line,
					Column: start.Column,
				}
			}
			current = field
		case reflect.Map:
			current = current.Elem()
		default:
			current = nil
		}
	}
	return names, current, nil
}

// schemaElement dereferences pointers, slices and arrays to the type whose
// keys a table or inline table sets.
func schemaElement(current reflect.Type) reflect.Type {
	for current != nil {
		switch current.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			current = current.Elem()
		case reflect.Struct, reflect.Map:
			return current
		default:
			return nil
		}
	}
	return nil
}

// exactSchemaField returns the type of the struct field the TOML key names
// with exactly the spelling of its tag.
func exactSchemaField(structure reflect.Type, name string) (reflect.Type, bool) {
	for index := range structure.NumField() {
		field := structure.Field(index)
		if !field.IsExported() {
			continue
		}
		tag, _, _ := strings.Cut(field.Tag.Get("toml"), ",")
		if tag == "-" {
			continue
		}
		if tag == "" {
			tag = field.Name
		}
		if tag == name {
			return field.Type, true
		}
	}
	return nil, false
}
