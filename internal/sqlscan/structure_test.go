package sqlscan_test

import "testing"

func TestScanStructure(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		source string
		want string
	}{
		{
			name: `unscoped and scoped DML`,
			source: `DELETE FROM t; UPDATE t SET a = 1; DELETE FROM t WHERE id = $1`,
			want: `DELETE
  statement DELETE
    DELETE FROM{t}
UPDATE
  statement UPDATE
    UPDATE{t}
    SET{a = 1} items[a = 1]
DELETE
  statement DELETE
    DELETE FROM{t}
    WHERE{id = $1}
`,
		},
		{
			name: `is distinct from`,
			source: `SELECT a FROM t WHERE a IS DISTINCT FROM b AND c IS NOT DISTINCT FROM d ORDER BY a`,
			want: `SELECT
  statement SELECT
    SELECT{a} items[a]
    FROM{t}
    WHERE{a IS DISTINCT FROM b AND c IS NOT DISTINCT FROM d}
    ORDER BY{a} items[a]
`,
		},
		{
			name: `recursive common tables`,
			source: `WITH RECURSIVE r(n) AS (VALUES (1) UNION ALL SELECT n + 1 FROM r WHERE n < 5) SEARCH DEPTH FIRST BY n SET ord, s AS NOT MATERIALIZED (SELECT 2) SELECT n FROM r`,
			want: `WITH
  statement SELECT
    WITH{r(n) AS (VALUES (1) UNION ALL SELECT n + 1 FROM r WHERE n < 5) SEARCH DEPTH FIRST BY n SET ord, s AS NOT MATERIALIZED (SELECT 2)}
    SELECT{n} items[n]
    FROM{r}
    cte VALUES r after "AS"
      VALUES{(1)} items[(1)]
      set operation{}
      SELECT{n + 1} items[n + 1]
      FROM{r}
      WHERE{n < 5}
    cte SELECT s after "MATERIALIZED"
      SELECT{2} items[2]
`,
		},
		{
			name: `malformed common tables`,
			source: `WITH x SELECT 1; WITH x AS SELECT 1; WITH; WITH x AS (SELECT 1) CYCLE`,
			want: `WITH
  statement SELECT
    WITH{x}
    SELECT{1} items[1]
WITH
  statement SELECT
    WITH{x AS}
    SELECT{1} items[1]
WITH
  statement statement
    WITH{}
WITH
  statement statement
    WITH{x AS (SELECT 1) CYCLE}
    cte SELECT x after "AS"
      SELECT{1} items[1]
`,
		},
		{
			name: `empty statements and comments`,
			source: `SELECT 1;; -- between
 SELECT 2; -- tail`,
			want: `SELECT
  statement SELECT
    SELECT{1} items[1]
SELECT -- between -- tail
  statement SELECT
    SELECT{2} items[2]
`,
		},
		{
			name: `values level`,
			source: `VALUES (1, 2), (3, 4) ORDER BY 1 LIMIT 1`,
			want: `VALUES
  statement VALUES
    VALUES{(1, 2), (3, 4)} items[(1, 2)|(3, 4)]
    ORDER BY{1} items[1]
    LIMIT{1}
`,
		},
		{
			name: `insert values`,
			source: `INSERT INTO t (a) VALUES ($1), ($2) RETURNING *; INSERT INTO t DEFAULT VALUES`,
			want: `INSERT
  statement INSERT
    INSERT INTO{t (a)}
    VALUES{($1), ($2)} items[($1)|($2)]
    RETURNING{*} items[*]
INSERT
  statement INSERT
    INSERT INTO{t}
    VALUES{}
`,
		},
		{
			name: `insert with source query`,
			source: `INSERT INTO t WITH s AS (SELECT 1) SELECT * FROM s RETURNING id`,
			want: `INSERT
  statement INSERT
    INSERT INTO{t}
    RETURNING{id} items[id]
    source SELECT
      WITH{s AS (SELECT 1)}
      SELECT{*} items[*]
      FROM{s}
      cte SELECT s after "AS"
        SELECT{1} items[1]
`,
		},
		{
			name: `merge`,
			source: `MERGE INTO t USING s ON t.id = s.id WHEN MATCHED AND s.x = CASE WHEN 1 = 1 THEN 1 END THEN UPDATE SET x = s.x WHEN NOT MATCHED THEN INSERT (id) VALUES (s.id) RETURNING t.id`,
			want: `MERGE
  statement MERGE
    MERGE INTO{t}
    USING{s ON t.id = s.id}
    WHEN{MATCHED AND s.x = CASE WHEN 1 = 1 THEN 1 END THEN UPDATE SET x = s.x}
    WHEN{NOT MATCHED THEN INSERT (id) VALUES (s.id)}
    RETURNING{t.id} items[t.id]
`,
		},
		{
			name: `locking clauses`,
			source: `SELECT 1 FROM t FOR NO KEY UPDATE OF t NOWAIT; SELECT 1 FOR KEY SHARE; SELECT 1 FOR SHARE SKIP LOCKED; SELECT 1 FOR`,
			want: `SELECT
  statement SELECT
    SELECT{1} items[1]
    FROM{t}
    locking clause{OF t NOWAIT} lock=NO KEY UPDATE nowait=true skip=false
SELECT
  statement SELECT
    SELECT{1} items[1]
    locking clause{} lock=KEY SHARE nowait=false skip=false
SELECT
  statement SELECT
    SELECT{1} items[1]
    locking clause{SKIP LOCKED} lock=SHARE nowait=false skip=true
SELECT
  statement SELECT
    SELECT{1 FOR} items[1 FOR]
`,
		},
		{
			name: `select into, grouping, and fetch`,
			source: `SELECT a, count(DISTINCT b) INTO tmp FROM t GROUP BY a HAVING count(*) > 1 OFFSET 2 ROWS FETCH FIRST 3 ROWS ONLY`,
			want: `SELECT
  statement SELECT
    SELECT{a, count(DISTINCT b)} items[a|count(DISTINCT b)]
    INTO{tmp}
    FROM{t}
    GROUP BY{a} items[a]
    HAVING{count(*) > 1}
    OFFSET{2 ROWS}
    FETCH{FIRST 3 ROWS ONLY}
    call count[b] distinct
    call count[*] star
`,
		},
		{
			name: `set operations`,
			source: `SELECT a FROM t UNION SELECT a FROM u INTERSECT SELECT 1 EXCEPT DISTINCT SELECT 2`,
			want: `SELECT
  statement SELECT
    SELECT{a} items[a]
    FROM{t}
    set operation{}
    SELECT{a} items[a]
    FROM{u}
    set operation{}
    SELECT{1} items[1]
    set operation{}
    SELECT{2} items[2]
`,
		},
		{
			name: `calls and non-calls`,
			source: `SELECT pg_catalog.count(*), "MyFunc"(1), x::varchar(10), CAST(x AS numeric(10, 2)), ARRAY(SELECT 1), coalesce(max(a), 0), sum(ALL x), now() FROM unnest($1::int[]) AS u(id) WHERE EXISTS (SELECT 1) AND y = ANY($2)`,
			want: `SELECT
  statement SELECT
    SELECT{pg_catalog.count(*), "MyFunc"(1), x::varchar(10), CAST(x AS numeric(10, 2)), ARRAY(SELECT 1), coalesce(max(a), 0), sum(ALL x), now()} items[pg_catalog.count(*)|"MyFunc"(1)|x::varchar(10)|CAST(x AS numeric(10, 2))|ARRAY(SELECT 1)|coalesce(max(a), 0)|sum(ALL x)|now()]
    FROM{unnest($1::int[]) AS u(id)}
    WHERE{EXISTS (SELECT 1) AND y = ANY($2)}
    call count[*] star
    call MyFunc[1]
    call cast[x AS numeric(10, 2)]
    call coalesce[max(a)|0]
    call max[a]
    call sum[x]
    call now[]
    call unnest[$1::int[]]
    subquery SELECT after "ARRAY"
      SELECT{1} items[1]
    subquery SELECT after "EXISTS"
      SELECT{1} items[1]
`,
		},
		{
			name: `call suffixes`,
			source: `SELECT string_agg(x, ',' ORDER BY), f(1) WITHIN GROUP (x), count(*) FILTER (x), g() OVER (w ORDER BY x ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW), h() OVER (PARTITION BY a RANGE UNBOUNDED PRECEDING), i() OVER (), j() OVER`,
			want: `SELECT
  statement SELECT
    SELECT{string_agg(x, ',' ORDER BY), f(1) WITHIN GROUP (x), count(*) FILTER (x), g() OVER (w ORDER BY x ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW), h() OVER (PARTITION BY a RANGE UNBOUNDED PRECEDING), i() OVER (), j() OVER} items[string_agg(x, ',' ORDER BY)|f(1) WITHIN GROUP (x)|count(*) FILTER (x)|g() OVER (w ORDER BY x ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW)|h() OVER (PARTITION BY a RANGE UNBOUNDED PRECEDING)|i() OVER ()|j() OVER]
    call string_agg[x|','] order[]
    call f[1] within[]
    call count[*] star filter{x}
    call g[] over{w order[x]}
    call h[] over{ partition[a]}
    call i[] over{}
    call j[]
`,
		},
		{
			name: `distinct forms`,
			source: `SELECT ALL a FROM t; SELECT DISTINCT a FROM t; SELECT DISTINCT ON () a; SELECT DISTINCT`,
			want: `SELECT
  statement SELECT
    SELECT{a} items[a]
    FROM{t}
SELECT
  statement SELECT
    SELECT{a} items[a] distinct
    FROM{t}
SELECT
  statement SELECT
    SELECT{a} items[a] distinct on[]
SELECT
  statement SELECT
    SELECT{} distinct
`,
		},
		{
			name: `subquery in other statement`,
			source: `COPY (SELECT a FROM t) TO STDOUT`,
			want: `COPY
  statement statement
    subquery SELECT after "COPY"
      SELECT{a} items[a]
      FROM{t}
`,
		},
		{
			name: `parenthesized set operand`,
			source: `((SELECT 1)); (1)`,
			want: `
  statement SELECT
    subquery SELECT after "("
      SELECT{1} items[1]

  statement statement
`,
		},
		{
			name: `window clause`,
			source: `SELECT 1 WINDOW w, v AS (PARTITION BY a)`,
			want: `SELECT
  statement SELECT
    SELECT{1} items[1]
    WINDOW{w, v AS (PARTITION BY a)} items[w|v AS (PARTITION BY a)]
    window v{ partition[a]}
`,
		},
		{
			name: `update only and delete using`,
			source: `UPDATE ONLY t AS x SET a = 1; DELETE FROM t USING u WHERE t.id = u.id RETURNING t.id`,
			want: `UPDATE
  statement UPDATE
    UPDATE{ONLY t AS x}
    SET{a = 1} items[a = 1]
DELETE
  statement DELETE
    DELETE FROM{t}
    USING{u}
    WHERE{t.id = u.id}
    RETURNING{t.id} items[t.id]
`,
		},
		{
			name: `unterminated string`,
			source: `SELECT 'open`,
			want: `incomplete
SELECT
  statement SELECT
    SELECT{'open} items['open]
`,
		},
		{
			name: `unclosed parenthesis`,
			source: `SELECT (1; SELECT 2`,
			want: `incomplete
SELECT
  statement SELECT
    SELECT{(1; SELECT 2} items[(1; SELECT 2]
`,
		},
		{
			name: `unbalanced closers`,
			source: `SELECT 1); SELECT (]`,
			want: `incomplete
SELECT
  statement SELECT
    SELECT{1)} items[1)]
SELECT
  statement SELECT
    SELECT{(]} items[(]]
`,
		},
		{
			name: `statements without keyword`,
			source: `$1; 1`,
			want: `
  statement statement

  statement statement
`,
		},
		{
			name: `named windows`,
			source: `SELECT f(x ORDER BY y) OVER w2 FROM t WINDOW w2 AS (w1 ORDER BY z), w1 AS (PARTITION BY a) ORDER BY 1`,
			want: `SELECT
  statement SELECT
    SELECT{f(x ORDER BY y) OVER w2} items[f(x ORDER BY y) OVER w2]
    FROM{t}
    WINDOW{w2 AS (w1 ORDER BY z), w1 AS (PARTITION BY a)} items[w2 AS (w1 ORDER BY z)|w1 AS (PARTITION BY a)]
    ORDER BY{1} items[1]
    call f[x] order[y] over{w2}
    window w2{w1 order[z]}
    window w1{ partition[a]}
`,
		},
		{
			name: `case expression`,
			source: `SELECT a FROM t WHERE CASE WHEN a THEN b END ORDER BY a`,
			want: `SELECT
  statement SELECT
    SELECT{a} items[a]
    FROM{t}
    WHERE{CASE WHEN a THEN b END}
    ORDER BY{a} items[a]
`,
		},
		{
			name: "update from",
			source: `UPDATE t SET a = u.a FROM u WHERE t.id = u.id`,
			want: "UPDATE\n  statement UPDATE\n    UPDATE{t}\n    SET{a = u.a} items[a = u.a]\n    FROM{u}\n    WHERE{t.id = u.id}\n",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				if got := describe(test.source); got != test.want {
					t.Fatalf(
						"Scan(%q) =\n%s\nwant\n%s",
						test.source,
						got,
						test.want,
					)
				}
			},
		)
	}
}
