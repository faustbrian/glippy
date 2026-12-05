package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type wrappedUnsignedModuloIndexRule struct{}

// NewWrappedUnsignedModuloIndexRule constructs the rule for x % n used as an
// index where x is an unsigned value converted to a signed type no wider than
// it, which is negative for half of its inputs.
func NewWrappedUnsignedModuloIndexRule() Rule {
	return wrappedUnsignedModuloIndexRule{}
}

func (wrappedUnsignedModuloIndexRule) Metadata() Metadata {
	return Metadata{
		ID: "wrapped-unsigned-modulo-index",
		Summary: "detects x % n used as an index where x converts an unsigned value that can set the sign bit of the result",
		Documentation: "Converting an unsigned value to a signed integer type of the same or a smaller size keeps its bits, so int(hash.Sum64()) is negative whenever the top bit is set, which is half of all hashes. Go's remainder keeps the sign of the dividend, so items[int(h.Sum64())%len(items)] panics with a negative index for those inputs. The rule reports an index or slice bound that is x % n where x is such a conversion, or a local variable defined once from one and not compared before the index. A conversion whose operand is a constant, or whose value an inner unsigned conversion, a constant shift, mask, remainder or quotient, a remainder by a length, or the definition of an unsigned local defined once keeps below the sign bit on some platform, is not reported, nor is a pointer converted to uintptr, whose top bit is clear on 64-bit platforms. Keep the arithmetic unsigned, as in h.Sum64() % uint64(len(items)), and convert the result.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Sizes are judged on both 32-bit and 64-bit platforms: int(uint32(x)) and int(wide>>1) wrap only on 32-bit platforms and are left to negative-modulo-index.",
			"A variable is followed only when it is a plain local defined exactly once with := or var in the same top-level function before the index; any comparison of it earlier in the function counts as a check.",
			"No fix is offered, because moving the remainder into the unsigned type changes which bucket each value lands in.",
		},
		Examples: []Example{
			{
				Title: "Take the remainder before converting",
				Incorrect: "shard := shards[int(hasher.Sum64())%len(shards)]",
				Correct: "shard := shards[hasher.Sum64()%uint64(len(shards))]",
			},
		},
	}
}

func (wrappedUnsignedModuloIndexRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("wrapped-unsigned-modulo-index requires type information")
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("wrapped-unsigned-modulo-index requires a file")
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, declaration := range file.Decls {
		function, _ := declaration.(*ast.FuncDecl)
		if function == nil || function.Body == nil {
			continue
		}
		facts := collectFunctionFacts(info, function.Body)
		for _, remainder := range moduloIndexes(info, function.Body) {
			if !signedInteger(info.TypeOf(remainder.X)) ||
				!wrappedUnsigned(info, facts, remainder.X, remainder.Pos()) {
				continue
			}
			range_, err := ctx.Range(remainder)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "wrapped-unsigned-modulo-index",
					Message: fmt.Sprintf(
						"%s is negative whenever the unsigned value converted into %s has its top bit set, which makes the index panic",
						types.ExprString(remainder),
						types.ExprString(remainder.X),
					),
					Range: range_,
					Help: "take the remainder in the unsigned type, then convert the result",
				},
			)
		}
	}
	return findings, nil
}
