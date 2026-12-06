package rulecatalog_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// runCachedSQLRule lints files with one rule twice through the package
// analyzer cache, which rejects duplicate diagnostics when it stores or
// replays a result, and returns the replayed result.
func runCachedSQLRule(t *testing.T, ruleID string, files map[string]string) analysis.PackageResult {
	t.Helper()
	root := queryInLoopModule(t, files)
	if err := os.WriteFile(
		filepath.Join(root, "pgx", "batch_identifier.go"),
		[]byte(
			"package pgx\n\ntype Identifier []string\n\nfunc (Identifier) Sanitize() string { return \"\" }\n",
		),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	var result analysis.PackageResult
	for run := range 2 {
		statistics := analysis.NewStatistics()
		result, err = analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
				SourceGoVersion: "go1.25",
				Statistics: statistics,
				Cache: &analysis.PackageCacheOptions{
					Store: store,
					ToolVersion: "v0.1.0",
					BuildGoVersion: runtime.Version(),
					SourceGoVersion: "1.25",
					Configuration: cache.DigestOf([]byte(ruleID)),
					FormatterMode: "glippy-v1",
				},
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: []string{"."},
				ModuleMode: analysis.ModuleReadonly,
				Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
				GOOS: runtime.GOOS,
				GOARCH: runtime.GOARCH,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		snapshot := statistics.Snapshot()
		if run == 1 &&
			(snapshot.Cache.Hits == 0 ||
				snapshot.Cache.Hits != snapshot.Cache.Lookups ||
				snapshot.Cache.Invalidations != 0) {
			t.Fatalf("cached run cache = %#v", snapshot.Cache)
		}
	}
	return result
}

func TestSQLValueInterpolationReportsEachHoleOnceThroughTheCache(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type request struct{ Name, Key string }

func union(ctx context.Context, conn *pgx.Conn, r request) {
	match := "'" + r.Name + "'"
	_, _ = conn.Query(ctx, "SELECT id FROM a WHERE n = "+match+" UNION SELECT id FROM b WHERE n = "+match)
}

func columnThenValue(ctx context.Context, conn *pgx.Conn, r request) {
	key := r.Key
	_, _ = conn.Exec(ctx, "SELECT "+key+" FROM t")
	_, _ = conn.Exec(ctx, "DELETE FROM t WHERE k = "+key)
}
`
	result := runCachedSQLRule(
		t,
		"sql-value-interpolation",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"sql-value-interpolation",
		"sql-value-interpolation",
		[]string{"r.Name", "r.Key"},
	)
}

func TestSQLValueInterpolationStaysLinearOverManyQueries(t *testing.T) {
	t.Parallel()

	var body strings.Builder
	want := make([]string, 0, 30)
	for index := range 30 {
		fmt.Fprintf(
			&body,
			"\tq%[1]d := \"SELECT id FROM t WHERE n = '\" + v[%[1]d] + \"'\"\n\t_, _ = conn.Exec(ctx, q%[1]d)\n",
			index,
		)
		want = append(want, fmt.Sprintf("v[%d]", index))
	}
	input := "package sample\n\nimport (\n\t\"context\"\n\n\t\"github.com/jackc/pgx/v5\"\n)\n\nfunc many(ctx context.Context, conn *pgx.Conn, v []string) {\n" +
		body.String() +
		"}\n"
	started := time.Now()
	result := runSQLValueInterpolation(t, map[string]string{"sample.go": input})
	if elapsed := time.Since(started); elapsed > 30 * time.Second {
		t.Fatalf("sql-value-interpolation took %s for 30 query pairs", elapsed)
	}
	assertRuleRanges(
		t,
		input,
		result,
		"sql-value-interpolation",
		"sql-value-interpolation",
		want,
	)
}

func TestSQLStringBuildingReportsEachHoleOnceThroughTheCache(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type store struct{ Schema string }

func reused(ctx context.Context, conn *pgx.Conn, s store) {
	query := "SELECT id FROM " + s.Schema + ".t WHERE a = " + s.Schema
	_, _ = conn.Query(ctx, query)
	_, _ = conn.Exec(ctx, query)
}
`
	result := runCachedSQLRule(t, "sql-string-building", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"sql-string-building",
		"sql-string-building",
		[]string{"s.Schema", "s.Schema"},
	)
}
