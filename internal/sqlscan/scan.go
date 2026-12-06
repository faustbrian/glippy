package sqlscan

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Range is a half-open range [Start, End) of indexes into Script.Tokens.
type Range struct {
	Start int
	End int
}

// Empty reports whether the range holds no token.
func (r Range) Empty() bool {
	return r.Start >= r.End
}

// Script is the scanned structure of one query text.
type Script struct {
	Source string
	// Tokens holds every token except comments, in source order. Every
	// Range indexes this slice.
	Tokens []Token
	// Comments holds the comments in source order.
	Comments []Token
	Statements []*Statement
	// Incomplete reports an unterminated constant, quoted identifier, or
	// comment, unbalanced parentheses or brackets, a CASE without END at a
	// query level's own depth, or query levels nested past the scanner's
	// limit. CASE inside parentheses is not tracked. The structure of an
	// incomplete script is a best effort.
	Incomplete bool
}

// Statement is one statement between top-level semicolons.
type Statement struct {
	Range
	// Keyword is the first word of the statement in upper case, such as
	// SELECT, WITH, or TRUNCATE, or empty when it does not start with a word.
	Keyword string
	// Query is the outermost query level of the statement.
	Query *Query
	// Comments holds the comments from the end of the previous statement's
	// semicolon line through this statement's semicolon and the rest of its
	// line, or to the end of the source for the last statement. A comment on
	// the same line as a semicolon, before the next statement starts, belongs
	// to the statement that semicolon ends.
	Comments []Token
}

// QueryKind is the statement form of one query level.
type QueryKind uint8

const (
	// QueryOther is any statement the scanner does not break into clauses,
	// such as TRUNCATE, CREATE, or EXPLAIN.
	QueryOther QueryKind = iota
	QuerySelect
	QueryInsert
	QueryUpdate
	QueryDelete
	QueryMerge
	QueryValues
)

var queryKindNames = [...]string{
	QueryOther: "statement",
	QuerySelect: "SELECT",
	QueryInsert: "INSERT",
	QueryUpdate: "UPDATE",
	QueryDelete: "DELETE",
	QueryMerge: "MERGE",
	QueryValues: "VALUES",
}

func (k QueryKind) String() string {
	return queryKindNames[k]
}

// QueryRole is where a query level appears.
type QueryRole uint8

const (
	// RoleStatement is the outermost query of a statement.
	RoleStatement QueryRole = iota
	// RoleCommonTable is the body of a WITH common table expression.
	RoleCommonTable
	// RoleSubquery is a parenthesized query.
	RoleSubquery
	// RoleInsertSource is the unparenthesized query of INSERT ... SELECT.
	RoleInsertSource
)

// Query is one query level: a statement, common table expression, or
// subquery. Its clauses, calls, and windows exclude those of its children.
type Query struct {
	// Range covers the query's own tokens, without the parentheses of a
	// subquery or common table expression.
	Range
	Kind QueryKind
	Role QueryRole
	// Name is the normalized name of a common table expression.
	Name string
	// Open is the index of the opening parenthesis of a subquery or common
	// table expression, or -1. The token before it tells how a subquery is
	// used, such as EXISTS, IN, ANY, or =.
	Open int
	Parent *Query
	Children []*Query
	Clauses []*Clause
	// Calls holds the function calls of the level. Statements of kind
	// QueryOther record no calls.
	Calls []*Call
	// Windows holds the named windows of a WINDOW clause.
	Windows []*Window
	// Target is the possibly qualified table name an INSERT, UPDATE,
	// DELETE, or MERGE level writes, or an empty range. Script.Column
	// returns its parts.
	Target Range
	// Columns holds the column list after an INSERT target, or nil.
	Columns []Range
}

// Clause returns the first clause of the kind, or nil.
func (q *Query) Clause(kind ClauseKind) *Clause {
	for _, clause := range q.Clauses {
		if clause.Kind == kind {
			return clause
		}
	}
	return nil
}

// Window returns the window the WINDOW clause defines under name, or nil.
func (q *Query) Window(name string) *Window {
	for _, window := range q.Windows {
		if window.Name == name {
			return window
		}
	}
	return nil
}

// Operand returns the query that a parenthesized shell wraps, or nil. A level
// that starts with a parenthesized query and has no set operation, as in
// (SELECT a FROM t ORDER BY a) LIMIT 10, is a shell whose ORDER BY, LIMIT,
// OFFSET, FETCH, and locking clauses apply to that one operand. Operand
// unwraps nested shells and returns the innermost query. It copies no
// clauses: each shell keeps its own trailing clauses, so a caller that needs
// all of them walks Parent from the operand up to q. A level with its own
// WITH clause does not start with a parenthesized query, so it is never a
// shell.
func (q *Query) Operand() *Query {
	current := q
	for len(current.Children) > 0 &&
		current.Children[0].Open == current.Start &&
		current.Clause(ClauseSetOperation) == nil {
		current = current.Children[0]
	}
	if current == q {
		return nil
	}
	return current
}

// Walk calls visit for the query and each descendant in source order of
// their opening token, parents first.
func (q *Query) Walk(visit func(*Query)) {
	visit(q)
	for _, child := range q.Children {
		child.Walk(visit)
	}
}

// ClauseKind names a clause of a query level.
type ClauseKind uint8

const (
	ClauseWith ClauseKind = iota + 1
	ClauseSelect
	ClauseInto
	ClauseFrom
	ClauseWhere
	ClauseGroupBy
	ClauseHaving
	ClauseWindow
	// ClauseSetOperation is UNION, INTERSECT, or EXCEPT. ORDER BY, LIMIT,
	// OFFSET, and FETCH after a set operation apply to the whole level.
	ClauseSetOperation
	ClauseOrderBy
	ClauseLimit
	ClauseOffset
	ClauseFetch
	// ClauseLock is FOR UPDATE, FOR NO KEY UPDATE, FOR SHARE, or FOR KEY
	// SHARE.
	ClauseLock
	ClauseValues
	// ClauseInsert is INSERT INTO with its target and column list.
	ClauseInsert
	ClauseOnConflict
	// ClauseUpdate is UPDATE with its target.
	ClauseUpdate
	ClauseSet
	// ClauseDelete is DELETE FROM with its target.
	ClauseDelete
	ClauseUsing
	// ClauseMerge is MERGE INTO with its target.
	ClauseMerge
	ClauseWhen
	ClauseReturning
)

var clauseKindNames = [...]string{
	ClauseWith: "WITH",
	ClauseSelect: "SELECT",
	ClauseInto: "INTO",
	ClauseFrom: "FROM",
	ClauseWhere: "WHERE",
	ClauseGroupBy: "GROUP BY",
	ClauseHaving: "HAVING",
	ClauseWindow: "WINDOW",
	ClauseSetOperation: "set operation",
	ClauseOrderBy: "ORDER BY",
	ClauseLimit: "LIMIT",
	ClauseOffset: "OFFSET",
	ClauseFetch: "FETCH",
	ClauseLock: "locking clause",
	ClauseValues: "VALUES",
	ClauseInsert: "INSERT INTO",
	ClauseOnConflict: "ON CONFLICT",
	ClauseUpdate: "UPDATE",
	ClauseSet: "SET",
	ClauseDelete: "DELETE FROM",
	ClauseUsing: "USING",
	ClauseMerge: "MERGE INTO",
	ClauseWhen: "WHEN",
	ClauseReturning: "RETURNING",
}

func (k ClauseKind) String() string {
	return clauseKindNames[k]
}

// Clause is one clause of a query level. It starts at its first keyword and
// ends where the next clause of the level starts.
type Clause struct {
	Range
	Kind ClauseKind
	// Body is the part after the clause keywords. For SELECT it starts after
	// ALL, DISTINCT, or DISTINCT ON (...).
	Body Range
	// Items holds the comma-separated items of SELECT, GROUP BY, ORDER BY,
	// SET, VALUES, and RETURNING bodies.
	Items []Range
	// Distinct reports SELECT DISTINCT, with or without ON.
	Distinct bool
	// DistinctOn holds the expressions of SELECT DISTINCT ON (...), or nil.
	DistinctOn []Range
	// CurrentOf reports WHERE CURRENT OF cursor.
	CurrentOf bool
	// Lock describes a locking clause.
	Lock *Lock
	// Conflict describes an ON CONFLICT clause.
	Conflict *Conflict
}

// Conflict describes one INSERT ... ON CONFLICT clause.
type Conflict struct {
	// Columns holds the conflict target items in parentheses, or nil.
	Columns []Range
	// Constraint is the normalized name after ON CONSTRAINT, or empty.
	Constraint string
	// Action is NOTHING or UPDATE, or empty when DO is missing.
	Action string
}

// Lock describes one FOR UPDATE-style locking clause.
type Lock struct {
	// Strength is UPDATE, NO KEY UPDATE, SHARE, or KEY SHARE.
	Strength string
	NoWait bool
	SkipLocked bool
}

// Call is one function call, such as count(*) or array_agg(x ORDER BY y).
type Call struct {
	// Range covers the possibly qualified name through the closing
	// parenthesis.
	Range
	// Name is the normalized unqualified function name.
	Name string
	// Open and Close index the parentheses of the argument list. Close is
	// len(Tokens) when the list is not closed.
	Open int
	Close int
	Distinct bool
	// Star reports a single * argument, as in count(*).
	Star bool
	// Arguments holds the arguments before any ORDER BY inside the call.
	Arguments []Range
	// OrderBy holds the ORDER BY items inside the call. It is nil without
	// ORDER BY and empty for ORDER BY without items.
	OrderBy []Range
	// WithinGroup holds the ORDER BY items of WITHIN GROUP (...), or nil.
	WithinGroup []Range
	// Filter is the condition range inside FILTER (...), or nil.
	Filter *Range
	// Over is the OVER window, or nil.
	Over *Window
}

// Window is a window specification after OVER or in a WINDOW clause.
type Window struct {
	// Range covers the window name of OVER name, or the parenthesized
	// specification.
	Range
	// Name is the normalized name a WINDOW clause defines.
	Name string
	// Reference is the normalized name of an existing window the
	// specification refers to, as in OVER w or OVER (w ORDER BY x).
	Reference string
	// PartitionBy and OrderBy hold the items of those parts, or nil.
	PartitionBy []Range
	OrderBy []Range
	// Framed reports a ROWS, RANGE or GROUPS frame clause.
	Framed bool
}

// Scan tokenizes source and recovers its statements, query levels, clauses,
// and calls. It accepts any input.
func Scan(source string) *Script {
	script := &Script{Source: source}
	for _, token := range Tokenize(source) {
		script.Incomplete = script.Incomplete || token.Unterminated
		if token.Comment() {
			script.Comments = append(script.Comments, token)
			continue
		}
		script.Tokens = append(script.Tokens, token)
	}
	scanner := scanner{script: script, tokens: script.Tokens}
	scanner.pair()
	scanner.statements()
	return script
}

// Text returns the source text the range covers, or an empty string.
func (s *Script) Text(r Range) string {
	end := min(r.End, len(s.Tokens))
	if r.Start < 0 || r.Start >= end {
		return ""
	}
	return s.Source[s.Tokens[r.Start].Start:s.Tokens[end - 1].End]
}

// Column returns the normalized parts of a possibly qualified column
// reference such as id, t.id, or "T"."Id", and false for other expressions.
func (s *Script) Column(r Range) ([]string, bool) {
	if r.Empty() || r.Start < 0 || r.End > len(s.Tokens) || (r.End - r.Start) % 2 == 0 {
		return nil, false
	}
	parts := make([]string, 0, (r.End - r.Start + 1) / 2)
	for index := r.Start; index < r.End; index += 2 {
		token := s.Tokens[index]
		if !name(token) || index + 1 < r.End && s.Tokens[index + 1].Kind != TokenDot {
			return nil, false
		}
		parts = append(parts, Normalize(token))
	}
	return parts, true
}

// TargetName returns the normalized parts of the table an INSERT, UPDATE,
// DELETE, or MERGE level writes, such as ["app", "Orders"] for
// app."Orders", or nil when the level names no target.
func (s *Script) TargetName(query *Query) []string {
	parts, ok := s.Column(query.Target)
	if !ok {
		return nil
	}
	return parts
}

// OrderExpression returns the expression of an ORDER BY item without its
// ASC, DESC, USING operator, and NULLS FIRST or NULLS LAST modifiers.
func (s *Script) OrderExpression(r Range) Range {
	at := func(offset int) Token {
		index := r.End - offset
		if index < r.Start || index < 0 || index >= len(s.Tokens) {
			return Token{}
		}
		return s.Tokens[index]
	}
	if at(2).Is("NULLS") && (at(1).Is("FIRST") || at(1).Is("LAST")) {
		r.End -= 2
	}
	switch {
	case at(1).Is("ASC") || at(1).Is("DESC"):
		r.End--
	case at(2).Is("USING"):
		r.End -= 2
	}
	return r
}

// Normalize returns the name a word or quoted identifier stands for: a word
// folded to lower case, or a quoted identifier without its quotes.
func Normalize(token Token) string {
	if token.Kind != TokenQuotedIdentifier {
		return strings.ToLower(token.Text)
	}
	text := token.Text
	unicode := text[0] != '"'
	if unicode {
		text = text[2:]
	}
	text = text[1:]
	if !token.Unterminated {
		text = text[:len(text) - 1]
	}
	text = strings.ReplaceAll(text, `""`, `"`)
	if unicode {
		text = decodeUnicodeEscapes(text)
	}
	return text
}

// decodeUnicodeEscapes decodes the \XXXX, \+XXXXXX, and \\ escapes of a U&
// identifier with the default escape character. A UESCAPE clause, which
// changes the escape character, is not applied, and an invalid escape is
// kept as written. UTF-16 surrogate pairs written as two \XXXX
// escapes are not combined; each half stays as written.
func decodeUnicodeEscapes(text string) string {
	var decoded strings.Builder
	for index := 0; index < len(text); index++ {
		if text[index] != '\\' {
			decoded.WriteByte(text[index])
			continue
		}
		digits := 4
		start := index + 1
		switch {
		case strings.HasPrefix(text[start:], `\`):
			decoded.WriteByte('\\')
			index++
			continue
		case strings.HasPrefix(text[start:], "+"):
			digits = 6
			start++
		}
		value, err := strconv.ParseUint(text[start:min(start + digits, len(text))], 16, 32)
		if err != nil || start + digits > len(text) || !utf8.ValidRune(rune(value)) {
			decoded.WriteByte(text[index])
			continue
		}
		decoded.WriteRune(rune(value))
		index = start + digits - 1
	}
	return decoded.String()
}

// callName reports whether the parenthesis at open starts a function call's
// argument list and returns the index where the possibly qualified name
// starts. A keyword such as IN or EXISTS, a type modifier after :: or AS, and
// a column list after INTO are not calls.
func (s *scanner) callName(open int) (int, bool) {
	token := s.at(open - 1)
	if !s.kind(open, TokenLeftParen) ||
		!name(token) ||
		token.Kind == TokenWord && nonCalls[strings.ToUpper(token.Text)] {
		return 0, false
	}
	start := open - 1
	for s.kind(start - 1, TokenDot) && name(s.at(start - 2)) {
		start -= 2
	}
	previous := s.at(start - 1)
	if previous.Kind == TokenCast || previous.Is("AS") || previous.Is("INTO") {
		return 0, false
	}
	return start, true
}

// callParenthesis reports whether the parenthesis at open starts a call's
// argument list, so a parenthesized argument such as row_to_json((SELECT
// ...)) is an expression, not a query level.
func (s *scanner) callParenthesis(open int) bool {
	_, ok := s.callName(open)
	return ok
}

func name(token Token) bool {
	return token.Kind == TokenWord || token.Kind == TokenQuotedIdentifier
}

type scanner struct {
	script *Script
	tokens []Token
	// match maps each parenthesis or bracket to its partner, and an
	// unclosed opening token to len(tokens).
	match []int
	// queries memoizes subquery: 1 for a parenthesis that opens a query,
	// -1 for one that does not, 0 before it is decided.
	queries []int8
	// nesting counts the query levels being scanned.
	nesting int
}

// maximumNesting bounds query-level nesting so hostile input cannot exhaust
// the stack. Deeper levels are not scanned and mark the script incomplete.
const maximumNesting = 1000

// pair matches parentheses and brackets and records each token's depth.
func (s *scanner) pair() {
	s.match = make([]int, len(s.tokens))
	stack := make([]int, 0, 8)
	for index := range s.tokens {
		token := &s.tokens[index]
		switch token.Kind {
		case TokenLeftParen, TokenLeftBracket:
			token.Depth = len(stack)
			stack = append(stack, index)
			continue
		case TokenRightParen, TokenRightBracket:
			partner := TokenLeftParen
			if token.Kind == TokenRightBracket {
				partner = TokenLeftBracket
			}
			if len(stack) > 0 && s.tokens[stack[len(stack) - 1]].Kind == partner {
				open := stack[len(stack) - 1]
				stack = stack[:len(stack) - 1]
				s.match[open] = index
				s.match[index] = open
			} else {
				s.script.Incomplete = true
			}
		}
		token.Depth = len(stack)
	}
	for _, open := range stack {
		s.match[open] = len(s.tokens)
		s.script.Incomplete = true
	}
}

// statements splits the tokens on top-level semicolons.
func (s *scanner) statements() {
	start := 0
	byteStart := 0
	for index := 0; index <= len(s.tokens); index++ {
		if index < len(s.tokens) &&
			(s.tokens[index].Kind != TokenSemicolon || s.tokens[index].Depth > 0) {
			continue
		}
		if index > start {
			statement := &Statement{Range: Range{Start: start, End: index}}
			if s.tokens[start].Kind == TokenWord {
				statement.Keyword = strings.ToUpper(s.tokens[start].Text)
			}
			statement.Query = s.query(statement.Range, RoleStatement, -1, nil, "")
			statement.Comments = s.comments(byteStart, s.statementEnd(index))
			s.script.Statements = append(s.script.Statements, statement)
			byteStart = s.statementEnd(index)
		} else if statements := s.script.Statements; len(statements) > 0 {
			// An empty statement ends no SQL of its own, so the comments up to
			// the end of its semicolon's line belong to the statement before it.
			previous := statements[len(statements) - 1]
			previous.Comments = append(
				previous.Comments,
				s.comments(byteStart, s.statementEnd(index))...,
			)
			byteStart = s.statementEnd(index)
		}
		start = index + 1
	}
	s.attachTrailingComments(byteStart)
}

// statementEnd returns the byte offset that ends the comments of the
// statement terminated at token index: the end of its semicolon's line or
// the next token on that line, whichever comes first, or the end of the
// source.
func (s *scanner) statementEnd(index int) int {
	source := s.script.Source
	if index >= len(s.tokens) {
		return len(source)
	}
	end := len(source)
	if newline := strings.IndexByte(source[s.tokens[index].End:], '\n'); newline >= 0 {
		end = s.tokens[index].End + newline
	}
	if index + 1 < len(s.tokens) {
		end = min(end, s.tokens[index + 1].Start)
	}
	return end
}

// attachTrailingComments gives the comments after the last statement's
// semicolon to that statement.
func (s *scanner) attachTrailingComments(byteStart int) {
	statements := s.script.Statements
	if len(statements) == 0 {
		return
	}
	last := statements[len(statements) - 1]
	last.Comments = append(last.Comments, s.comments(byteStart, len(s.script.Source))...)
}

func (s *scanner) comments(start, end int) []Token {
	var comments []Token
	for _, comment := range s.script.Comments {
		if comment.Start >= start && comment.Start < end {
			comments = append(comments, comment)
		}
	}
	return comments
}

func (s *scanner) at(index int) Token {
	if index < 0 || index >= len(s.tokens) {
		return Token{}
	}
	return s.tokens[index]
}

func (s *scanner) is(index int, words ...string) bool {
	for offset, word := range words {
		if !s.at(index + offset).Is(word) {
			return false
		}
	}
	return true
}

func (s *scanner) kind(index int, kind TokenKind) bool {
	return s.at(index).Kind == kind
}

// query scans one query level and its descendants.
func (s *scanner) query(r Range, role QueryRole, open int, parent *Query, name string) *Query {
	query := &Query{Range: r, Role: role, Open: open, Parent: parent, Name: name}
	if parent != nil {
		parent.Children = append(parent.Children, query)
	}
	if s.nesting >= maximumNesting {
		s.script.Incomplete = true
		return query
	}
	s.nesting++
	defer func() {
		s.nesting--
	}()
	position := r.Start
	if s.is(position, "WITH") {
		position = s.commonTables(query, position)
	}
	query.Kind = s.queryKind(position, r.End)
	walker := levelWalker{scanner: s, query: query, depth: s.at(r.Start).Depth}
	walker.walk(position)
	return query
}

// queryKind classifies the query that starts at index and ends before end. A
// query that starts with parentheses is a set operation over parenthesized
// SELECTs.
func (s *scanner) queryKind(index, end int) QueryKind {
	if index >= end {
		return QueryOther
	}
	switch {
	case s.is(index, "SELECT"):
		return QuerySelect
	case s.is(index, "VALUES"):
		return QueryValues
	case s.is(index, "INSERT"):
		return QueryInsert
	case s.is(index, "UPDATE"):
		return QueryUpdate
	case s.is(index, "DELETE"):
		return QueryDelete
	case s.is(index, "MERGE"):
		return QueryMerge
	}
	parenthesized := index
	for index < end && s.kind(index, TokenLeftParen) {
		index++
	}
	if index > parenthesized &&
		index < end &&
		(s.is(index, "SELECT") || s.is(index, "VALUES") || s.is(index, "WITH")) {
		return QuerySelect
	}
	return QueryOther
}

// commonTables scans WITH [RECURSIVE] name [(columns)] AS [NOT]
// [MATERIALIZED] (query) [SEARCH ... | CYCLE ...], ... and returns the index
// of the main statement.
func (s *scanner) commonTables(query *Query, start int) int {
	end := query.End
	position := start + 1
	if s.is(position, "RECURSIVE") {
		position++
	}
	body := position
	for position < end && name(s.tokens[position]) {
		tableName := Normalize(s.tokens[position])
		position++
		if s.kind(position, TokenLeftParen) {
			position = s.match[position] + 1
		}
		if !s.is(position, "AS") {
			break
		}
		position++
		if s.is(position, "NOT") {
			position++
		}
		if s.is(position, "MATERIALIZED") {
			position++
		}
		if position >= end || !s.kind(position, TokenLeftParen) {
			break
		}
		closing := s.match[position]
		s.query(
			Range{Start: position + 1, End: min(closing, end)},
			RoleCommonTable,
			position,
			query,
			tableName,
		)
		position = closing + 1
		for position < end &&
			!s.kind(position, TokenComma) &&
			!s.kind(position, TokenLeftParen) &&
			s.queryKind(position, end) == QueryOther {
			position++
		}
		if !s.kind(position, TokenComma) {
			break
		}
		position++
	}
	position = min(position, end)
	query.Clauses = append(
		query.Clauses,
		&Clause{
			Range: Range{Start: start, End: position},
			Kind: ClauseWith,
			Body: Range{Start: min(body, position), End: position},
		},
	)
	return position
}

// subquery reports whether the parenthesis at index opens a query: one
// whose first token is SELECT, VALUES, or WITH, or a parenthesized query
// followed by a set operation, ORDER BY, LIMIT, OFFSET, FETCH, a FOR locking
// clause, or the closing parenthesis, as in
// ((SELECT a FROM t) UNION (SELECT a FROM u) LIMIT 10). The argument list of a
// call is never a query level.
func (s *scanner) subquery(index int) bool {
	if !s.kind(index, TokenLeftParen) {
		return false
	}
	if s.queries == nil {
		s.queries = make([]int8, len(s.tokens))
	}
	if s.queries[index] != 0 {
		return s.queries[index] > 0
	}
	innermost := index
	for s.kind(innermost + 1, TokenLeftParen) && s.queries[innermost + 1] == 0 {
		innermost++
	}
	for position := innermost; position >= index; position-- {
		s.queries[position] = -1
		switch {
		case s.is(position + 1, "SELECT") ||
			s.is(position + 1, "VALUES") ||
			s.is(position + 1, "WITH"):
			s.queries[position] = 1
		case s.kind(position + 1, TokenLeftParen) &&
			s.queries[position + 1] > 0 &&
			!s.callParenthesis(position):
			after := s.match[position + 1] + 1
			if after == s.match[position] ||
				s.is(after, "UNION") ||
				s.is(after, "INTERSECT") ||
				s.is(after, "EXCEPT") ||
				s.is(after, "ORDER") ||
				s.is(after, "LIMIT") ||
				s.is(after, "OFFSET") ||
				s.is(after, "FETCH") ||
				s.is(after, "FOR") {
				s.queries[position] = 1
			}
		}
	}
	return s.queries[index] > 0
}

// split returns the non-empty comma-separated items of r at depth.
func (s *scanner) split(r Range, depth int) []Range {
	var items []Range
	start := r.Start
	for index := r.Start; index <= r.End; index++ {
		if index < r.End &&
			(s.tokens[index].Kind != TokenComma || s.tokens[index].Depth != depth) {
			continue
		}
		if index > start {
			items = append(items, Range{Start: start, End: index})
		}
		start = index + 1
	}
	return items
}

// find returns the first index in r at depth where the words start, or -1.
func (s *scanner) find(r Range, depth int, words ...string) int {
	for index := r.Start; index < r.End; index++ {
		if s.tokens[index].Depth == depth && s.is(index, words...) {
			return index
		}
	}
	return -1
}
