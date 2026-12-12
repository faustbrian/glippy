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
		Documentation: "logr's Info, Error and WithValues take alternating string keys and values after the message. An odd number of them leaves the last key without a value, and a key that is not a string, such as an error or a number in key position, shifts every pair after it, so the log record is malformed. The rule is adapted from golangci-lint's loggercheck for logr, and reports a call on a github.com/go-logr/logr Logger whose key and value list has an odd length, and each key whose static type is neither a string nor an interface.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"A list passed with ... is not checked, since its length is unknown, nor is a key of interface type, whose dynamic type is unknown.",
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
	fixed, checked := map[string]int{"Info": 1, "Error": 2, "WithValues": 0}[method.Name()]
	if !checked || len(call.Args) < fixed {
		return nil, nil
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
	for index := 0; index < len(pairs); index += 2 {
		key := ctx.Info().TypeOf(pairs[index])
		if key == nil || types.IsInterface(key) {
			continue
		}
		if basic, ok := key.Underlying().(*types.Basic);
			ok && basic.Info() & types.IsString != 0 {
			continue
		}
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
