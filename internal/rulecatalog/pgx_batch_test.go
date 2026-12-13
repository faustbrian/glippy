package rulecatalog_test

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// pgxBatchModule writes a module with stub pgx v5 batch APIs.
func pgxBatchModule(t *testing.T, input string) string {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/pgxlifecycle\n\ngo 1.25.0\n\nrequire github.com/jackc/pgx/v5 v5.0.0\n\nreplace github.com/jackc/pgx/v5 => ./pgx\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "pgx", "go.mod"),
		"module github.com/jackc/pgx/v5\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "pgx", "pgx.go"),
		`package pgx

import "context"

type Row interface{ Scan(...any) error }

type Rows interface{ Close() }

type QueuedQuery struct{}

func (*QueuedQuery) Exec(func(int64) error) {}

type Batch struct{ QueuedQueries []*QueuedQuery }

func (*Batch) Queue(string, ...any) *QueuedQuery { return nil }
func (*Batch) Len() int { return 0 }

type BatchResults interface {
	Exec() (int64, error)
	Query() (Rows, error)
	QueryRow() Row
	Close() error
}

type Conn struct{}

func (*Conn) SendBatch(context.Context, *Batch) BatchResults { return nil }

type Tx interface {
	SendBatch(context.Context, *Batch) BatchResults
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "pgx", "pgxpool", "pool.go"),
		`package pgxpool

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type Pool struct{}

func (*Pool) SendBatch(context.Context, *pgx.Batch) pgx.BatchResults { return nil }

type Conn struct{}

func (*Conn) SendBatch(context.Context, *pgx.Batch) pgx.BatchResults { return nil }
`,
	)
	writeFixture(t, filepath.Join(root, "sample", "sample.go"), input)
	writeFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		`package helper

import "github.com/jackc/pgx/v5"

func Borrow(pgx.BatchResults) {}

func Finish(results pgx.BatchResults) error { return results.Close() }
`,
	)
	return root
}

func TestPGXBatchNotClosedReportsOpenResults(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"example.com/pgxlifecycle/helper"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func missing(ctx context.Context, pool *pgxpool.Pool, batch *pgx.Batch) error {
	poolResults := pool.SendBatch(ctx, batch)
	_, err := poolResults.Exec()
	return err
}

func early(ctx context.Context, tx pgx.Tx, batch *pgx.Batch) error {
	txResults := tx.SendBatch(ctx, batch)
	if _, err := txResults.Exec(); err != nil {
		return err
	}
	return txResults.Close()
}

func borrowed(ctx context.Context, conn *pgx.Conn, batch *pgx.Batch) {
	connResults := conn.SendBatch(ctx, batch)
	helper.Borrow(connResults)
}

func acquired(ctx context.Context, conn *pgxpool.Conn, batch *pgx.Batch) error {
	acquiredResults := conn.SendBatch(ctx, batch)
	_, err := acquiredResults.Exec()
	return err
}

func deferred(ctx context.Context, pool *pgxpool.Pool, batch *pgx.Batch) error {
	results := pool.SendBatch(ctx, batch)
	defer results.Close()
	_, err := results.Exec()
	return err
}

func finished(ctx context.Context, pool *pgxpool.Pool, batch *pgx.Batch) error {
	results := pool.SendBatch(ctx, batch)
	return helper.Finish(results)
}

func inCase(ctx context.Context, pool *pgxpool.Pool, batch *pgx.Batch, kind int) {
	switch kind {
	case 1:
		caseResults := pool.SendBatch(ctx, batch)
		_, _ = caseResults.Exec()
	}
}

func earlyDeferred(ctx context.Context, pool *pgxpool.Pool, batch *pgx.Batch) {
	var earlyResults pgx.BatchResults
	defer func() { earlyResults.Close() }()
	earlyResults = pool.SendBatch(ctx, batch)
}

func returned(ctx context.Context, pool *pgxpool.Pool, batch *pgx.Batch) pgx.BatchResults {
	results := pool.SendBatch(ctx, batch)
	return results
}
`
	root := pgxBatchModule(t, input)
	result := runPGXLifecycleRule(t, root, "pgx-batch-not-closed")
	assertRuleRanges(
		t,
		input,
		result,
		"pgx-batch-not-closed",
		"batch-not-closed",
		[]string{
			"poolResults",
			"txResults",
			"connResults",
			"acquiredResults",
			"caseResults",
		},
	)
	generic := runPGXLifecycleRule(t, root, "resource-not-closed")
	if len(generic.Files) != 1 || len(generic.Files[0].Diagnostics) != 0 {
		t.Fatalf("resource-not-closed reported batch results: %#v", generic.Files)
	}
}

func TestPGXBatchResultCountReportsMismatchedReads(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func fewer(ctx context.Context, pool *pgxpool.Pool) error {
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO a VALUES (1)")
	batch.Queue("INSERT INTO b VALUES (1)")
	results := pool.SendBatch(ctx, batch)
	defer results.Close()
	_, err := results.Exec()
	return err
}

func more(ctx context.Context, tx pgx.Tx) error {
	var batch pgx.Batch
	batch.Queue("INSERT INTO a VALUES (1)")
	results := tx.SendBatch(ctx, &batch)
	defer results.Close()
	if _, err := results.Exec(); err != nil { return err }
	var id int
	return results.QueryRow().Scan(&id)
}

func nilChecked(ctx context.Context, tx pgx.Tx) error {
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO a VALUES (1) RETURNING id")
	nilResults := tx.SendBatch(ctx, batch)
	if nilResults == nil {
		return nil
	}
	defer nilResults.Close()
	if _, err := nilResults.Exec(); err != nil { return err }
	_, err := nilResults.Exec()
	return err
}

func matched(ctx context.Context, pool *pgxpool.Pool) error {
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO a VALUES (1)")
	batch.Queue("SELECT 1")
	results := pool.SendBatch(ctx, batch)
	defer results.Close()
	if _, err := results.Exec(); err != nil { return err }
	rows, err := results.Query()
	if err != nil { return err }
	rows.Close()
	return nil
}

func looped(ctx context.Context, pool *pgxpool.Pool, ids []int) error {
	batch := &pgx.Batch{}
	for range ids {
		batch.Queue("INSERT INTO a VALUES (1)")
	}
	results := pool.SendBatch(ctx, batch)
	defer results.Close()
	_, err := results.Exec()
	return err
}

func callbacks(ctx context.Context, pool *pgxpool.Pool) error {
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO a VALUES (1)").Exec(func(int64) error { return nil })
	batch.Queue("INSERT INTO b VALUES (1)").Exec(func(int64) error { return nil })
	return pool.SendBatch(ctx, batch).Close()
}

func passed(ctx context.Context, pool *pgxpool.Pool) error {
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO a VALUES (1)")
	batch.Queue("INSERT INTO b VALUES (1)")
	results := pool.SendBatch(ctx, batch)
	return drain(results, batch.Len())
}

func drain(results pgx.BatchResults, count int) error {
	defer results.Close()
	for range count {
		if _, err := results.Exec(); err != nil { return err }
	}
	return nil
}

func parameter(ctx context.Context, pool *pgxpool.Pool, batch *pgx.Batch) error {
	results := pool.SendBatch(ctx, batch)
	defer results.Close()
	_, err := results.Exec()
	return err
}

func returnsBatch(ctx context.Context, pool *pgxpool.Pool) *pgx.Batch {
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO a VALUES (1)")
	results := pool.SendBatch(ctx, batch)
	_ = results.Close()
	return batch
}

func discardedClose(ctx context.Context, discardPool *pgxpool.Pool) {
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO a VALUES (1)")
	batch.Queue("INSERT INTO b VALUES (1)")
	discarded := discardPool.SendBatch(ctx, batch)
	_ = discarded.Close()
}

func checkedClose(ctx context.Context, pool *pgxpool.Pool) error {
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO a VALUES (1)")
	batch.Queue("INSERT INTO b VALUES (1)")
	results := pool.SendBatch(ctx, batch)
	return results.Close()
}

func checkedAfterRead(ctx context.Context, pool *pgxpool.Pool) error {
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO a VALUES (1)")
	batch.Queue("INSERT INTO b VALUES (1)")
	results := pool.SendBatch(ctx, batch)
	if _, err := results.Exec(); err != nil {
		_ = results.Close()
		return err
	}
	if err := results.Close(); err != nil { return err }
	return nil
}

func deferredChecked(ctx context.Context, pool *pgxpool.Pool) (err error) {
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO a VALUES (1)")
	batch.Queue("INSERT INTO b VALUES (1)")
	results := pool.SendBatch(ctx, batch)
	defer func() {
		if closeErr := results.Close(); err == nil { err = closeErr }
	}()
	return nil
}

func branchRead(ctx context.Context, pool *pgxpool.Pool, both bool) error {
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO a VALUES (1)")
	results := pool.SendBatch(ctx, batch)
	defer results.Close()
	if both {
		if _, err := results.Exec(); err != nil { return err }
	} else {
		if _, err := results.Exec(); err != nil { return err }
	}
	return nil
}

func caseRead(ctx context.Context, pool *pgxpool.Pool, kind int) error {
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO a VALUES (1)")
	results := pool.SendBatch(ctx, batch)
	defer results.Close()
	switch kind {
	case 1:
		_, err := results.Exec()
		return err
	default:
		_, err := results.Exec()
		return err
	}
}

func branchQueue(ctx context.Context, pool *pgxpool.Pool, extra bool) error {
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO a VALUES (1)")
	if extra {
		batch.Queue("INSERT INTO b VALUES (1)")
	}
	results := pool.SendBatch(ctx, batch)
	defer results.Close()
	_, err := results.Exec()
	return err
}

func newBatch(ctx context.Context, newPool *pgxpool.Pool) error {
	batch := new(pgx.Batch)
	batch.Queue("INSERT INTO a VALUES (1)")
	batch.Queue("INSERT INTO b VALUES (1)")
	results := newPool.SendBatch(ctx, batch)
	defer results.Close()
	_, err := results.Exec()
	return err
}

func buildAuditBatch(string) *pgx.Batch { return &pgx.Batch{} }

func aliased(ctx context.Context, tx pgx.Tx, shared *pgx.Batch) error {
	batch := shared
	batch.Queue("INSERT INTO a VALUES (1)")
	results := tx.SendBatch(ctx, batch)
	defer results.Close()
	_, err := results.Exec()
	if err != nil { return err }
	_, err = results.Exec()
	return err
}

func helperBuilt(ctx context.Context, tx pgx.Tx) error {
	batch := buildAuditBatch("event")
	results := tx.SendBatch(ctx, batch)
	defer results.Close()
	_, err := results.Exec()
	return err
}

func queuedLiteral(ctx context.Context, tx pgx.Tx, queued []*pgx.QueuedQuery) error {
	batch := &pgx.Batch{QueuedQueries: queued}
	results := tx.SendBatch(ctx, batch)
	defer results.Close()
	_, err := results.Exec()
	return err
}

func reassigned(ctx context.Context, tx pgx.Tx) error {
	batch := &pgx.Batch{}
	batch = buildAuditBatch("event")
	results := tx.SendBatch(ctx, batch)
	defer results.Close()
	_, err := results.Exec()
	return err
}

type recorder struct{}

func (recorder) SendBatch(context.Context, *pgx.Batch) {}

func recorded(ctx context.Context, pool *pgxpool.Pool, rec recorder) error {
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO a VALUES (1)")
	batch.Queue("INSERT INTO b VALUES (1)")
	rec.SendBatch(ctx, batch)
	results := pool.SendBatch(ctx, batch)
	defer results.Close()
	_, err := results.Exec()
	return err
}

func readInLiteral(ctx context.Context, pool *pgxpool.Pool) error {
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO a VALUES (1)")
	batch.Queue("INSERT INTO b VALUES (1)")
	results := pool.SendBatch(ctx, batch)
	defer results.Close()
	read := func() error { _, err := results.Exec(); return err }
	return read()
}
`
	root := pgxBatchModule(t, input)
	result := runPGXLifecycleRule(t, root, "pgx-batch-result-count")
	assertRuleRanges(
		t,
		input,
		result,
		"pgx-batch-result-count",
		"batch-result-count",
		[]string{
			"pool.SendBatch(ctx, batch)",
			"tx.SendBatch(ctx, &batch)",
			"tx.SendBatch(ctx, batch)",
			"discardPool.SendBatch(ctx, batch)",
			"newPool.SendBatch(ctx, batch)",
		},
	)
}

func TestPGXBatchRulesMetadataAndIncompleteContext(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range
		[]rules.Rule{rules.NewPGXBatchNotClosedRule(), rules.NewPGXBatchResultCountRule()} {
		metadata, found := registry.Metadata(rule.Metadata().ID)
		if !found ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetCorrectness},
			) ||
			metadata.Requirement != rules.RequireControlFlow ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			len(metadata.Fixes) != 0 {
			t.Fatalf(
				"%s metadata = %#v, found = %v",
				rule.Metadata().ID,
				metadata,
				found,
			)
		}
		controlFlow := rule.(rules.ControlFlowRule)
		if findings, err := controlFlow.RunControlFlow(nil); err == nil || findings != nil {
			t.Fatalf(
				"%s RunControlFlow(nil) = %#v, %v",
				rule.Metadata().ID,
				findings,
				err,
			)
		}
	}
}
