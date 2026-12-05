package rules

import (
	"fmt"
	"go/ast"
	"go/types"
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
			"The two calls must be adjacent statements in one block and call Lock and Unlock, or RLock and RUnlock, methods without parameters or results on receivers written the same way. Any statement between them, even one that does nothing, prevents a report.",
			"Receivers are compared as written, so x.m().Lock() followed by x.m().Unlock() is reported even though each call to m may return a different lock, as in Staticcheck.",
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
	var findings []Finding
	for index := 1; index < len(block.List); index++ {
		lockReceiver, lock := lockMethodCall(ctx, block.List[index - 1])
		unlockReceiver, unlock := lockMethodCall(ctx, block.List[index])
		if lockReceiver == "" ||
			lockReceiver != unlockReceiver ||
			!(lock == "Lock" && unlock == "Unlock" ||
				lock == "RLock" && unlock == "RUnlock") {
			continue
		}
		range_, err := ctx.Range(block.List[index])
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "empty-critical-section",
				Message: "empty critical section",
				Range: range_,
				Help: "defer the unlock, or explain in a comment why the lock is released at once",
			},
		)
	}
	return findings, nil
}

// lockMethodCall returns the receiver, as written, and the method name of a
// statement that only calls a method without parameters or results.
func lockMethodCall(ctx *TypesContext, statement ast.Stmt) (string, string) {
	expression, ok := statement.(*ast.ExprStmt)
	if !ok {
		return "", ""
	}
	call, ok := ast.Unparen(expression.X).(*ast.CallExpr)
	if !ok {
		return "", ""
	}
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", ""
	}
	method, ok := ctx.Info().ObjectOf(selector.Sel).(*types.Func)
	if !ok {
		return "", ""
	}
	signature := method.Signature()
	if signature.Params().Len() != 0 || signature.Results().Len() != 0 {
		return "", ""
	}
	return types.ExprString(selector.X), method.Name()
}
