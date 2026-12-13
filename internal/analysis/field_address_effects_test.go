package analysis_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunControlFlowFollowsFieldAddressesAndReceiverCopies covers a
// composite literal that holds only the address of a field, which cannot
// end the value, and a copy of the value made with *value, which borrows
// it only when the copy itself is a borrow.
func TestRunControlFlowFollowsFieldAddressesAndReceiverCopies(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n\nrequire github.com/jmoiron/sqlx v1.0.0\n\n" +
			"replace github.com/jmoiron/sqlx => ./sqlx\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "sqlx", "go.mod"),
		"module github.com/jmoiron/sqlx\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "sqlx", "sqlx.go"),
		"package sqlx\n\nimport \"database/sql\"\n\ntype Tx struct{ *sql.Tx }\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "project.go"),
		`package project

import (
	"database/sql"
	"io"
	"time"

	"github.com/jmoiron/sqlx"
)

type client struct {
	base string
	timeout time.Duration
	inner io.Closer
}

type options struct{ timeout *time.Duration }
type holder struct{ inner *io.Closer }
type owner struct{ client *client }

func (*client) Close() error { return nil }
func (current *client) send(budget options) error {
	_ = budget
	return nil
}
func (current *client) Options() options { return options{timeout: &current.timeout} }
func (current *client) Send() error {
	return current.send(options{timeout: &current.timeout})
}
func (current *client) Inner() holder { return holder{inner: &current.inner} }
func (current *client) Owner() owner { return owner{client: current} }
func (current *client) Request() error {
	peer := *current
	peer.base = "https://example.test"
	return peer.send(options{timeout: &peer.timeout})
}
func (current *client) CloseCopy() error {
	peer := *current
	return peer.Close()
}
func (current *client) EscapeCopy() *client {
	peer := *current
	return &peer
}
func (current *client) Indexed(table map[*client]*client) options {
	return options{timeout: &table[current].timeout}
}
func configure(value *client) options { return options{timeout: &value.timeout} }

type transaction struct{ inner **sql.Tx }

func keep(value *sqlx.Tx) transaction { return transaction{inner: &value.Tx} }

func inspect(value *client) {
	value.Options()
	value.Send()
	value.Inner()
	value.Owner()
	value.Request()
	value.CloseCopy()
	value.EscapeCopy()
	value.Indexed(nil)
	configure(value)
	keep(nil)
}
`,
	)
	loaded, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Requirement: rules.RequireControlFlow,
			LoadEffectFacts: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	summaries := make(map[string]rules.ParameterEffectSummary)
	metadata := controlFlowMetadata("field-address-effects")
	metadata.RequiresEffectFacts = true
	rule := controlFlowRule{
		metadata: metadata,
		run: func(ctx *rules.ControlFlowContext) ([]rules.Finding, error) {
			declaration, ok := ctx.Function().(*ast.FuncDecl)
			if !ok || declaration.Name.Name != "inspect" {
				return nil, nil
			}
			for _, statement := range declaration.Body.List {
				call := statement.(*ast.ExprStmt).X.(*ast.CallExpr)
				if method, ok := call.Fun.(*ast.SelectorExpr); ok {
					summaries[method.Sel.Name] = ctx.ReceiverEffect(call)
					continue
				}
				summaries[call.Fun.(*ast.Ident).Name] = ctx.ParameterEffect(call, 0)
			}
			return nil, nil
		},
	}
	registry, err := rules.NewRegistry(rule)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunControlFlow(context.Background(), loaded, registry, selection);
		err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Options", "Send", "Request", "configure"} {
		if summary := summaries[name]; !summary.Known || summary.Kinds != 0 {
			t.Errorf("%s summary = %#v, want a borrow", name, summary)
		}
	}
	for _, name := range
		[]string{"Inner", "Owner", "CloseCopy", "EscapeCopy", "Indexed", "keep"} {
		summary := summaries[name]
		if !summary.GuaranteesAny(rules.ParameterEffectTransfer) ||
			summary.Kinds != rules.ParameterEffectTransfer {
			t.Errorf("%s summary = %#v, want a hand-off", name, summary)
		}
	}
}
