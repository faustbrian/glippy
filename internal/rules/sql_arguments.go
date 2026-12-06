package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"slices"
	"strconv"
	"strings"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

type sqlPlaceholderMismatchRule struct{}

type sqlMultiStatementArgumentsRule struct{}

// NewSQLPlaceholderMismatchRule constructs the rule that compares query
// placeholders with the arguments passed.
func NewSQLPlaceholderMismatchRule() Rule {
	return sqlPlaceholderMismatchRule{}
}

// NewSQLMultiStatementArgumentsRule constructs the rule that reports
// multi-statement queries sent with arguments.
func NewSQLMultiStatementArgumentsRule() Rule {
	return sqlMultiStatementArgumentsRule{}
}

func (sqlPlaceholderMismatchRule) Metadata() Metadata {
	return Metadata{
		ID: "sql-placeholder-mismatch",
		Summary: "detects constant queries whose placeholders do not match the arguments passed",
		Documentation: "PostgreSQL binds one argument to each $n placeholder. pgx v5, pgx's database/sql driver and lib/pq reject a query whose highest $n differs from the number of arguments, so the call fails every time it runs. pgx.NamedArgs rewrites @name placeholders and binds a name with no key as NULL without an error, and pgx.StrictNamedArgs fails when a name has no key or a key has no name. This rule reads the constant query text passed to Exec, Query, QueryRow and their Context variants and to Batch.Queue, on pgx, pgxpool, database/sql and any wrapper with the same signature. It reports when the highest $n differs from the number of arguments after pgx's leading query options, when a pgx.NamedArgs literal lacks a key for one of the query's @names, and when a pgx.StrictNamedArgs literal's keys differ from the @names. Names are compared case-sensitively, as pgx does. Placeholders inside comments, string constants, quoted identifiers and dollar-quoted bodies are ignored.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only constant query strings are read; argument lists spread with ... and named arguments held in variables or built with non-constant keys are skipped.",
			"Leading pgx query options such as QueryExecMode and QueryResultFormats are not counted as arguments. A call whose first argument has an interface type, or is a query rewriter other than NamedArgs and StrictNamedArgs, is skipped because it may rewrite the arguments.",
			"Outside pgx a query with arguments but no $n placeholder is not reported, because database/sql drivers for other databases use ? placeholders, and database/sql calls passing sql.Named arguments are skipped.",
			"A NamedArgs key with no @name is not reported, because pgx ignores it.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Pass one argument per placeholder",
				Incorrect: "pool.Exec(ctx, \"UPDATE t SET a = $1, b = $2 WHERE id = $3\", a, b)",
				Correct: "pool.Exec(ctx, \"UPDATE t SET a = $1, b = $2 WHERE id = $3\", a, b, id)",
			},
		},
	}
}

func (sqlMultiStatementArgumentsRule) Metadata() Metadata {
	return Metadata{
		ID: "sql-multi-statement-arguments",
		Summary: "detects constant queries with several statements sent with arguments",
		Documentation: "A query with arguments goes through PostgreSQL's extended protocol, which prepares exactly one statement, so a constant query containing several semicolon-separated statements fails with \"cannot insert multiple commands into a prepared statement\" every time it runs. This rule reads the constant query text passed to Exec, Query, QueryRow and their Context variants and to Batch.Queue, on pgx, pgxpool, database/sql and any wrapper with the same signature, and reports when it contains more than one statement and at least one argument is bound. A call that selects pgx.QueryExecModeSimpleProtocol, which interpolates the arguments client-side, is not reported. Outside pgx a query is read as PostgreSQL only when it uses a $n placeholder.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only constant query strings are read; semicolons inside comments, string constants, quoted identifiers and dollar-quoted bodies do not separate statements.",
			"A connection configured with the simple protocol as its default exec mode is not seen, so such calls report. A query exec mode held in a variable is treated as unknown and the call is skipped.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Send one statement per call",
				Incorrect: "tx.Exec(ctx, \"DELETE FROM a WHERE id = $1; DELETE FROM b WHERE id = $1\", id)",
				Correct: "tx.Exec(ctx, \"DELETE FROM a WHERE id = $1\", id)\ntx.Exec(ctx, \"DELETE FROM b WHERE id = $1\", id)",
			},
		},
	}
}

// sqlExecMode is what a call's leading pgx options say about the protocol.
type sqlExecMode uint8

const (
	// sqlModeDefault means no mode option was passed.
	sqlModeDefault sqlExecMode = iota
	// sqlModeExtended means a constant mode other than the simple protocol.
	sqlModeExtended
	// sqlModeSimple means the simple protocol was selected.
	sqlModeSimple
	// sqlModeUnknown means a mode option whose value is not constant.
	sqlModeUnknown
)

// sqlArgumentCall is a query method call with constant SQL text.
type sqlArgumentCall struct {
	// positional is the highest $n placeholder, or zero.
	positional int
	// names holds the @name placeholders pgx.NamedArgs would rewrite.
	names map[string]bool
	// hiddenNames reports an @ inside a dollar-quoted body, where pgx
	// rewrites names the scanner does not see.
	hiddenNames bool
	// statements counts the non-empty statements.
	statements int
	// arguments counts the bound arguments after the leading options.
	arguments int
	// rewriter is the NamedArgs or StrictNamedArgs argument, or nil.
	rewriter ast.Expr
	strict bool
	mode sqlExecMode
	// pgx reports a method declared by pgx or pgxpool.
	pgx bool
}

func (sqlPlaceholderMismatchRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runSQLArgumentRule(
		ctx,
		node,
		"sql-placeholder-mismatch",
		func(call sqlArgumentCall) (string, bool) {
			return placeholderMismatch(ctx.Info(), call)
		},
		"placeholder-mismatch",
		"pass exactly one argument per placeholder, and one named argument per @name",
	)
}

func (sqlMultiStatementArgumentsRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	return runSQLArgumentRule(
		ctx,
		node,
		"sql-multi-statement-arguments",
		multiStatementArguments,
		"multi-statement-arguments",
		"send each statement in its own call, or queue them on a pgx.Batch",
	)
}

func runSQLArgumentRule(
	ctx *TypesContext,
	node ast.Node,
	ruleID string,
	check func(sqlArgumentCall) (string, bool),
	messageKey string,
	help string,
) ([]Finding, error) {
	call, isCall := node.(*ast.CallExpr)
	if !isCall || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a call expression with type information",
			ruleID,
		)
	}
	parsed, found := parseSQLArgumentCall(ctx.Info(), call)
	if !found {
		return nil, nil
	}
	message, report := check(parsed)
	if !report {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{{MessageKey: messageKey, Message: message, Range: range_, Help: help}}, nil
}

// parseSQLArgumentCall reads a recognized query call whose SQL text is a
// constant and whose arguments can be counted.
func parseSQLArgumentCall(info *types.Info, call *ast.CallExpr) (sqlArgumentCall, bool) {
	if call.Ellipsis.IsValid() {
		return sqlArgumentCall{}, false
	}
	index, _, recognized := queryArgument(info, call)
	signature, _ := types.Unalias(info.TypeOf(call.Fun)).(*types.Signature)
	if !recognized ||
		signature == nil ||
		!signature.Variadic() ||
		index != signature.Params().Len() - 2 ||
		index >= len(call.Args) {
		return sqlArgumentCall{}, false
	}
	text, isConstant := constantString(info, call.Args[index])
	if !isConstant {
		return sqlArgumentCall{}, false
	}
	parsed, scanned := scanSQLArguments(text)
	if !scanned {
		return sqlArgumentCall{}, false
	}
	target, _ := resolveMethodCall(info, call)
	parsed.pgx = pgxDeclaredPath(target.path)
	arguments := call.Args[index + 1:]
	if target.path == databaseSQLPackagePath {
		return parsed, databaseSQLArguments(info, arguments, &parsed)
	}
	return parsed, pgxArguments(info, arguments, &parsed)
}

// scanSQLArguments reads the placeholders and statements of constant SQL
// text. It rejects text the scanner could not read completely.
func scanSQLArguments(text string) (sqlArgumentCall, bool) {
	script := sqlscan.Scan(text)
	if script.Incomplete {
		return sqlArgumentCall{}, false
	}
	parsed := sqlArgumentCall{names: make(map[string]bool), statements: len(script.Statements)}
	for _, token := range script.Tokens {
		switch token.Kind {
		case sqlscan.TokenParameter:
			number, err := strconv.Atoi(token.Text[1:])
			if err != nil {
				return sqlArgumentCall{}, false
			}
			parsed.positional = max(parsed.positional, number)
		case sqlscan.TokenNamedParameter:
			if name, ok := pgxNamedArgument(token.Text); ok {
				parsed.names[name] = true
			}
		case sqlscan.TokenDollarString:
			// pgx's named-argument lexer does not know dollar quotes and
			// rewrites @names inside them, which the scanner skips.
			parsed.hiddenNames = parsed.hiddenNames || strings.Contains(token.Text, "@")
		}
	}
	return parsed, true
}

// pgxNamedArgument returns the name pgx.NamedArgs reads from a @name token:
// an ASCII letter or underscore followed by ASCII letters, digits and
// underscores.
func pgxNamedArgument(text string) (string, bool) {
	name := text[1:]
	end := 0
	for end < len(name) &&
		(asciiLetter(name[end]) ||
			name[end] == '_' ||
			end > 0 && '0' <= name[end] && name[end] <= '9') {
		end++
	}
	return name[:end], end > 0
}

func asciiLetter(character byte) bool {
	return 'a' <= character && character <= 'z' || 'A' <= character && character <= 'Z'
}

func pgxDeclaredPath(path string) bool {
	for _, prefix := range []string{pgxPackagePath, pgxV4PackagePath} {
		if path == prefix || strings.HasPrefix(path, prefix + "/") {
			return true
		}
	}
	return false
}

const pgxV4PackagePath = "github.com/jackc/pgx/v4"

// databaseSQLArguments counts database/sql arguments. Calls passing
// sql.Named or pgx types are skipped: the driver decides how they bind.
func databaseSQLArguments(info *types.Info, arguments []ast.Expr, parsed *sqlArgumentCall) bool {
	for _, argument := range arguments {
		named, _ := types.Unalias(info.TypeOf(argument)).(*types.Named)
		if named != nil &&
			named.Obj().Pkg() != nil &&
			(pgxDeclaredPath(named.Obj().Pkg().Path()) ||
				named.Obj().Pkg().Path() == databaseSQLPackagePath &&
					named.Obj().Name() == "NamedArg") {
			return false
		}
	}
	parsed.arguments = len(arguments)
	return true
}

// pgxArguments consumes pgx's leading query options and counts the rest,
// as pgx does. It rejects calls whose options cannot be read statically.
func pgxArguments(info *types.Info, arguments []ast.Expr, parsed *sqlArgumentCall) bool {
	for len(arguments) > 0 {
		argument := arguments[0]
		type_ := info.TypeOf(argument)
		name := pgxTypeName(type_)
		switch {
		case name == "QueryExecMode":
			parsed.mode = max(parsed.mode, pgxExecMode(info, argument))
		case name == "QuerySimpleProtocol":
			value := info.Types[argument].Value
			switch {
			case value == nil:
				parsed.mode = sqlModeUnknown
			case constant.BoolVal(value):
				parsed.mode = max(parsed.mode, sqlModeSimple)
			}
		case name == "QueryResultFormats" || name == "QueryResultFormatsByOID":
		case name == "NamedArgs" || name == "StrictNamedArgs":
			parsed.rewriter = argument
			parsed.strict = name == "StrictNamedArgs"
			// pgx replaces every argument with the rewriter's values.
			return true
		case types.IsInterface(type_) || hasMethod(type_, "RewriteQuery"):
			return false
		default:
			parsed.arguments = len(arguments)
			return true
		}
		arguments = arguments[1:]
	}
	return true
}

// pgxTypeName returns the name of a type declared in pgx's root package,
// or an empty string.
func pgxTypeName(type_ types.Type) string {
	named, _ := types.Unalias(type_).(*types.Named)
	if named == nil || named.Obj().Pkg() == nil {
		return ""
	}
	switch named.Obj().Pkg().Path() {
	case pgxPackagePath, pgxV4PackagePath:
		return named.Obj().Name()
	}
	return ""
}

// pgxExecMode reads a constant pgx.QueryExecMode argument.
func pgxExecMode(info *types.Info, argument ast.Expr) sqlExecMode {
	var identifier *ast.Ident
	switch value := ast.Unparen(argument).(type) {
	case *ast.Ident:
		identifier = value
	case *ast.SelectorExpr:
		identifier = value.Sel
	}
	object, isConstant := info.ObjectOf(identifier).(*types.Const)
	switch {
	case identifier == nil || !isConstant:
		return sqlModeUnknown
	case object.Name() == "QueryExecModeSimpleProtocol":
		return sqlModeSimple
	default:
		return sqlModeExtended
	}
}

func hasMethod(type_ types.Type, name string) bool {
	object, _, _ := types.LookupFieldOrMethod(type_, true, nil, name)
	_, isFunc := object.(*types.Func)
	return isFunc
}

func placeholderMismatch(info *types.Info, call sqlArgumentCall) (string, bool) {
	if call.rewriter != nil {
		return namedArgumentMismatch(info, call)
	}
	if call.positional == call.arguments || call.positional == 0 && !call.pgx {
		return "", false
	}
	if call.positional == 0 {
		return fmt.Sprintf(
			"query has no placeholders but %d arguments are passed",
			call.arguments,
		), true
	}
	return fmt.Sprintf(
		"query uses placeholders up to $%d but %d arguments are passed",
		call.positional,
		call.arguments,
	), true
}

func namedArgumentMismatch(info *types.Info, call sqlArgumentCall) (string, bool) {
	literal, isLiteral := ast.Unparen(call.rewriter).(*ast.CompositeLit)
	if !isLiteral || call.hiddenNames || call.positional != 0 {
		return "", false
	}
	keys := make(map[string]bool, len(literal.Elts))
	for _, element := range literal.Elts {
		key, isConstant := constantString(info, element.(*ast.KeyValueExpr).Key)
		if !isConstant {
			return "", false
		}
		keys[key] = true
	}
	missing := sortedDifference(call.names, keys)
	if !call.strict {
		if len(missing) == 0 {
			return "", false
		}
		return fmt.Sprintf(
			"pgx.NamedArgs has no key for %s, so pgx binds NULL",
			namedList(missing),
		), true
	}
	unused := sortedDifference(keys, call.names)
	if len(missing) == 0 && len(unused) == 0 {
		return "", false
	}
	return fmt.Sprintf(
		"pgx.StrictNamedArgs keys do not match the query's @names: missing %s, unused %s",
		namedList(missing),
		namedList(unused),
	), true
}

func multiStatementArguments(call sqlArgumentCall) (string, bool) {
	bound := call.arguments
	if call.rewriter != nil {
		bound = len(call.names)
		if call.hiddenNames {
			bound = 1
		}
	}
	report := call.statements > 1 &&
		bound > 0 &&
		(call.mode == sqlModeDefault || call.mode == sqlModeExtended) &&
		(call.pgx || call.rewriter != nil || call.positional > 0)
	return fmt.Sprintf(
		"query with %d statements is sent with arguments, which the extended protocol rejects",
		call.statements,
	), report
}

func sortedDifference(left, right map[string]bool) []string {
	result := make([]string, 0)
	for key := range left {
		if !right[key] {
			result = append(result, key)
		}
	}
	slices.Sort(result)
	return result
}

func namedList(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return "@" + strings.Join(values, ", @")
}
