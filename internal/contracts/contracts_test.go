package contracts

import (
	"bytes"
	"errors"
	"reflect"
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestParseFilesBuildsCanonicalSemanticContracts(t *testing.T) {
	t.Parallel()

	set, err := ParseFiles(
		[]File{
			{
				Path: "/project/z.toml",
				Bytes: []byte(
					`version = 1

[[functions]]
symbol = "example.com/project/api.Open"
must-use = [1, 0]
blocking = true
returns-alias = [{ result = 0, argument = 0 }]
nil-error = [{ value = 0, error = 1, when-error-nil = "non-nil", when-error-non-nil = "nil" }]
`,
				),
			},
			{
				Path: "/project/a.toml",
				Bytes: []byte(
					`version = 1

[[functions]]
symbol = "example.com/project/api.Resource.Finish"
noreturn = true
closes = [0]
takes-ownership = [1]
completes-transaction = [2]
invokes-cancellation = [3]
`,
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	declarations := set.Functions()
	if len(declarations) != 2 {
		t.Fatalf("Functions() count = %d, want 2", len(declarations))
	}
	open := declarations[0]
	if open.Symbol != "example.com/project/api.Open" ||
		!open.Blocking ||
		!slices.Equal(open.MustUse, []int{0, 1}) ||
		len(open.ReturnsAlias) != 1 ||
		open.ReturnsAlias[0] != (ReturnAlias{Result: 0, Argument: 0}) ||
		len(open.NilError) != 1 ||
		open.NilError[0] !=
			(NilErrorRelation{
				Value: 0,
				Error: 1,
				WhenErrorNil: NilStateNonNil,
				WhenErrorNonNil: NilStateNil,
			}) {
		t.Fatalf("Open contract = %#v", open)
	}
	finish := declarations[1]
	if finish.Symbol != "example.com/project/api.Resource.Finish" ||
		!finish.NoReturn ||
		!slices.Equal(finish.Closes, []int{0}) ||
		!slices.Equal(finish.TakesOwnership, []int{1}) ||
		!slices.Equal(finish.CompletesTransaction, []int{2}) ||
		!slices.Equal(finish.InvokesCancellation, []int{3}) {
		t.Fatalf("Finish contract = %#v", finish)
	}
	declarations[0].MustUse[0] = 99
	if set.Functions()[0].MustUse[0] != 0 {
		t.Fatal("Functions() exposed mutable contract storage")
	}

	reordered, err := ParseFiles(
		[]File{
			{
				Path: "/elsewhere/first.toml",
				Bytes: []byte(
					`version = 1
[[functions]]
symbol = "example.com/project/api.Resource.Finish"
invokes-cancellation = [3]
completes-transaction = [2]
takes-ownership = [1]
closes = [0]
noreturn = true
`,
				),
			},
			{
				Path: "/elsewhere/second.toml",
				Bytes: []byte(
					`version = 1
[[functions]]
symbol = "example.com/project/api.Open"
nil-error = [{ error = 1, value = 0, when-error-non-nil = "nil", when-error-nil = "non-nil" }]
returns-alias = [{ argument = 0, result = 0 }]
blocking = true
must-use = [0, 1]
`,
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(set.CanonicalBytes(), reordered.CanonicalBytes()) {
		t.Fatal("canonical identity depends on file, declaration, field, or index order")
	}
}

func TestParseFilesRejectsInvalidContracts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		files []File
		want string
	}{
		{
			name: "unknown field",
			files: []File{
				{
					Path: "contract.toml",
					Bytes: []byte("version = 1\nunknown = true\n"),
				},
			},
			want: "unknown field",
		},
		{
			name: "missing version",
			files: []File{
				{
					Path: "contract.toml",
					Bytes: []byte(
						"[[functions]]\nsymbol = \"example.com/p.F\"\nnoreturn = true\n",
					),
				},
			},
			want: "version is required",
		},
		{
			name: "unsupported version",
			files: []File{{Path: "contract.toml", Bytes: []byte("version = 2\n")}},
			want: "unsupported contract version 2",
		},
		{
			name: "duplicate path",
			files: []File{
				{Path: "contract.toml", Bytes: []byte("version = 1\n")},
				{Path: "contract.toml", Bytes: []byte("version = 1\n")},
			},
			want: "duplicate contract file",
		},
		{
			name: "duplicate symbol",
			files: []File{
				{
					Path: "a.toml",
					Bytes: []byte(
						"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nnoreturn = true\n",
					),
				},
				{
					Path: "b.toml",
					Bytes: []byte(
						"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nblocking = true\n",
					),
				},
			},
			want: "duplicate function contract",
		},
		{
			name: "invalid symbol",
			files: []File{
				{
					Path: "contract.toml",
					Bytes: []byte(
						"version = 1\n[[functions]]\nsymbol = \"not a symbol\"\nnoreturn = true\n",
					),
				},
			},
			want: "invalid function symbol",
		},
		{
			name: "invalid package path",
			files: []File{
				{
					Path: "contract.toml",
					Bytes: []byte(
						"version = 1\n[[functions]]\nsymbol = \"example.com\\\\project.F\"\nnoreturn = true\n",
					),
				},
			},
			want: "invalid function symbol",
		},
		{
			name: "empty effects",
			files: []File{
				{
					Path: "contract.toml",
					Bytes: []byte(
						"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\n",
					),
				},
			},
			want: "does not declare an effect",
		},
		{
			name: "duplicate index",
			files: []File{
				{
					Path: "contract.toml",
					Bytes: []byte(
						"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nmust-use = [0, 0]\n",
					),
				},
			},
			want: "must-use contains duplicate index 0",
		},
		{
			name: "negative index",
			files: []File{
				{
					Path: "contract.toml",
					Bytes: []byte(
						"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\ncloses = [-1]\n",
					),
				},
			},
			want: "closes contains negative index -1",
		},
		{
			name: "unknown nil state",
			files: []File{
				{
					Path: "contract.toml",
					Bytes: []byte(
						"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nnil-error = [{ value = 0, error = 1, when-error-nil = \"maybe\" }]\n",
					),
				},
			},
			want: "when-error-nil must be nil or non-nil",
		},
		{
			name: "duplicate relation",
			files: []File{
				{
					Path: "contract.toml",
					Bytes: []byte(
						"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nnil-error = [{ value = 0, error = 1, when-error-nil = \"nil\" }, { value = 0, error = 1, when-error-non-nil = \"nil\" }]\n",
					),
				},
			},
			want: "repeats nil-error relationship",
		},
		{
			name: "same value and error result",
			files: []File{
				{
					Path: "contract.toml",
					Bytes: []byte(
						"version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nnil-error = [{ value = 0, error = 0, when-error-nil = \"nil\" }]\n",
					),
				},
			},
			want: "must use distinct value and error results",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				_, err := ParseFiles(test.files)
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf(
						"ParseFiles() error = %v, want containing %q",
						err,
						test.want,
					)
				}
			},
		)
	}
}

func TestParseFilesBoundsInput(t *testing.T) {
	t.Parallel()

	if _, err := ParseFiles(
		[]File{{Path: "large.toml", Bytes: make([]byte, MaxFileBytes + 1)}},
	);
		err == nil || !strings.Contains(err.Error(), "exceeds 1048576-byte limit") {
		t.Fatalf("ParseFiles() error = %v, want per-file byte bound", err)
	}
	total := make([]File, 0, 5)
	for index := 0; index < 4; index++ {
		total = append(
			total,
			File{
				Path: fmt.Sprintf("total-%d.toml", index),
				Bytes: make([]byte, MaxFileBytes),
			},
		)
	}
	total = append(total, File{Path: "total-overflow.toml", Bytes: []byte{'x'}})
	if _, err := ParseFiles(total);
		err == nil || !strings.Contains(err.Error(), "4194304-byte total limit") {
		t.Fatalf("ParseFiles() error = %v, want total byte bound", err)
	}

	files := make([]File, MaxFiles + 1)
	for index := range files {
		files[index] = File{
			Path: string(rune('a' + index)) + ".toml",
			Bytes: []byte("version = 1\n"),
		}
	}
	if _, err := ParseFiles(files);
		err == nil || !strings.Contains(err.Error(), "too many contract files") {
		t.Fatalf("ParseFiles() error = %v, want file bound", err)
	}

	var functions strings.Builder
	functions.WriteString("version = 1\n")
	for index := 0; index <= MaxFunctions; index++ {
		fmt.Fprintf(
			&functions,
			"[[functions]]\nsymbol = \"example.com/p.F%d\"\nnoreturn = true\n",
			index,
		)
	}
	if _, err := ParseFiles(
		[]File{{Path: "functions.toml", Bytes: []byte(functions.String())}},
	);
		err == nil || !strings.Contains(err.Error(), "function limit") {
		t.Fatalf("ParseFiles() error = %v, want function bound", err)
	}

	indices := make([]string, MaxIndices + 1)
	for index := range indices {
		indices[index] = strconv.Itoa(index)
	}
	input := "version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nmust-use = [" +
		strings.Join(indices, ",") +
		"]\n"
	if _, err := ParseFiles([]File{{Path: "indices.toml", Bytes: []byte(input)}});
		err == nil || !strings.Contains(err.Error(), "more than 64 indices") {
		t.Fatalf("ParseFiles() error = %v, want index bound", err)
	}
}

func TestParseFilesLocatesSemanticFunctionErrors(t *testing.T) {
	t.Parallel()

	_, err := ParseFiles(
		[]File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					"version = 1\n\n  [[functions]] # contract\n  symbol = \"invalid symbol\"\n  noreturn = true\n",
				),
			},
		},
	)
	var diagnostic *Error
	if !errors.As(err, &diagnostic) ||
		diagnostic.Path != "contracts.toml" ||
		diagnostic.Line != 3 ||
		diagnostic.Column != 3 {
		t.Fatalf("ParseFiles() error = %#v, want contracts.toml:3:3", diagnostic)
	}
}

func TestParseFilesLocatesSpacedAndQuotedFunctionHeaders(t *testing.T) {
	t.Parallel()

	valid := "symbol = \"example.com/p.F\"\nnoreturn = true\n"
	invalid := "symbol = \"invalid symbol\"\nnoreturn = true\n"
	for _, test := range
		[]struct {
			name string
			input string
			line, column int
		}{
			{
				name: "spaced header",
				input: "version = 1\n[[functions]]\n" +
					valid +
					"  [[ functions ]]\n" +
					invalid,
				line: 5,
				column: 3,
			},
			{
				name: "quoted header",
				input: "version = 1\n[[ functions ]]\n" +
					valid +
					"[[\"functions\"]] # quoted\n" +
					invalid,
				line: 5,
				column: 1,
			},
			{
				name: "nested array table",
				input: "version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\n[[functions.nil-error]]\nvalue = 0\nerror = 1\nwhen-error-nil = \"non-nil\"\n[[ functions ]]\n" +
					invalid,
				line: 8,
				column: 1,
			},
			{
				name: "first of three",
				input: "version = 1\n[[\"functions\"]]\n" +
					invalid +
					"[[functions]]\n" +
					valid +
					"[[ functions ]]\nsymbol = \"example.com/p.G\"\nnoreturn = true\n",
				line: 2,
				column: 1,
			},
			{
				name: "literal quoted header",
				input: "version = 1\n[[functions]]\n" +
					valid +
					"[['functions']]\n" +
					invalid,
				line: 5,
				column: 1,
			},
			{
				name: "crlf and tab",
				input: "version = 1\r\n[[functions]]\r\nsymbol = \"example.com/p.F\"\r\nnoreturn = true\r\n\t[[functions]]\r\nsymbol = \"invalid symbol\"\r\nnoreturn = true\r\n",
				line: 5,
				column: 2,
			},
			{
				name: "inline array",
				input: "version = 1\nfunctions = [\n  { symbol = \"example.com/p.F\", noreturn = true },\n  { symbol = \"invalid symbol\", noreturn = true },\n]\n",
				line: 4,
				column: 3,
			},
		} {
		_, err := ParseFiles([]File{{Path: "contracts.toml", Bytes: []byte(test.input)}})
		var diagnostic *Error
		if !errors.As(err, &diagnostic) ||
			diagnostic.Line != test.line ||
			diagnostic.Column != test.column {
			t.Fatalf(
				"%s: ParseFiles() error = %#v, want %d:%d",
				test.name,
				diagnostic,
				test.line,
				test.column,
			)
		}
	}
}

func TestResolveValidatesLoadedFunctionSignatures(t *testing.T) {
	t.Parallel()

	package_ := types.NewPackage("example.com/project/api", "api")
	errorType := types.Universe.Lookup("error").Type()
	resourceName := types.NewTypeName(token.NoPos, package_, "Resource", nil)
	resource := types.NewNamed(resourceName, types.NewStruct(nil, nil), nil)
	package_.Scope().Insert(resourceName)
	open := types.NewFunc(
		token.NoPos,
		package_,
		"Open",
		types.NewSignatureType(
			nil,
			nil,
			nil,
			types.NewTuple(
				types.NewVar(
					token.NoPos,
					package_,
					"resource",
					types.NewPointer(resource),
				),
			),
			types.NewTuple(
				types.NewVar(
					token.NoPos,
					package_,
					"resource",
					types.NewPointer(resource),
				),
				types.NewVar(token.NoPos, package_, "err", errorType),
			),
			false,
		),
	)
	package_.Scope().Insert(open)
	receiver := types.NewVar(token.NoPos, package_, "resource", types.NewPointer(resource))
	finish := types.NewFunc(
		token.NoPos,
		package_,
		"Finish",
		types.NewSignatureType(
			receiver,
			nil,
			nil,
			types.NewTuple(
				types.NewVar(
					token.NoPos,
					package_,
					"closer",
					types.NewPointer(resource),
				),
			),
			types.NewTuple(),
			false,
		),
	)
	resource.AddMethod(finish)

	set, err := ParseFiles(
		[]File{
			{
				Path: "contract.toml",
				Bytes: []byte(
					`version = 1
[[functions]]
symbol = "example.com/project/api.Open"
must-use = [0, 1]
returns-alias = [{ result = 0, argument = 0 }]
nil-error = [{ value = 0, error = 1, when-error-nil = "non-nil" }]

[[functions]]
symbol = "example.com/project/api.Resource.Finish"
closes = [0]
`,
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := Resolve(set, []*types.Package{package_})
	if err != nil {
		t.Fatal(err)
	}
	openContract, found := resolved.Lookup(open)
	if !found || !slices.Equal(openContract.MustUse, []int{0, 1}) {
		t.Fatalf("Lookup(Open) = %#v, %t", openContract, found)
	}
	finishContract, found := resolved.Lookup(finish)
	if !found || !slices.Equal(finishContract.Closes, []int{0}) {
		t.Fatalf("Lookup(Finish) = %#v, %t", finishContract, found)
	}

	invalid, err := ParseFiles(
		[]File{
			{
				Path: "invalid.toml",
				Bytes: []byte(
					`version = 1
[[functions]]
symbol = "example.com/project/api.Open"
must-use = [2]
`,
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(invalid, []*types.Package{package_});
		err == nil || !strings.Contains(err.Error(), "result index 2") {
		t.Fatalf("Resolve() error = %v, want result bound", err)
	}

	unresolved, err := ParseFiles(
		[]File{
			{
				Path: "unresolved.toml",
				Bytes: []byte(
					`version = 1
[[functions]]
symbol = "example.com/project/api.Missing"
noreturn = true
`,
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	// An incomplete package, as an import's export data leaves one, may
	// not mention the function, so the declaration stays deferred.
	if _, err := Resolve(unresolved, []*types.Package{package_}); err != nil {
		t.Fatalf("Resolve(incomplete package) error = %v, want deferred", err)
	}
	package_.MarkComplete()
	if _, err := Resolve(unresolved, []*types.Package{package_});
		err == nil || !strings.Contains(err.Error(), "does not resolve in loaded package") {
		t.Fatalf("Resolve() error = %v, want unresolved symbol", err)
	}

	external, err := ParseFiles(
		[]File{
			{
				Path: "external.toml",
				Bytes: []byte(
					`version = 1
[[functions]]
symbol = "example.com/external/api.Stop"
noreturn = true
`,
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	deferred, err := Resolve(external, []*types.Package{package_})
	if err != nil || deferred.Len() != 0 {
		t.Fatalf(
			"Resolve(external) = %#v, %v, want deferred unloaded package",
			deferred,
			err,
		)
	}
}

func TestResolveValidatesPackageVariantsDeterministically(t *testing.T) {
	t.Parallel()

	newVariant := func(resultCount int) *types.Package {
		package_ := types.NewPackage("example.com/project/api", "api")
		results := make([]*types.Var, resultCount)
		for index := range results {
			results[index] = types.NewVar(
				token.NoPos,
				package_,
				"",
				types.Typ[types.Int],
			)
		}
		function := types.NewFunc(
			token.NoPos,
			package_,
			"Open",
			types.NewSignatureType(
				nil,
				nil,
				nil,
				types.NewTuple(),
				types.NewTuple(results...),
				false,
			),
		)
		package_.Scope().Insert(function)
		return package_
	}
	set, err := ParseFiles(
		[]File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"example.com/project/api.Open\"\nmust-use = [2]\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	zero := newVariant(0)
	one := newVariant(1)
	_, firstErr := Resolve(set, []*types.Package{zero, one})
	_, secondErr := Resolve(set, []*types.Package{one, zero})
	if firstErr == nil || secondErr == nil || firstErr.Error() != secondErr.Error() {
		t.Fatalf(
			"Resolve() errors = %q and %q, want identical variant-independent failure",
			firstErr,
			secondErr,
		)
	}
}

func TestResolveBindsEveryCompatiblePackageVariant(t *testing.T) {
	t.Parallel()

	newVariant := func(resultCount int) (*types.Package, *types.Func) {
		package_ := types.NewPackage("example.com/project/api", "api")
		results := make([]*types.Var, resultCount)
		for index := range results {
			results[index] = types.NewVar(
				token.NoPos,
				package_,
				"",
				types.Typ[types.Int],
			)
		}
		function := types.NewFunc(
			token.NoPos,
			package_,
			"Open",
			types.NewSignatureType(
				nil,
				nil,
				nil,
				types.NewTuple(),
				types.NewTuple(results...),
				false,
			),
		)
		package_.Scope().Insert(function)
		return package_, function
	}
	set, err := ParseFiles(
		[]File{
			{
				Path: "contracts.toml",
				Bytes: []byte(
					"version = 1\n[[functions]]\nsymbol = \"example.com/project/api.Open\"\nmust-use = [0]\n",
				),
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	firstPackage, first := newVariant(1)
	secondPackage, second := newVariant(2)
	resolved, err := Resolve(set, []*types.Package{firstPackage, secondPackage})
	if err != nil {
		t.Fatal(err)
	}
	if _, found := resolved.Lookup(first); !found {
		t.Fatal("Resolve() omitted first compatible package variant")
	}
	if _, found := resolved.Lookup(second); !found {
		t.Fatal("Resolve() omitted second compatible package variant")
	}
}

func TestParseFilesRejectsKeysInTheWrongLetterCase(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		input string
		wantLine int
		wantColumn int
		wantMessage string
	}{
		{
			name: "top-level key",
			input: "Version = 1\n",
			wantLine: 1,
			wantColumn: 1,
			wantMessage: `unknown field "Version"`,
		},
		{
			name: "array table",
			input: "version = 1\n[[Functions]]\nsymbol = \"example.com/p.F\"\nnoreturn = true\n",
			wantLine: 2,
			wantColumn: 3,
			wantMessage: `unknown field "Functions"`,
		},
		{
			name: "function key",
			input: "version = 1\n[[functions]]\nSymbol = \"example.com/p.F\"\nnoreturn = true\n",
			wantLine: 3,
			wantColumn: 1,
			wantMessage: `unknown field "functions.Symbol"`,
		},
		{
			name: "duplicate in two spellings",
			input: "version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nnoreturn = true\nNoReturn = false\n",
			wantLine: 5,
			wantColumn: 1,
			wantMessage: `unknown field "functions.NoReturn"`,
		},
		{
			name: "nested inline table key",
			input: "version = 1\n[[functions]]\nsymbol = \"example.com/p.F\"\nnil-error = [{ Value = 0, error = 1 }]\n",
			wantLine: 4,
			wantColumn: 16,
			wantMessage: `unknown field "functions.nil-error.Value"`,
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				_, err := ParseFiles(
					[]File{{Path: "contract.toml", Bytes: []byte(test.input)}},
				)
				var diagnostic *Error
				if !errors.As(err, &diagnostic) ||
					diagnostic.Path != "contract.toml" ||
					diagnostic.Line != test.wantLine ||
					diagnostic.Column != test.wantColumn ||
					diagnostic.Message != test.wantMessage {
					t.Fatalf(
						"ParseFiles() error = %#v, want %q at %d:%d",
						diagnostic,
						test.wantMessage,
						test.wantLine,
						test.wantColumn,
					)
				}
			},
		)
	}
}

// TestContractSchemaFieldsNameTheirTOMLKeys keeps the exact-spelling check in
// step with the decoder: every field of the contract schema names its key in
// a tag and is neither embedded nor skipped.
func TestContractSchemaFieldsNameTheirTOMLKeys(t *testing.T) {
	t.Parallel()

	seen := make(map[reflect.Type]bool)
	var visit func(reflect.Type)
	visit = func(current reflect.Type) {
		for current.Kind() == reflect.Pointer ||
			current.Kind() == reflect.Slice ||
			current.Kind() == reflect.Array ||
			current.Kind() == reflect.Map {
			current = current.Elem()
		}
		if current.Kind() != reflect.Struct || seen[current] {
			return
		}
		seen[current] = true
		for index := range current.NumField() {
			field := current.Field(index)
			if field.Anonymous {
				t.Errorf("%s embeds %s", current, field.Type)
				continue
			}
			if !field.IsExported() {
				continue
			}
			tag, _, _ := strings.Cut(field.Tag.Get("toml"), ",")
			if tag == "" || tag == "-" {
				t.Errorf(
					"%s.%s has toml tag %q",
					current,
					field.Name,
					field.Tag.Get("toml"),
				)
			}
			visit(field.Type)
		}
	}
	visit(reflect.TypeFor[document]())
}
