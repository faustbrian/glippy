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
				Summary: "also report == and != between two error values when neither is a package-level sentinel, as go-errorlint does",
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
			"One operand must have the static type error and the other must name a package-level variable whose type implements error. Comparisons with nil and between two package-level variables are not reported. Comparisons between two other error values, such as err == lastErr, are reported only with report-non-sentinel-comparisons, which follows go-errorlint's comparison check; they get no fix, because which side is the target of errors.Is is a decision the rule cannot make. Neither is a local variable that can hold only package-level error variables, such as the value of for _, known := range []error{ErrA, ErrB}.",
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
			ast.Inspect(
				scope.body,
				func(node ast.Node) bool {
					if failure != nil {
						return false
					}
					var found []Finding
					switch node := node.(type) {
					case *ast.BinaryExpr:
						found, failure = sentinelComparisonFindings(
							ctx,
							file,
							scope.body,
							node,
							reportNonSentinel,
						)
					case *ast.SwitchStmt:
						found, failure = sentinelSwitchFindings(
							ctx,
							scope.body,
							node,
						)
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

func sentinelComparisonFindings(
	ctx *TypesContext,
	file *ast.File,
	body *ast.BlockStmt,
	comparison *ast.BinaryExpr,
	reportNonSentinel bool,
) ([]Finding, error) {
	if comparison.Op != token.EQL && comparison.Op != token.NEQ {
		return nil, nil
	}
	info := ctx.Info()
	value, target := comparison.X, comparison.Y
	sentinel := sentinelError(info, target)
	if sentinel == nil || !hasErrorInterfaceType(info, value) {
		value, target = comparison.Y, comparison.X
		sentinel = sentinelError(info, target)
	}
	if sentinel == nil &&
		sentinelError(info, comparison.X) == nil &&
		sentinelError(info, comparison.Y) == nil {
		if !reportNonSentinel {
			return nil, nil
		}
		return errorValueComparisonFindings(ctx, comparison)
	}
	if sentinel == nil ||
		!hasErrorInterfaceType(info, value) ||
		sentinelError(info, value) != nil ||
		holdsOnlySentinels(info, body, value) ||
		returnsSentinelUnwrapped(info, body, value, sentinel) {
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
		Help: "use errors.Is to match the sentinel through wrapping",
	}
	fix, err := errorsIsFix(ctx, file, comparison, value, target)
	if err != nil {
		return nil, err
	}
	if fix != nil {
		finding.Fixes = []Fix{*fix}
	}
	return []Finding{finding}, nil
}

// errorValueComparisonFindings reports == or != between two error values,
// neither nil, when one has the static type error and the other implements
// it, as go-errorlint's comparison check does.
func errorValueComparisonFindings(
	ctx *TypesContext,
	comparison *ast.BinaryExpr,
) ([]Finding, error) {
	info := ctx.Info()
	if info.Types[comparison.X].IsNil() ||
		info.Types[comparison.Y].IsNil() ||
		!(hasErrorInterfaceType(info, comparison.X) && implementsError(info, comparison.Y) ||
			hasErrorInterfaceType(info, comparison.Y) && implementsError(info, comparison.X)) {
		return nil, nil
	}
	whole, err := ctx.Range(comparison)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "error-comparison",
			Message: fmt.Sprintf(
				"comparing two error values by %s misses wrapped errors",
				comparison.Op,
			),
			Range: whole,
			Help: "use errors.Is with the error you expect as its target",
		},
	}, nil
}

func implementsError(info *types.Info, expression ast.Expr) bool {
	type_ := info.TypeOf(expression)
	return type_ != nil &&
		types.Implements(type_, types.Universe.Lookup("error").Type().Underlying().(*types.Interface))
}

func sentinelSwitchFindings(
	ctx *TypesContext,
	body *ast.BlockStmt,
	statement *ast.SwitchStmt,
) ([]Finding, error) {
	info := ctx.Info()
	if statement.Tag == nil ||
		!hasErrorInterfaceType(info, statement.Tag) ||
		holdsOnlySentinels(info, body, statement.Tag) {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for _, clause := range statement.Body.List {
		clause, ok := clause.(*ast.CaseClause)
		if !ok {
			continue
		}
		for _, expression := range clause.List {
			sentinel := sentinelError(info, expression)
			if sentinel == nil ||
				returnsSentinelUnwrapped(info, body, statement.Tag, sentinel) {
				continue
			}
			range_, err := ctx.Range(expression)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "sentinel-switch-case",
					Message: fmt.Sprintf(
						"switch case %s compares the error by == and misses wrapped errors",
						sentinel.Name(),
					),
					Range: range_,
					Help: "switch on true with case errors.Is(err, sentinel) instead",
				},
			)
		}
	}
	return findings, nil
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
