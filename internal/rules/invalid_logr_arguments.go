package rules

import (
	"fmt"
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

const (
	invalidLogrArgumentsID = "invalid-logr-arguments"
	logrPackagePath = "github.com/go-logr/logr"
)

type invalidLogrArgumentsRule struct{}

// NewInvalidLogrArgumentsRule constructs the rule for malformed key and
// value lists passed to a logr.Logger.
func NewInvalidLogrArgumentsRule() Rule {
	return invalidLogrArgumentsRule{}
}

func (invalidLogrArgumentsRule) Metadata() Metadata {
	return Metadata{
		ID: invalidLogrArgumentsID,
		Summary: "detects malformed key and value lists passed to logr",
		Documentation: "logr's Info, Error and WithValues take alternating string keys and values after the message. An odd number of them leaves the last key without a value, and a key that is not a string, such as an error or a number in key position, shifts every pair after it, so the log record is malformed. The rule is adapted from golangci-lint's loggercheck for logr, and reports a call on a github.com/go-logr/logr Logger whose key and value list has an odd length, and each key whose static type can never hold a plain string: anything but string, an interface a string satisfies or a type parameter, so an error or a named string type in key position is reported, since logr's sinks render such keys as non-string keys.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"A list passed with ..., or a call whose result spreads into several arguments, is not checked, since the pairs are unknown; a key of type parameter type or of an interface a string satisfies, such as any, is not checked either.",
			"Only the Info, Error and WithValues methods of logr.Logger are checked, as in loggercheck; LogSink implementations and other wrappers are not.",
			"loggercheck's options to require inlined ASCII constant keys and to reject printf-style messages, and its check for nil pointers whose element type is a fmt.Stringer, are not ported; invalid-slog-arguments covers log/slog.",
		},
		Examples: []Example{
			{
				Title: "Pair each key with a value",
				Incorrect: "logger.Info(\"request\", \"method\")",
				Correct: "logger.Info(\"request\", \"method\", method)",
			},
		},
	}
}

func (invalidLogrArgumentsRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a call expression and type information",
			invalidLogrArgumentsID,
		)
	}
	method, ok := typeutil.Callee(ctx.Info(), call).(*types.Func)
	if !ok || call.Ellipsis.IsValid() {
		return nil, nil
	}
	signature := method.Signature()
	if signature.Recv() == nil ||
		!namedReceiver(signature.Recv().Type(), logrPackagePath, "Logger") {
		return nil, nil
	}
	if _, checked := map[string]bool{
		"Info": true,
		"Error": true,
		"WithValues": true,
	}[method.Name()];
		!checked {
		return nil, nil
	}
	// The pairs follow the fixed parameters, counted from the call's own
	// signature so that a method expression's receiver argument counts.
	fixed := ctx.Info().TypeOf(call.Fun).(*types.Signature).Params().Len() - 1
	for _, argument := range call.Args {
		// A call returning several values expands to several arguments.
		if _, tuple := ctx.Info().TypeOf(argument).(*types.Tuple); tuple {
			return nil, nil
		}
	}
	pairs := call.Args[fixed:]
	var findings []Finding
	if len(pairs) % 2 != 0 {
		range_, err := ctx.Range(pairs[len(pairs) - 1])
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "logr-odd-key-values",
				Message: fmt.Sprintf(
					"%s has an odd number of key and value arguments, so the last key has no value",
					method.Name(),
				),
				Range: range_,
				Help: "give the last key a value, or remove it",
			},
		)
	}
	for index := 0; index + 1 < len(pairs); index += 2 {
		if !logrNonStringKey(ctx.Info().TypeOf(pairs[index])) {
			continue
		}
		key := ctx.Info().TypeOf(pairs[index])
		range_, err := ctx.Range(pairs[index])
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "logr-non-string-key",
				Message: fmt.Sprintf(
					"argument in key position has type %s, not string",
					types.TypeString(key, types.RelativeTo(ctx.Package())),
				),
				Range: range_,
				Help: "put a string key before the value",
			},
		)
	}
	return findings, nil
}

// logrNonStringKey reports whether a key of the type can never hold a
// plain string, which logr's sinks require: a type parameter or an
// interface a string satisfies may, and any other type, a named string
// type included, cannot.
func logrNonStringKey(key types.Type) bool {
	if _, parameter := types.Unalias(key).(*types.TypeParam); parameter || key == nil {
		return false
	}
	if types.IsInterface(key) {
		return !types.AssignableTo(types.Typ[types.String], key)
	}
	return !types.Identical(types.Default(key), types.Typ[types.String])
}
