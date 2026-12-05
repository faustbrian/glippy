package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type embeddedMutexRule struct{}

// NewEmbeddedMutexRule constructs the rule for struct fields that embed a
// mutex or hold one by pointer.
func NewEmbeddedMutexRule() Rule {
	return embeddedMutexRule{}
}

func (embeddedMutexRule) Metadata() Metadata {
	return Metadata{
		ID: "embedded-mutex",
		Summary: "detects structs that embed a mutex or hold one by pointer",
		Documentation: "Embedding sync.Mutex or sync.RWMutex promotes Lock, Unlock, and their relatives into the struct's method set, so every caller can take or release the lock and the locking protocol becomes part of the type's API. A pointer field to a mutex is rarely needed, because the zero-value mutex is ready to use, and it lets copies of the struct share one lock or leaves a nil mutex that panics on first use. Keep the mutex in a named, non-pointer field and use the struct by pointer.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeStructType},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"Only sync.Mutex and sync.RWMutex fields, directly or through an alias, are recognized; a struct that embeds another type containing a mutex is not reported.",
			"A pointer field that deliberately shares one lock between several values is reported and needs a reasoned suppression.",
			"No fix is offered because renaming an embedded field changes every promoted Lock and Unlock call.",
		},
		Examples: []Example{
			{
				Title: "Keep the mutex in a named field",
				Incorrect: "type Cache struct {\n\tsync.Mutex\n\tentries map[string]string\n}",
				Correct: "type Cache struct {\n\tmu sync.Mutex\n\tentries map[string]string\n}",
			},
		},
	}
}

func (embeddedMutexRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("embedded-mutex requires type information")
	}
	structure, ok := node.(*ast.StructType)
	if !ok {
		return nil, fmt.Errorf("embedded-mutex requires a struct type")
	}
	findings := make([]Finding, 0)
	if structure.Fields == nil {
		return findings, nil
	}
	for _, field := range structure.Fields.List {
		name, pointer := mutexTypeName(ctx.Info().TypeOf(field.Type))
		if name == "" {
			continue
		}
		spelled := name
		if pointer {
			spelled = "*" + name
		}
		var finding Finding
		switch {
		case len(field.Names) == 0:
			finding = Finding{
				MessageKey: "embedded-mutex",
				Message: fmt.Sprintf(
					"embedded %s promotes its locking methods into the struct's method set",
					spelled,
				),
				Help: "hold the mutex in a named, non-pointer field such as mu " +
					name,
			}
		case pointer:
			finding = Finding{
				MessageKey: "pointer-to-mutex",
				Message: fmt.Sprintf(
					"field holds a %s although the zero-value mutex is ready to use",
					spelled,
				),
				Help: "store the mutex by value and use the struct by pointer",
			}
		default:
			continue
		}
		range_, err := ctx.Range(field.Type)
		if err != nil {
			return nil, err
		}
		finding.Range = range_
		findings = append(findings, finding)
	}
	return findings, nil
}

// mutexTypeName returns "sync.Mutex" or "sync.RWMutex" when the type, or the
// type it points to, is that mutex, and whether it is a pointer.
func mutexTypeName(type_ types.Type) (string, bool) {
	if type_ == nil {
		return "", false
	}
	type_ = types.Unalias(type_)
	pointer := false
	if value, ok := type_.(*types.Pointer); ok {
		type_ = types.Unalias(value.Elem())
		pointer = true
		// A pointer to a mutex pointer is a deliberate indirection, not the
		// *sync.Mutex field the rule reports.
		if _, double := type_.(*types.Pointer); double {
			return "", false
		}
	}
	for _, name := range []string{"Mutex", "RWMutex"} {
		if isNamedReceiver(type_, "sync", name) {
			return "sync." + name, pointer
		}
	}
	return "", false
}
