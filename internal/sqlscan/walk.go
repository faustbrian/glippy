package sqlscan

import "strings"

// levelWalker scans the tokens of one query level for clauses, calls, and
// child queries.
type levelWalker struct {
	scanner *scanner
	query *Query
	// depth is the parenthesis depth of the level's own clause keywords.
	depth int
	current *Clause
	// cases counts the open CASE expressions at the level's depth, inside
	// which WHEN and other words start no clause.
	cases int
}

func (w *levelWalker) walk(start int) {
	s := w.scanner
	end := w.query.End
	for index := start; index < end; index++ {
		if s.subquery(index) {
			closing := s.match[index]
			s.query(
				Range{Start: index + 1, End: min(closing, end)},
				RoleSubquery,
				index,
				w.query,
				"",
			)
			index = closing
			continue
		}
		if w.query.Kind == QueryOther {
			continue
		}
		if call := w.call(index); call != nil {
			w.query.Calls = append(w.query.Calls, call)
		}
		token := s.tokens[index]
		if token.Depth != w.depth {
			continue
		}
		switch {
		case token.Is("CASE"):
			w.cases++
			continue
		case token.Is("END") && w.cases > 0:
			w.cases--
			continue
		case w.cases > 0:
			continue
		case w.query.Kind == QueryInsert && (token.Is("SELECT") || token.Is("WITH")):
			sourceEnd := w.insertSourceEnd(index)
			w.close(index)
			s.query(
				Range{Start: index, End: sourceEnd},
				RoleInsertSource,
				-1,
				w.query,
				"",
			)
			index = sourceEnd - 1
			continue
		}
		if kind, body := w.clauseAt(index); kind != 0 {
			w.close(index)
			w.current = &Clause{
				Range: Range{Start: index},
				Kind: kind,
				Body: Range{Start: body},
			}
			w.query.Clauses = append(w.query.Clauses, w.current)
		}
	}
	w.close(end)
	if w.cases > 0 {
		s.script.Incomplete = true
	}
}

// insertSourceEnd returns where the unparenthesized query of INSERT ...
// SELECT starting at index ends: at ON CONFLICT, RETURNING, or the level end.
func (w *levelWalker) insertSourceEnd(index int) int {
	s := w.scanner
	for position := index + 1; position < w.query.End; position++ {
		if s.tokens[position].Depth == w.depth &&
			(s.is(position, "ON", "CONFLICT") || s.is(position, "RETURNING")) {
			return position
		}
	}
	return w.query.End
}

// clauseAt returns the clause that starts at index and the index of its body,
// or zero when no clause starts there.
func (w *levelWalker) clauseAt(index int) (ClauseKind, int) {
	s := w.scanner
	switch w.query.Kind {
	case QuerySelect, QueryValues:
		return w.selectClauseAt(index)
	case QueryInsert:
		switch {
		case s.is(index, "INSERT", "INTO"):
			return ClauseInsert, index + 2
		case s.is(index, "DEFAULT", "VALUES"):
			return ClauseValues, index + 2
		case s.is(index, "VALUES") && !s.is(index - 1, "DEFAULT"):
			return ClauseValues, index + 1
		case s.is(index, "ON", "CONFLICT"):
			return ClauseOnConflict, index + 2
		}
	case QueryUpdate:
		switch {
		case s.is(index, "UPDATE"):
			return ClauseUpdate, index + 1
		case s.is(index, "SET"):
			return ClauseSet, index + 1
		case w.from(index):
			return ClauseFrom, index + 1
		case s.is(index, "WHERE"):
			return ClauseWhere, index + 1
		}
	case QueryDelete:
		switch {
		case s.is(index, "DELETE", "FROM"):
			return ClauseDelete, index + 2
		case s.is(index, "USING"):
			return ClauseUsing, index + 1
		case s.is(index, "WHERE"):
			return ClauseWhere, index + 1
		}
	case QueryMerge:
		switch {
		case s.is(index, "MERGE", "INTO"):
			return ClauseMerge, index + 2
		case s.is(index, "USING"):
			return ClauseUsing, index + 1
		case s.is(index, "WHEN"):
			return ClauseWhen, index + 1
		}
	}
	if s.is(index, "RETURNING") {
		return ClauseReturning, index + 1
	}
	return 0, 0
}

// from reports whether a FROM clause starts at index. IS [NOT] DISTINCT FROM
// compares two values; it starts no clause.
func (w *levelWalker) from(index int) bool {
	return w.scanner.is(index, "FROM") && !w.scanner.is(index - 1, "DISTINCT")
}

// selectClauseAt recognizes the clauses of SELECT and VALUES levels.
func (w *levelWalker) selectClauseAt(index int) (ClauseKind, int) {
	s := w.scanner
	switch {
	case s.is(index, "SELECT"):
		return ClauseSelect, index + 1
	case s.is(index, "VALUES"):
		return ClauseValues, index + 1
	case s.is(index, "INTO"):
		return ClauseInto, index + 1
	case w.from(index):
		return ClauseFrom, index + 1
	case s.is(index, "WHERE"):
		return ClauseWhere, index + 1
	case s.is(index, "GROUP", "BY"):
		return ClauseGroupBy, index + 2
	case s.is(index, "HAVING"):
		return ClauseHaving, index + 1
	case s.is(index, "WINDOW"):
		return ClauseWindow, index + 1
	case s.is(index, "UNION") || s.is(index, "INTERSECT") || s.is(index, "EXCEPT"):
		if s.is(index + 1, "ALL") || s.is(index + 1, "DISTINCT") {
			return ClauseSetOperation, index + 2
		}
		return ClauseSetOperation, index + 1
	case s.is(index, "ORDER", "BY"):
		return ClauseOrderBy, index + 2
	case s.is(index, "LIMIT"):
		return ClauseLimit, index + 1
	case s.is(index, "OFFSET"):
		return ClauseOffset, index + 1
	case s.is(index, "FETCH"):
		return ClauseFetch, index + 1
	}
	if strength, length := w.lockStrength(index); strength != "" {
		return ClauseLock, index + 1 + length
	}
	return 0, 0
}

// lockStrength returns the strength of a FOR locking clause at index and the
// number of strength words, or an empty string.
func (w *levelWalker) lockStrength(index int) (string, int) {
	s := w.scanner
	if !s.is(index, "FOR") {
		return "", 0
	}
	for _, strength := range []string{"UPDATE", "NO KEY UPDATE", "SHARE", "KEY SHARE"} {
		words := strings.Fields(strength)
		if s.is(index + 1, words...) {
			return strength, len(words)
		}
	}
	return "", 0
}

// close ends the current clause at index and derives its details.
func (w *levelWalker) close(index int) {
	clause := w.current
	if clause == nil {
		return
	}
	w.current = nil
	s := w.scanner
	clause.End = index
	clause.Body.Start = min(clause.Body.Start, index)
	clause.Body.End = index
	switch clause.Kind {
	case ClauseSelect:
		w.selectBody(clause)
		clause.Items = s.split(clause.Body, w.depth)
	case ClauseGroupBy, ClauseOrderBy, ClauseSet, ClauseValues, ClauseReturning:
		clause.Items = s.split(clause.Body, w.depth)
	case ClauseWhere:
		clause.CurrentOf = s.is(clause.Body.Start, "CURRENT", "OF")
	case ClauseInsert, ClauseUpdate, ClauseDelete, ClauseMerge:
		w.target(clause)
	case ClauseOnConflict:
		clause.Conflict = w.conflict(clause.Body)
	case ClauseWindow:
		clause.Items = s.split(clause.Body, w.depth)
		for _, item := range clause.Items {
			if name(s.tokens[item.Start]) &&
				s.is(item.Start + 1, "AS") &&
				s.kind(item.Start + 2, TokenLeftParen) {
				window := w.window(item.Start + 2)
				window.Name = Normalize(s.tokens[item.Start])
				w.query.Windows = append(w.query.Windows, window)
			}
		}
	case ClauseLock:
		strength, _ := w.lockStrength(clause.Start)
		clause.Lock = &Lock{
			Strength: strength,
			NoWait: s.find(clause.Body, w.depth, "NOWAIT") >= 0,
			SkipLocked: s.find(clause.Body, w.depth, "SKIP", "LOCKED") >= 0,
		}
	}
}

// target records the table a writing clause names and, after an INSERT
// target, its column list.
func (w *levelWalker) target(clause *Clause) {
	s := w.scanner
	start := clause.Body.Start
	if start < clause.End && s.is(start, "ONLY") {
		start++
	}
	end := start
	for end < clause.End && name(s.tokens[end]) {
		end++
		if end + 1 >= clause.End || !s.kind(end, TokenDot) {
			break
		}
		end++
	}
	w.query.Target = Range{Start: start, End: end}
	if clause.Kind != ClauseInsert {
		return
	}
	if s.is(end, "AS") {
		end += 2
	}
	if end < clause.End && s.kind(end, TokenLeftParen) && !s.subquery(end) {
		w.query.Columns = s.split(
			Range{Start: end + 1, End: min(s.match[end], clause.End)},
			w.depth + 1,
		)
		if w.query.Columns == nil {
			w.query.Columns = []Range{}
		}
	}
}

// conflict reads the target and action of an ON CONFLICT clause body.
func (w *levelWalker) conflict(body Range) *Conflict {
	s := w.scanner
	conflict := &Conflict{}
	position := body.Start
	switch {
	case position < body.End && s.kind(position, TokenLeftParen):
		conflict.Columns = s.split(
			Range{Start: position + 1, End: min(s.match[position], body.End)},
			w.depth + 1,
		)
		if conflict.Columns == nil {
			conflict.Columns = []Range{}
		}
	case s.is(position, "ON", "CONSTRAINT") &&
		position + 2 < body.End &&
		name(s.tokens[position + 2]):
		conflict.Constraint = Normalize(s.tokens[position + 2])
	}
	if do := s.find(body, w.depth, "DO"); do >= 0 && do + 1 < body.End {
		switch {
		case s.is(do + 1, "NOTHING"):
			conflict.Action = "NOTHING"
		case s.is(do + 1, "UPDATE"):
			conflict.Action = "UPDATE"
		}
	}
	return conflict
}

// selectBody moves the body of a SELECT clause past ALL, DISTINCT, or
// DISTINCT ON (...).
func (w *levelWalker) selectBody(clause *Clause) {
	s := w.scanner
	start := clause.Body.Start
	switch {
	case start < clause.End && s.is(start, "ALL"):
		start++
	case start < clause.End && s.is(start, "DISTINCT"):
		clause.Distinct = true
		start++
		if s.is(start, "ON") && s.kind(start + 1, TokenLeftParen) {
			closing := s.match[start + 1]
			clause.DistinctOn = s.split(
				Range{Start: start + 2, End: min(closing, clause.End)},
				w.depth + 1,
			)
			if clause.DistinctOn == nil {
				clause.DistinctOn = []Range{}
			}
			start = closing + 1
		}
	}
	clause.Body.Start = min(start, clause.End)
}

// nonCalls are words that may precede a parenthesis without calling a
// function.
var nonCalls = map[string]bool{
	"ALL": true,
	"AND": true,
	"ANY": true,
	"ARRAY": true,
	"AS": true,
	"BETWEEN": true,
	"BY": true,
	"CASE": true,
	"CHECK": true,
	"CONFLICT": true,
	"CUBE": true,
	"DEFAULT": true,
	"DISTINCT": true,
	"DO": true,
	"ELSE": true,
	"END": true,
	"EXCEPT": true,
	"EXISTS": true,
	"FILTER": true,
	"FIRST": true,
	"FROM": true,
	"GROUP": true,
	"GROUPS": true,
	"HAVING": true,
	"ILIKE": true,
	"IN": true,
	"INSERT": true,
	"INTERSECT": true,
	"INTO": true,
	"IS": true,
	"JOIN": true,
	"KEY": true,
	"LATERAL": true,
	"LIKE": true,
	"LIMIT": true,
	"MATERIALIZED": true,
	"NEXT": true,
	"NOT": true,
	"OF": true,
	"OFFSET": true,
	"ON": true,
	"ONLY": true,
	"OR": true,
	"ORDER": true,
	"OVER": true,
	"PARTITION": true,
	"RANGE": true,
	"RETURNING": true,
	"ROLLUP": true,
	"ROWS": true,
	"SELECT": true,
	"SET": true,
	"SETS": true,
	"SIMILAR": true,
	"SOME": true,
	"TABLE": true,
	"THEN": true,
	"UNION": true,
	"USING": true,
	"VALUES": true,
	"WHEN": true,
	"WHERE": true,
	"WINDOW": true,
	"WITH": true,
	"WITHIN": true,
}

// call returns the function call whose name ends at index, or nil.
func (w *levelWalker) call(index int) *Call {
	s := w.scanner
	token := s.tokens[index]
	if !name(token) ||
		!s.kind(index + 1, TokenLeftParen) ||
		token.Kind == TokenWord && nonCalls[strings.ToUpper(token.Text)] {
		return nil
	}
	start := index
	for s.kind(start - 1, TokenDot) && name(s.at(start - 2)) {
		start -= 2
	}
	// A type modifier, column list, or alias column list is no call.
	if previous := s.at(start - 1);
		previous.Kind == TokenCast || previous.Is("AS") || previous.Is("INTO") {
		return nil
	}
	open := index + 1
	closing := s.match[open]
	call := &Call{
		Range: Range{Start: start, End: min(closing + 1, len(s.tokens))},
		Name: Normalize(token),
		Open: open,
		Close: closing,
	}
	depth := token.Depth + 1
	arguments := open + 1
	switch {
	case s.is(arguments, "DISTINCT"):
		call.Distinct = true
		arguments++
	case s.is(arguments, "ALL"):
		arguments++
	}
	argumentsEnd := closing
	inner := Range{Start: min(arguments, closing), End: closing}
	if order := s.find(inner, depth, "ORDER", "BY"); order >= 0 {
		argumentsEnd = order
		call.OrderBy = s.split(Range{Start: order + 2, End: closing}, depth)
		if call.OrderBy == nil {
			call.OrderBy = []Range{}
		}
	}
	call.Arguments = s.split(Range{Start: inner.Start, End: argumentsEnd}, depth)
	call.Star = len(call.Arguments) == 1 &&
		call.Arguments[0].End - call.Arguments[0].Start == 1 &&
		s.at(call.Arguments[0].Start).Kind == TokenOperator &&
		s.at(call.Arguments[0].Start).Text == "*"
	w.callSuffix(call, closing + 1)
	return call
}

// callSuffix reads WITHIN GROUP (ORDER BY ...), FILTER (WHERE ...), and OVER
// after a call's closing parenthesis.
func (w *levelWalker) callSuffix(call *Call, index int) {
	s := w.scanner
	if s.is(index, "WITHIN", "GROUP") && s.kind(index + 2, TokenLeftParen) {
		closing := s.match[index + 2]
		call.WithinGroup = []Range{}
		if s.is(index + 3, "ORDER", "BY") {
			call.WithinGroup = s.split(
				Range{Start: index + 5, End: closing},
				s.tokens[index + 2].Depth + 1,
			)
		}
		index = closing + 1
	}
	if s.is(index, "FILTER") && s.kind(index + 1, TokenLeftParen) {
		closing := s.match[index + 1]
		start := index + 2
		if s.is(start, "WHERE") {
			start++
		}
		call.Filter = &Range{Start: min(start, closing), End: closing}
		index = closing + 1
	}
	if !s.is(index, "OVER") {
		return
	}
	switch {
	case s.kind(index + 1, TokenLeftParen):
		call.Over = w.window(index + 1)
	case name(s.at(index + 1)):
		call.Over = &Window{
			Range: Range{Start: index + 1, End: index + 2},
			Reference: Normalize(s.tokens[index + 1]),
		}
	}
}

// window reads the parenthesized window specification opened at index.
func (w *levelWalker) window(open int) *Window {
	s := w.scanner
	closing := s.match[open]
	depth := s.tokens[open].Depth + 1
	window := &Window{Range: Range{Start: open, End: min(closing + 1, len(s.tokens))}}
	start := open + 1
	if start < closing &&
		name(s.tokens[start]) &&
		!s.is(start, "PARTITION") &&
		!s.is(start, "ORDER") &&
		!s.is(start, "ROWS") &&
		!s.is(start, "RANGE") &&
		!s.is(start, "GROUPS") {
		window.Reference = Normalize(s.tokens[start])
		start++
	}
	inner := Range{Start: min(start, closing), End: closing}
	frame := closing
	for _, word := range []string{"ROWS", "RANGE", "GROUPS"} {
		if position := s.find(inner, depth, word); position >= 0 {
			frame = min(frame, position)
		}
	}
	order := s.find(inner, depth, "ORDER", "BY")
	if order >= 0 {
		window.OrderBy = s.split(Range{Start: order + 2, End: frame}, depth)
	}
	if partition := s.find(inner, depth, "PARTITION", "BY"); partition >= 0 {
		partitionEnd := frame
		if order >= 0 {
			partitionEnd = order
		}
		window.PartitionBy = s.split(Range{Start: partition + 2, End: partitionEnd}, depth)
	}
	return window
}
