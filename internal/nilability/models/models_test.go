package models

import (
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/contracts"
)

func parse(t *testing.T, files ...string) *Library {
	t.Helper()
	input := make([]contracts.File, len(files))
	for index, content := range files {
		input[index] = contracts.File{
			Path: "m" + string(rune('a' + index)) + ".toml",
			Bytes: []byte(content),
		}
	}
	library, err := Parse(input)
	if err != nil {
		t.Fatal(err)
	}
	return library
}

const stdFile = `schema = 1
module = "std"
go = ">=1.22, <2"

[[functions]]
symbol = "lib/sub.Parse"
nil-error = [{ value = 0, error = 1, when-error-nil = "non-nil" }]

[[functions]]
symbol = "lib/sub.Join"
nil-results = [{ result = 0, state = "from-params", params = [0] }]

[[functions]]
symbol = "lib/sub.Conn.Close"
receiver-requires-non-nil = true

[[functions]]
symbol = "lib/sub.Reader.Read"
requires-non-nil = [0]

[[functions]]
symbol = "lib/sub.Missing"
noreturn = true

[[functions]]
symbol = "lib/sub.Count"
nil-results = [{ result = 0, state = "non-nil" }]

[[functions]]
symbol = "lib/other.F"
noreturn = true

[[globals]]
symbol = "lib/sub.Out"
state = "non-nil"

[[globals]]
symbol = "lib/sub.Limit"
state = "non-nil"
`

func TestParseRejectsInvalidFiles(t *testing.T) {
	t.Parallel()

	header := "schema = 1\nmodule = \"example.com/lib\"\nversions = \">=1.0.0\"\n"
	entry := "[[functions]]\nsymbol = \"example.com/lib.F\"\nnoreturn = true\n"
	for _, test := range
		[]struct {
			name string
			files []string
			want string
		}{
			{
				"missing schema",
				[]string{"module = \"std\"\ngo = \">=1.22\"\n"},
				"schema is required",
			},
			{
				"unknown schema",
				[]string{"schema = 2\nmodule = \"std\"\ngo = \">=1.22\"\n"},
				"unsupported model schema 2",
			},
			{"unknown key", []string{header + "extra = 1\n"}, "extra"},
			{
				"wrong letter case",
				[]string{"Schema = 1\nmodule = \"std\"\ngo = \">=1.22\"\n"},
				"Schema",
			},
			{
				"missing module",
				[]string{"schema = 1\ngo = \">=1.22\"\n"},
				"module is required",
			},
			{
				"std with versions",
				[]string{"schema = 1\nmodule = \"std\"\nversions = \">=1.0.0\"\n"},
				"must set go",
			},
			{
				"third party with go",
				[]string{
					"schema = 1\nmodule = \"example.com/lib\"\ngo = \">=1.22\"\n",
				},
				"must set versions",
			},
			{
				"third party without versions",
				[]string{"schema = 1\nmodule = \"example.com/lib\"\n"},
				"must set versions",
			},
			{
				"bad range",
				[]string{
					"schema = 1\nmodule = \"example.com/lib\"\nversions = \"1.0.0\"\n",
				},
				"has no operator",
			},
			{
				"bad version",
				[]string{
					"schema = 1\nmodule = \"example.com/lib\"\nversions = \">=v1.0.0\"\n",
				},
				"invalid version",
			},
			{
				"symbol outside module",
				[]string{
					header +
						"[[functions]]\nsymbol = \"example.com/library.F\"\nnoreturn = true\n",
				},
				"outside module",
			},
			{
				"third-party symbol in std",
				[]string{
					"schema = 1\nmodule = \"std\"\ngo = \">=1.22\"\n[[functions]]\nsymbol = \"example.com/lib.F\"\nnoreturn = true\n",
				},
				"outside module",
			},
			{
				"entry without effect",
				[]string{
					header + "[[functions]]\nsymbol = \"example.com/lib.F\"\n",
				},
				"does not declare a nilability effect",
			},
			{
				"invalid entry",
				[]string{
					header +
						"[[functions]]\nsymbol = \"example.com/lib.F\"\nnil-results = [{ result = 0, state = \"nil\" }]\n",
				},
				"state must be",
			},
			{
				"bad global state",
				[]string{
					header +
						"[[globals]]\nsymbol = \"example.com/lib.V\"\nstate = \"nil\"\n",
				},
				"state must be",
			},
			{
				"bad global symbol",
				[]string{
					header +
						"[[globals]]\nsymbol = \"example.com/lib\"\nstate = \"non-nil\"\n",
				},
				"invalid or outside",
			},
			{"duplicate module", []string{header, header}, "already modeled"},
			{"duplicate symbol", []string{header + entry + entry}, "already modeled"},
		} {
		input := make([]contracts.File, len(test.files))
		for index, content := range test.files {
			input[index] = contracts.File{
				Path: "m" + string(rune('a' + index)) + ".toml",
				Bytes: []byte(content),
			}
		}
		if _, err := Parse(input); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: Parse() error = %v, want %q", test.name, err, test.want)
		}
	}
}

func TestParseLocatesEntryErrors(t *testing.T) {
	t.Parallel()

	_, err := Parse(
		[]contracts.File{
			{
				Path: "data/std.toml",
				Bytes: []byte(
					"schema = 1\nmodule = \"std\"\ngo = \">=1.22\"\n\n[[functions]]\nsymbol = \"errors.New\"\n",
				),
			},
		},
	)
	if err == nil || !strings.Contains(err.Error(), "data/std.toml:5:1") {
		t.Fatalf("Parse() error = %v, want the entry's location", err)
	}
}

func TestRangeContains(t *testing.T) {
	t.Parallel()

	module, err := ParseRange(">=1.8.0, <2.0.0", false)
	if err != nil {
		t.Fatal(err)
	}
	goRange, err := ParseRange(">=1.22, <=1.27.4", true)
	if err != nil {
		t.Fatal(err)
	}
	languageRange, err := ParseRange(">1.26, <=1.27", true)
	if err != nil {
		t.Fatal(err)
	}
	exact, err := ParseRange("=1.2.3", false)
	if err != nil {
		t.Fatal(err)
	}
	above, err := ParseRange(">1.2.3", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			name string
			range_ Range
			version string
			want bool
		}{
			{"lower bound", module, "v1.8.0", true},
			{"inside", module, "v1.9.3", true},
			{"pseudo-version", module, "v1.8.5-0.20240101000000-abcdefabcdef", true},
			{"below", module, "v1.7.9", false},
			{"upper bound excluded", module, "v2.0.0", false},
			{"empty module version", module, "", false},
			{"go language version", goRange, "go1.22", true},
			{"go patch release", goRange, "go1.27.4", true},
			{"go above", goRange, "go1.27.5", false},
			{"go below", goRange, "go1.21.9", false},
			{"go devel", goRange, "devel +abc", false},
			{"language bound holds every patch", languageRange, "go1.27.4", true},
			{"language bound excludes the next", languageRange, "go1.28.0", false},
			{"language bound excludes the previous", languageRange, "go1.26.9", false},
			{"exact", exact, "v1.2.3", true},
			{"not exact", exact, "v1.2.4", false},
			{"strictly above", above, "v1.2.3", false},
		} {
		if got := test.range_.Contains(test.version); got != test.want {
			t.Errorf(
				"%s: %s Contains(%q) = %t, want %t",
				test.name,
				test.range_,
				test.version,
				got,
				test.want,
			)
		}
	}
}

func TestDigestBindsPathsAndBytes(t *testing.T) {
	t.Parallel()

	base := []contracts.File{
		{Path: "data/a.toml", Bytes: []byte(stdFile)},
		{
			Path: "data/b.toml",
			Bytes: []byte(
				"schema = 1\nmodule = \"example.com/lib\"\nversions = \">=1.0.0\"\n",
			),
		},
	}
	reordered := []contracts.File{base[1], base[0]}
	if digestFiles(base) != digestFiles(reordered) {
		t.Fatal("digest depends on file order")
	}
	edited := []contracts.File{
		base[0],
		{
			Path: base[1].Path,
			Bytes: []byte(
				"schema = 1\nmodule = \"example.com/lib\"\nversions = \">=1.0.1\"\n",
			),
		},
	}
	renamed := []contracts.File{base[0], {Path: "data/c.toml", Bytes: base[1].Bytes}}
	for name, changed := range
		map[string][]contracts.File{
			"edited": edited,
			"renamed": renamed,
			"removed": base[:1],
		} {
		if digestFiles(changed) == digestFiles(base) {
			t.Errorf("%s model file kept the digest", name)
		}
	}
	library, err := Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	if library.Digest() != digestFiles(base) {
		t.Fatal("Library.Digest() differs from the file digest")
	}
}

func TestEmbeddedModelsParse(t *testing.T) {
	t.Parallel()

	library, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if library.Digest() != EmbeddedDigest() {
		t.Fatal("EmbeddedDigest() differs from the parsed library's digest")
	}
	if !slices.ContainsFunc(
		library.Files(),
		func(file File) bool {
			return file.Module == StandardLibrary
		},
	) {
		t.Fatalf("embedded library files = %+v, want the std file", library.Files())
	}
}

// TestParseRejectsNonNilBeside checks that a library model cannot declare
// non-nil-beside, whose sentinel only project contracts resolve
// (DEVELOP-7123).
func TestParseRejectsNonNilBeside(t *testing.T) {
	t.Parallel()

	model := "schema = 1\nmodule = \"example.com/lib\"\nversions = \">=1.0.0\"\n\n[[functions]]\n" +
		"symbol = \"example.com/lib.Mutate\"\n" +
		"non-nil-beside = [{ result = 0, error = 1, sentinel = \"example.com/lib.ErrRejected\" }]\n"
	_, err := Parse([]contracts.File{{Path: "lib.toml", Bytes: []byte(model)}})
	if err == nil || !strings.Contains(err.Error(), "non-nil-beside is not supported") {
		t.Fatalf("Parse error %v, want non-nil-beside rejected", err)
	}
}
