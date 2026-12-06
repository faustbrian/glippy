package rules_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestPGXBatchResultCountReportsRangeErrors(t *testing.T) {
	t.Parallel()

	ctx := pgxMismatchedControlFlowContext(
		t,
		map[string]string{
			"github.com/jackc/pgx/v5": "package pgx\n\ntype QueuedQuery struct{}\n\ntype Batch struct{}\n\nfunc (*Batch) Queue(string, ...any) *QueuedQuery { return nil }\n\ntype BatchResults interface {\n\tExec() (int64, error)\n\tClose() error\n}\n\ntype Conn struct{}\n\nfunc (*Conn) SendBatch(any, *Batch) BatchResults { return nil }\n",
		},
		"package sample\n\nimport \"github.com/jackc/pgx/v5\"\n\nfunc send(conn *pgx.Conn) error {\n\tbatch := &pgx.Batch{}\n\tbatch.Queue(\"INSERT INTO a VALUES (1)\")\n\tbatch.Queue(\"INSERT INTO b VALUES (1)\")\n\tresults := conn.SendBatch(nil, batch)\n\tdefer results.Close()\n\t_, err := results.Exec()\n\treturn err\n}\n",
	)
	rule := rules.NewPGXBatchResultCountRule().(rules.ControlFlowRule)
	if findings, err := rule.RunControlFlow(ctx); err == nil || findings != nil {
		t.Fatalf("RunControlFlow(mismatched source) = %#v, %v", findings, err)
	}
}
