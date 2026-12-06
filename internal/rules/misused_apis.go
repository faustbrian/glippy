package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"unicode/utf8"

	"golang.org/x/tools/go/ssa"
)

type invalidUTF8CutsetRule struct{}

type writerModifiesBufferRule struct{}

type timerResetResultRule struct{}

// NewInvalidUTF8CutsetRule constructs the rule for constant cutsets and
// character sets that are not valid UTF-8.
func NewInvalidUTF8CutsetRule() Rule {
	return invalidUTF8CutsetRule{}
}

// NewWriterModifiesBufferRule constructs the rule for io.Writer
// implementations that modify the buffer they are given.
func NewWriterModifiesBufferRule() Rule {
	return writerModifiesBufferRule{}
}

// NewTimerResetResultRule constructs the rule for code that drains a timer
// depending on what Reset returned.
func NewTimerResetResultRule() Rule {
	return timerResetResultRule{}
}

func (invalidUTF8CutsetRule) Metadata() Metadata {
	return Metadata{
		ID: "invalid-utf8-cutset",
		Summary: "detects constant character sets passed to strings functions that are not valid UTF-8",
		Documentation: "strings.Trim, TrimLeft, TrimRight, IndexAny, LastIndexAny, and ContainsAny treat their second argument as a set of Unicode code points. An invalid UTF-8 byte such as \\xff in the set decodes to utf8.RuneError, so the set matches every invalid byte in the string and the U+FFFD character, not just the byte written. The bytes package's equivalents decode the set the same way. Staticcheck reports the same mistake as SA1011.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a constant passed directly is checked; a set held in a local variable is not, while Staticcheck follows local variables.",
			"The bytes package's equivalents, which decode the set the same way, are not checked, as in Staticcheck.",
		},
		Examples: []Example{
			{
				Title: "Compare bytes directly",
				Incorrect: "value = strings.TrimRight(value, \"\\xff\")",
				Correct: "for len(value) > 0 && value[len(value)-1] == 0xff {\n\tvalue = value[:len(value)-1]\n}",
			},
		},
	}
}

func (invalidUTF8CutsetRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"invalid-utf8-cutset requires a call expression and type information",
		)
	}
	function := directStandardFunction(ctx.Info(), call.Fun, "strings")
	if function == nil || len(call.Args) != 2 {
		return nil, nil
	}
	switch function.Name() {
	case "IndexAny", "LastIndexAny", "ContainsAny", "Trim", "TrimLeft", "TrimRight":
	default:
		return nil, nil
	}
	set, ok := constantString(ctx.Info(), call.Args[1])
	if !ok || utf8.ValidString(set) {
		return nil, nil
	}
	range_, err := ctx.Range(call.Args[1])
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "invalid-utf8-cutset",
			Message: "argument to strings." +
				function.Name() +
				" is not a valid UTF-8 encoded string",
			Range: range_,
			Help: "write the characters as valid UTF-8, or compare bytes directly, for example with strings.IndexByte or a byte loop",
		},
	}, nil
}

func (writerModifiesBufferRule) Metadata() Metadata {
	return Metadata{
		ID: "writer-modifies-buffer",
		Summary: "detects io.Writer implementations that modify the buffer they are given",
		Documentation: "io.Writer says Write must not modify the slice data, even temporarily, because the caller still owns it and may reuse or share it. Writing to an element of the buffer or appending to it, which can write into its spare capacity, breaks that contract. Staticcheck reports the same mistake as SA1023.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSSA,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a method named Write whose signature is func([]byte) (int, error), with aliases allowed, is checked.",
			"Only a direct element store into the parameter and an append to the parameter are reported; copies made through other slices, helpers, or a reassigned parameter are not followed.",
			"Captured variables are not followed, so a change to the buffer inside a function literal or a range-over-func loop body in Write is not reported.",
		},
		Examples: []Example{
			{
				Title: "Copy before changing the data",
				Incorrect: "func (w *lineWriter) Write(p []byte) (int, error) {\n\tp = append(p, '\\n')\n\treturn w.out.Write(p)\n}",
				Correct: "func (w *lineWriter) Write(p []byte) (int, error) {\n\tline := append(slices.Clip(p), '\\n')\n\treturn w.out.Write(line)\n}",
			},
		},
	}
}

func (writerModifiesBufferRule) RunSSA(ctx *SSAContext) ([]Finding, error) {
	if ctx == nil || ctx.Function() == nil || ctx.Syntax() == nil {
		return nil, fmt.Errorf("writer-modifies-buffer requires a complete SSA context")
	}
	function := ctx.Function()
	if function.Name() != "Write" ||
		function.Signature.Recv() == nil ||
		!writerSignature(function.Signature) {
		return nil, nil
	}
	buffer := function.Params[1]
	findings := make([]Finding, 0)
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			if !modifiesBuffer(instruction, buffer) {
				continue
			}
			syntax := nodeAtPosition(ctx.Syntax(), instruction.Pos())
			if syntax == nil {
				return nil, fmt.Errorf("cannot map buffer modification to source")
			}
			range_, err := ctx.Range(syntax)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "writer-modifies-buffer",
					Message: "io.Writer.Write must not modify the provided buffer, not even temporarily",
					Range: range_,
					Help: "copy the data into a buffer the writer owns before changing it",
				},
			)
		}
	}
	return findings, nil
}

// writerSignature reports whether the signature, ignoring its receiver, is
// io.Writer's func([]byte) (int, error).
func writerSignature(signature *types.Signature) bool {
	parameters := signature.Params()
	results := signature.Results()
	if signature.Variadic() || parameters.Len() != 1 || results.Len() != 2 {
		return false
	}
	slice, ok := types.Unalias(parameters.At(0).Type()).(*types.Slice)
	return ok &&
		types.Identical(slice.Elem(), types.Typ[types.Byte]) &&
		types.Identical(results.At(0).Type(), types.Typ[types.Int]) &&
		types.Identical(results.At(1).Type(), types.Universe.Lookup("error").Type())
}

// modifiesBuffer reports whether the instruction stores into an element of
// the buffer parameter or appends to it.
func modifiesBuffer(instruction ssa.Instruction, buffer *ssa.Parameter) bool {
	switch current := instruction.(type) {
	case *ssa.Store:
		address, ok := current.Addr.(*ssa.IndexAddr)
		return ok && address.X == buffer
	case *ssa.Call:
		builtin, ok := current.Call.Value.(*ssa.Builtin)
		return ok &&
			builtin.Name() == "append" &&
			len(current.Call.Args) > 0 &&
			current.Call.Args[0] == buffer
	}
	return false
}

// nodeAtPosition returns the index expression or call expression at the
// position an SSA element store or call reports: the opening bracket of the
// index for a store and the opening parenthesis for a call.
func nodeAtPosition(root ast.Node, position token.Pos) ast.Node {
	var found ast.Node
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.IndexExpr:
				if current.Lbrack == position {
					found = current
				}
			case *ast.CallExpr:
				if current.Lparen == position {
					found = current
				}
			}
			return found == nil
		},
	)
	return found
}

func (timerResetResultRule) Metadata() Metadata {
	return Metadata{
		ID: "timer-reset-result",
		Summary: "detects draining a timer channel depending on Reset's result",
		Documentation: "time.Timer.Reset's result cannot be used to decide whether to drain the timer's channel: between Reset returning and the receive, the new timer can expire, so the receive either takes the new value or blocks. Staticcheck reports the same mistake as SA1025. Since Go 1.23 a timer channel never delivers a stale value after Reset, so call Reset and ignore its result.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSSA,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a Reset result used directly as an if condition, negated, joined with &&, or stored in a local variable first, is followed; a result joined with || or combined through another variable is not, as in Staticcheck.",
			"Any receive from a <-chan time.Time in a branch the condition dominates counts as the drain, not only the same timer's channel.",
		},
		Examples: []Example{
			{
				Title: "Reset without draining",
				Incorrect: "if !timer.Reset(delay) {\n\t<-timer.C\n}",
				Correct: "timer.Reset(delay)",
			},
		},
	}
}

func (timerResetResultRule) RunSSA(ctx *SSAContext) ([]Finding, error) {
	if ctx == nil || ctx.Function() == nil || ctx.Syntax() == nil {
		return nil, fmt.Errorf("timer-reset-result requires a complete SSA context")
	}
	findings := make([]Finding, 0)
	for _, block := range ctx.Function().Blocks {
		for _, instruction := range block.Instrs {
			call, ok := instruction.(*ssa.Call)
			if !ok || !timerResetCall(call) || !drainedByResult(call) {
				continue
			}
			syntax := nodeAtPosition(ctx.Syntax(), call.Pos())
			if syntax == nil {
				return nil, fmt.Errorf("cannot map Reset call to source")
			}
			range_, err := ctx.Range(syntax)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "timer-reset-result",
					Message: "it is not possible to use Reset's return value correctly, as there is a race condition between draining the channel and the new timer expiring",
					Range: range_,
					Help: "call Reset and ignore its result; since Go 1.23 the channel never delivers a stale value after Reset",
				},
			)
		}
	}
	return findings, nil
}

func timerResetCall(call *ssa.Call) bool {
	callee := call.Call.StaticCallee()
	if callee == nil || callee.Name() != "Reset" || callee.Signature.Recv() == nil {
		return false
	}
	pointer, ok := callee.Signature.Recv().Type().(*types.Pointer)
	if !ok {
		return false
	}
	named, ok := pointer.Elem().(*types.Named)
	return ok &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "time" &&
		named.Obj().Name() == "Timer"
}

// drainedByResult reports whether the call's result decides an if whose
// branch, on a block with a single predecessor, receives from a timer
// channel in a block it dominates.
func drainedByResult(call *ssa.Call) bool {
	for _, referrer := range *call.Referrers() {
		condition, ok := referrer.(*ssa.If)
		if !ok {
			continue
		}
		for _, successor := range condition.Block().Succs {
			if len(successor.Preds) == 1 && branchReceivesTime(successor) {
				return true
			}
		}
	}
	return false
}

func branchReceivesTime(start *ssa.BasicBlock) bool {
	seen := map[*ssa.BasicBlock]bool{start: true}
	pending := []*ssa.BasicBlock{start}
	for len(pending) > 0 {
		block := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		for _, instruction := range block.Instrs {
			receive, ok := instruction.(*ssa.UnOp)
			if ok &&
				receive.Op == token.ARROW &&
				types.TypeString(receive.X.Type(), nil) == "<-chan time.Time" {
				return true
			}
		}
		for _, successor := range block.Succs {
			if !seen[successor] && start.Dominates(successor) {
				seen[successor] = true
				pending = append(pending, successor)
			}
		}
	}
	return false
}
