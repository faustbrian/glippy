package rules

import (
	"fmt"
	"go/ast"
	"go/types"

	"github.com/faustbrian/glippy/internal/source"
)

type emptyCriticalSectionRule struct{}

// NewEmptyCriticalSectionRule constructs the rule for a Lock directly
// followed by the matching Unlock.
func NewEmptyCriticalSectionRule() Rule {
	return emptyCriticalSectionRule{}
}

func (emptyCriticalSectionRule) Metadata() Metadata {
	return Metadata{
		ID: "empty-critical-section",
		Summary: "detects a Lock call directly followed by the matching Unlock",
		Documentation: "mu.Lock() followed directly by mu.Unlock() protects nothing. It is almost always a typo for mu.Lock() followed by defer mu.Unlock(). An empty critical section can be used on purpose to wait until another goroutine releases the lock, but that is rare and needs a comment and a suppression. Staticcheck reports the same mistake as SA2001.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBlockStmt},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"The two calls must be adjacent statements in one block statement and call Lock and Unlock, or RLock and RUnlock, methods or package functions without parameters or results, on receivers written the same way. Any statement between them, even one that does nothing, prevents a report. Statements directly in a case or select clause are not checked, as in Staticcheck.",
			"Receivers are compared by their source text, so x.m().Lock() followed by x.m().Unlock() is reported even though each call to m may return a different lock, as in Staticcheck, and receivers that differ only in spacing or comments are not reported.",
			"Staticcheck skips the standard library's sync_test package, whose tests use empty critical sections on purpose; this rule has no such exception because it never analyzes the standard library's tests.",
		},
		Examples: []Example{
			{
				Title: "Defer the unlock",
				Incorrect: "mu.Lock()\nmu.Unlock()\nupdate()",
				Correct: "mu.Lock()\ndefer mu.Unlock()\nupdate()",
			},
		},
	}
}

func (emptyCriticalSectionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	block, ok := node.(*ast.BlockStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"empty-critical-section requires a block statement and type information",
		)
	}
	if len(block.List) < 2 {
		return nil, nil
	}
	// Every node in the block maps to the source through the block's range,
	// because positions within one file are contiguous byte offsets.
	blockRange, err := ctx.Range(block)
	if err != nil {
		return nil, err
	}
	nodeRange := func(node ast.Node) source.Range {
		return source.Range{
			Start: blockRange.Start + int(node.Pos() - block.Pos()),
			End: blockRange.Start + int(node.End() - block.Pos()),
		}
	}
	text := ctx.File().Bytes()
	receiverText := func(receiver ast.Expr) string {
		receiverRange := nodeRange(receiver)
		return string(text[receiverRange.Start:receiverRange.End])
	}
	var findings []Finding
	for index := 1; index < len(block.List); index++ {
		lockReceiver, lock := lockMethodCall(ctx, block.List[index - 1])
		unlockReceiver, unlock := lockMethodCall(ctx, block.List[index])
		if lockReceiver == nil ||
			unlockReceiver == nil ||
			!(lock == "Lock" && unlock == "Unlock" ||
				lock == "RLock" && unlock == "RUnlock") ||
			receiverText(lockReceiver) != receiverText(unlockReceiver) {
			continue
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "empty-critical-section",
				Message: "empty critical section",
				Range: nodeRange(block.List[index]),
				Help: "defer the unlock, or explain in a comment why the lock is released at once",
			},
		)
	}
	return findings, nil
}

// lockMethodCall returns the receiver and the name of a statement that only
// calls a method or function without parameters or results through a
// selector.
func lockMethodCall(ctx *TypesContext, statement ast.Stmt) (ast.Expr, string) {
	expression, ok := statement.(*ast.ExprStmt)
	if !ok {
		return nil, ""
	}
	call, ok := ast.Unparen(expression.X).(*ast.CallExpr)
	if !ok {
		return nil, ""
	}
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return nil, ""
	}
	method, ok := ctx.Info().ObjectOf(selector.Sel).(*types.Func)
	if !ok {
		return nil, ""
	}
	signature := method.Signature()
	if signature.Params().Len() != 0 || signature.Results().Len() != 0 {
		return nil, ""
	}
	return selector.X, method.Name()
}
