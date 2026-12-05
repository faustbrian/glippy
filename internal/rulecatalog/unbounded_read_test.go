package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func runUnboundedRead(
	t *testing.T,
	ruleID string,
	input string,
	withTest bool,
) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/unboundedread\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "sample.go"), input)
	if withTest {
		writeFixture(
			t,
			filepath.Join(root, "sample_test.go"),
			"package sample\n\nimport (\n\t\"compress/gzip\"\n\t\"io\"\n\t\"net/http\"\n)\n\nfunc readAll(response *http.Response, source io.Reader) {\n\t_, _ = io.ReadAll(response.Body)\n\treader, _ := gzip.NewReader(source)\n\t_, _ = io.ReadAll(reader)\n}\n",
		)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestUnboundedBodyReadReportsUnlimitedBodies(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"io"
	"io/ioutil"
	"net/http"
	"os"
)

func handle(writer http.ResponseWriter, request *http.Request) {
	var input map[string]any
	_ = json.NewDecoder(request.Body).Decode(&input)
}

func fetch(client *http.Client, request *http.Request) ([]byte, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	return io.ReadAll(response.Body)
}

func others(request *http.Request, response *http.Response, file *os.File) {
	_, _ = ioutil.ReadAll((request.Body))
	_ = xml.NewDecoder(response.Body)
	var buffer bytes.Buffer
	_, _ = buffer.ReadFrom(response.Body)
	_, _ = io.Copy(file, request.Body)
	go func() { _, _ = io.ReadAll(request.Body) }()
}

func limitedLater(writer http.ResponseWriter, request *http.Request) {
	_, _ = io.ReadAll(request.Body)
	request.Body = http.MaxBytesReader(writer, request.Body, 1<<20)
}
`
	result := runUnboundedRead(t, "unbounded-body-read", input, false)
	assertRuleRanges(
		t,
		input,
		result,
		"unbounded-body-read",
		"unbounded-body-read",
		[]string{
			"json.NewDecoder(request.Body)",
			"io.ReadAll(response.Body)",
			"ioutil.ReadAll((request.Body))",
			"xml.NewDecoder(response.Body)",
			"buffer.ReadFrom(response.Body)",
			"io.Copy(file, request.Body)",
			"io.ReadAll(request.Body)",
			"io.ReadAll(request.Body)",
		},
	)
	wantMessages := []string{
		"json.NewDecoder reads the whole request body without a size limit",
		"io.ReadAll reads the whole response body without a size limit",
		"ioutil.ReadAll reads the whole request body without a size limit",
		"xml.NewDecoder reads the whole response body without a size limit",
		"bytes.Buffer.ReadFrom reads the whole response body without a size limit",
		"io.Copy reads the whole request body without a size limit",
		"io.ReadAll reads the whole request body without a size limit",
		"io.ReadAll reads the whole request body without a size limit",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] ||
			diagnostic.Help !=
				"wrap the body with http.MaxBytesReader or io.LimitReader before reading it" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("unbounded-body-read diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestUnboundedBodyReadIgnoresLimitedBodies(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

type envelope struct{ Body io.Reader }

func limited(writer http.ResponseWriter, request *http.Request) {
	request.Body = http.MaxBytesReader(writer, request.Body, 1<<20)
	var input map[string]any
	_ = json.NewDecoder(request.Body).Decode(&input)
}

func wrapped(response *http.Response) ([]byte, error) {
	defer response.Body.Close()
	return io.ReadAll(io.LimitReader(response.Body, 1<<20))
}

func drained(response *http.Response) error {
	_, _ = io.Copy(io.Discard, response.Body)
	return response.Body.Close()
}

func lookalike(value envelope) ([]byte, error) {
	return io.ReadAll(value.Body)
}

func other(text string) ([]byte, error) {
	return io.ReadAll(strings.NewReader(text))
}

func reassigned(response *http.Response, limit int64) ([]byte, error) {
	response.Body = io.NopCloser(io.LimitReader(response.Body, limit))
	return io.ReadAll(response.Body)
}
`
	result := runUnboundedRead(t, "unbounded-body-read", input, true)
	if len(result.Files) != 2 ||
		len(result.Files[0].Diagnostics) != 0 ||
		len(result.Files[1].Diagnostics) != 0 {
		t.Fatalf("unbounded-body-read negative result = %#v", result.Files)
	}
}

func TestDecompressionWithoutLimitReportsUnlimitedReads(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"compress/bzip2"
	"compress/flate"
	"compress/gzip"
	"compress/lzw"
	"compress/zlib"
	"encoding/json"
	"io"
	"os"
)

func extract(source io.Reader, target *os.File) error {
	reader, err := gzip.NewReader(source)
	if err != nil {
		return err
	}
	defer reader.Close()
	_, err = io.Copy(target, reader)
	return err
}

func others(source io.Reader, target io.Writer) {
	zreader, _ := zlib.NewReader(source)
	_, _ = io.ReadAll(zreader)
	var freader = flate.NewReader(source)
	_ = json.NewDecoder(freader)
	_, _ = io.CopyBuffer(target, bzip2.NewReader(source), nil)
	var buffer bytes.Buffer
	_, _ = buffer.ReadFrom(lzw.NewReader(source, lzw.LSB, 8))
}
`
	result := runUnboundedRead(t, "decompression-without-limit", input, false)
	assertRuleRanges(
		t,
		input,
		result,
		"decompression-without-limit",
		"decompression-without-limit",
		[]string{
			"io.Copy(target, reader)",
			"io.ReadAll(zreader)",
			"json.NewDecoder(freader)",
			"io.CopyBuffer(target, bzip2.NewReader(source), nil)",
			"buffer.ReadFrom(lzw.NewReader(source, lzw.LSB, 8))",
		},
	)
	wantMessages := []string{
		"io.Copy reads a gzip stream to the end without a size limit",
		"io.ReadAll reads a zlib stream to the end without a size limit",
		"json.NewDecoder reads a flate stream to the end without a size limit",
		"io.CopyBuffer reads a bzip2 stream to the end without a size limit",
		"bytes.Buffer.ReadFrom reads a lzw stream to the end without a size limit",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] || len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"decompression-without-limit diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestDecompressionWithoutLimitIgnoresLimitedReads(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"compress/gzip"
	"io"
	"strings"
)

func limited(source io.Reader, target io.Writer) error {
	reader, err := gzip.NewReader(source)
	if err != nil {
		return err
	}
	_, err = io.Copy(target, io.LimitReader(reader, 1<<20))
	return err
}

func discarded(source io.Reader) {
	reader, _ := gzip.NewReader(source)
	_, _ = io.Copy(io.Discard, reader)
}

func reassigned(source io.Reader, limit int64) {
	reader, _ := gzip.NewReader(source)
	var limitedReader io.Reader = reader
	limitedReader = io.LimitReader(reader, limit)
	_, _ = io.ReadAll(limitedReader)
}

func plain(text string) {
	_, _ = io.ReadAll(strings.NewReader(text))
}

func header(source io.Reader) string {
	reader, _ := gzip.NewReader(source)
	return reader.Header.Name
}
`
	result := runUnboundedRead(t, "decompression-without-limit", input, true)
	if len(result.Files) != 2 ||
		len(result.Files[0].Diagnostics) != 0 ||
		len(result.Files[1].Diagnostics) != 0 {
		t.Fatalf("decompression-without-limit negative result = %#v", result.Files)
	}
}

func TestUnboundedBodyReadFollowsFieldPathsAndWrappers(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bufio"
	"io"
	"net/http"
	"os"
)

type handlerContext struct{ Request *http.Request }

type session struct{ resp *http.Response }

func fields(c handlerContext, s *session, file *os.File) {
	_, _ = io.ReadAll(c.Request.Body)
	_, _ = io.Copy(file, s.resp.Body)
	_, _ = io.ReadAll(bufio.NewReader(c.Request.Body))
	_, _ = io.ReadAll(io.NopCloser(s.resp.Body))
	_, _ = io.ReadAll(io.TeeReader(c.Request.Body, file))
}

func limitedField(writer http.ResponseWriter, c handlerContext) {
	c.Request.Body = http.MaxBytesReader(writer, c.Request.Body, 1<<20)
	_, _ = io.ReadAll(c.Request.Body)
}

func otherField(writer http.ResponseWriter, c handlerContext, s *session) {
	c.Request.Body = http.MaxBytesReader(writer, c.Request.Body, 1<<20)
	_, _ = io.ReadAll(s.resp.Body)
}
`
	result := runUnboundedRead(t, "unbounded-body-read", input, false)
	assertRuleRanges(
		t,
		input,
		result,
		"unbounded-body-read",
		"unbounded-body-read",
		[]string{
			"io.ReadAll(c.Request.Body)",
			"io.Copy(file, s.resp.Body)",
			"io.ReadAll(bufio.NewReader(c.Request.Body))",
			"io.ReadAll(io.NopCloser(s.resp.Body))",
			"io.ReadAll(io.TeeReader(c.Request.Body, file))",
			"io.ReadAll(s.resp.Body)",
		},
	)
}

func TestUnboundedBodyReadIgnoresLimitsInEnclosingFunctionsAndStreams(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io"
	"net/http"
)

func enclosing(writer http.ResponseWriter, request *http.Request) {
	request.Body = http.MaxBytesReader(writer, request.Body, 1<<20)
	read := func() { _, _ = io.ReadAll(request.Body) }
	read()
}

func proxy(writer http.ResponseWriter, response *http.Response) {
	_, _ = io.Copy(writer, response.Body)
}

func literalLimit(response *http.Response) {
	_, _ = io.ReadAll(&io.LimitedReader{R: response.Body, N: 1 << 20})
}
`
	result := runUnboundedRead(t, "unbounded-body-read", input, false)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("unbounded-body-read negative result = %#v", result.Files)
	}
}

func TestUnboundedBodyReadReportsLimitAfterFunctionLiteral(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io"
	"net/http"
)

func late(writer http.ResponseWriter, request *http.Request) {
	read := func() { _, _ = io.ReadAll(request.Body) }
	request.Body = http.MaxBytesReader(writer, request.Body, 1<<20)
	read()
}
`
	result := runUnboundedRead(t, "unbounded-body-read", input, false)
	assertRuleRanges(
		t,
		input,
		result,
		"unbounded-body-read",
		"unbounded-body-read",
		[]string{"io.ReadAll(request.Body)"},
	)
}

func TestDecompressionWithoutLimitFollowsZipAndWrappers(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"archive/zip"
	"bufio"
	"compress/gzip"
	"io"
)

func archive(file *zip.File, reader *zip.Reader, target io.Writer) error {
	entry, err := file.Open()
	if err != nil {
		return err
	}
	_, err = io.Copy(target, entry)
	named, err := reader.Open("data.json")
	if err != nil {
		return err
	}
	_, _ = io.ReadAll(named)
	return err
}

func wrapped(source io.Reader) {
	var decoder io.Reader
	decoder, _ = gzip.NewReader(source)
	buffered := bufio.NewReader(decoder)
	_, _ = io.ReadAll(buffered)
	_, _ = io.ReadAll(io.NopCloser(decoder))
}
`
	result := runUnboundedRead(t, "decompression-without-limit", input, false)
	assertRuleRanges(
		t,
		input,
		result,
		"decompression-without-limit",
		"decompression-without-limit",
		[]string{
			"io.Copy(target, entry)",
			"io.ReadAll(named)",
			"io.ReadAll(buffered)",
			"io.ReadAll(io.NopCloser(decoder))",
		},
	)
	wantMessages := []string{
		"io.Copy reads a zip stream to the end without a size limit",
		"io.ReadAll reads a zip stream to the end without a size limit",
		"io.ReadAll reads a gzip stream to the end without a size limit",
		"io.ReadAll reads a gzip stream to the end without a size limit",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] {
			t.Fatalf(
				"decompression-without-limit diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

const decompressedRequestBodyInput = `package sample

import (
	"compress/gzip"
	"compress/zlib"
	"encoding/json"
	"io"
	"net/http"
)

func direct(request *http.Request) error {
	reader, err := gzip.NewReader(request.Body)
	if err != nil {
		return err
	}
	return json.NewDecoder(reader).Decode(new(any))
}

func local(request *http.Request) {
	body := request.Body
	reader, _ := zlib.NewReader(body)
	_, _ = io.ReadAll(reader)
}

func limitedInput(writer http.ResponseWriter, request *http.Request) {
	request.Body = http.MaxBytesReader(writer, request.Body, 1<<20)
	reader, _ := gzip.NewReader(http.MaxBytesReader(writer, request.Body, 1<<20))
	_, _ = io.ReadAll(reader)
}

func limitedOutput(request *http.Request) {
	reader, _ := gzip.NewReader(request.Body)
	_, _ = io.ReadAll(io.LimitReader(reader, 1<<20))
}

func response(response *http.Response) {
	reader, _ := gzip.NewReader(response.Body)
	_, _ = io.ReadAll(reader)
}
`

func TestDecompressedRequestBodyWithoutLimitReportsRequestBodies(t *testing.T) {
	t.Parallel()

	result := runUnboundedRead(
		t,
		"decompressed-request-body-without-limit",
		decompressedRequestBodyInput,
		false,
	)
	assertRuleRanges(
		t,
		decompressedRequestBodyInput,
		result,
		"decompressed-request-body-without-limit",
		"decompressed-request-body-without-limit",
		[]string{"json.NewDecoder(reader)", "io.ReadAll(reader)", "io.ReadAll(reader)"},
	)
	wantMessages := []string{
		"json.NewDecoder reads a gzip-compressed request body to the end without a size limit",
		"io.ReadAll reads a zlib-compressed request body to the end without a size limit",
		"io.ReadAll reads a gzip-compressed request body to the end without a size limit",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != wantMessages[index] ||
			diagnostic.Help !=
				"wrap the decompressor with io.LimitReader and treat reaching the limit as an error" {
			t.Fatalf(
				"decompressed-request-body-without-limit diagnostic[%d] = %#v",
				index,
				diagnostic,
			)
		}
	}
}

func TestDecompressionWithoutLimitLeavesRequestBodiesToTheNarrowRule(t *testing.T) {
	t.Parallel()

	result := runUnboundedRead(
		t,
		"decompression-without-limit",
		decompressedRequestBodyInput,
		false,
	)
	diagnostics := result.Files[0].Diagnostics
	want := strings.LastIndex(decompressedRequestBodyInput, "io.ReadAll(reader)")
	if len(diagnostics) != 1 ||
		diagnostics[0].Range.Start != want ||
		diagnostics[0].Message !=
			"io.ReadAll reads a gzip stream to the end without a size limit" {
		t.Fatalf("decompression-without-limit diagnostics = %#v", diagnostics)
	}
}

func TestDecompressionWithoutLimitIgnoresClosureAndPointerLimits(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"compress/gzip"
	"io"
)

func applyLimit(reader *io.Reader) { *reader = io.LimitReader(*reader, 1<<20) }

func closure(source io.Reader) {
	var reader io.Reader
	reader, _ = gzip.NewReader(source)
	limit := func() { reader = io.LimitReader(reader, 1<<20) }
	limit()
	_, _ = io.ReadAll(reader)
}

func pointer(source io.Reader) {
	var reader io.Reader
	reader, _ = gzip.NewReader(source)
	applyLimit(&reader)
	_, _ = io.ReadAll(reader)
}
`
	result := runUnboundedRead(t, "decompression-without-limit", input, false)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf(
			"decompression-without-limit negative result = %#v",
			result.Files[0].Diagnostics,
		)
	}
}

func TestUnboundedBodyReadKeysPromotedBodies(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io"
	"net/http"
)

type requestContext struct{ *http.Request }

func promotedLimit(writer http.ResponseWriter, c requestContext) {
	c.Body = http.MaxBytesReader(writer, c.Body, 1<<20)
	_, _ = io.ReadAll(c.Request.Body)
}

func explicitLimit(writer http.ResponseWriter, c requestContext) {
	c.Request.Body = http.MaxBytesReader(writer, c.Request.Body, 1<<20)
	_, _ = io.ReadAll(c.Body)
}

func unlimited(c requestContext) {
	_, _ = io.ReadAll(c.Body)
}
`
	result := runUnboundedRead(t, "unbounded-body-read", input, false)
	if len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("unbounded-body-read diagnostics = %#v", result.Files[0].Diagnostics)
	}
	if got := result.Files[0].Diagnostics[0].Range.Start;
		got != strings.LastIndex(input, "io.ReadAll(c.Body)") {
		t.Fatalf("unbounded-body-read reported at %d, want the unlimited read", got)
	}
}
