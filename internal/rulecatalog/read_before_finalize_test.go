package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestReadBeforeFinalizeReportsReadsBeforeClose(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"strings"
)

func compress(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(data)
	return buf.Bytes(), zw.Close()
}

func archive() (string, error) {
	buf := new(bytes.Buffer)
	writer := zip.NewWriter(buf)
	return buf.String(), writer.Close()
}

func buffered(text string) (int, error) {
	var builder strings.Builder
	var w = bufio.NewWriter(&builder)
	_, _ = w.WriteString(text)
	n, err := builder.Len(), w.Flush()
	return n, err
}

func nested(data []byte) error {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(data)
	return store(buf.Bytes(), zw.Close())
}

func store([]byte, error) error { return nil }

type result struct {
	data []byte
	err error
}

func shapes(data []byte) (*result, error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, 9)
	if err != nil {
		return nil, err
	}
	var out, closeErr = buf.Bytes(), zw.Close()
	_, _ = out, closeErr
	defer log(buf.Len(), zw.Close())
	return &result{data: buf.Bytes(), err: zw.Close()}, nil
}

func log(int, error) {}

func literal() func() ([]byte, error) {
	return func() ([]byte, error) {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		return buf.Bytes(), zw.Close()
	}
}

func twoWriters() ([]byte, error, error) {
	var buf bytes.Buffer
	first := gzip.NewWriter(&buf)
	second := bufio.NewWriter(&buf)
	return buf.Bytes(), first.Close(), second.Flush()
}

func reused() ([]byte, error) {
	var a, b bytes.Buffer
	w := gzip.NewWriter(&a)
	x, err := a.Bytes(), w.Close()
	w = gzip.NewWriter(&b)
	_, _ = x, err
	return b.Bytes(), nil
}
`
	result := runOnePedanticRule(t, "read-before-finalize", input)
	want := [][2]string{
		{"return buf.Bytes(), zw.Close()", "buf.Bytes()"},
		{"return buf.String(), writer.Close()", "buf.String()"},
		{"n, err := builder.Len(), w.Flush()", "builder.Len()"},
		{"return store(buf.Bytes(), zw.Close())", "buf.Bytes()"},
		{"var out, closeErr = buf.Bytes(), zw.Close()", "buf.Bytes()"},
		{"defer log(buf.Len(), zw.Close())", "buf.Len()"},
		{"return &result{data: buf.Bytes(), err: zw.Close()}", "buf.Bytes()"},
		{"\t\treturn buf.Bytes(), zw.Close()", "buf.Bytes()"},
		{"return buf.Bytes(), first.Close(), second.Flush()", "buf.Bytes()"},
		{"x, err := a.Bytes(), w.Close()", "a.Bytes()"},
	}
	related := []string{
		"zw.Close()",
		"writer.Close()",
		"w.Flush()",
		"zw.Close()",
		"zw.Close()",
		"zw.Close()",
		"zw.Close()",
		"zw.Close()",
		"first.Close()",
		"w.Close()",
	}
	messages := []string{
		"buf is read before zw finishes writing into it",
		"buf is read before writer finishes writing into it",
		"builder is read before w finishes writing into it",
		"buf is read before zw finishes writing into it",
		"buf is read before zw finishes writing into it",
		"buf is read before zw finishes writing into it",
		"buf is read before zw finishes writing into it",
		"buf is read before zw finishes writing into it",
		"buf is read before first finishes writing into it",
		"a is read before w finishes writing into it",
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("read-before-finalize result = %#v", result)
	}
	for index, diagnostic := range diagnostics {
		context := strings.Index(input, want[index][0])
		if context < 0 {
			t.Fatalf("missing diagnostic context %q", want[index][0])
		}
		start := context + strings.Index(want[index][0], want[index][1])
		relatedStart := context + strings.Index(want[index][0], related[index])
		if diagnostic.RuleID != "read-before-finalize" ||
			diagnostic.MessageKey != "read-before-finalize" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index][1]) ||
			diagnostic.Message != messages[index] ||
			diagnostic.Help !=
				"close or flush the writer in an earlier statement, then read the buffer" ||
			len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Message != "writer finalized here, after the read" ||
			diagnostic.Related[0].Label != "finalized here, after the read" ||
			diagnostic.Label != "read here, before the writer finishes" ||
			diagnostic.Related[0].Range.Start != relatedStart ||
			diagnostic.Related[0].Range.End != relatedStart + len(related[index]) ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("read-before-finalize diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestReadBeforeFinalizeIgnoresOrderedAndUnrelatedShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
)

var shared bytes.Buffer

type holder struct{ buf bytes.Buffer }

type closer struct{}

func (closer) Close() error { return nil }

func ordered(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(data)
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func closeFirst(data []byte) (error, []byte) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	return zw.Close(), buf.Bytes()
}

func otherBuffer(data []byte) ([]byte, error) {
	var buf, other bytes.Buffer
	zw := gzip.NewWriter(&buf)
	return other.Bytes(), zw.Close()
}

func unrelatedCloser(c closer) ([]byte, error) {
	var buf bytes.Buffer
	return buf.Bytes(), c.Close()
}

func packageBuffer() ([]byte, error) {
	zw := gzip.NewWriter(&shared)
	return shared.Bytes(), zw.Close()
}

func fieldBuffer(h *holder) ([]byte, error) {
	zw := gzip.NewWriter(&h.buf)
	return h.buf.Bytes(), zw.Close()
}

func interfaceWriter(w io.Writer) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(w)
	return buf.Bytes(), zw.Close()
}

func closure(data []byte) ([]byte, func() error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	return buf.Bytes(), func() error { return zw.Close() }
}

func reader(data []byte) (int, error) {
	buf := bytes.NewBuffer(data)
	zr, err := gzip.NewReader(buf)
	if err != nil {
		return 0, err
	}
	nop := io.NopCloser(buf)
	return buf.Len(), errors.Join(zr.Close(), nop.Close())
}

func reassignedWriter(data []byte) ([]byte, error) {
	var a, b bytes.Buffer
	w := gzip.NewWriter(&a)
	w = gzip.NewWriter(&b)
	return a.Bytes(), w.Close()
}

func separateStatements(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	out := buf.Bytes()
	return out, zw.Close()
}
`
	result := runOnePedanticRule(t, "read-before-finalize", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("read-before-finalize negative result = %#v", result)
	}
}

func TestReadBeforeFinalizeHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/finalize\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import (
	"bytes"
	"compress/gzip"
)

func suppressed() ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	//glippy:ignore read-before-finalize -- the header alone is wanted here
	return buf.Bytes(), zw.Close()
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import (
	"bytes"
	"compress/gzip"
)

func generated() ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	return buf.Bytes(), zw.Close()
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import (
	"bytes"
	"compress/gzip"
)

func invalid() ([]byte, error) {
	var broken string = 1
	_ = broken
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	return buf.Bytes(), zw.Close()
}
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"read-before-finalize": rules.SeverityError,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("read-before-finalize policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != "read-before-finalize" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed read-before-finalize result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded read-before-finalize result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestReadBeforeFinalizeMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"read-before-finalize": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 read-before-finalize selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("read-before-finalize")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{rules.NodeFuncDecl, rules.NodeFuncLit},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("read-before-finalize metadata = %#v, found = %v", metadata, found)
	}
}

func TestReadBeforeFinalizeRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewReadBeforeFinalizeRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkReadBeforeFinalizePackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"read-before-finalize",
		"package sample\nimport (\n\t\"bytes\"\n\t\"compress/gzip\"\n)\nfunc run() ([]byte, error) {\n\tvar buf bytes.Buffer\n\tzw := gzip.NewWriter(&buf)\n\treturn buf.Bytes(), zw.Close()\n}\n",
	)
}
