package rules

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

// methodValueSource declares its types in a package at the database/sql
// path, so Commit and Rollback are judged as that package's transaction
// methods. Each call in use passes one method value of a parameter.
const methodValueSource = `package sql

type Conn struct{}

func (*Conn) Close() error { return nil }
func (*Conn) Ping() {}
func (*Conn) Park() {}
func (*Conn) Wait(...int) {}
func (*Conn) Release() {}
func (*Conn) Commit() error { return nil }
func (*Conn) Rollback(int) error { return nil }

type Stream struct{}

func (*Stream) Close(...bool) error { return nil }
func (*Stream) Release() {}

type Valve struct{}

func (*Valve) Close(int) error { return nil }
func (*Valve) Release() {}

type Lease struct{}

func (*Lease) Release() {}
func (*Lease) Hijack() {}

type Pooled interface{ Release() }

type Closer interface {
	Release()
	Close() error
}

func run(...any) {}

func use(
	conn *Conn,
	stream *Stream,
	valve *Valve,
	lease *Lease,
	pooled Pooled,
	closer Closer,
) {
	run(conn.Ping)
	run(conn.Close)
	run(stream.Close)
	run(valve.Close)
	run(conn.Release)
	run(lease.Release)
	run(lease.Hijack)
	run(conn.Commit)
	run(conn.Rollback)
	run(conn.Park)
	run(conn.Wait)
	run((conn).Ping)
	run(stream.Release)
	run(valve.Release)
	run(pooled.Release)
	run(closer.Release)
}
`

// TestMethodValueArgumentsHandOffOnlyWhatMayEndTheValue checks each
// method value against the summary a call of it would have. Every method
// here has a known borrowing summary except the Release of Conn, Stream
// and Valve, which records a release, Park, which hands its receiver on,
// and Wait and the Release of Closer, which are unknown, so the names
// alone decide Close, Commit, Rollback and a pgxpool-shaped Release.
func TestMethodValueArgumentsHandOffOnlyWhatMayEndTheValue(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "sql.go", methodValueSource, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	if _, err := (&types.Config{}).Check("database/sql", fileSet, []*ast.File{file}, info);
		err != nil {
		t.Fatal(err)
	}
	released := ParameterEffectSummary{Known: true, Kinds: ParameterEffectRelease}
	summaries := map[string]ParameterEffectSummary{
		"Conn.Release": released,
		"Stream.Release": released,
		"Valve.Release": released,
		"Conn.Park": {Known: true, Kinds: ParameterEffectTransfer},
		"Conn.Wait": {},
		"Closer.Release": {},
	}
	receiverEffect := func(call *ast.CallExpr) ParameterEffectSummary {
		if len(call.Args) != 0 {
			t.Fatalf("method value summary read with arguments %v", call.Args)
		}
		selection := info.Selections[call.Fun.(*ast.SelectorExpr)]
		receiver := selection.Recv()
		if pointer, ok := receiver.(*types.Pointer); ok {
			receiver = pointer.Elem()
		}
		name := receiver.(*types.Named).Obj().Name() + "." + selection.Obj().Name()
		if summary, found := summaries[name]; found {
			return summary
		}
		return ParameterEffectSummary{Known: true}
	}
	use := file.Decls[len(file.Decls) - 1].(*ast.FuncDecl)
	parameters := use.Type.Params.List
	objects := map[string]types.Object{}
	for _, field := range parameters {
		objects[field.Names[0].Name] = info.Defs[field.Names[0]]
	}
	want := []obligationEffect{
		obligationOpen, // conn.Ping borrows.
		obligationTransferred, // conn.Close ends the value.
		obligationTransferred, // stream.Close is callable with no arguments.
		obligationOpen, // valve.Close needs an argument, so it ends nothing.
		obligationOpen, // conn.Release does not end a value with Close.
		obligationOpen, // lease.Release lacks the pgxpool shape and borrows.
		obligationOpen, // lease.Hijack lacks it too.
		obligationTransferred, // conn.Commit completes a transaction.
		obligationOpen, // conn.Rollback with an argument does not.
		obligationTransferred, // conn.Park hands the value on.
		obligationTransferred, // conn.Wait has no known summary.
		obligationOpen, // (conn).Ping borrows like conn.Ping.
		obligationOpen, // stream.Release: a variadic Close may still end it.
		obligationTransferred, // valve.Release: Close(int) cannot end it.
		obligationTransferred, // pooled.Release has the pgxpool shape.
		obligationTransferred, // closer.Release has no known summary.
	}
	statements := use.Body.List
	if len(statements) != len(want) {
		t.Fatalf("statements = %d, want %d", len(statements), len(want))
	}
	for index, statement := range statements {
		call := statement.(*ast.ExprStmt).X.(*ast.CallExpr)
		selector := ast.Unparen(call.Args[0]).(*ast.SelectorExpr)
		object := objects[ast.Unparen(selector.X).(*ast.Ident).Name]
		got := objectObligationEffect(
			info,
			statement,
			object,
			nil,
			receiverEffect,
			nil,
			ParameterEffectClose | ParameterEffectTransfer,
			nil,
		)
		if got != want[index] {
			t.Errorf("statement %d effect = %v, want %v", index, got, want[index])
		}
		// Without receiver summaries every method value hands the value
		// off.
		withoutSummaries := objectObligationEffect(
			info,
			statement,
			object,
			nil,
			nil,
			nil,
			ParameterEffectClose | ParameterEffectTransfer,
			nil,
		)
		if withoutSummaries != obligationTransferred {
			t.Errorf(
				"statement %d effect without summaries = %v, want transferred",
				index,
				withoutSummaries,
			)
		}
	}
}
