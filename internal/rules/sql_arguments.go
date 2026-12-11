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
		Documentation: "PostgreSQL binds one argument to each $n placeholder. pgx, pgx's database/sql driver and lib/pq reject a query whose highest $n differs from the number of arguments, and database/sql itself checks the driver's parameter count, so the call fails every time it runs. pgx.NamedArgs rewrites @name placeholders and binds a name with no key as NULL without an error, and pgx.StrictNamedArgs fails when a name has no key or a key has no name. This rule reads the constant query text passed to Exec, Query, QueryRow and their Context variants and to Batch.Queue on pgx v5 and v4, pgxpool and database/sql. It reports when the highest $n differs from the number of arguments left after pgx's leading options for that method, when a pgx.NamedArgs literal lacks a key for one of the query's @names, and when a pgx.StrictNamedArgs literal's keys differ from the @names. Names are read the way pgx reads them, after any @ outside quotes and comments, and compared case-sensitively. Named arguments are also checked on wrapper methods with the same signature; positional counts are not, because a wrapper may add its own arguments.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only constant query strings are read; argument lists spread with ... and named arguments held in variables or built with non-constant keys are skipped.",
			"Leading pgx options are not counted as arguments: QueryExecMode and QueryRewriter for Exec, those plus QueryResultFormats and QueryResultFormatsByOID for Query and QueryRow, and QueryRewriter only for Batch.Queue. A call whose leading argument has an interface type, or is a query rewriter other than NamedArgs and StrictNamedArgs, is skipped because it may rewrite the arguments.",
			"A pgx call whose text is one bare word is skipped, because pgx reads it as the name of a prepared statement. A statement name that is not one bare word, such as users.get, is still reported.",
			"A query that declares parameters, such as PREPARE, CREATE FUNCTION or EXPLAIN (GENERIC_PLAN), is not reported when it is sent without arguments. Only the first statement's keyword is read, so such a statement after another one is still reported.",
			"Outside pgx a query with arguments but no $n placeholder is not reported, because database/sql drivers for other databases use ? placeholders, and database/sql calls passing sql.Named arguments are skipped. SQLite also accepts $n and counts distinct names, so a SQLite query that skips a number is reported.",
			"A NamedArgs key with no @name is not reported, because pgx ignores it. A named call whose dollar-quoted body contains @ is skipped, because pgx before v5.13 rewrites names there.",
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
		Documentation: "A query with arguments goes through PostgreSQL's extended protocol, which prepares exactly one statement, so a constant query containing several semicolon-separated statements fails with \"cannot insert multiple commands into a prepared statement\" every time it runs. This rule reads the constant query text passed to Exec, Query, QueryRow and their Context variants and to Batch.Queue on pgx v5 and v4 and pgxpool, and on wrapper methods with the same signature declared in packages that import pgx, and reports when it contains more than one statement and at least one argument is bound. A call that selects the simple protocol, which interpolates the arguments client-side, is not reported; the last exec mode option wins, as in pgx.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only constant query strings are read; semicolons inside comments, string constants, quoted identifiers and dollar-quoted bodies do not separate statements.",
			"A connection configured with the simple protocol as its default exec mode is not seen, so its calls report; pass QueryExecModeSimpleProtocol on the call instead. A query exec mode held in a variable is treated as unknown and the call is skipped.",
			"database/sql calls are not checked, because the driver is unknown and SQLite drivers run several statements with arguments.",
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
	// statementName reports text that is one bare word, which pgx reads as
	// the name of a prepared statement rather than as SQL.
	statementName bool
	// keyword is the first word of the first statement in upper case.
	keyword string
	// pgx reports a method declared by pgx or pgxpool.
	pgx bool
	// databaseSQL reports a database/sql method.
	databaseSQL bool
	// pgxWrapper reports a wrapper method declared in a package that
	// imports pgx, so it is taken to run PostgreSQL through pgx.
	pgxWrapper bool
}

func (sqlPlaceholderMismatchRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return runSQLArgumentRule(
		ctx,
		node,
		"sql-placeholder-mismatch",
		false,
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
		true,
		multiStatementArguments,
		"multi-statement-arguments",
		"send each statement in its own call, or queue them on a pgx.Batch",
	)
}

func runSQLArgumentRule(
	ctx *TypesContext,
	node ast.Node,
	ruleID string,
	readsWrappers bool,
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
	parsed, found, err := parseSQLArgumentCall(ctx, call, readsWrappers)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ruleID, err)
	}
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
// constant and whose arguments can be counted. Only a rule that
// readsWrappers decides pgxWrapper, which reads the import listing.
func parseSQLArgumentCall(
	ctx *TypesContext,
	call *ast.CallExpr,
	readsWrappers bool,
) (sqlArgumentCall, bool, error) {
	info := ctx.Info()
	if call.Ellipsis.IsValid() {
		return sqlArgumentCall{}, false, nil
	}
	index, _, recognized := queryArgument(info, call)
	signature, _ := types.Unalias(info.TypeOf(call.Fun)).(*types.Signature)
	if !recognized ||
		signature == nil ||
		!signature.Variadic() ||
		index != signature.Params().Len() - 2 ||
		index >= len(call.Args) {
		return sqlArgumentCall{}, false, nil
	}
	text, isConstant := constantString(info, call.Args[index])
	if !isConstant {
		return sqlArgumentCall{}, false, nil
	}
	parsed, scanned := scanSQLArguments(text)
	if !scanned {
		return sqlArgumentCall{}, false, nil
	}
	target, _ := resolveMethodCall(info, call)
	parsed.pgx = pgxDeclaredPath(target.path)
	arguments := call.Args[index + 1:]
	if target.path == databaseSQLPackagePath {
		parsed.databaseSQL = true
		return parsed, databaseSQLArguments(info, arguments, &parsed), nil
	}
	if parsed.statementName {
		return sqlArgumentCall{}, false, nil
	}
	if readsWrappers && !parsed.pgx {
		wrapper, err := importsPGX(ctx, call)
		if err != nil {
			return sqlArgumentCall{}, false, err
		}
		parsed.pgxWrapper = wrapper
	}
	return parsed, pgxArguments(info, arguments, &parsed, target.method), nil
}

// scanSQLArguments reads the placeholders and statements of constant SQL
// text. It rejects text the scanner could not read completely.
func scanSQLArguments(text string) (sqlArgumentCall, bool) {
	script := sqlscan.Scan(text)
	if script.Incomplete {
		return sqlArgumentCall{}, false
	}
	parsed := sqlArgumentCall{
		names: make(map[string]bool),
		statements: len(script.Statements),
		statementName: len(script.Tokens) == 1 &&
			script.Tokens[0].Kind == sqlscan.TokenWord,
	}
	if len(script.Statements) > 0 {
		parsed.keyword = script.Statements[0].Keyword
	}
	hidden := make([]bool, len(text))
	for _, token := range script.Comments {
		markHidden(hidden, token)
	}
	for _, token := range script.Tokens {
		switch token.Kind {
		case sqlscan.TokenParameter:
			number, err := strconv.Atoi(token.Text[1:])
			if err != nil {
				return sqlArgumentCall{}, false
			}
			parsed.positional = max(parsed.positional, number)
		case sqlscan.TokenString, sqlscan.TokenQuotedIdentifier:
			markHidden(hidden, token)
		case sqlscan.TokenDollarString:
			// pgx v5 before v5.13, which the private application monorepo
			// pins, rewrites @names inside dollar quotes; the names there
			// are not read, so a call with one is left alone.
			markHidden(hidden, token)
			parsed.hiddenNames = parsed.hiddenNames || strings.Contains(token.Text, "@")
		}
	}
	for offset := 0; offset < len(text); offset++ {
		if text[offset] == '@' && !hidden[offset] {
			if name, ok := pgxNamedArgument(text[offset:]); ok {
				parsed.names[name] = true
			}
		}
	}
	return parsed, true
}

// markHidden marks the bytes of a token whose text pgx's named-argument
// lexer does not read for @names.
func markHidden(hidden []bool, token sqlscan.Token) {
	for offset := token.Start; offset < token.End; offset++ {
		hidden[offset] = true
	}
}

// pgxNamedArgument returns the name pgx.NamedArgs reads after an @: an
// ASCII letter or underscore followed by ASCII letters, digits and
// underscores. pgx reads it wherever the @ appears outside quotes and
// comments, including directly after an operator such as id=@id.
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

// importsPGX reports whether the package declaring the called method
// imports pgx or pgxpool. It reads the go command's listing of that
// package's imports, which includes imports used only in function bodies;
// a package read from export data lists only what its exported API
// mentions. The load lists every package in the analyzed package's
// closure, so a missing listing is an error rather than no imports.
func importsPGX(ctx *TypesContext, call *ast.CallExpr) (bool, error) {
	selector := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	// Every method with a variadic query signature is declared in a package.
	declaring := ctx.Info().Selections[selector].Obj().Pkg()
	imports, listed := ctx.ImportPaths(declaring.Path())
	if !listed {
		return false, fmt.Errorf(
			"the load did not list the imports of %s",
			declaring.Path(),
		)
	}
	return slices.ContainsFunc(imports, pgxDeclaredPath), nil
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

// pgxOptions names the leading argument types pgx consumes as options
// instead of binding them, per method. A wrapper is unknown, so it gets
// every option.
var pgxOptions = map[string]map[string]bool{
	"Exec": {"QueryExecMode": true, "QuerySimpleProtocol": true},
	"Queue": {},
	"Query": pgxQueryOptions,
	"QueryRow": pgxQueryOptions,
}

var pgxQueryOptions = map[string]bool{
	"QueryExecMode": true,
	"QuerySimpleProtocol": true,
	"QueryResultFormats": true,
	"QueryResultFormatsByOID": true,
}

// pgxArguments consumes pgx's leading query options and counts the rest,
// as pgx does: a query rewriter replaces every argument, and the last exec
// mode wins. It rejects calls whose options cannot be read statically.
func pgxArguments(
	info *types.Info,
	arguments []ast.Expr,
	parsed *sqlArgumentCall,
	method string,
) bool {
	options, known := pgxOptions[method]
	if !parsed.pgx || !known {
		options = pgxQueryOptions
	}
	index := 0
options:
	for ; index < len(arguments); index++ {
		argument := arguments[index]
		type_ := info.TypeOf(argument)
		name := pgxTypeName(type_)
		switch {
		case options[name] && name == "QueryExecMode":
			parsed.mode = pgxExecMode(info, argument)
		case options[name] && name == "QuerySimpleProtocol":
			parsed.mode = pgxSimpleProtocol(info, argument)
		case options[name]:
		case name == "NamedArgs" || name == "StrictNamedArgs":
			parsed.rewriter = argument
			parsed.strict = name == "StrictNamedArgs"
		case types.IsInterface(type_) || hasMethod(type_, "RewriteQuery"):
			return false
		default:
			break options
		}
	}
	// With a rewriter, pgx binds the rewriter's values instead of these.
	parsed.arguments = len(arguments) - index
	return true
}

// pgxSimpleProtocol reads a pgx v4 QuerySimpleProtocol argument.
func pgxSimpleProtocol(info *types.Info, argument ast.Expr) sqlExecMode {
	value := info.Types[argument].Value
	switch {
	case value == nil:
		return sqlModeUnknown
	case constant.BoolVal(value):
		return sqlModeSimple
	default:
		return sqlModeExtended
	}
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

// parameterStatements declare parameters instead of binding them: PREPARE,
// CREATE FUNCTION or PROCEDURE bodies, and EXPLAIN (GENERIC_PLAN). Sent
// without arguments, pgx uses the simple protocol and the server reads the
// $n there itself.
var parameterStatements = map[string]bool{"PREPARE": true, "CREATE": true, "EXPLAIN": true}

func placeholderMismatch(info *types.Info, call sqlArgumentCall) (string, bool) {
	if call.rewriter != nil {
		return namedArgumentMismatch(info, call)
	}
	if call.positional == call.arguments ||
		!call.pgx && !call.databaseSQL ||
		call.positional == 0 && !call.pgx ||
		call.arguments == 0 && parameterStatements[call.keyword] {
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
		(call.pgx || call.pgxWrapper || call.rewriter != nil)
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
