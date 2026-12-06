package sqlscan_test

import "testing"

func TestScanStructure(t *testing.T) {
	t.Parallel()

	tests := structureCases()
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

type structureCase struct {
	name string
	source string
	want string
}

func structureCases() []structureCase {
	return []structureCase{
		{
			name: `unscoped and scoped DML`,
			source: `DELETE FROM t; UPDATE t SET a = 1; DELETE FROM t WHERE id = $1`,
			want: "DELETE\n  statement DELETE\n    target t\n    DELETE FROM{t}\nUPDATE\n  statement UPDATE\n    target t\n    UPDATE{t}\n    SET{a = 1} items[a = 1]\nDELETE\n  statement DELETE\n    target t\n    DELETE FROM{t}\n    WHERE{id = $1}\n",
		},
		{
			name: `is distinct from`,
			source: `SELECT a FROM t WHERE a IS DISTINCT FROM b AND c IS NOT DISTINCT FROM d ORDER BY a`,
			want: "SELECT\n  statement SELECT\n    SELECT{a} items[a]\n    FROM{t}\n    WHERE{a IS DISTINCT FROM b AND c IS NOT DISTINCT FROM d}\n    ORDER BY{a} items[a]\n",
		},
		{
			name: `recursive common tables`,
			source: `WITH RECURSIVE r(n) AS (VALUES (1) UNION ALL SELECT n + 1 FROM r WHERE n < 5) SEARCH DEPTH FIRST BY n SET ord, s AS NOT MATERIALIZED (SELECT 2) SELECT n FROM r`,
			want: "WITH\n  statement SELECT\n    WITH{r(n) AS (VALUES (1) UNION ALL SELECT n + 1 FROM r WHERE n < 5) SEARCH DEPTH FIRST BY n SET ord, s AS NOT MATERIALIZED (SELECT 2)}\n    SELECT{n} items[n]\n    FROM{r}\n    cte VALUES r after \"AS\"\n      VALUES{(1)} items[(1)]\n      set operation{}\n      SELECT{n + 1} items[n + 1]\n      FROM{r}\n      WHERE{n < 5}\n    cte SELECT s after \"MATERIALIZED\"\n      SELECT{2} items[2]\n",
		},
		{
			name: `malformed common tables`,
			source: `WITH x SELECT 1; WITH x AS SELECT 1; WITH; WITH x AS (SELECT 1) CYCLE`,
			want: "WITH\n  statement SELECT\n    WITH{x}\n    SELECT{1} items[1]\nWITH\n  statement SELECT\n    WITH{x AS}\n    SELECT{1} items[1]\nWITH\n  statement statement\n    WITH{}\nWITH\n  statement statement\n    WITH{x AS (SELECT 1) CYCLE}\n    cte SELECT x after \"AS\"\n      SELECT{1} items[1]\n",
		},
		{
			name: `empty statements and comments`,
			source: `SELECT 1;; -- between
 SELECT 2; -- tail`,
			want: "SELECT -- between\n  statement SELECT\n    SELECT{1} items[1]\nSELECT -- tail\n  statement SELECT\n    SELECT{2} items[2]\n",
		},
		{
			name: `values level`,
			source: `VALUES (1, 2), (3, 4) ORDER BY 1 LIMIT 1`,
			want: "VALUES\n  statement VALUES\n    VALUES{(1, 2), (3, 4)} items[(1, 2)|(3, 4)]\n    ORDER BY{1} items[1]\n    LIMIT{1}\n",
		},
		{
			name: `insert values`,
			source: `INSERT INTO t (a) VALUES ($1), ($2) RETURNING *; INSERT INTO t DEFAULT VALUES`,
			want: "INSERT\n  statement INSERT\n    target t columns[a]\n    INSERT INTO{t (a)}\n    VALUES{($1), ($2)} items[($1)|($2)]\n    RETURNING{*} items[*]\nINSERT\n  statement INSERT\n    target t\n    INSERT INTO{t}\n    VALUES{}\n",
		},
		{
			name: `insert with source query`,
			source: `INSERT INTO t WITH s AS (SELECT 1) SELECT * FROM s RETURNING id`,
			want: "INSERT\n  statement INSERT\n    target t\n    INSERT INTO{t}\n    RETURNING{id} items[id]\n    source SELECT\n      WITH{s AS (SELECT 1)}\n      SELECT{*} items[*]\n      FROM{s}\n      cte SELECT s after \"AS\"\n        SELECT{1} items[1]\n",
		},
		{
			name: `merge`,
			source: `MERGE INTO t USING s ON t.id = s.id WHEN MATCHED AND s.x = CASE WHEN 1 = 1 THEN 1 END THEN UPDATE SET x = s.x WHEN NOT MATCHED THEN INSERT (id) VALUES (s.id) RETURNING t.id`,
			want: "MERGE\n  statement MERGE\n    target t\n    MERGE INTO{t}\n    USING{s ON t.id = s.id}\n    WHEN{MATCHED AND s.x = CASE WHEN 1 = 1 THEN 1 END THEN UPDATE SET x = s.x}\n    WHEN{NOT MATCHED THEN INSERT (id) VALUES (s.id)}\n    RETURNING{t.id} items[t.id]\n",
		},
		{
			name: `locking clauses`,
			source: `SELECT 1 FROM t FOR NO KEY UPDATE OF t NOWAIT; SELECT 1 FOR KEY SHARE; SELECT 1 FOR SHARE SKIP LOCKED; SELECT 1 FOR`,
			want: "SELECT\n  statement SELECT\n    SELECT{1} items[1]\n    FROM{t}\n    locking clause{OF t NOWAIT} lock=NO KEY UPDATE nowait=true skip=false\nSELECT\n  statement SELECT\n    SELECT{1} items[1]\n    locking clause{} lock=KEY SHARE nowait=false skip=false\nSELECT\n  statement SELECT\n    SELECT{1} items[1]\n    locking clause{SKIP LOCKED} lock=SHARE nowait=false skip=true\nSELECT\n  statement SELECT\n    SELECT{1 FOR} items[1 FOR]\n",
		},
		{
			name: `select into, grouping, and fetch`,
			source: `SELECT a, count(DISTINCT b) INTO tmp FROM t GROUP BY a HAVING count(*) > 1 OFFSET 2 ROWS FETCH FIRST 3 ROWS ONLY`,
			want: "SELECT\n  statement SELECT\n    SELECT{a, count(DISTINCT b)} items[a|count(DISTINCT b)]\n    INTO{tmp}\n    FROM{t}\n    GROUP BY{a} items[a]\n    HAVING{count(*) > 1}\n    OFFSET{2 ROWS}\n    FETCH{FIRST 3 ROWS ONLY}\n    call count[b] distinct\n    call count[*] star\n",
		},
		{
			name: `set operations`,
			source: `SELECT a FROM t UNION SELECT a FROM u INTERSECT SELECT 1 EXCEPT DISTINCT SELECT 2`,
			want: "SELECT\n  statement SELECT\n    SELECT{a} items[a]\n    FROM{t}\n    set operation{}\n    SELECT{a} items[a]\n    FROM{u}\n    set operation{}\n    SELECT{1} items[1]\n    set operation{}\n    SELECT{2} items[2]\n",
		},
		{
			name: `calls and non-calls`,
			source: `SELECT pg_catalog.count(*), "MyFunc"(1), x::varchar(10), CAST(x AS numeric(10, 2)), ARRAY(SELECT 1), coalesce(max(a), 0), sum(ALL x), now() FROM unnest($1::int[]) AS u(id) WHERE EXISTS (SELECT 1) AND y = ANY($2)`,
			want: "SELECT\n  statement SELECT\n    SELECT{pg_catalog.count(*), \"MyFunc\"(1), x::varchar(10), CAST(x AS numeric(10, 2)), ARRAY(SELECT 1), coalesce(max(a), 0), sum(ALL x), now()} items[pg_catalog.count(*)|\"MyFunc\"(1)|x::varchar(10)|CAST(x AS numeric(10, 2))|ARRAY(SELECT 1)|coalesce(max(a), 0)|sum(ALL x)|now()]\n    FROM{unnest($1::int[]) AS u(id)}\n    WHERE{EXISTS (SELECT 1) AND y = ANY($2)}\n    call count[*] star\n    call MyFunc[1]\n    call cast[x AS numeric(10, 2)]\n    call coalesce[max(a)|0]\n    call max[a]\n    call sum[x]\n    call now[]\n    call unnest[$1::int[]]\n    subquery SELECT after \"ARRAY\"\n      SELECT{1} items[1]\n    subquery SELECT after \"EXISTS\"\n      SELECT{1} items[1]\n",
		},
		{
			name: `call suffixes`,
			source: `SELECT string_agg(x, ',' ORDER BY), f(1) WITHIN GROUP (x), count(*) FILTER (x), g() OVER (w ORDER BY x ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW), h() OVER (PARTITION BY a RANGE UNBOUNDED PRECEDING), i() OVER (), j() OVER`,
			want: "SELECT\n  statement SELECT\n    SELECT{string_agg(x, ',' ORDER BY), f(1) WITHIN GROUP (x), count(*) FILTER (x), g() OVER (w ORDER BY x ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW), h() OVER (PARTITION BY a RANGE UNBOUNDED PRECEDING), i() OVER (), j() OVER} items[string_agg(x, ',' ORDER BY)|f(1) WITHIN GROUP (x)|count(*) FILTER (x)|g() OVER (w ORDER BY x ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW)|h() OVER (PARTITION BY a RANGE UNBOUNDED PRECEDING)|i() OVER ()|j() OVER]\n    call string_agg[x|','] order[]\n    call f[1] within[]\n    call count[*] star filter{x}\n    call g[] over{w order[x]}\n    call h[] over{ partition[a]}\n    call i[] over{}\n    call j[]\n",
		},
		{
			name: `distinct forms`,
			source: `SELECT ALL a FROM t; SELECT DISTINCT a FROM t; SELECT DISTINCT ON () a; SELECT DISTINCT`,
			want: "SELECT\n  statement SELECT\n    SELECT{a} items[a]\n    FROM{t}\nSELECT\n  statement SELECT\n    SELECT{a} items[a] distinct\n    FROM{t}\nSELECT\n  statement SELECT\n    SELECT{a} items[a] distinct on[]\nSELECT\n  statement SELECT\n    SELECT{} distinct\n",
		},
		{
			name: `subquery in other statement`,
			source: `COPY (SELECT a FROM t) TO STDOUT`,
			want: "COPY\n  statement statement\n    subquery SELECT after \"COPY\"\n      SELECT{a} items[a]\n      FROM{t}\n",
		},
		{
			name: `window clause`,
			source: `SELECT 1 WINDOW w, v AS (PARTITION BY a)`,
			want: "SELECT\n  statement SELECT\n    SELECT{1} items[1]\n    WINDOW{w, v AS (PARTITION BY a)} items[w|v AS (PARTITION BY a)]\n    window v{ partition[a]}\n",
		},
		{
			name: `update only and delete using`,
			source: `UPDATE ONLY t AS x SET a = 1; DELETE FROM t USING u WHERE t.id = u.id RETURNING t.id`,
			want: "UPDATE\n  statement UPDATE\n    target t\n    UPDATE{ONLY t AS x}\n    SET{a = 1} items[a = 1]\nDELETE\n  statement DELETE\n    target t\n    DELETE FROM{t}\n    USING{u}\n    WHERE{t.id = u.id}\n    RETURNING{t.id} items[t.id]\n",
		},
		{
			name: `unterminated string`,
			source: `SELECT 'open`,
			want: "incomplete\nSELECT\n  statement SELECT\n    SELECT{'open} items['open]\n",
		},
		{
			name: `unclosed parenthesis`,
			source: `SELECT (1; SELECT 2`,
			want: "incomplete\nSELECT\n  statement SELECT\n    SELECT{(1; SELECT 2} items[(1; SELECT 2]\n",
		},
		{
			name: `unbalanced closers`,
			source: `SELECT 1); SELECT (]`,
			want: "incomplete\nSELECT\n  statement SELECT\n    SELECT{1)} items[1)]\nSELECT\n  statement SELECT\n    SELECT{(]} items[(]]\n",
		},
		{
			name: `statements without keyword`,
			source: `$1; 1`,
			want: "\n  statement statement\n\n  statement statement\n",
		},
		{
			name: `named windows`,
			source: `SELECT f(x ORDER BY y) OVER w2 FROM t WINDOW w2 AS (w1 ORDER BY z), w1 AS (PARTITION BY a) ORDER BY 1`,
			want: "SELECT\n  statement SELECT\n    SELECT{f(x ORDER BY y) OVER w2} items[f(x ORDER BY y) OVER w2]\n    FROM{t}\n    WINDOW{w2 AS (w1 ORDER BY z), w1 AS (PARTITION BY a)} items[w2 AS (w1 ORDER BY z)|w1 AS (PARTITION BY a)]\n    ORDER BY{1} items[1]\n    call f[x] order[y] over{w2}\n    window w2{w1 order[z]}\n    window w1{ partition[a]}\n",
		},
		{
			name: `case expression`,
			source: `SELECT a FROM t WHERE CASE WHEN a THEN b END ORDER BY a`,
			want: "SELECT\n  statement SELECT\n    SELECT{a} items[a]\n    FROM{t}\n    WHERE{CASE WHEN a THEN b END}\n    ORDER BY{a} items[a]\n",
		},
		{
			name: "update from",
			source: `UPDATE t SET a = u.a FROM u WHERE t.id = u.id`,
			want: "UPDATE\n  statement UPDATE\n    target t\n    UPDATE{t}\n    SET{a = u.a} items[a = u.a]\n    FROM{u}\n    WHERE{t.id = u.id}\n",
		},
		{
			name: "nested parenthesized statement",
			source: "((SELECT 1)); (1)",
			want: "\n  statement SELECT\n    subquery SELECT after \"\"\n      subquery SELECT after \"(\"\n        SELECT{1} items[1]\n\n  statement statement\n",
		},
		{
			name: "is distinct from in update",
			source: "UPDATE t SET a = $1 WHERE id = $2 AND a IS DISTINCT FROM $1; UPDATE t SET a = b IS NOT DISTINCT FROM c FROM u WHERE t.id = u.id",
			want: "UPDATE\n  statement UPDATE\n    target t\n    UPDATE{t}\n    SET{a = $1} items[a = $1]\n    WHERE{id = $2 AND a IS DISTINCT FROM $1}\nUPDATE\n  statement UPDATE\n    target t\n    UPDATE{t}\n    SET{a = b IS NOT DISTINCT FROM c} items[a = b IS NOT DISTINCT FROM c]\n    FROM{u}\n    WHERE{t.id = u.id}\n",
		},
		{
			name: "nested parenthesized set operation in from",
			source: "SELECT * FROM ((SELECT a FROM t) UNION ALL (SELECT a FROM u) LIMIT 10) s",
			want: "SELECT\n  statement SELECT\n    SELECT{*} items[*]\n    FROM{((SELECT a FROM t) UNION ALL (SELECT a FROM u) LIMIT 10) s}\n    subquery SELECT after \"FROM\"\n      set operation{(SELECT a FROM u)}\n      LIMIT{10}\n      subquery SELECT after \"(\"\n        SELECT{a} items[a]\n        FROM{t}\n      subquery SELECT after \"ALL\"\n        SELECT{a} items[a]\n        FROM{u}\n",
		},
		{
			name: "nested parenthesized set operation in in",
			source: "SELECT 1 WHERE x IN ((SELECT a FROM t) EXCEPT (SELECT a FROM u)) AND y = ((SELECT 1) + 1)",
			want: "SELECT\n  statement SELECT\n    SELECT{1} items[1]\n    WHERE{x IN ((SELECT a FROM t) EXCEPT (SELECT a FROM u)) AND y = ((SELECT 1) + 1)}\n    subquery SELECT after \"IN\"\n      set operation{(SELECT a FROM u)}\n      subquery SELECT after \"(\"\n        SELECT{a} items[a]\n        FROM{t}\n      subquery SELECT after \"EXCEPT\"\n        SELECT{a} items[a]\n        FROM{u}\n    subquery SELECT after \"(\"\n      SELECT{1} items[1]\n",
		},
		{
			name: "unclosed case",
			source: "SELECT CASE WHEN a THEN 1 FROM t",
			want: "incomplete\nSELECT\n  statement SELECT\n    SELECT{CASE WHEN a THEN 1 FROM t} items[CASE WHEN a THEN 1 FROM t]\n",
		},
		{
			name: "insert targets and conflicts",
			source: "INSERT INTO s.t AS x (a, b) VALUES (1, 2) ON CONFLICT (a, lower(b)) WHERE a > 0 DO UPDATE SET b = 2; INSERT INTO t VALUES (1) ON CONFLICT ON CONSTRAINT t_pkey DO NOTHING; INSERT INTO t (SELECT 1) ON CONFLICT DO NOTHING; INSERT INTO t () VALUES (); INSERT INTO t ON CONFLICT () DO",
			want: "INSERT\n  statement INSERT\n    target s.t columns[a|b]\n    INSERT INTO{s.t AS x (a, b)}\n    VALUES{(1, 2)} items[(1, 2)]\n    ON CONFLICT{(a, lower(b)) WHERE a > 0 DO UPDATE SET b = 2} conflict[a|lower(b)] constraint= action=UPDATE\n    call lower[b]\nINSERT\n  statement INSERT\n    target t\n    INSERT INTO{t}\n    VALUES{(1)} items[(1)]\n    ON CONFLICT{ON CONSTRAINT t_pkey DO NOTHING} conflict[] constraint=t_pkey action=NOTHING\nINSERT\n  statement INSERT\n    target t\n    INSERT INTO{t (SELECT 1)}\n    ON CONFLICT{DO NOTHING} conflict[] constraint= action=NOTHING\n    subquery SELECT after \"t\"\n      SELECT{1} items[1]\nINSERT\n  statement INSERT\n    target t columns[]\n    INSERT INTO{t ()}\n    VALUES{()} items[()]\nINSERT\n  statement INSERT\n    target t\n    INSERT INTO{t}\n    ON CONFLICT{() DO} conflict[] constraint= action=\n",
		},
		{
			name: "write targets",
			source: "UPDATE ONLY s.t SET a = 1; DELETE FROM ONLY t WHERE a; MERGE INTO t USING s ON true WHEN MATCHED THEN DELETE; UPDATE s. SET a = 1",
			want: "UPDATE\n  statement UPDATE\n    target s.t\n    UPDATE{ONLY s.t}\n    SET{a = 1} items[a = 1]\nDELETE\n  statement DELETE\n    target t\n    DELETE FROM{ONLY t}\n    WHERE{a}\nMERGE\n  statement MERGE\n    target t\n    MERGE INTO{t}\n    USING{s ON true}\n    WHEN{MATCHED THEN DELETE}\nUPDATE\n  statement UPDATE\n    target s\n    UPDATE{s.}\n    SET{a = 1} items[a = 1]\n",
		},
		{
			name: "parenthesized call arguments",
			source: "SELECT json_agg((SELECT x FROM u WHERE u.id = t.id) ORDER BY t.id), row_to_json((SELECT a)) FROM t",
			want: "SELECT\n  statement SELECT\n    SELECT{json_agg((SELECT x FROM u WHERE u.id = t.id) ORDER BY t.id), row_to_json((SELECT a))} items[json_agg((SELECT x FROM u WHERE u.id = t.id) ORDER BY t.id)|row_to_json((SELECT a))]\n    FROM{t}\n    call json_agg[(SELECT x FROM u WHERE u.id = t.id)] order[t.id]\n    call row_to_json[(SELECT a)]\n    subquery SELECT after \"(\"\n      SELECT{x} items[x]\n      FROM{u}\n      WHERE{u.id = t.id}\n    subquery SELECT after \"(\"\n      SELECT{a} items[a]\n",
		},
		{
			name: "insert with doubly parenthesized source",
			source: "INSERT INTO t ((SELECT 1))",
			want: "INSERT\n  statement INSERT\n    target t\n    INSERT INTO{t ((SELECT 1))}\n    subquery SELECT after \"t\"\n      subquery SELECT after \"(\"\n        SELECT{1} items[1]\n",
		},
		{
			name: "locked parenthesized operand in FROM",
			source: "SELECT * FROM ((SELECT a FROM t) FOR UPDATE) s",
			want: "SELECT\n  statement SELECT\n    SELECT{*} items[*]\n    FROM{((SELECT a FROM t) FOR UPDATE) s}\n    subquery SELECT after \"FROM\"\n      locking clause{} lock=UPDATE nowait=false skip=false\n      subquery SELECT after \"(\"\n        SELECT{a} items[a]\n        FROM{t}\n",
		},
		{
			name: "exists over a parenthesized set operation",
			source: "SELECT 1 WHERE EXISTS ((SELECT 1) UNION (SELECT 2))",
			want: "SELECT\n  statement SELECT\n    SELECT{1} items[1]\n    WHERE{EXISTS ((SELECT 1) UNION (SELECT 2))}\n    subquery SELECT after \"EXISTS\"\n      set operation{(SELECT 2)}\n      subquery SELECT after \"(\"\n        SELECT{1} items[1]\n      subquery SELECT after \"UNION\"\n        SELECT{2} items[2]\n",
		},
		{
			name: "array over an ordered parenthesized query",
			source: "SELECT ARRAY((SELECT a FROM t) ORDER BY a)",
			want: "SELECT\n  statement SELECT\n    SELECT{ARRAY((SELECT a FROM t) ORDER BY a)} items[ARRAY((SELECT a FROM t) ORDER BY a)]\n    subquery SELECT after \"ARRAY\"\n      ORDER BY{a} items[a]\n      subquery SELECT after \"(\"\n        SELECT{a} items[a]\n        FROM{t}\n",
		},
		{
			name: "keywords before parentheses are not calls",
			source: "DECLARE c CURSOR FOR (SELECT 1); COPY (SELECT a FROM t) TO STDOUT; SELECT ts AT TIME ZONE (z) FROM t; INSERT INTO t OVERRIDING SYSTEM VALUE (SELECT 1)",
			want: "DECLARE\n  statement statement\n    subquery SELECT after \"FOR\"\n      SELECT{1} items[1]\nCOPY\n  statement statement\n    subquery SELECT after \"COPY\"\n      SELECT{a} items[a]\n      FROM{t}\nSELECT\n  statement SELECT\n    SELECT{ts AT TIME ZONE (z)} items[ts AT TIME ZONE (z)]\n    FROM{t}\nINSERT\n  statement INSERT\n    target t\n    INSERT INTO{t OVERRIDING SYSTEM VALUE (SELECT 1)}\n    subquery SELECT after \"VALUE\"\n      SELECT{1} items[1]\n",
		},
		{
			name: "column named distinct",
			source: "SELECT t.distinct FROM t; SELECT 1 AS distinct FROM t WHERE a IS NOT DISTINCT FROM b",
			want: "SELECT\n  statement SELECT\n    SELECT{t.distinct} items[t.distinct]\n    FROM{t}\nSELECT\n  statement SELECT\n    SELECT{1 AS distinct} items[1 AS distinct]\n    FROM{t}\n    WHERE{a IS NOT DISTINCT FROM b}\n",
		},
		{
			name: "locking after parenthesized operand",
			source: "(SELECT a FROM t ORDER BY a) FOR UPDATE SKIP LOCKED",
			want: "\n  statement SELECT\n    locking clause{SKIP LOCKED} lock=UPDATE nowait=false skip=true\n    subquery SELECT after \"\"\n      SELECT{a} items[a]\n      FROM{t}\n      ORDER BY{a} items[a]\n",
		},
		{
			name: "comments after a semicolon",
			source: "DELETE FROM a; -- keep a\nDELETE FROM b; /* b */\n-- before c\nDELETE FROM c; /* x */ SELECT 2",
			want: "DELETE -- keep a\n  statement DELETE\n    target a\n    DELETE FROM{a}\nDELETE /* b */\n  statement DELETE\n    target b\n    DELETE FROM{b}\nDELETE -- before c /* x */\n  statement DELETE\n    target c\n    DELETE FROM{c}\nSELECT\n  statement SELECT\n    SELECT{2} items[2]\n",
		},
		{
			name: "comments after an empty statement",
			source: "; -- lead\nDELETE FROM a;; -- keep a\nDELETE FROM b",
			want: "DELETE -- lead -- keep a\n  statement DELETE\n    target a\n    DELETE FROM{a}\nDELETE\n  statement DELETE\n    target b\n    DELETE FROM{b}\n",
		},
	}
}
