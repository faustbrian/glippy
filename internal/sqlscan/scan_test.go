package sqlscan_test

import (
	"reflect"
	"strings"
	"testing"
	"unicode"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

func TestScriptText(t *testing.T) {
	t.Parallel()

	script := sqlscan.Scan("SELECT a ,  b")
	tests := []struct {
		r sqlscan.Range
		want string
	}{
		{sqlscan.Range{Start: 1, End: 4}, "a ,  b"},
		{sqlscan.Range{Start: 1, End: 99}, "a ,  b"},
		{sqlscan.Range{Start: 2, End: 2}, ""},
		{sqlscan.Range{Start: -1, End: 2}, ""},
		{sqlscan.Range{Start: 9, End: 10}, ""},
	}
	for _, test := range tests {
		if got := script.Text(test.r); got != test.want {
			t.Errorf("Text(%v) = %q, want %q", test.r, got, test.want)
		}
	}
	if !(sqlscan.Range{Start: 2, End: 2}).Empty() || (sqlscan.Range{Start: 1, End: 2}).Empty() {
		t.Fatal("Range.Empty mismatch")
	}
}

func TestScriptColumn(t *testing.T) {
	t.Parallel()

	tests := []struct {
		source string
		want []string
	}{
		{"id", []string{"id"}},
		{"t.ID", []string{"t", "id"}},
		{`s."T".id`, []string{"s", "T", "id"}},
		{"t.", nil},
		{"t.id DESC", nil},
		{"t + id", nil},
		{"lower(id)", nil},
		{"1", nil},
		{"", nil},
	}
	for _, test := range tests {
		script := sqlscan.Scan(test.source)
		got, ok := script.Column(sqlscan.Range{Start: 0, End: len(script.Tokens)})
		if ok != (test.want != nil) || !reflect.DeepEqual(got, test.want) {
			t.Errorf("Column(%q) = %v, %t; want %v", test.source, got, ok, test.want)
		}
	}
	script := sqlscan.Scan("a")
	if _, ok := script.Column(sqlscan.Range{Start: -1, End: 0}); ok {
		t.Error("Column accepted a negative start")
	}
	if _, ok := script.Column(sqlscan.Range{Start: 0, End: 3}); ok {
		t.Error("Column accepted a range past the tokens")
	}
}

func TestScriptTargetName(t *testing.T) {
	t.Parallel()

	tests := map[string][]string{
		`INSERT INTO app."Orders" AS o (id) VALUES (1)`: {"app", "Orders"},
		"INSERT INTO orders SELECT 1": {"orders"},
		"UPDATE ONLY Orders SET a = 1": {"orders"},
		"DELETE FROM s.t WHERE a": {"s", "t"},
		"MERGE INTO t USING s ON true WHEN MATCHED THEN DELETE": {"t"},
		"SELECT 1": nil,
		"INSERT INTO": nil,
	}
	for source, want := range tests {
		script := sqlscan.Scan(source)
		got := script.TargetName(script.Statements[0].Query)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("TargetName(%q) = %q, want %q", source, got, want)
		}
	}
}

func TestQueryOperand(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"(SELECT a FROM t ORDER BY a) LIMIT 10": "SELECT a FROM t ORDER BY a",
		"((SELECT a FROM t)) OFFSET 5": "SELECT a FROM t",
		"(SELECT 1) UNION (SELECT 2) LIMIT 1": "",
		"SELECT a FROM t LIMIT 10": "",
		"WITH c AS (SELECT 1) SELECT * FROM c": "",
	}
	for source, want := range tests {
		script := sqlscan.Scan(source)
		got := ""
		if operand := script.Statements[0].Query.Operand(); operand != nil {
			got = script.Text(operand.Range)
		}
		if got != want {
			t.Errorf("Operand(%q) = %q, want %q", source, got, want)
		}
	}
}

func TestQueryOperandKeepsEachShellsClauses(t *testing.T) {
	t.Parallel()

	script := sqlscan.Scan("((SELECT a FROM t ORDER BY a) LIMIT 5) OFFSET 2")
	outer := script.Statements[0].Query
	operand := outer.Operand()
	if operand == nil || script.Text(operand.Range) != "SELECT a FROM t ORDER BY a" {
		t.Fatalf("Operand() = %#v", operand)
	}
	inner := operand.Parent
	if inner == nil || inner == outer || inner.Parent != outer {
		t.Fatalf("operand parents = %#v", operand)
	}
	if operand.Clause(sqlscan.ClauseOrderBy) == nil ||
		operand.Clause(sqlscan.ClauseLimit) != nil ||
		inner.Clause(sqlscan.ClauseLimit) == nil ||
		inner.Clause(sqlscan.ClauseOffset) != nil ||
		outer.Clause(sqlscan.ClauseOffset) == nil ||
		outer.Clause(sqlscan.ClauseLimit) != nil {
		t.Fatalf("shell clauses moved: outer %#v, inner %#v", outer.Clauses, inner.Clauses)
	}
}

func TestScriptOrderExpression(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"created_at": "created_at",
		"created_at DESC": "created_at",
		"t.id asc": "t.id",
		"a NULLS LAST": "a",
		"a DESC NULLS FIRST": "a",
		"a USING <": "a",
		"a USING < NULLS LAST": "a",
		"lower(a) DESC": "lower(a)",
		"DESC": "",
		"NULLS": "NULLS",
	}
	for source, want := range tests {
		script := sqlscan.Scan(source)
		r := script.OrderExpression(sqlscan.Range{Start: 0, End: len(script.Tokens)})
		if got := script.Text(r); got != want {
			t.Errorf("OrderExpression(%q) = %q, want %q", source, got, want)
		}
	}
}

func TestQueryLookups(t *testing.T) {
	t.Parallel()

	script := sqlscan.Scan(
		"WITH c AS (SELECT 1) SELECT x FROM c WHERE y IN (SELECT z FROM (SELECT 1) AS q) WINDOW w AS ()",
	)
	root := script.Statements[0].Query
	if root.Clause(sqlscan.ClauseWhere) == nil || root.Clause(sqlscan.ClauseOrderBy) != nil {
		t.Fatal("Clause lookup mismatch")
	}
	if root.Window("w") == nil || root.Window("v") != nil {
		t.Fatal("Window lookup mismatch")
	}
	var roles []sqlscan.QueryRole
	root.Walk(
		func(query *sqlscan.Query) {
			roles = append(roles, query.Role)
			if query.Parent != nil && query.Parent.Children[0] == nil {
				t.Fatal("parent link broken")
			}
		},
	)
	want := []sqlscan.QueryRole{
		sqlscan.RoleStatement,
		sqlscan.RoleCommonTable,
		sqlscan.RoleSubquery,
		sqlscan.RoleSubquery,
	}
	if !reflect.DeepEqual(roles, want) {
		t.Fatalf("Walk roles = %v, want %v", roles, want)
	}
}

func TestKindNames(t *testing.T) {
	t.Parallel()

	queries := map[sqlscan.QueryKind]string{
		sqlscan.QueryOther: "statement",
		sqlscan.QuerySelect: "SELECT",
		sqlscan.QueryInsert: "INSERT",
		sqlscan.QueryUpdate: "UPDATE",
		sqlscan.QueryDelete: "DELETE",
		sqlscan.QueryMerge: "MERGE",
		sqlscan.QueryValues: "VALUES",
	}
	for kind, want := range queries {
		if kind.String() != want {
			t.Errorf("QueryKind(%d) = %q, want %q", kind, kind, want)
		}
	}
	for kind := sqlscan.ClauseWith; kind <= sqlscan.ClauseReturning; kind++ {
		if kind.String() == "" {
			t.Errorf("ClauseKind(%d) has no name", kind)
		}
	}
	if sqlscan.ClauseGroupBy.String() != "GROUP BY" ||
		sqlscan.ClauseLock.String() != "locking clause" {
		t.Error("clause names changed")
	}
}

func TestScanUnclosedCallParts(t *testing.T) {
	t.Parallel()

	for _, source := range
		[]string{
			"SELECT f(",
			"SELECT f(x ORDER BY",
			"SELECT f(1) WITHIN GROUP (ORDER BY x",
			"SELECT f(1) FILTER (WHERE",
			"SELECT f(1) OVER (PARTITION BY a ORDER",
			"SELECT DISTINCT ON (a",
			"WITH c(a AS (SELECT 1",
			"WITH c AS (SELECT 1",
			"INSERT INTO t SELECT (1",
			"SELECT a FROM t WINDOW w AS (",
		} {
		script := sqlscan.Scan(source)
		if !script.Incomplete || len(script.Statements) != 1 {
			t.Errorf(
				"Scan(%q) = incomplete %t with %d statements",
				source,
				script.Incomplete,
				len(script.Statements),
			)
		}
		checkScript(t, source, script)
	}
}

func TestScanNestingLimit(t *testing.T) {
	t.Parallel()

	const levels = 1500
	// The root and 999 nested levels are scanned; the 1000th is recorded empty.
	const maximumNestingLevels = 1000
	source := strings.Repeat("SELECT (", levels) + "1" + strings.Repeat(")", levels)
	script := sqlscan.Scan(source)
	if !script.Incomplete {
		t.Fatal("deep nesting did not mark the script incomplete")
	}
	depth := 0
	for query := script.Statements[0].Query;
		len(query.Children) > 0;
		query = query.Children[0] {
		depth++
	}
	if depth != maximumNestingLevels {
		t.Fatalf("scanned nesting depth = %d, want %d", depth, maximumNestingLevels)
	}
	checkScript(t, source, script)

	shallow := sqlscan.Scan(strings.Repeat("SELECT (", 10) + "1" + strings.Repeat(")", 10))
	if shallow.Incomplete {
		t.Fatal("shallow nesting marked the script incomplete")
	}
}

func FuzzScan(f *testing.F) {
	for _, seed := range
		[]string{
			"",
			"SELECT 1",
			"WITH RECURSIVE r(n) AS (VALUES (1) UNION ALL SELECT n + 1 FROM r) SELECT * FROM r ORDER BY n LIMIT 5",
			"DELETE FROM t WHERE id = $1; UPDATE t SET a = @a WHERE CURRENT OF c",
			"INSERT INTO t (a) SELECT a FROM u ON CONFLICT (a) DO UPDATE SET a = 1 WHERE x RETURNING *",
			"SELECT DISTINCT ON (a) a, array_agg(b ORDER BY c), row_number() OVER (PARTITION BY a ORDER BY b) FROM t FOR UPDATE SKIP LOCKED",
			"SELECT E'\\'' || $q$;$q$ /* /* */ */ -- x\n, \"a\"\"b\"::text[] FROM t WINDOW w AS (w2 ORDER BY x)",
			"MERGE INTO t USING s ON true WHEN MATCHED THEN DELETE",
			"(SELECT 1) UNION (SELECT 2) ORDER BY 1 FETCH FIRST 1 ROW ONLY",
			"SELECT (]]); ((( '",
		} {
		f.Add(seed)
	}
	f.Fuzz(
		func(t *testing.T, source string) {
			checkScript(t, source, sqlscan.Scan(source))
		},
	)
}

// checkScript verifies the invariants every scan must keep: tokens cover the
// non-whitespace source in order, and every range lies inside its owner.
func checkScript(t *testing.T, source string, script *sqlscan.Script) {
	t.Helper()
	all := sqlscan.Tokenize(source)
	if len(all) != len(script.Tokens) + len(script.Comments) {
		t.Fatalf("Scan(%q) lost tokens", source)
	}
	offset := 0
	for _, token := range all {
		if token.Start < offset ||
			token.End <= token.Start ||
			token.End > len(source) ||
			source[token.Start:token.End] != token.Text {
			t.Fatalf("Scan(%q) token %#v out of order or bounds", source, token)
		}
		if strings.TrimFunc(source[offset:token.Start], unicode.IsSpace) != "" {
			t.Fatalf("Scan(%q) skipped %q", source, source[offset:token.Start])
		}
		offset = token.End
	}
	if strings.TrimFunc(source[offset:], unicode.IsSpace) != "" {
		t.Fatalf("Scan(%q) skipped trailing %q", source, source[offset:])
	}
	count := len(script.Tokens)
	inside := func(inner, outer sqlscan.Range, what string) {
		if inner.Start < outer.Start || inner.End > outer.End || inner.Start > inner.End {
			t.Fatalf("Scan(%q) %s %v outside %v", source, what, inner, outer)
		}
	}
	whole := sqlscan.Range{Start: 0, End: count}
	for _, statement := range script.Statements {
		inside(statement.Range, whole, "statement")
		statement.Query.Walk(
			func(query *sqlscan.Query) {
				inside(query.Range, statement.Range, "query")
				for _, clause := range query.Clauses {
					inside(clause.Range, query.Range, "clause")
					inside(clause.Body, clause.Range, "clause body")
					for _, item := range
						append(
							append([]sqlscan.Range{}, clause.Items...),
							clause.DistinctOn...,
						) {
						inside(item, clause.Range, "clause item")
					}
				}
				for _, call := range query.Calls {
					inside(call.Range, whole, "call")
					parts := append(
						append(
							append(
								[]sqlscan.Range{},
								call.Arguments...,
							),
							call.OrderBy...,
						),
						call.WithinGroup...,
					)
					if call.Filter != nil {
						parts = append(parts, *call.Filter)
					}
					for _, part := range parts {
						inside(part, whole, "call part")
					}
					if call.Over != nil {
						inside(call.Over.Range, whole, "window")
					}
				}
				_ = script.Text(query.Range)
			},
		)
	}
}
