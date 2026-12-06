package rulecatalog_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestPartialReadReportsDroppedCounts(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"encoding/binary"
	"io"
	"net"
)

func header(conn net.Conn) (uint64, error) {
	buf := make([]byte, 8)
	if _, err := conn.Read(buf); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint64(buf), nil
}

func ignored(r io.Reader) byte {
	var buf [4]byte
	r.Read(buf[:])
	return buf[0]
}

func assigned(r io.Reader) ([]byte, error) {
	buf := make([]byte, 16)
	var err error
	_, err = r.Read(buf)
	return buf, err
}
`
	result := runSecurityRule(t, "partial-read", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"partial-read",
		"partial-read",
		[]string{"conn.Read(buf)", "r.Read(buf[:])", "r.Read(buf)"},
	)
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Message !=
		"the byte count of this Read is dropped, but the buffer is used afterwards as if it were full" ||
		diagnostic.Help !=
			"use io.ReadFull when the whole buffer is needed, or use only buf[:n]" {
		t.Fatalf("partial-read diagnostic = %#v", diagnostic)
	}
}

func TestPartialReadIgnoresCountedAndFillingReads(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"partial-read",
		map[string]string{
			"sample.go": `package sample

import (
	cryptorand "crypto/rand"
	"io"
	"math/rand"
)

type source struct{ buf []byte }

func counted(r io.Reader) []byte {
	buf := make([]byte, 16)
	n, _ := r.Read(buf)
	return buf[:n]
}

func full(r io.Reader) ([]byte, error) {
	buf := make([]byte, 16)
	_, err := io.ReadFull(r, buf)
	return buf, err
}

func discarded(r io.Reader) error {
	buf := make([]byte, 16)
	_, err := r.Read(buf)
	return err
}

func random(g *rand.Rand) []byte {
	buf := make([]byte, 16)
	g.Read(buf)
	_, _ = cryptorand.Reader.Read(buf)
	return buf
}

func field(r io.Reader, s *source) []byte {
	_, _ = r.Read(s.buf)
	return s.buf
}

type notReader struct{}

func (notReader) Read(p []byte) error { return nil }

func other(n notReader) []byte {
	buf := make([]byte, 4)
	_ = n.Read(buf)
	return buf
}
`,
			"sample_test.go": "package sample\n\nimport \"io\"\n\nfunc testRead(r io.Reader) []byte {\n\tbuf := make([]byte, 4)\n\tr.Read(buf)\n\treturn buf\n}\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"partial-read near misses in %s = %#v",
				file.Path,
				file.Diagnostics,
			)
		}
	}
}

func TestReadErrorBeforeDataReportsEarlyChecks(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io"
)

func copyAll(r io.Reader, w io.Writer) error {
	buf := make([]byte, 1024)
	for {
		n, err := r.Read(buf)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		_, _ = w.Write(buf[:n])
	}
	return nil
}

func once(r io.Reader, w io.Writer) error {
	buf := make([]byte, 1024)
	n, err := r.Read(buf)
	_ = w
	if err != nil {
		panic(err)
	}
	_, _ = w.Write(buf[:n])
	return nil
}

func switched(r io.Reader, w io.Writer, mode int) error {
	buf := make([]byte, 1024)
	var n int
	var err error
	switch mode {
	case 1:
		n, err = r.Read(buf)
		if err != nil {
			return err
		}
	}
	_, _ = w.Write(buf[:n])
	return nil
}
`
	result := runSecurityRule(
		t,
		"read-error-before-data",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"read-error-before-data",
		"read-error-before-data",
		[]string{
			"if err == io.EOF {\n\t\t\tbreak\n\t\t}",
			"if err != nil {\n\t\tpanic(err)\n\t}",
			"if err != nil {\n\t\t\treturn err\n\t\t}",
		},
	)
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Message !=
		"the Read error is acted on before the bytes returned with it are used" ||
		diagnostic.Help != "process buf[:n] before checking the error" {
		t.Fatalf("read-error-before-data diagnostic = %#v", diagnostic)
	}
}

func TestReadErrorBeforeDataIgnoresDataFirst(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"read-error-before-data",
		map[string]string{
			"sample.go": `package sample

import (
	"io"
	"log"
)

func dataFirst(r io.Reader, w io.Writer) error {
	buf := make([]byte, 1024)
	for {
		n, err := r.Read(buf)
		_, _ = w.Write(buf[:n])
		if err != nil {
			return err
		}
	}
}

func countChecked(r io.Reader) error {
	buf := make([]byte, 1024)
	n, err := r.Read(buf)
	if err != nil && n == 0 {
		return err
	}
	return nil
}

func usedInside(r io.Reader, w io.Writer) error {
	buf := make([]byte, 1024)
	n, err := r.Read(buf)
	if err != nil {
		_, _ = w.Write(buf[:n])
		return err
	}
	return nil
}

func logged(r io.Reader) {
	buf := make([]byte, 1024)
	n, err := r.Read(buf)
	if err != nil {
		log.Print(err)
	}
	_ = buf[:n]
}

func blank(r io.Reader) error {
	buf := make([]byte, 1024)
	_, err := r.Read(buf)
	if err != nil {
		return err
	}
	return nil
}

func scoped(r io.Reader) error {
	buf := make([]byte, 1024)
	if n, err := r.Read(buf); err != nil {
		return err
	} else {
		_ = buf[:n]
	}
	return nil
}

func unrelated(r io.Reader, other error) error {
	buf := make([]byte, 1024)
	n, err := r.Read(buf)
	if other != nil {
		return other
	}
	_ = buf[:n]
	return err
}

func notRead(f func([]byte) (int, error)) error {
	buf := make([]byte, 8)
	n, err := f(buf)
	if err != nil {
		return err
	}
	_ = buf[:n]
	return nil
}
`,
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"read-error-before-data near misses in %s = %#v",
				file.Path,
				file.Diagnostics,
			)
		}
	}
}

func TestBufioReaderInLoopReportsInvariantReaders(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bufio"
	"net"
	"os"
)

type session struct{ conn net.Conn }

func prompt() {
	for {
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if line == "q\n" {
			return
		}
	}
}

func messages(conn net.Conn, handle func(string)) {
	for i := 0; i < 10; i++ {
		scanner := bufio.NewScanner(conn)
		if scanner.Scan() {
			handle(scanner.Text())
		}
	}
}

func fields(s *session) {
	for range 3 {
		_, _ = bufio.NewReaderSize(s.conn, 64).ReadByte()
	}
}

func nested(conn net.Conn) func() {
	return func() {
		for {
			_, _ = bufio.NewReader(conn).ReadByte()
		}
	}
}
`
	result := runSecurityRule(t, "bufio-reader-in-loop", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"bufio-reader-in-loop",
		"bufio-reader-in-loop",
		[]string{
			"bufio.NewReader(os.Stdin)",
			"bufio.NewScanner(conn)",
			"bufio.NewReaderSize(s.conn, 64)",
			"bufio.NewReader(conn)",
		},
	)
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Message !=
		"a new bufio reader over the same reader is created on every iteration, so bytes it read ahead are lost" ||
		diagnostic.Help != "create the bufio reader or scanner once, before the loop" {
		t.Fatalf("bufio-reader-in-loop diagnostic = %#v", diagnostic)
	}
}

func TestBufioReaderInLoopIgnoresChangingReaders(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"bufio-reader-in-loop",
		map[string]string{
			"sample.go": `package sample

import (
	"bufio"
	"io"
	"net"
	"os"
	"strings"
)

func files(paths []string) {
	for _, path := range paths {
		file, _ := os.Open(path)
		_ = bufio.NewScanner(file)
	}
}

func accepted(listener net.Listener) {
	for {
		conn, _ := listener.Accept()
		_ = bufio.NewReader(conn)
	}
}

func lines(text []string) {
	for _, line := range text {
		_ = bufio.NewScanner(strings.NewReader(line))
	}
}

func reassigned(r io.Reader, next func() io.Reader) {
	for range 3 {
		r = next()
		_ = bufio.NewReader(r)
	}
}

func addressed(r io.Reader, fill func(*io.Reader)) {
	for range 3 {
		fill(&r)
		_ = bufio.NewReader(r)
	}
}

func once(conn net.Conn) {
	reader := bufio.NewReader(conn)
	for {
		_, _ = reader.ReadByte()
	}
}

func closure(conn net.Conn) {
	for range 3 {
		go func(c net.Conn) {
			_ = bufio.NewReader(c)
		}(conn)
	}
}

func outside(conn net.Conn) {
	_ = bufio.NewReader(conn)
	for range 3 {
		_ = bufio.NewWriter(conn)
	}
}
`,
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"bufio-reader-in-loop near misses in %s = %#v",
				file.Path,
				file.Diagnostics,
			)
		}
	}
}

func TestIOReaderRuleMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			id string
			limitations int
		}{{"partial-read", 4}, {"read-error-before-data", 5}, {"bufio-reader-in-loop", 5}} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetSuspicious},
			) ||
			!reflect.DeepEqual(
				metadata.NodeInterests,
				[]rules.NodeKind{rules.NodeFuncDecl},
			) ||
			len(metadata.KnownLimitations) != test.limitations {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
	for _, rule := range
		[]rules.Rule{
			rules.NewPartialReadRule(),
			rules.NewReadErrorBeforeDataRule(),
			rules.NewBufioReaderInLoopRule(),
		} {
		typed, ok := rule.(rules.TypesRule)
		if !ok {
			t.Fatalf("%s is not a types rule", rule.Metadata().ID)
		}
		if _, err := typed.RunTypes(nil, nil); err == nil {
			t.Fatalf("%s accepted a missing context", rule.Metadata().ID)
		}
	}
}
