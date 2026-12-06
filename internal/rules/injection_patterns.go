package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strconv"
	"strings"

	"github.com/faustbrian/glippy/internal/sqlscan"
	"golang.org/x/tools/go/types/typeutil"
)

type unescapedLikePatternRule struct{}

// NewUnescapedLikePatternRule constructs the rule for request input placed
// into a LIKE pattern next to wildcards without escaping its own wildcards.
func NewUnescapedLikePatternRule() Rule {
	return unescapedLikePatternRule{}
}

func (unescapedLikePatternRule) Metadata() Metadata {
	return securityMetadata(
		"unescaped-like-pattern",
		"detects request input placed into a LIKE pattern without escaping its wildcards",
		"In a SQL LIKE or ILIKE pattern, % matches any text and _ any one character. A search that wraps request input in wildcards, as in '%' || $1 || '%' or a parameter built as \"%\" + q + \"%\", lets the client send % or _ of its own: a single % matches every row, which can expose data the search was meant to narrow and makes the query scan the whole table. Escape \\, % and _ in the input before adding the wildcards, for example with strings.NewReplacer(`\\`, `\\\\`, `%`, `\\%`, `_`, `\\_`), or match with = when wildcards are not needed.",
		[]NodeKind{NodeFuncDecl},
		[]string{
			"The query is a constant SQL argument of a call that querySources recognizes. Each LIKE or ILIKE pattern is read with sqlscan: its parameters ($n or ?) and constant strings, joined with ||, through function calls such as lower(...), and casts. A parameter is reported when its argument derives from a *http.Request parameter of the function, followed as in path-traversal-flow, and wildcards are added around it: a % in a constant string of the SQL pattern, or a constant containing % in the Go expression of the argument.",
			"A value passed through strings.ReplaceAll or strings.Replace that replaces %, _ or \\, a strings.Replacer, or any function outside fmt, strings, path, path/filepath and net/url counts as escaped. A pattern taken from the request as a whole, without added wildcards, is not reported, since the caller may mean to accept wildcards.",
			"Arguments spread with args... and queries built at run time are not followed.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Escape the wildcards before adding your own",
			Incorrect: "rows, err := conn.Query(ctx, \"SELECT id FROM users WHERE name ILIKE $1\", \"%\"+r.FormValue(\"q\")+\"%\")",
			Correct: "q := likeEscaper.Replace(r.FormValue(\"q\"))\nrows, err := conn.Query(ctx, \"SELECT id FROM users WHERE name ILIKE $1\", \"%\"+q+\"%\")",
		},
	)
}

func (unescapedLikePatternRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"unescaped-like-pattern requires a function declaration and type information",
		)
	}
	if declaration.Body == nil || isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	if !hasUntrustedSources(info, declaration.Type.Params, declaration.Body) {
		return nil, nil
	}
	input := newUntrustedInput(
		info,
		declaration.Type.Params,
		declaration.Body,
		taintPolicy{ends: likeEscaped},
	)
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || failure != nil {
				return failure == nil
			}
			for _, argument := range likePatternArguments(input, call) {
				range_, err := ctx.Range(argument)
				if err != nil {
					failure = err
					return false
				}
				findings = append(
					findings,
					Finding{
						MessageKey: "unescaped-like-pattern",
						Message: "request input is placed into a LIKE pattern next to wildcards, so a % or _ in it matches more than intended",
						Range: range_,
						Help: "escape \\, % and _ in the input before adding wildcards",
					},
				)
			}
			return true
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// likeEscaped reports whether a call escapes LIKE wildcards: strings.Replace
// or strings.ReplaceAll of a constant containing %, _ or \.
func likeEscaped(t *untrustedInput, call *ast.CallExpr, function *types.Func) bool {
	if function.Pkg() == nil || function.Pkg().Path() != "strings" || len(call.Args) < 2 {
		return false
	}
	if function.Name() != "Replace" && function.Name() != "ReplaceAll" {
		return false
	}
	value := t.info.Types[ast.Unparen(call.Args[1])].Value
	return value != nil &&
		value.Kind() == constant.String &&
		strings.ContainsAny(constant.StringVal(value), `%_\`)
}

// likePatternArguments returns the request-derived arguments of call's
// constant SQL that sit in a LIKE or ILIKE pattern with added wildcards.
func likePatternArguments(input *untrustedInput, call *ast.CallExpr) []ast.Expr {
	info := input.info
	index, _, ok := queryArgument(info, call)
	if !ok || index >= len(call.Args) || call.Ellipsis.IsValid() {
		return nil
	}
	value := info.Types[ast.Unparen(call.Args[index])].Value
	if value == nil || value.Kind() != constant.String {
		return nil
	}
	tokens := make([]sqlscan.Token, 0)
	for _, token := range sqlscan.Tokenize(constant.StringVal(value)) {
		if !token.Comment() {
			tokens = append(tokens, token)
		}
	}
	questions := 0
	ordinal := map[int]int{}
	for position, token := range tokens {
		if token.Kind == sqlscan.TokenOperator && token.Text == "?" {
			questions++
			ordinal[position] = questions
		}
	}
	found := make([]ast.Expr, 0)
	for position, token := range tokens {
		if !token.Is("LIKE") && !token.Is("ILIKE") {
			continue
		}
		parameters, wildcards := likePattern(tokens, position + 1)
		for _, parameter := range parameters {
			number := ordinal[parameter]
			if text := tokens[parameter].Text; strings.HasPrefix(text, "$") {
				number, _ = strconv.Atoi(text[1:])
			}
			if number < 1 || index + number >= len(call.Args) {
				continue
			}
			argument := call.Args[index + number]
			if input.kind(argument) & (taintRequest | taintRequestPath) == 0 ||
				!wildcards && !addsWildcard(input, argument, 0) {
				continue
			}
			found = append(found, argument)
		}
	}
	return found
}

// likePattern reads the pattern expression that starts at tokens[start]:
// parameters, constant strings, || operators, casts, and function calls,
// and returns the positions of its parameters and whether a constant string
// in it holds a %.
func likePattern(tokens []sqlscan.Token, start int) ([]int, bool) {
	parameters := make([]int, 0)
	wildcards := false
	depth := 0
	for position := start; position < len(tokens); position++ {
		token := tokens[position]
		switch {
		case token.Kind == sqlscan.TokenParameter,
			token.Kind == sqlscan.TokenOperator && token.Text == "?":
			parameters = append(parameters, position)
		case token.Kind == sqlscan.TokenString, token.Kind == sqlscan.TokenDollarString:
			wildcards = wildcards || strings.Contains(token.Text, "%")
		case token.Kind == sqlscan.TokenOperator && token.Text == "||":
		case token.Kind == sqlscan.TokenCast:
			position++
		case token.Kind == sqlscan.TokenLeftParen:
			depth++
		case token.Kind == sqlscan.TokenRightParen:
			if depth == 0 {
				return parameters, wildcards
			}
			depth--
		case token.Kind == sqlscan.TokenComma && depth > 0:
		case token.Kind == sqlscan.TokenWord &&
			position + 1 < len(tokens) &&
			tokens[position + 1].Kind == sqlscan.TokenLeftParen:
		default:
			if depth == 0 {
				return parameters, wildcards
			}
		}
	}
	return parameters, wildcards
}

// addsWildcard reports whether a Go argument expression adds a % around
// its value: a constant containing % in a concatenation or fmt.Sprintf,
// directly or through a local variable assigned once.
func addsWildcard(input *untrustedInput, expression ast.Expr, depth int) bool {
	info := input.info
	expression = ast.Unparen(expression)
	if depth > 4 {
		return false
	}
	if value := info.Types[expression].Value; value != nil {
		return value.Kind() == constant.String &&
			strings.Contains(constant.StringVal(value), "%")
	}
	switch current := expression.(type) {
	case *ast.BinaryExpr:
		return current.Op == token.ADD &&
			(addsWildcard(input, current.X, depth + 1) ||
				addsWildcard(input, current.Y, depth + 1))
	case *ast.CallExpr:
		function, _ := typeutil.Callee(info, current).(*types.Func)
		if function == nil ||
			function.Pkg() == nil ||
			function.Pkg().Path() != "fmt" ||
			function.Name() != "Sprintf" ||
			len(current.Args) == 0 {
			return false
		}
		format := info.Types[ast.Unparen(current.Args[0])].Value
		return format != nil &&
			format.Kind() == constant.String &&
			strings.Contains(
				strings.ReplaceAll(constant.StringVal(format), "%%", "\x00"),
				"\x00",
			)
	case *ast.Ident:
		list := input.assignments[info.Uses[current]]
		return len(list) == 1 &&
			list[0].value != nil &&
			addsWildcard(input, list[0].value, depth + 1)
	}
	return false
}

type csvFormulaInjectionRule struct {
	// request selects request-csv-formula-injection, which reports only
	// cells derived from request input.
	request bool
}

// NewCSVFormulaInjectionRule constructs the opt-in rule for CSV cells that
// are not neutralized against spreadsheet formulas.
func NewCSVFormulaInjectionRule() Rule {
	return csvFormulaInjectionRule{}
}

// NewRequestCSVFormulaInjectionRule constructs the rule for request input
// written as a CSV cell without neutralizing a leading formula character.
func NewRequestCSVFormulaInjectionRule() Rule {
	return csvFormulaInjectionRule{request: true}
}

const csvFormulaDocumentation = "A spreadsheet opening a CSV file treats a cell that starts with =, +, -, @, a tab, or a carriage return as a formula. A cell taken from user data, such as a shipment reference or a customer name, can therefore run a formula on the machine of whoever opens the export: DDE commands in older Excel, or HYPERLINK and WEBSERVICE calls that send other cells to another site. OWASP's CSV injection guidance is to prefix such cells with a single quote and to quote every cell, or to strip the leading character."

var csvFormulaShared = []string{
	"Cells are the elements of a []string literal passed to (*csv.Writer).Write, directly or through a local variable assigned once, and of [][]string literals passed to WriteAll. A record built with append, or passed in from elsewhere, is not followed.",
	"A cell counts as neutralized when it is a constant, a strconv result, a concatenation or fmt.Sprintf whose leading constant text is not empty and does not start with a formula character, or the result of a function outside fmt, strings, path, path/filepath and net/url, which is taken to be a sanitizer. A numeric value formatted with strconv can start with - but is a number, not a formula.",
	"Test files are not reported.",
	"Generated files and packages with type errors are excluded.",
}

func (rule csvFormulaInjectionRule) Metadata() Metadata {
	if rule.request {
		return securityMetadata(
			"request-csv-formula-injection",
			"detects request input written as a CSV cell without neutralizing formulas",
			csvFormulaDocumentation +
				" This rule reports cells derived from a *http.Request parameter of the function, followed as in path-traversal-flow; csv-formula-injection reports every unneutralized cell for a codebase that opts in.",
			[]NodeKind{NodeFuncDecl},
			append(
				[]string{
					"Only cells derived from request input in the same function are reported; data read back from a database or another service is not followed, which is the common export path and is covered by the opt-in csv-formula-injection.",
					"csv-formula-injection also reports these cells; enabling both reports such a cell twice.",
				},
				csvFormulaShared...,
			),
			Example{
				Title: "Neutralize a leading formula character",
				Incorrect: "_ = w.Write([]string{r.FormValue(\"reference\")})",
				Correct: "_ = w.Write([]string{neutralizeCSV(r.FormValue(\"reference\"))})",
			},
		)
	}
	metadata := securityMetadata(
		"csv-formula-injection",
		"detects CSV cells written without neutralizing spreadsheet formulas",
		csvFormulaDocumentation +
			" This opt-in rule reports every cell that is not neutralized, because the rule cannot tell which stored values came from users.",
		[]NodeKind{NodeFuncDecl},
		csvFormulaShared,
		Example{
			Title: "Neutralize a leading formula character",
			Incorrect: "_ = w.Write([]string{shipment.Reference, shipment.Recipient})",
			Correct: "_ = w.Write([]string{neutralizeCSV(shipment.Reference), neutralizeCSV(shipment.Recipient)})",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (rule csvFormulaInjectionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			rule.Metadata().ID,
		)
	}
	if declaration.Body == nil || isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	if rule.request && !hasUntrustedSources(info, declaration.Type.Params, declaration.Body) {
		return nil, nil
	}
	input := newUntrustedInput(info, declaration.Type.Params, declaration.Body, taintPolicy{})
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || failure != nil {
				return failure == nil
			}
			for _, cell := range csvCells(input, call) {
				if csvNeutralized(info, cell) ||
					rule.request &&
						input.kind(cell) &
							(taintRequest | taintRequestPath) ==
							0 {
					continue
				}
				range_, err := ctx.Range(cell)
				if err != nil {
					failure = err
					return false
				}
				key := "csv-formula-injection"
				message := "this CSV cell is written without neutralizing a leading =, +, -, or @, so a spreadsheet can run it as a formula"
				if rule.request {
					key = "request-csv-formula-injection"
					message = "request input is written as a CSV cell without neutralizing a leading =, +, -, or @, so a spreadsheet can run it as a formula"
				}
				findings = append(
					findings,
					Finding{
						MessageKey: key,
						Message: message,
						Range: range_,
						Help: "prefix a cell that starts with =, +, -, @, a tab or a carriage return with a single quote",
					},
				)
			}
			return true
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// csvCells returns the cells a call writes when it is (*csv.Writer).Write
// or WriteAll with a literal record.
func csvCells(input *untrustedInput, call *ast.CallExpr) []ast.Expr {
	info := input.info
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != "encoding/csv" ||
		len(call.Args) != 1 {
		return nil
	}
	literal := func(expression ast.Expr) *ast.CompositeLit {
		expression = ast.Unparen(expression)
		if identifier, ok := expression.(*ast.Ident); ok {
			list := input.assignments[info.Uses[identifier]]
			if len(list) != 1 || list[0].value == nil {
				return nil
			}
			expression = ast.Unparen(list[0].value)
		}
		composite, _ := expression.(*ast.CompositeLit)
		return composite
	}
	record := literal(call.Args[0])
	if record == nil {
		return nil
	}
	switch function.Name() {
	case "Write":
		return record.Elts
	case "WriteAll":
		cells := make([]ast.Expr, 0)
		for _, row := range record.Elts {
			if inner, ok := ast.Unparen(row).(*ast.CompositeLit); ok {
				cells = append(cells, inner.Elts...)
			}
		}
		return cells
	}
	return nil
}

// csvNeutralized reports whether a CSV cell cannot start with a formula
// character supplied by data.
func csvNeutralized(info *types.Info, cell ast.Expr) bool {
	cell = ast.Unparen(cell)
	if value := info.Types[cell].Value; value != nil {
		return true
	}
	switch current := cell.(type) {
	case *ast.BinaryExpr:
		return safeCSVPrefix(info, current.X)
	case *ast.CallExpr:
		function, _ := typeutil.Callee(info, current).(*types.Func)
		if function == nil || function.Pkg() == nil {
			return false
		}
		if signature, _ := function.Type().(*types.Signature);
			signature != nil && signature.Recv() != nil {
			return false
		}
		switch function.Pkg().Path() {
		case "strconv":
			return true
		case "fmt":
			if function.Name() != "Sprintf" || len(current.Args) == 0 {
				return false
			}
			value := info.Types[ast.Unparen(current.Args[0])].Value
			if value == nil || value.Kind() != constant.String {
				return false
			}
			format := constant.StringVal(value)
			return format != "" &&
				(numericVerbFirst(format) ||
					format[0] != '%' && !formulaStart(format[0]))
		case "strings", "path", "path/filepath", "net/url":
			return false
		}
		return true
	}
	return false
}

// safeCSVPrefix reports whether the leading operand of a concatenation is
// constant text that does not start with a formula character, or itself
// such a concatenation.
func safeCSVPrefix(info *types.Info, operand ast.Expr) bool {
	operand = ast.Unparen(operand)
	if binary, ok := operand.(*ast.BinaryExpr); ok && binary.Op == token.ADD {
		return safeCSVPrefix(info, binary.X)
	}
	value := info.Types[operand].Value
	if value == nil || value.Kind() != constant.String {
		return false
	}
	text := constant.StringVal(value)
	return text != "" && !formulaStart(text[0])
}

func formulaStart(character byte) bool {
	return strings.IndexByte("=+-@\t\r", character) >= 0
}

// numericVerbFirst reports whether format starts with a numeric verb such
// as %d or %.3f, whose output is a number even when it starts with -.
func numericVerbFirst(format string) bool {
	if !strings.HasPrefix(format, "%") {
		return false
	}
	index := 1
	for index < len(format) && strings.IndexByte("+-# 0123456789.", format[index]) >= 0 {
		index++
	}
	return index < len(format) && strings.IndexByte("dfFeEgGxXob", format[index]) >= 0
}
