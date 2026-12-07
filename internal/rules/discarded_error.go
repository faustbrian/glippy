package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// discardedErrorStandardExclusions is the call list of golangci-lint's
// std-error-handling exclusion preset (rule EXC0001 in
// pkg/result/processors/exclusion_presets.go at v2.14.0), split into one
// pattern per alternative and tightened: each pattern must match a call's
// whole name, ignoring case, and the preset's .*print(f|ln)? is narrowed to a
// whole final name segment, so Fingerprint is not taken for a print call.
var discardedErrorStandardExclusions = []string{
	`(os\.)?std(out|err)\..*`,
	`.*Close`,
	`.*Flush`,
	`os\.Remove(All)?`,
	`(.*\.)?[ef]?print(f|ln)?`,
	`os\.(Un)?Setenv`,
}

// discardedErrorExclusionCache holds the compiled exclude-calls patterns,
// keyed by their quoted source list.
var discardedErrorExclusionCache sync.Map

type discardedErrorRule struct{}

// NewDiscardedErrorRule constructs the ignored-error-result rule for product
// registry composition.
func NewDiscardedErrorRule() Rule {
	return discardedErrorRule{}
}

func (discardedErrorRule) Metadata() Metadata {
	includeTestsDefault := BooleanOption(false)
	includeDeferDefault := BooleanOption(true)
	includeGoDefault := BooleanOption(true)
	excludeCallsDefault := StringsOption(
		append([]string(nil), discardedErrorStandardExclusions...),
	)
	return Metadata{
		ID: "discarded-error",
		Summary: "detects call, defer and go statements that discard an error result",
		Documentation: "A call used as a statement discards every returned value, and so does a call in a defer or go statement. When one result implements error, that can silently hide a failed operation. Like errcheck, the rule checks all three forms. Calls in defer and go statements whose selector text matches an exclude-calls pattern are not reported; the default list is based on golangci-lint's std-error-handling exclusion preset (v2.14.0) and tightened, not identical to it: each pattern must match the whole name and print-style calls must end in a print, printf or println segment, optionally prefixed with e or f, so a deferred Close, Flush, os.Remove, os.Setenv or print call is accepted by default. Bare call statements are stricter than that preset: exclude-calls does not apply to them, so a bare c.Close() statement is still reported. The rule intentionally remains opt-in because explicitly best-effort operations may need a narrow suppression.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeExprStmt, NodeDeferStmt, NodeGoStmt},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		Options: []OptionMetadata{
			{
				Name: "include-tests",
				Summary: "report discarded errors in files whose base name ends in _test.go",
				Kind: OptionBoolean,
				Default: &includeTestsDefault,
			},
			{
				Name: "include-defer",
				Summary: "report discarded errors of calls in defer statements",
				Kind: OptionBoolean,
				Default: &includeDeferDefault,
			},
			{
				Name: "include-go",
				Summary: "report discarded errors of calls in go statements",
				Kind: OptionBoolean,
				Default: &includeGoDefault,
			},
			{
				Name: "exclude-calls",
				Summary: "Go regular expressions, matched case-insensitively against the whole selector text of a call in a defer or go statement, such as resp.Body.Close, or its full function name when the call has no plain selector; a matching call is not reported, and the default is based on golangci-lint's std-error-handling list, tightened to whole-name matches and whole print-style name segments",
				Kind: OptionStrings,
				Default: &excludeCallsDefault,
			},
		},
		KnownLimitations: []string{
			"The rule covers call statements and calls in defer and go statements; errors explicitly assigned to a blank identifier remain outside this rule.",
			"exclude-calls applies only to calls in defer and go statements, so a bare c.Close() statement is still reported with the default list.",
			"Only a call of a declared function or method can be excluded: a call through a function value, such as a func-typed field or variable, is always reported, and so is a call to an unqualified local function, which has no selector to match.",
			"With exclude-calls emptied, a deferred Close of a written *os.File can also be reported by unchecked-file-close.",
			"Known in-memory writers whose error result is documented as always nil are excluded.",
			"Exact standard-library buffered-writer Flush and Close calls are owned by the default correctness rule unchecked-writer-error to avoid duplicate diagnostics.",
			"Test files are excluded by default because fixture-driving calls frequently discard deliberately injected errors; include-tests enables them.",
			"Best-effort calls must be handled explicitly or suppressed with a reason.",
		},
		Examples: []Example{
			{
				Title: "Handle a returned error",
				Incorrect: "persist(value)",
				Correct: "if err := persist(value); err != nil { return err }",
			},
		},
	}
}

func (discardedErrorRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("discarded-error requires complete type information")
	}
	includeTests, found := ctx.BooleanOption("include-tests")
	if !found {
		return nil, fmt.Errorf("discarded-error requires the include-tests option")
	}
	if !includeTests && strings.HasSuffix(filepath.Base(ctx.File().Path()), "_test.go") {
		return nil, nil
	}
	var call *ast.CallExpr
	scheduled := ""
	switch statement := node.(type) {
	case *ast.ExprStmt:
		call, _ = ast.Unparen(statement.X).(*ast.CallExpr)
	case *ast.DeferStmt:
		call, scheduled = statement.Call, "include-defer"
	case *ast.GoStmt:
		call, scheduled = statement.Call, "include-go"
	default:
		return nil, fmt.Errorf(
			"discarded-error requires an expression, defer or go statement",
		)
	}
	if call == nil ||
		infallibleDiscardedCall(ctx.Info(), call) ||
		isWriterFinalizer(ctx, call) {
		return nil, nil
	}
	if scheduled != "" {
		included, found := ctx.BooleanOption(scheduled)
		if !found {
			return nil, fmt.Errorf("discarded-error requires the %s option", scheduled)
		}
		if !included {
			return nil, nil
		}
	}
	signature, _ := types.Unalias(ctx.Info().TypeOf(call.Fun)).(*types.Signature)
	if signature == nil || !tupleIncludesError(signature.Results()) {
		return nil, nil
	}
	if scheduled != "" {
		excluded, err := discardedErrorExcluded(ctx, call)
		if err != nil || excluded {
			return nil, err
		}
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "discarded-error",
			Message: "this call's error result is discarded",
			Range: range_,
			Help: "handle the error explicitly or suppress this best-effort call with a reason",
		},
	}, nil
}

// discardedErrorExcluded reports whether a deferred or spawned call matches
// an exclude-calls pattern. Like errcheck, only a call of a declared
// function or method can be excluded; it is named by its selector text when
// the selector is a chain of identifiers, and otherwise by its function's
// full name. A call through a function value is never excluded.
func discardedErrorExcluded(ctx *TypesContext, call *ast.CallExpr) (bool, error) {
	patterns, found := ctx.StringsOption("exclude-calls")
	if !found {
		return false, fmt.Errorf("discarded-error requires the exclude-calls option")
	}
	compiled, err := discardedErrorExclusions(patterns)
	if err != nil {
		return false, err
	}
	selector, _ := discardedErrorCallee(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false, nil
	}
	function, _ := ctx.Info().ObjectOf(selector.Sel).(*types.Func)
	if function == nil {
		return false, nil
	}
	name := discardedErrorSelectorText(selector)
	if name == "" {
		name = function.FullName()
	}
	for _, pattern := range compiled {
		if pattern.MatchString(name) {
			return true, nil
		}
	}
	return false, nil
}

// discardedErrorCallee strips parentheses and explicit type arguments from
// a call's function expression, as errcheck does, so closeutil.Close[T] is
// named closeutil.Close.
func discardedErrorCallee(expression ast.Expr) ast.Expr {
	for {
		switch typed := expression.(type) {
		case *ast.ParenExpr:
			expression = typed.X
		case *ast.IndexExpr:
			expression = typed.X
		case *ast.IndexListExpr:
			expression = typed.X
		default:
			return expression
		}
	}
}

func discardedErrorExclusions(patterns []string) ([]*regexp.Regexp, error) {
	key := fmt.Sprintf("%q", patterns)
	if cached, ok := discardedErrorExclusionCache.Load(key); ok {
		return cached.([]*regexp.Regexp), nil
	}
	compiled := make([]*regexp.Regexp, 0, len(patterns))
	for _, pattern := range patterns {
		if pattern == "" {
			return nil, fmt.Errorf("discarded-error exclude-calls has an empty entry")
		}
		expression, err := regexp.Compile("(?i)^(?:" + pattern + ")$")
		if err != nil {
			return nil, fmt.Errorf(
				"discarded-error exclude-calls entry %q: %w",
				pattern,
				err,
			)
		}
		compiled = append(compiled, expression)
	}
	discardedErrorExclusionCache.Store(key, compiled)
	return compiled, nil
}

// discardedErrorSelectorText spells a selector whose operand is a chain of
// identifiers, such as resp.Body.Close, and returns "" for any other operand.
func discardedErrorSelectorText(selector *ast.SelectorExpr) string {
	switch operand := selector.X.(type) {
	case *ast.Ident:
		return operand.Name + "." + selector.Sel.Name
	case *ast.SelectorExpr:
		prefix := discardedErrorSelectorText(operand)
		if prefix == "" {
			return ""
		}
		return prefix + "." + selector.Sel.Name
	}
	return ""
}

func tupleIncludesError(results *types.Tuple) bool {
	if results == nil {
		return false
	}
	errorType := types.Universe.Lookup("error").Type().Underlying().(*types.Interface)
	for index := range results.Len() {
		resultType := results.At(index).Type()
		if types.Implements(resultType, errorType) ||
			types.Implements(types.NewPointer(resultType), errorType) {
			return true
		}
	}
	return false
}

func infallibleDiscardedCall(info *types.Info, call *ast.CallExpr) bool {
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return false
	}
	if function, _ := info.ObjectOf(selector.Sel).(*types.Func);
		function != nil && function.Pkg() != nil && function.Pkg().Path() == "fmt" {
		switch function.Name() {
		case "Print", "Printf", "Println", "Fprint", "Fprintf", "Fprintln":
			return true
		}
	}
	selection := info.Selections[selector]
	if selection == nil {
		return false
	}
	function, _ := selection.Obj().(*types.Func)
	if function == nil || function.Pkg() == nil {
		return false
	}
	switch function.Pkg().Path() {
	case "bytes":
		switch function.Name() {
		case "Write", "WriteByte", "WriteRune", "WriteString":
			return namedReceiver(selection.Recv(), "bytes", "Buffer")
		}
	case "strings":
		switch function.Name() {
		case "Write", "WriteByte", "WriteRune", "WriteString":
			return namedReceiver(selection.Recv(), "strings", "Builder")
		}
	}
	return false
}

func namedReceiver(type_ types.Type, packagePath, name string) bool {
	if pointer, ok := types.Unalias(type_).(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj() != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == packagePath &&
		named.Obj().Name() == name
}
