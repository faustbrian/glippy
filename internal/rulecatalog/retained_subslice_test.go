package rulecatalog_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const retainedSubsliceSource = `package sample

import (
	"bytes"
	"io"
	"os"
)

type header struct {
	magic []byte
	name  string
}

type store struct {
	id    []byte
	cache map[string][]byte
}

var latest []byte

var events = make(chan []byte, 1)

func magic(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return data[:4], nil
}

func (s *store) load(r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.id = data[8:16]
	s.cache["key"] = data[16:24]
	return nil
}

func publish(r io.Reader, offset int) {
	data, _ := io.ReadAll(r)
	latest = data[offset : offset+32]
	events <- data[:2]
}

func parse(path string) (*header, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := string(data)
	name := text[4:12]
	return &header{magic: data[:4], name: name}, nil
}

func made() []int64 {
	buffer := make([]int64, 1024)
	fill(buffer)
	return buffer[:16]
}

func fill([]int64) {}

func both(path string) ([]byte, []byte) {
	data, _ := os.ReadFile(path)
	return data, data[:4]
}

func open(path string, n int) ([]byte, []byte) {
	data, _ := os.ReadFile(path)
	return data[4:], data[:n]
}

func copied(path string) ([]byte, string) {
	data, _ := os.ReadFile(path)
	return bytes.Clone(data[:4]), string(data[4:8])
}

func local(path string) int {
	data, _ := os.ReadFile(path)
	piece := data[:4]
	return len(piece)
}

func small() []byte {
	buffer := make([]byte, 64)
	return buffer[:4]
}

func quarter() []byte {
	buffer := make([]byte, 1024)
	return buffer[:512]
}

func large(path string) []byte {
	data, _ := os.ReadFile(path)
	return data[:2048]
}

func reassigned(path string) []byte {
	data, _ := os.ReadFile(path)
	data = append(data, '\n')
	return data[:4]
}

func parameter(data []byte) []byte { return data[:4] }

type node[T any] struct{ value T }

func pair[T any](a, b T) ([]T, []node[T]) {
	out := make([]T, 2048)
	out[0], out[1] = a, b
	nodes := make([]node[T], 2048)
	return out[:1], nodes[:1]
}

func split(path string) ([]byte, []byte) {
	data, _ := os.ReadFile(path)
	return data[:4], data[4:]
}

func aliased(s *store, path string) []byte {
	data, _ := os.ReadFile(path)
	alias := data
	s.id = alias
	return data[:4]
}

func appended(list [][]byte, path string) ([][]byte, []byte) {
	data, _ := os.ReadFile(path)
	list = append(list, data)
	return list, data[:4]
}

func captured(path string) ([]byte, func() []byte) {
	data, _ := os.ReadFile(path)
	return data[:4], func() []byte { return data }
}

func named(path string) (out []byte) {
	data, _ := os.ReadFile(path)
	out = data
	latest = data[:4]
	return
}

func localValues(path string) (bool, int) {
	data, _ := os.ReadFile(path)
	var h header
	h.magic = data[:4]
	table := map[string][]byte{}
	table["k"] = data[4:8]
	return len(h.magic) == 4, len(table)
}

func zero() []byte {
	buffer := make([]byte, 4096)
	return buffer[:0]
}

func under() []byte {
	buffer := make([]byte, 1023)
	return buffer[:8]
}

var literal = func(path string) []byte {
	data, _ := os.ReadFile(path)
	return data[:3]
}

func edge(path string) []byte {
	data, _ := os.ReadFile(path)
	return data[:1024]
}

func exactQuarter() []byte {
	buffer := make([]byte, 1024)
	return buffer[:256]
}

func swapped(path string, index int) []byte {
	data, _ := os.ReadFile(path)
	return data[index : 8+index]
}

func capped(path string) []byte {
	data, _ := os.ReadFile(path)
	return data[:4:4]
}

func varForm(path string) []byte {
	var data, _ = os.ReadFile(path)
	var head = data[:4]
	return head
}

func pairwise() ([]byte, int) {
	buffer, count := make([]byte, 4096), 0
	return buffer[:8], count
}

type unit byte

func units() []unit {
	cells := make([]unit, 4096)
	return cells[:8]
}

type record struct {
	kind byte
	name []byte
}

func (r *record) parse(path string) {
	data, _ := os.ReadFile(path)
	r.kind = data[0]
	r.name = data[1:9]
}

func appendCopy(destination []byte, path string) ([]byte, []byte) {
	data, _ := os.ReadFile(path)
	destination = append(destination, data...)
	return destination, data[:5]
}
`

func TestRetainedSubsliceReportsSmallPiecesThatOutliveTheFunction(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "retained-subslice", retainedSubsliceSource)
	read := " outlives the function and keeps the whole read alive"
	want := []struct {
		piece string
		message string
		clone string
	}{
		{"data[:4], nil\n}\n\nfunc (s", "this 4-byte piece" + read, "bytes.Clone"},
		{"data[8:16]", "this 8-byte piece" + read, "bytes.Clone"},
		{"data[16:24]", "this 8-byte piece" + read, "bytes.Clone"},
		{"data[offset : offset+32]", "this 32-byte piece" + read, "bytes.Clone"},
		{"data[:2]", "this 2-byte piece" + read, "bytes.Clone"},
		{"text[4:12]", "this 8-byte piece" + read, "strings.Clone"},
		{"data[:4], name", "this 4-byte piece" + read, "bytes.Clone"},
		{
			"buffer[:16]",
			"this 128-byte piece outlives the function and keeps all 8192 bytes of the buffer alive",
			"slices.Clone",
		},
		{"data[:3]", "this 3-byte piece" + read, "bytes.Clone"},
		{"data[:1024]", "this 1024-byte piece" + read, "bytes.Clone"},
		{
			"buffer[:256]",
			"this 256-byte piece outlives the function and keeps all 1024 bytes of the buffer alive",
			"bytes.Clone",
		},
		{"data[index : 8+index]", "this 8-byte piece" + read, "bytes.Clone"},
		{"data[:4:4]", "this 4-byte piece" + read, "bytes.Clone"},
		{"data[:4]\n\treturn head", "this 4-byte piece" + read, "bytes.Clone"},
		{
			"buffer[:8], count",
			"this 8-byte piece outlives the function and keeps all 4096 bytes of the buffer alive",
			"bytes.Clone",
		},
		{
			"cells[:8]",
			"this 8-byte piece outlives the function and keeps all 4096 bytes of the buffer alive",
			"slices.Clone",
		},
		{"data[1:9]", "this 8-byte piece" + read, "bytes.Clone"},
		{"data[:5]", "this 5-byte piece" + read, "bytes.Clone"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("retained-subslice result = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		start := strings.Index(retainedSubsliceSource, want[index].piece)
		length := strings.Index(want[index].piece, "]") + 1
		if start < 0 ||
			diagnostic.RuleID != "retained-subslice" ||
			diagnostic.MessageKey != "retained-subslice" ||
			diagnostic.Message != want[index].message ||
			diagnostic.Help !=
				"copy it with " +
					want[index].clone +
					" so the buffer can be collected" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + length {
			t.Fatalf("retained-subslice diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestRetainedSubsliceSkipsTestFiles(t *testing.T) {
	t.Parallel()

	result := runRuleWithOptions(
		t,
		"retained-subslice",
		map[string]string{
			"sample.go": "package sample\n",
			"sample_test.go": "package sample\n\nimport \"os\"\n\n" +
				"func magic(path string) []byte {\n\tdata, _ := os.ReadFile(path)\n\treturn data[:4]\n}\n",
		},
		nil,
	)
	if len(result.Files) == 0 {
		t.Fatal("retained-subslice test files were not loaded")
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("retained-subslice test file result = %#v", file.Diagnostics)
		}
	}
}

func TestRetainedSubsliceHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/pieces\n\ngo 1.25.0\n")
	body := "(path string) []byte {\n\tdata, _ := os.ReadFile(path)\n\treturn data[:4]\n}\n"
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		"package sample\n\nimport \"os\"\n\nfunc suppressed(path string) []byte {\n" +
			"\tdata, _ := os.ReadFile(path)\n" +
			"\t//glippy:ignore retained-subslice -- the file is a few bytes long\n" +
			"\treturn data[:4]\n}\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage sample\n\nimport \"os\"\n\n" +
			"func generated" +
			body,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		"package invalid\n\nimport \"os\"\n\nvar broken string = 1\n\nfunc invalid" + body,
	)
	result := runOneRulePackages(t, root, "retained-subslice")
	requirePolicyFiles(t, "retained-subslice", result)
}

func TestRetainedSubsliceRequiresPackageTypes(t *testing.T) {
	t.Parallel()

	rule := rules.NewRetainedSubsliceRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(nil); err == nil || findings != nil {
		t.Fatalf("RunPackage(nil) = %#v, %v", findings, err)
	}
}
