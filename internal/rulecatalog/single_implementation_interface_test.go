package rulecatalog_test

import (
	"path/filepath"
	"reflect"
	"testing"
)

const singleImplementationKit = `package kit

type Store interface{ Load() }

type Two interface{ Close() }

type None interface{ Run() }

type Faked interface{ Get() }

type Local interface{ Ping() }

type pinger struct{}

func (pinger) Ping() {}

type Constraint interface{ ~int | ~string }

type Empty interface{}

type hidden interface{ Hide() }

type hider struct{}

func (hider) Hide() {}

type Generic[T any] interface{ Put(T) }

type Embeds interface{ Store }

type Order struct{}

type Repo interface{ Find() Order }

type Field struct{ Get int }

type Putter interface{ Put(key string, values ...int) error }

type Request struct{}

type Saver interface{ Save(Request) }

type Cycler interface{ Cycle() error }

type Taker interface{ Take(int) }

type Tagger interface{ Tag([]string) }

type Rare interface {
	Close()
	Zap()
}

type Loader interface{ Load() error }

type Box[T any] struct{ value T }

type Wide interface {
	Do(
		*Order,
		[2]int,
		map[string][]string,
		chan int,
		<-chan int,
		func(int) error,
		struct {
			Order
			Name string ` +
	"`json:\"name\"`" +
	`
		},
		interface{ M() },
		Box[int],
		...string,
	) error
}
`

func TestSingleImplementationInterfaceReportsOneImplementer(t *testing.T) {
	t.Parallel()

	result := runModuleRuleFixture(
		t,
		"single-implementation-interface",
		map[string]string{
			"internal/kit/kit.go": singleImplementationKit,
			"internal/kit/kit_test.go": "package kit\n\nimport \"testing\"\n\nfunc TestFake(t *testing.T) {}\n\ntype fakeGetter struct{}\n\nfunc (fakeGetter) Get() {}\n\ntype fakeRepo struct{}\n\nfunc (fakeRepo) Find() Order { return Order{} }\n\ntype cyclerStub struct{}\n\nfunc (cyclerStub) Cycle() error { return nil }\n",
			"internal/impl/impl.go": `package impl

import "example.com/app/internal/kit"

type Memory struct{}

func (*Memory) Load() {}

type A struct{}

func (A) Close() {}

type B struct{}

func (B) Close() {}

type Real struct{}

func (Real) Get() {}

type Finder struct{}

func (Finder) Find() kit.Order { return kit.Order{} }

type KeyPutter struct{}

func (KeyPutter) Put(key string, values ...int) error { return nil }

type NamePutter struct{}

func (NamePutter) Put(name string, rest ...int) error { return nil }

type Req = kit.Request

type SaverA struct{}

func (SaverA) Save(Req) {}

type SaverB struct{}

func (SaverB) Save(kit.Request) {}

type Poller[T any] struct{ value T }

func (*Poller[T]) Cycle() error { return nil }

type GenericTaker[T any] struct{}

func (GenericTaker[T]) Take(T) {}

type IntTaker struct{}

func (IntTaker) Take(int) {}

type Zapper struct{}

func (Zapper) Close() {}

func (Zapper) Zap() {}

type ID = string

type IDs = []ID

type AliasTagger struct{}

func (AliasTagger) Tag([]ID) {}

type PlainTagger struct{}

func (PlainTagger) Tag([]string) {}

type WideA struct{}

func (WideA) Do(
	*kit.Order,
	[2]int,
	map[ID]IDs,
	chan int,
	<-chan int,
	func(int) error,
	struct {
		kit.Order
		Name string ` +
				"`json:\"name\"`" +
				`
	},
	interface{ M() },
	kit.Box[int],
	...ID,
) error {
	return nil
}

type WideB struct{}

func (WideB) Do(
	*kit.Order,
	[2]int,
	map[string][]string,
	chan int,
	<-chan int,
	func(int) error,
	struct {
		kit.Order
		Name string ` +
				"`json:\"name\"`" +
				`
	},
	interface{ M() },
	kit.Box[int],
	...string,
) error {
	return nil
}

type Holder[T any] struct{}

func (Holder[T]) Put(T) {}
`,
			"pkg/public/public.go": "package public\n\ntype Store interface{ Save() }\n\ntype saver struct{}\n\nfunc (saver) Save() {}\n",
		},
	)
	got := moduleRuleDiagnostics(
		t,
		result,
		"single-implementation-interface",
		singleImplementationKit,
	)
	want := []string{
		"kit.go: Embeds: interface Embeds has only one implementation in the load, impl.Memory",
		"kit.go: Local: interface Local has only one implementation in the load, kit.pinger",
		"kit.go: Rare: interface Rare has only one implementation in the load, impl.Zapper",
		"kit.go: Store: interface Store has only one implementation in the load, impl.Memory",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("single-implementation-interface diagnostics = %q, want %q", got, want)
	}
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			local := singleImplementationKit[diagnostic.
				Range.
				Start:diagnostic.Range.End] ==
				"Local"
			if local != (len(diagnostic.Related) == 1) {
				t.Fatalf(
					"single-implementation-interface related = %#v",
					diagnostic,
				)
			}
			if local {
				related := diagnostic.Related[0]
				if singleImplementationKit[related.Range.Start:related.Range.End] !=
					"pinger" ||
					related.Label != "the only implementation" {
					t.Fatalf(
						"single-implementation-interface related = %#v",
						related,
					)
				}
			}
		}
	}
}

func TestSingleImplementationInterfaceCountsDependencyTypes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.work"), "go 1.25.0\n\nuse (\n\t./app\n\t./lib\n)\n")
	writeFixture(
		t,
		filepath.Join(root, "lib", "go.mod"),
		"module example.com/lib\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "lib", "runner", "runner.go"),
		"package runner\n\ntype Runner struct{}\n\nfunc (*Runner) Run() error { return nil }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "app", "go.mod"),
		"module example.com/app\n\ngo 1.25.0\n\nrequire example.com/lib v0.0.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "app", "internal", "migrate", "migrate.go"),
		"package migrate\n\nimport \"example.com/lib/runner\"\n\ntype Runner interface{ Run() error }\n\nfunc New() *runner.Runner { return &runner.Runner{} }\n\nfunc Apply(value Runner) error { return value.Run() }\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "app", "internal", "migrate", "migrate_test.go"),
		"package migrate\n\ntype runnerStub struct{}\n\nfunc (runnerStub) Run() error { return nil }\n",
	)
	result := runModuleRuleIn(
		t,
		"single-implementation-interface",
		filepath.Join(root, "app"),
		[]string{"./..."},
		true,
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("single-implementation-interface dependency result = %#v", file)
		}
	}
}
