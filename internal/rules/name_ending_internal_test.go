package rules

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

// nameEndingSources are type-checked in order, each at its import path,
// so the pgxpool methods carry pgxpool's path and the project's methods do
// not.
var nameEndingSources = []struct {
	path, source string
}{
	{"github.com/jackc/pgx/v5", "package pgx\n\ntype Conn struct{}\n"},
	{
		"github.com/jackc/pgx/v5/pgxpool",
		`package pgxpool

import "github.com/jackc/pgx/v5"

type Conn struct{}

func (*Conn) Release() {}
func (*Conn) Hijack() *pgx.Conn { return nil }
`,
	},
	{
		"database/sql",
		`package sql

import (
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Lease interface {
	Release()
	Hijack() *pgx.Conn
}

type Odd interface {
	Release(int)
	Hijack() int
}

type Returning interface{ Release() error }

type Closing interface {
	Release()
	Close() error
}

type Local struct{}

func (*Local) Release() {}
func (*Local) Commit() error { return nil }
func (*Local) Rollback(int) error { return nil }
func (*Local) Close(int) error { return nil }

type Plain struct{ *pgxpool.Conn }

func (*Plain) Close() error { return nil }

type Stream struct{ *pgxpool.Conn }

func (*Stream) Close(...bool) error { return nil }

type Valve struct{ *pgxpool.Conn }

func (*Valve) Close(int) error { return nil }

type Bare struct{ *pgxpool.Conn }
`,
	},
}

// nameEndingPackage type-checks nameEndingSources and returns the last
// package.
func nameEndingPackage(t *testing.T) *types.Package {
	t.Helper()
	fileSet := token.NewFileSet()
	packages := map[string]*types.Package{}
	config := &types.Config{
		Importer: importerFunc(
			func(path string) (*types.Package, error) {
				return packages[path], nil
			},
		),
	}
	var checked *types.Package
	for _, source := range nameEndingSources {
		file, err := parser.ParseFile(fileSet, source.path + ".go", source.source, 0)
		if err != nil {
			t.Fatal(err)
		}
		checked, err = config.Check(source.path, fileSet, []*ast.File{file}, nil)
		if err != nil {
			t.Fatal(err)
		}
		packages[source.path] = checked
	}
	return checked
}

type importerFunc func(string) (*types.Package, error)

func (importer importerFunc) Import(path string) (*types.Package, error) {
	return importer(path)
}

// nameEndingMethod returns the method name in the method set of a pointer
// to the named type, or of the named interface.
func nameEndingMethod(
	t *testing.T,
	scope *types.Scope,
	typeName, name string,
) (*types.Func, types.Type) {
	t.Helper()
	type_ := scope.Lookup(typeName).Type()
	if !types.IsInterface(type_) {
		type_ = types.NewPointer(type_)
	}
	object, _, _ := types.LookupFieldOrMethod(type_, true, nil, name)
	method, _ := object.(*types.Func)
	if method == nil {
		t.Fatalf("%s has no method %s", typeName, name)
	}
	return method, type_
}

// TestNameEndingDecidesFromNameShapeAndReceiver covers every way a method
// may end its receiver by name. Release and Hijack need the pgxpool shape,
// declared by pgxpool or on an interface, and do not end a receiver that
// a Close without arguments may still end; a Close that needs an argument
// neither ends the receiver nor keeps a release from ending it.
func TestNameEndingDecidesFromNameShapeAndReceiver(t *testing.T) {
	t.Parallel()

	scope := nameEndingPackage(t).Scope()
	tests := []struct {
		typeName, method string
		arguments int
		kind ParameterEffectKind
		ends bool
	}{
		{"Plain", "Close", 0, ParameterEffectClose, true},
		{"Plain", "Close", 1, 0, false},
		{"Bare", "Release", 0, ParameterEffectRelease, true},
		{"Bare", "Release", 1, 0, false},
		{"Bare", "Hijack", 0, ParameterEffectRelease, true},
		{"Plain", "Release", 0, ParameterEffectRelease, false},
		{"Stream", "Release", 0, ParameterEffectRelease, false},
		{"Valve", "Release", 0, ParameterEffectRelease, true},
		{"Lease", "Release", 0, ParameterEffectRelease, true},
		{"Lease", "Hijack", 0, ParameterEffectRelease, true},
		{"Odd", "Release", 0, 0, false},
		{"Odd", "Hijack", 0, 0, false},
		{"Returning", "Release", 0, 0, false},
		{"Local", "Release", 0, 0, false},
		{"Local", "Commit", 0, ParameterEffectTransactionComplete, true},
		{"Local", "Rollback", 1, 0, false},
	}
	for _, test := range tests {
		method, receiver := nameEndingMethod(t, scope, test.typeName, test.method)
		kind, ends := NameEnding(method, test.arguments, receiver)
		if kind != test.kind || ends != test.ends {
			t.Errorf(
				"%s.%s(%d arguments) = %v, %t, want %v, %t",
				test.typeName,
				test.method,
				test.arguments,
				kind,
				ends,
				test.kind,
				test.ends,
			)
		}
	}
}

// TestClosableNeedsCloseWithoutArguments checks that only a Close callable
// without arguments, including a variadic one, makes a value closable.
func TestClosableNeedsCloseWithoutArguments(t *testing.T) {
	t.Parallel()

	scope := nameEndingPackage(t).Scope()
	for typeName, want := range
		map[string]bool{
			"Plain": true,
			"Stream": true,
			"Valve": false,
			"Bare": false,
			"Lease": false,
		} {
		type_ := scope.Lookup(typeName).Type()
		if !types.IsInterface(type_) {
			type_ = types.NewPointer(type_)
		}
		if got := Closable(type_); got != want {
			t.Errorf("Closable(%s) = %t, want %t", typeName, got, want)
		}
	}
	// An addressable Plain value can call its pointer method Close.
	if !Closable(scope.Lookup("Plain").Type()) {
		t.Error("Closable(Plain) = false, want true")
	}
}

// TestMethodBorrowsReadsTheSummaryUnlessTheNameEndsTheReceiver checks that
// a method ending its receiver by name never borrows and pgxpool's own
// Release or Hijack on a closable receiver always does, both without
// reading the summary, that any other method borrows only with a known
// summary without effects, and that a release in the summary is ignored
// on a closable receiver.
func TestMethodBorrowsReadsTheSummaryUnlessTheNameEndsTheReceiver(t *testing.T) {
	t.Parallel()

	scope := nameEndingPackage(t).Scope()
	tests := []struct {
		typeName, method string
		summary ParameterEffectSummary
		read, borrows bool
	}{
		{"Plain", "Close", ParameterEffectSummary{Known: true}, false, false},
		{"Bare", "Release", ParameterEffectSummary{Known: true}, false, false},
		// pgxpool's own Release and Hijack borrow a closable receiver
		// without a summary, which pgxpool's source may not provide.
		{"Plain", "Release", ParameterEffectSummary{}, false, true},
		{
			"Plain",
			"Hijack",
			ParameterEffectSummary{Known: true, Kinds: ParameterEffectTransfer},
			false,
			true,
		},
		{"Closing", "Release", ParameterEffectSummary{Known: true}, true, true},
		{"Closing", "Release", ParameterEffectSummary{}, true, false},
		{
			"Closing",
			"Release",
			ParameterEffectSummary{Known: true, Kinds: ParameterEffectRelease},
			true,
			true,
		},
		{
			"Local",
			"Release",
			ParameterEffectSummary{Known: true, Kinds: ParameterEffectRelease},
			true,
			false,
		},
		{
			"Closing",
			"Release",
			ParameterEffectSummary{Known: true, Kinds: ParameterEffectTransfer},
			true,
			false,
		},
	}
	for index, test := range tests {
		method, receiver := nameEndingMethod(t, scope, test.typeName, test.method)
		read := false
		got := MethodBorrows(
			method,
			0,
			receiver,
			func() ParameterEffectSummary {
				read = true
				return test.summary
			},
		)
		if got != test.borrows || read != test.read {
			t.Errorf(
				"test %d: borrows = %t, read = %t, want %t, %t",
				index,
				got,
				read,
				test.borrows,
				test.read,
			)
		}
	}
}
