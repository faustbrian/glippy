package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strconv"
	"strings"
)

type sentinelErrorComparisonRule struct{}

const useErrorsIsFix = "use-errors-is"

// NewSentinelErrorComparisonRule constructs the rule for errors compared with
// a sentinel by == or != or a switch case instead of errors.Is.
func NewSentinelErrorComparisonRule() Rule {
	return sentinelErrorComparisonRule{}
}

func (sentinelErrorComparisonRule) Metadata() Metadata {
	reportNonSentinelDefault := BooleanOption(false)
	return Metadata{
		ID: "sentinel-error-comparison",
		Summary: "detects errors compared with a sentinel by == or a switch case instead of errors.Is",
		Documentation: "err == ErrNotFound, and a switch on err with case ErrNotFound, match only the sentinel itself. As soon as any layer wraps the error with fmt.Errorf(\"...: %w\", err), the comparison is false and the code silently takes the generic error path. errors.Is follows the wrapping chain and the error's own Is method. This is the comparison check of go-errorlint.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		Options: []OptionMetadata{
			{
				Name: "report-non-sentinel-comparisons",
				Summary: "also report the == and != comparisons and switch cases on errors that go-errorlint reports and the sentinel check does not, without a fix",
				Kind: OptionBoolean,
				Default: &reportNonSentinelDefault,
			},
		},
		Fixes: []FixMetadata{
			{
				Name: useErrorsIsFix,
				Description: "replace the comparison with errors.Is",
				Safety: FixUnsafe,
			},
		},
		KnownLimitations: []string{
			"One operand must have the static type error and the other must name a package-level variable whose type implements error. Comparisons with nil are never reported. Without report-non-sentinel-comparisons, comparisons between two package-level variables and between two other error values, such as err == lastErr, are not reported, nor is a comparison or switch whose error operand is a local variable that can hold only package-level error variables, such as the value of for _, known := range []error{ErrA, ErrB}.",
			"With report-non-sentinel-comparisons, the rule also reports what go-errorlint's comparison check reports beyond that: == and != where either operand has the static type error and neither is nil, such as err == lastErr, err == value with value of type any, r == ErrAbort with r from recover(), a comparison between two package-level variables and the range value above, and every switch case on an error that is not nil. These findings get no fix, because which side is the target of errors.Is is a decision the rule cannot make. The remaining differences from go-errorlint are that test files and As methods are skipped as described below, that every offending switch case is reported rather than the first, that a comparison or case whose operand is a call to fmt.Errorf, errors.New or errors.Join, or a local variable declared from one, is left to fresh-error-comparison, which reports it, that the list of sentinels returned unwrapped is the extended one below, and that comparisons outside function bodies, such as in package-level variable initializers, are not checked. The fresh-operand exclusion relies on fresh-error-comparison being enabled: with it off, or with --only selecting this rule alone, a comparison such as err == fmt.Errorf(...) is reported by neither rule. Like go-errorlint, it does not report operands whose type is a type parameter constrained by error.",
			"Test files are not checked: a test that compares an error with == fails loudly when wrapping is added, and many tests check on purpose that an error is returned unwrapped.",
			"Comparisons inside an Is(error) bool or As(any) bool method, including function literals in it, are not reported, because those methods implement errors.Is and errors.As.",
			"A comparison with io.EOF, io.ErrUnexpectedEOF, bufio.ErrBufferFull, database/sql.ErrNoRows, pgx v5's ErrNoRows, http.ErrServerClosed, context.Canceled, context.DeadlineExceeded and a few other sentinels is not reported when the error comes straight from a function documented to return the sentinel unwrapped, such as io.Reader.Read, (*xml.Decoder).Token, (*sql.Row).Scan, pgx.Row.Scan or context.Context.Err. A local variable counts when the assignment that reaches the comparison in straight-line code is such a call, or, when that assignment cannot be determined because of a loop, a branch, a closure or a goto, when every assignment to it in the function is; a parameter, including one of a function literal, counts only through a reaching assignment in the function, and a variable whose address is taken never counts. The list follows go-errorlint v1.8.0, with pgx v5, encoding/xml, x/net/html and bufio.ErrBufferFull added.",
			"The fix is unsafe because errors.Is also matches wrapped errors and errors whose Is method accepts the sentinel, which is the intended change but a change in behavior. It is offered only for == and != outside switch cases, and is withheld when a comment lies inside the comparison, when errors is dot or blank imported, or when the name the fix would use for the errors package means something else at the comparison.",
		},
		Examples: []Example{
			{
				Title: "Match wrapped errors with errors.Is",
				Incorrect: "if err == ErrNotFound {\n\treturn nil\n}",
				Correct: "if errors.Is(err, ErrNotFound) {\n\treturn nil\n}",
			},
		},
	}
}

func (sentinelErrorComparisonRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"sentinel-error-comparison requires a file and type information",
		)
	}
	reportNonSentinel, found := ctx.BooleanOption("report-non-sentinel-comparisons")
	if !found {
		return nil, fmt.Errorf(
			"sentinel-error-comparison requires the report-non-sentinel-comparisons option",
		)
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var failure error
	errorFunctionScopes(
		info,
		file,
		func(scope errorFunctionScope) {
			if scope.errorMethod || failure != nil {
				return
			}
			comparison := errorComparisonScope{
				ctx: ctx,
				file: file,
				body: scope.body,
				reportNonSentinel: reportNonSentinel,
			}
			if reportNonSentinel {
				comparison.freshLocals = freshErrorLocals(info, scope.body)
			}
			ast.Inspect(
				scope.body,
				func(node ast.Node) bool {
					if failure != nil {
						return false
					}
					var found []Finding
					switch node := node.(type) {
					case *ast.BinaryExpr:
						found, failure = comparison.binaryFindings(node)
					case *ast.SwitchStmt:
						found, failure = comparison.switchFindings(node)
					}
					findings = append(findings, found...)
					return true
				},
			)
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// errorComparisonScope holds what the comparison checks of one function body
// share.
type errorComparisonScope struct {
	ctx *TypesContext
	file *ast.File
	body *ast.BlockStmt
	reportNonSentinel bool
	// freshLocals holds the local variables fresh-error-comparison treats as
	// new error values; it is filled only with report-non-sentinel-comparisons.
	freshLocals map[types.Object]bool
}

func (scope errorComparisonScope) binaryFindings(comparison *ast.BinaryExpr) ([]Finding, error) {
	if comparison.Op != token.EQL && comparison.Op != token.NEQ {
		return nil, nil
	}
	ctx := scope.ctx
	info := ctx.Info()
	value, target := comparison.X, comparison.Y
	sentinel := sentinelError(info, target)
	if sentinel == nil || !hasErrorInterfaceType(info, value) {
		value, target = comparison.Y, comparison.X
		sentinel = sentinelError(info, target)
	}
	if sentinel == nil ||
		!hasErrorInterfaceType(info, value) ||
		sentinelError(info, value) != nil ||
		holdsOnlySentinels(info, scope.body, value) {
		return scope.errorValueFindings(comparison)
	}
	if returnsSentinelUnwrapped(info, scope.body, value, sentinel) {
		return nil, nil
	}
	whole, err := ctx.Range(comparison)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "sentinel-comparison",
		Message: fmt.Sprintf(
			"comparing an error with %s by %s misses wrapped errors",
			sentinel.Name(),
			comparison.Op,
		),
		Range: whole,
		Label: "compared by identity here",
		Help: "use errors.Is to match the sentinel through wrapping",
	}
	fix, err := errorsIsFix(ctx, scope.file, comparison, value, target)
	if err != nil {
		return nil, err
	}
	if fix != nil {
		finding.Fixes = []Fix{*fix}
	}
	return []Finding{finding}, nil
}

// errorValueFindings reports, with report-non-sentinel-comparisons, == or !=
// that go-errorlint's comparison check reports and the sentinel check does
// not: one operand has the static type error and neither is nil. It leaves
// comparisons with a sentinel returned unwrapped, as the sentinel check does,
// and comparisons fresh-error-comparison reports.
func (scope errorComparisonScope) errorValueFindings(
	comparison *ast.BinaryExpr,
) ([]Finding, error) {
	info := scope.ctx.Info()
	if !scope.reportNonSentinel ||
		info.Types[comparison.X].IsNil() ||
		info.Types[comparison.Y].IsNil() ||
		!hasErrorInterfaceType(info, comparison.X) &&
			!hasErrorInterfaceType(info, comparison.Y) ||
		scope.allowedComparison(comparison.X, comparison.Y) {
		return nil, nil
	}
	whole, err := scope.ctx.Range(comparison)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "error-comparison",
			Message: fmt.Sprintf(
				"comparing an error by %s misses wrapped errors",
				comparison.Op,
			),
			Range: whole,
			Label: "compared by identity here",
			Help: "use errors.Is with the error you expect as its target",
		},
	}, nil
}

// allowedComparison reports whether a comparison of two operands is one of a
// sentinel with an error documented to be returned unwrapped, or one that
// fresh-error-comparison reports.
func (scope errorComparisonScope) allowedComparison(left, right ast.Expr) bool {
	info := scope.ctx.Info()
	for _, pair := range [][2]ast.Expr{{left, right}, {right, left}} {
		sentinel := sentinelError(info, pair[1])
		if sentinel != nil &&
			returnsSentinelUnwrapped(info, scope.body, pair[0], sentinel) {
			return true
		}
		if freshErrorOperand(info, scope.freshLocals, pair[0]) &&
			!sameErrorIdentifier(info, pair[0], pair[1]) {
			return true
		}
	}
	return false
}

// freshErrorOperand reports whether an expression is a call that returns a
// new error value or a local variable declared from one, as
// fresh-error-comparison decides.
func freshErrorOperand(
	info *types.Info,
	freshLocals map[types.Object]bool,
	expression ast.Expr,
) bool {
	expression = ast.Unparen(expression)
	if call, ok := expression.(*ast.CallExpr); ok {
		return freshErrorCall(info, call)
	}
	identifier, ok := expression.(*ast.Ident)
	return ok && freshLocals[info.Uses[identifier]]
}

func (scope errorComparisonScope) switchFindings(statement *ast.SwitchStmt) ([]Finding, error) {
	info := scope.ctx.Info()
	if statement.Tag == nil || !hasErrorInterfaceType(info, statement.Tag) {
		return nil, nil
	}
	onlySentinels := holdsOnlySentinels(info, scope.body, statement.Tag)
	if onlySentinels && !scope.reportNonSentinel {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for _, clause := range statement.Body.List {
		clause, ok := clause.(*ast.CaseClause)
		if !ok {
			continue
		}
		for _, expression := range clause.List {
			finding, report := scope.switchCaseFinding(
				statement.Tag,
				expression,
				onlySentinels,
			)
			if !report {
				continue
			}
			range_, err := scope.ctx.Range(expression)
			if err != nil {
				return nil, err
			}
			finding.Range = range_
			findings = append(findings, finding)
		}
	}
	return findings, nil
}

// switchCaseFinding returns the finding for one case expression of a switch
// on an error, without its range, and whether the case is reported.
func (scope errorComparisonScope) switchCaseFinding(
	tag ast.Expr,
	expression ast.Expr,
	onlySentinels bool,
) (Finding, bool) {
	info := scope.ctx.Info()
	sentinel := sentinelError(info, expression)
	if sentinel != nil && !onlySentinels {
		if returnsSentinelUnwrapped(info, scope.body, tag, sentinel) {
			return Finding{}, false
		}
		return Finding{
			MessageKey: "sentinel-switch-case",
			Message: fmt.Sprintf(
				"switch case %s compares the error by == and misses wrapped errors",
				sentinel.Name(),
			),
			Label: "compared by identity here",
			Help: "switch on true with case errors.Is(err, sentinel) instead",
		}, true
	}
	if !scope.reportNonSentinel ||
		info.Types[expression].IsNil() ||
		scope.allowedComparison(tag, expression) {
		return Finding{}, false
	}
	return Finding{
		MessageKey: "error-switch-case",
		Message: fmt.Sprintf(
			"switch case %s compares the error by == and misses wrapped errors",
			types.ExprString(expression),
		),
		Help: "switch on true with case errors.Is(err, target) instead",
	}, true
}

// errorsIsFix rewrites a comparison as errors.Is(value, target), negated for
// !=. It returns nil when the rewrite cannot be offered safely.
func errorsIsFix(
	ctx *TypesContext,
	file *ast.File,
	comparison *ast.BinaryExpr,
	value ast.Expr,
	target ast.Expr,
) (*Fix, error) {
	for _, group := range file.Comments {
		if group.Pos() < comparison.End() && group.End() > comparison.Pos() {
			return nil, nil
		}
	}
	name, ok := errorsPackageName(ctx, file, comparison.Pos())
	if !ok {
		return nil, nil
	}
	whole, err := ctx.Range(comparison)
	if err != nil {
		return nil, err
	}
	valueRange, err := ctx.Range(value)
	if err != nil {
		return nil, err
	}
	targetRange, err := ctx.Range(target)
	if err != nil {
		return nil, err
	}
	text := ctx.File().Bytes()
	replacement := name +
		".Is(" +
		string(text[valueRange.Start:valueRange.End]) +
		", " +
		string(text[targetRange.Start:targetRange.End]) +
		")"
	if comparison.Op == token.NEQ {
		replacement = "!" + replacement
	}
	return &Fix{
		Name: useErrorsIsFix,
		Safety: FixUnsafe,
		Edits: []Edit{{Range: whole, NewText: replacement}},
		RequiredImports: []ImportRequirement{{Path: "errors", Name: name}},
	}, nil
}

// errorsPackageName returns the name under which the file imports, or would
// import, the standard errors package, and whether that name refers to it at
// the position.
func errorsPackageName(ctx *TypesContext, file *ast.File, position token.Pos) (string, bool) {
	name := "errors"
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return "", false
		}
		local := ""
		if spec.Name != nil {
			local = spec.Name.Name
		}
		switch {
		case path == "errors" && (local == "_" || local == "."):
			return "", false
		case path == "errors" && local != "":
			name = local
		case path != "errors" && local == "errors":
			return "", false
		}
	}
	if ctx.Package() == nil {
		return "", false
	}
	scope := ctx.Package().Scope().Innermost(position)
	if scope == nil {
		return "", false
	}
	_, object := scope.LookupParent(name, position)
	if object == nil {
		return name, true
	}
	imported, ok := object.(*types.PkgName)
	return name, ok && imported.Imported().Path() == "errors"
}
