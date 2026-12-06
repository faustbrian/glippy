package rulecatalog_test

import (
	"reflect"
	"strings"
	"testing"
)

func TestAlwaysTrueFilterReportsTautologies(t *testing.T) {
	t.Parallel()

	got, diagnostics := sqlRuleDiagnostics(
		t,
		"always-true-filter",
		map[string]string{
			"sample/sample.go": `package sample

import (
	"context"

	"github.com/jackc/pgx/v5"
)

func positives(ctx context.Context, conn *pgx.Conn) {
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE true")
	_, _ = conn.Exec(ctx, "UPDATE t SET a = 1 WHERE 1 = 1")
	_, _ = conn.Query(ctx, "SELECT id FROM orders WHERE tenant_id = $1 OR 1 = 1")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE (a = $1 OR 'x' = 'x')")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE NOT FALSE")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE 1 = 1 AND 2 > 1")
	_, _ = conn.Exec(ctx, "UPDATE t SET a = 1 WHERE TRUE = TRUE")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE x = $1 OR (1 <> 0 AND true)")
	_, _ = conn.Query(ctx, "SELECT a FROM a WHERE id IN (SELECT id FROM b WHERE b.t = $1 OR 1 = 1)")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE 1.0 = 1")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE 'a' != 'b'")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE 1 >= 1 OR 2 <= 1 OR 1 < 2 OR 2 > 3")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE 2 <= 3")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE 3 < 2 OR 2 != 3")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE (a OR 1 = 1) AND true")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE 'a' = 'a'")
}

func nearMisses(ctx context.Context, conn *pgx.Conn) {
	_, _ = conn.Query(ctx, "SELECT a FROM t WHERE true")
	_, _ = conn.Query(ctx, "SELECT a FROM t WHERE 1 = 1 AND b = $1")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE 1 = 1 AND b = $1")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE x = x")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE 1 = 2 OR a = $1")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE 'a' < 'b' OR 'a' = 'b' OR 'a' <> 'a'")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE a BETWEEN 1 AND 2 OR b")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE 1 BETWEEN 0 AND 2")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE CURRENT OF c")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE $1 = $1")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE 0x10 = 16 OR 16 = 0x10")
	_, _ = conn.Exec(ctx, "INSERT INTO t VALUES (1) ON CONFLICT (a) DO UPDATE SET a = 1 WHERE true")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE (a) OR (b)")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE a = 1 OR")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE 1 || 1 OR 1 IS 1 OR NOT TRUE OR false OR TRUE = 1")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE E'a' = E'a' OR 2 < 1 OR 1 > 2 OR 1 <= 0 OR 0 >= 1 OR 1 <> 1 OR 1 = 0")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE true AND (a = 'open")
	_, _ = conn.Exec(ctx, "UPDATE t SET a = 1 WHERE 1 = 1 AND (b OR 2 = 3)")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE x OR (a = 1 OR b = 2)")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE 'A' = 'a'")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE 'A' <> 'a'")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE CASE WHEN a OR true OR b THEN c END")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE CASE WHEN a THEN b OR 1 = 1 ELSE c AND true END")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE CASE WHEN a THEN true END AND x")
}
`,
		},
	)
	want := []string{
		`sample.go "DELETE FROM t WHERE true": the WHERE clause of this DELETE is always true because of true, so it deletes every row of t`,
		`sample.go "UPDATE t SET a = 1 WHERE 1 = 1": the WHERE clause of this UPDATE is always true because of 1 = 1, so it updates every row of t`,
		`sample.go "SELECT id FROM orders WHERE tenant_id = $1 OR 1 = 1": the WHERE clause of this SELECT is always true because of 1 = 1, so the other conditions filter nothing`,
		`sample.go "DELETE FROM t WHERE (a = $1 OR 'x' = 'x')": the WHERE clause of this DELETE is always true because of 'x' = 'x', so it deletes every row of t`,
		`sample.go "DELETE FROM t WHERE NOT FALSE": the WHERE clause of this DELETE is always true because of NOT FALSE, so it deletes every row of t`,
		`sample.go "DELETE FROM t WHERE 1 = 1 AND 2 > 1": the WHERE clause of this DELETE is always true because of 1 = 1 AND 2 > 1, so it deletes every row of t`,
		`sample.go "UPDATE t SET a = 1 WHERE TRUE = TRUE": the WHERE clause of this UPDATE is always true because of TRUE = TRUE, so it updates every row of t`,
		`sample.go "DELETE FROM t WHERE x = $1 OR (1 <> 0 AND true)": the WHERE clause of this DELETE is always true because of (1 <> 0 AND true), so it deletes every row of t`,
		`sample.go "SELECT a FROM a WHERE id IN (SELECT id FROM b WHERE b.t = $1 OR 1 = 1)": the WHERE clause of this SELECT is always true because of 1 = 1, so the other conditions filter nothing`,
		`sample.go "DELETE FROM t WHERE 1.0 = 1": the WHERE clause of this DELETE is always true because of 1.0 = 1, so it deletes every row of t`,
		`sample.go "DELETE FROM t WHERE 'a' != 'b'": the WHERE clause of this DELETE is always true because of 'a' != 'b', so it deletes every row of t`,
		`sample.go "DELETE FROM t WHERE 1 >= 1 OR 2 <= 1 OR 1 < 2 OR 2 > 3": the WHERE clause of this DELETE is always true because of 1 >= 1, so it deletes every row of t`,
		`sample.go "DELETE FROM t WHERE 2 <= 3": the WHERE clause of this DELETE is always true because of 2 <= 3, so it deletes every row of t`,
		`sample.go "DELETE FROM t WHERE 3 < 2 OR 2 != 3": the WHERE clause of this DELETE is always true because of 2 != 3, so it deletes every row of t`,
		`sample.go "DELETE FROM t WHERE (a OR 1 = 1) AND true": the WHERE clause of this DELETE is always true because of (a OR 1 = 1) AND true, so it deletes every row of t`,
		`sample.go "DELETE FROM t WHERE 'a' = 'a'": the WHERE clause of this DELETE is always true because of 'a' = 'a', so it deletes every row of t`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"always-true-filter findings =\n%s\nwant\n%s",
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
	if diagnostics[0].Help != "remove the always-true condition or restore the intended one" {
		t.Fatalf("help = %q", diagnostics[0].Help)
	}
}
