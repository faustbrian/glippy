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

type fieldReader struct{ Read func([]byte) (int, error) }

func fieldRead(f fieldReader) []byte {
	buf := make([]byte, 4)
	_, _ = f.Read(buf)
	return buf
}

type oneResult struct{}

func (oneResult) Read(p []byte) int { return 0 }

type textReader struct{}

func (textReader) Read(p string) (int, error) { return 0, nil }

type wideReader struct{}

func (wideReader) Read(p []byte) (int64, error) { return 0, nil }

type flagReader struct{}

func (flagReader) Read(p []byte) (int, bool) { return 0, true }

func flagged(f flagReader) []byte {
	buf := make([]byte, 4)
	_, _ = f.Read(buf)
	return buf
}

func oddReads(a oneResult, b textReader, c wideReader) []byte {
	buf := make([]byte, 4)
	a.Read(buf)
	_, _ = b.Read("x")
	_, _ = c.Read(buf)
	return buf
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
	"errors"
	"io"
)

func copyAll(r io.Reader, w io.Writer) error {
	buf := make([]byte, 1024)
	for {
		n, err := r.Read(buf)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		_, _ = w.Write(buf[:n])
	}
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

func failureThenEnd(r io.Reader) (string, error) {
	var prefix [64]byte
	count, err := r.Read(prefix[:])
	if err != nil && err != io.EOF {
		return "", err
	}
	if errors.Is(err, io.EOF) {
		return "", nil
	}
	return string(prefix[:count]), nil
}

func otherSentinel(r io.Reader) error {
	buf := make([]byte, 8)
	n, err := r.Read(buf)
	if err != nil && err != io.ErrUnexpectedEOF {
		return err
	}
	if err != nil && !errors.Is(err, io.ErrClosedPipe) {
		return err
	}
	_ = buf[:n]
	return nil
}

func bareEndOfFile(r io.Reader) error {
	buf := make([]byte, 8)
	n, err := r.Read(buf)
	if err != io.EOF {
		return err
	}
	_ = buf[:n]
	return nil
}

func generic[R io.Reader](r R) error {
	buf := make([]byte, 8)
	n, err := r.Read(buf)
	if err != nil {
		goto failed
	}
	_ = buf[:n]
	return nil
failed:
	return err
}

func parenthesized(r io.Reader) error {
	buf := make([]byte, 8)
	n, err := (r.Read)(buf)
	if err != nil {
		return err
	}
	_ = buf[:n]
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
			"if err == io.EOF {\n\t\t\treturn nil\n\t\t}",
			"if err != nil {\n\t\tpanic(err)\n\t}",
			"if errors.Is(err, io.EOF) {\n\t\treturn \"\", nil\n\t}",
			"if err != nil && err != io.ErrUnexpectedEOF {\n\t\treturn err\n\t}",
			"if err != io.EOF {\n\t\treturn err\n\t}",
			"if err != nil {\n\t\tgoto failed\n\t}",
			"if err != nil {\n\t\treturn err\n\t}",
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
	"bytes"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"strings"
)

func concreteReaders(file *os.File, buffer *bytes.Buffer, reader *bytes.Reader, text *strings.Reader, conn *net.TCPConn) error {
	buf := make([]byte, 8)
	n, err := file.Read(buf)
	if err != nil {
		return err
	}
	n, err = buffer.Read(buf)
	if err != nil {
		return err
	}
	n, err = reader.Read(buf)
	if err != nil {
		return err
	}
	n, err = text.Read(buf)
	if err != nil {
		return err
	}
	n, err = conn.Read(buf)
	if err != nil {
		return err
	}
	_ = buf[:n]
	return nil
}

func tailAfterLoop(r io.Reader) []byte {
	buf := make([]byte, 8)
	var n int
	for {
		var err error
		n, err = r.Read(buf)
		if err != nil {
			break
		}
	}
	return buf[:n]
}

func tailAfterSwitch(r io.Reader, mode int) []byte {
	buf := make([]byte, 8)
	var n int
	switch mode {
	case 1:
		var err error
		n, err = r.Read(buf)
		if err != nil {
			break
		}
	}
	return buf[:n]
}

func replaced(r io.Reader, check func() error) error {
	buf := make([]byte, 8)
	n, err := r.Read(buf)
	err = check()
	if err != nil {
		return err
	}
	_ = buf[:n]
	return nil
}

func realFailure(r io.Reader) (string, error) {
	var prefix [64]byte
	count, err := r.Read(prefix[:])
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return string(prefix[:count]), nil
}

func realFailureCompared(r io.Reader) (string, error) {
	var prefix [64]byte
	count, err := r.Read(prefix[:])
	if err != io.EOF && err != nil {
		return "", err
	}
	return string(prefix[:count]), nil
}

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

func selectRead(r io.Reader, ready chan struct{}) error {
	buf := make([]byte, 8)
	select {
	case <-ready:
		n, err := r.Read(buf)
		_ = buf[:n]
		return err
	}
}

func lookedUp(values map[string]int) int {
	value, ok := values["x"]
	if !ok {
		return 0
	}
	return value
}

func trailing(r io.Reader) {
	buf := make([]byte, 8)
	n, err := r.Read(buf)
	_, _ = n, err
}

func lastRead(r io.Reader) (n int, err error) {
	buf := make([]byte, 8)
	_ = buf
	n, err = r.Read(buf)
	return
}

func emptyBranch(r io.Reader) []byte {
	buf := make([]byte, 8)
	n, err := r.Read(buf)
	if err != nil {
	}
	return buf[:n]
}

func waits(r io.Reader, done chan struct{}) []byte {
	buf := make([]byte, 8)
	n, err := r.Read(buf)
	if err != nil {
		<-done
	}
	return buf[:n]
}

func recorded(r io.Reader, failures *int) []byte {
	buf := make([]byte, 8)
	n, err := r.Read(buf)
	if err != nil {
		*failures++
	}
	return buf[:n]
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
	"fmt"
	"net"
	"os"
	"time"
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

func pointed(conn *net.Conn) {
	for range 3 {
		_, _ = bufio.NewReader(*conn).ReadByte()
	}
}

func echo(conn net.Conn, reply func(string) []byte) {
	for {
		line, _ := bufio.NewReader(conn).ReadString('\n')
		_ = conn.SetReadDeadline(time.Time{})
		_, _ = conn.Write(reply(line))
		_, _ = fmt.Fprintf(conn, "%s", line)
	}
}

func lazyInside(conn net.Conn) {
	for range 3 {
		var fresh *bufio.Reader
		if fresh == nil {
			fresh = bufio.NewReader(conn)
		}
		_, _ = fresh.ReadByte()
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
			"bufio.NewReader(*conn)",
			"bufio.NewReader(conn)",
			"bufio.NewReader(conn)",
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

type client struct{ conn net.Conn }

func (c *client) dial() { c.conn, _ = net.Dial("tcp", "localhost:1") }

func reconnecting(c *client) {
	for range 3 {
		c.dial()
		_, _ = bufio.NewReader(c.conn).ReadByte()
	}
}

func rewound(file *os.File) {
	for range 3 {
		_, _ = file.Seek(0, io.SeekStart)
		_, _ = bufio.NewReader(file).ReadByte()
	}
}

func reset(text *strings.Reader, lines []string) {
	for _, line := range lines {
		text.Reset(line)
		_ = bufio.NewScanner(text)
	}
}

func passedOn(conn *net.Conn, refresh func(*net.Conn)) {
	for range 3 {
		refresh(conn)
		_ = bufio.NewReader(*conn)
	}
}

func buffered(reader *bufio.Reader) {
	for range 3 {
		_, _ = bufio.NewReader(reader).ReadByte()
		_, _ = bufio.NewReaderSize(reader, 16).ReadByte()
	}
}

func lazy(conn net.Conn) {
	var reader *bufio.Reader
	attempts := 0
	defer func() { _ = attempts }()
	for range 3 {
		if reader == nil {
			reader = bufio.NewReader(conn)
			attempts++
		}
		_, _ = reader.ReadByte()
	}
}

func readWriter(input *bufio.Reader, w *bufio.Writer) {
	for range 3 {
		_ = bufio.NewReadWriter(input, w)
	}
}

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
		}{{"partial-read", 4}, {"read-error-before-data", 6}, {"bufio-reader-in-loop", 7}} {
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
