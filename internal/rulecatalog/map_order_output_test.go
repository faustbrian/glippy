package rulecatalog_test

import (
	"go/ast"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const mapOrderOutputInput = `package sample

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/csv"
	"encoding/gob"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"hash"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
)

type cache struct{ key strings.Builder }

type summer struct{}

func (*summer) Write(p []byte) (int, error) { return len(p), nil }
func (*summer) Sum(b []byte) []byte { return b }
func (*summer) Reset() {}
func (*summer) BlockSize() int { return 1 }

func helper(string) {}

func builder() *strings.Builder { return &strings.Builder{} }

type Labels map[string]string

func sinks(m map[string]string, labels Labels, w io.Writer, h hash.Hash, c *cache, keys []strings.Builder) {
	var b strings.Builder
	for k, v := range m {
		fmt.Fprintf(&b, "%s=%s;", k, v)
	}
	var buffer bytes.Buffer
	for k := range labels {
		buffer.WriteString(k)
	}
	digest := sha256.New()
	for k := range m {
		digest.Write([]byte(k))
	}
	for k := range m {
		h.Write([]byte(k))
	}
	for k := range m {
		io.WriteString(w, k)
		c.key.WriteByte(k[0])
	}
	for _, v := range m {
		keys[0].WriteRune(rune(v[0]))
	}
	encoder := json.NewEncoder(w)
	for _, v := range m {
		_ = encoder.Encode(v)
	}
	gobs := gob.NewEncoder(w)
	for _, v := range m {
		_ = gobs.Encode(v)
	}
	xmls := xml.NewEncoder(w)
	for _, v := range m {
		_ = xmls.EncodeElement(v, xml.StartElement{})
	}
	records := csv.NewWriter(w)
	for k, v := range m {
		_ = records.Write([]string{k, v})
	}
	for k := range m {
		fmt.Fprintln(h, k)
	}
	var s summer
	for k := range m {
		s.Write([]byte(k))
	}
	pointer := &buffer
	for k := range m {
		(*pointer).WriteString(k)
	}
	for k := range m {
		io.WriteString(&b, k)
	}
	for k := range maps.Keys(m) {
		_ = binary.Write(&buffer, binary.BigEndian, int64(len(k)))
	}
	for k, v := range maps.All(m) {
		b.WriteString(k + v)
	}
}

func nearMisses(m map[string]string, w io.Writer, h hash.Hash, values []string) {
	for k := range m {
		var inner strings.Builder
		inner.WriteString(k)
		_ = inner.String()
		fmt.Fprintln(w, k)
		_, _ = w.Write([]byte(k))
	}
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(m)) {
		b.WriteString(k)
	}
	for _, v := range values {
		b.WriteString(v)
	}
	for k := range m {
		go func() { b.WriteString(k) }()
	}
	for k := range m {
		fmt.Println(k)
		_ = strings.ToUpper(k)
		h.Reset()
	}
	call := func() {}
	for range m {
		call()
	}
	var anon interface{ io.Writer } = w
	for k := range m {
		helper(k)
		fmt.Fprintln(anon, k)
		fmt.Fprintln(os.Stdout, k)
		builder().WriteString(k)
	}
	var each strings.Builder
	out := make(map[string]string)
	for k := range m {
		each.Reset()
		each.WriteString(k)
		out[k] = each.String()
	}
	var bytesOnly bytes.Buffer
	for k := range m {
		_ = bytesOnly.Len()
		_ = k
	}
	var truncated bytes.Buffer
	for k := range m {
		truncated.Truncate(0)
		truncated.WriteString(k)
	}
}
`

func TestMapOrderOutputReportsOrderedWritesFromMapRanges(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "map-order-output", mapOrderOutputInput)
	want := []struct {
		text, sink string
	}{
		{"m", "a strings.Builder"},
		{"labels", "a bytes.Buffer"},
		{"m", "a strings.Builder"},
		{"m", "a strings.Builder"},
		{"m", "an encoder"},
		{"m", "an encoder"},
		{"m", "an encoder"},
		{"m", "a CSV writer"},
		{"m", "a bytes.Buffer"},
		{"m", "a strings.Builder"},
		{"maps.Keys(m)", "a bytes.Buffer"},
		{"maps.All(m)", "a strings.Builder"},
	}
	assertMapOrderDiagnostics(t, result.Files[0].Diagnostics, "map-order-output", want)
}

const mapOrderHashInput = `package sample

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"hash/fnv"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
)

var Shared = sha256.New()

func fed(m map[string]string, h hash.Hash, key ed25519.PrivateKey, private *ecdsa.PrivateKey) {
	digest := sha256.New()
	for k := range m {
		digest.Write([]byte(k))
	}
	for k := range maps.Keys(m) {
		io.WriteString(h, k)
	}
	for v := range maps.Values(m) {
		_ = binary.Write(h, binary.BigEndian, int64(len(v)))
	}
	for k := range m {
		Shared.Write([]byte(k))
	}
	var payload bytes.Buffer
	for k, v := range m {
		payload.WriteString(k + "=" + v)
		func() {}()
	}
	_ = ed25519.Sign(key, payload.Bytes())
	var text strings.Builder
	for k := range maps.All(m) {
		text.WriteString(k)
	}
	_ = sha256.Sum256([]byte(text.String()))
	var raw []byte
	for k := range m {
		raw = append(raw, k...)
	}
	_, _ = ecdsa.SignASN1(nil, private, raw)
	var streamed bytes.Buffer
	for k := range m {
		streamed.WriteString(k)
	}
	h.Write(streamed.Bytes())
	sign := func() []byte {
		var inner bytes.Buffer
		for k := range m {
			inner.WriteString(k)
		}
		return ed25519.Sign(key, inner.Bytes())
	}
	_ = sign
}

func perEntry(
	m map[string]string,
	counts map[string]int64,
	n uint64,
	hashes map[string]hash.Hash,
	key ed25519.PrivateKey,
) map[string]uint64 {
	sums := make(map[string]uint64)
	h := fnv.New64a()
	for k, v := range m {
		h.Reset()
		h.Write([]byte(v))
		sums[k] = h.Sum64()
	}
	var acc uint64
	for k := range m {
		h.Write([]byte(k))
		acc ^= h.Sum64()
	}
	digests := make([][]byte, 0)
	for k := range m {
		h.Write([]byte(k))
		digests = append(digests, h.Sum(nil))
	}
	_ = digests
	for k, v := range m {
		h.Reset()
		h.Write([]byte(v))
		acc ^= h.Sum64() + uint64(len(k))
	}
	for k := range m {
		hashes[k].Write([]byte(k))
	}
	for k := range m {
		each := fnv.New64a()
		each.Write([]byte(k))
		_ = each.Sum64() % n
	}
	var early bytes.Buffer
	_ = ed25519.Sign(key, early.Bytes())
	for k := range m {
		early.WriteString(k)
	}
	var unsigned bytes.Buffer
	for k := range m {
		unsigned.WriteString(k)
	}
	_ = unsigned.String()
	var other bytes.Buffer
	for k := range m {
		other.WriteString(k)
	}
	_ = sha256.Sum256([]byte(os.Args[0]))
	_ = len(other.Bytes())
	var counted []byte
	for k := range m {
		counted = append(make([]byte, 0), k...)
		raw := []byte(k)
		raw = append(raw, k...)
	}
	_ = counted
	for range m {
	}
	_ = acc
	sigs := make(map[string][]byte)
	var each bytes.Buffer
	for k := range m {
		each.Reset()
		each.WriteString(k)
		sigs[k] = ed25519.Sign(key, each.Bytes())
	}
	var line []byte
	for k := range m {
		line = line[:0]
		line = append(line, k...)
		_ = sha256.Sum256(line)
	}
	var rebuilt bytes.Buffer
	for k := range m {
		rebuilt.WriteString(k)
	}
	rebuilt.Reset()
	for _, k := range slices.Sorted(maps.Keys(m)) {
		rebuilt.WriteString(k)
	}
	_ = ed25519.Sign(key, rebuilt.Bytes())
	var replaced []byte
	for k := range m {
		replaced = append(replaced, k...)
	}
	replaced = []byte("fixed")
	_ = sha256.Sum256(replaced)
	var multi []byte
	for k := range m {
		multi = append(multi, k...)
		multi, _ = trim(multi)
	}
	_ = sha256.Sum256(multi)
	var canonical []byte
	for k, v := range counts {
		canonical = strconv.AppendQuote(canonical, k)
		canonical = strconv.AppendInt(canonical, v, 10)
	}
	_ = sha256.Sum256(canonical)
	var trailed []byte
	for k := range m {
		trailed = append(trailed, k...)
	}
	trailed = append(trailed, '\n')
	_ = ed25519.Sign(key, trailed)
	var sorted bytes.Buffer
	for _, name := range slices.Sorted(maps.Keys(m)) {
		sorted.WriteString(name + "=" + m[name])
	}
	_ = ed25519.Sign(key, sorted.Bytes())
	return sums
}

func trim(b []byte) ([]byte, bool) { return b, true }

type signer struct {
	log bytes.Buffer
	payload []byte
	key ed25519.PrivateKey
}

func (s *signer) sign(m map[string]string) []byte {
	for k := range m {
		s.log.WriteString(k)
	}
	return ed25519.Sign(s.key, s.payload)
}

func (s *signer) seal(m map[string]string) []byte {
	for k := range m {
		s.log.WriteString(k)
	}
	return ed25519.Sign(s.key, s.log.Bytes())
}

func lastEntry(m map[string]string, values []string, key ed25519.PrivateKey) {
	var buf bytes.Buffer
	for k, v := range m {
		buf.Reset()
		buf.WriteString(k)
		buf.WriteString(v)
	}
	_ = sha256.Sum256(buf.Bytes())
	var line []byte
	for k := range m {
		line = line[:0]
		line = append(line, k...)
	}
	_ = ed25519.Sign(key, line)
	var nested bytes.Buffer
	for k := range maps.Keys(m) {
		nested.Reset()
		for _, r := range k {
			if r == 'x' {
				break
			}
		}
		switch k {
		case "a":
			break
		}
		switch any(k).(type) {
		case string:
			break
		}
		select {
		default:
			break
		}
		upper := strings.ToUpper(k)
		func() {
			for {
				break
			}
		}()
		nested.WriteString(upper)
	}
	_ = sha256.Sum256(nested.Bytes())
	var inside bytes.Buffer
	for k := range m {
		inside.Reset()
		inside.WriteString(k)
		_ = sha256.Sum256(inside.Bytes())
	}
	var cleared bytes.Buffer
	for k := range m {
		cleared.WriteString(k)
		cleared.Reset()
	}
	_ = sha256.Sum256(cleared.Bytes())
	var listed bytes.Buffer
	for _, v := range values {
		listed.Reset()
		listed.WriteString(v)
	}
	_ = sha256.Sum256(listed.Bytes())
	var found bytes.Buffer
	for k, v := range m {
		found.Reset()
		found.WriteString(v)
		if k == "id" {
			break
		}
	}
	_ = sha256.Sum256(found.Bytes())
	var labeled bytes.Buffer
outer:
	for k := range m {
		labeled.Reset()
		labeled.WriteString(k)
		for range k {
			break outer
		}
	}
	_ = sha256.Sum256(labeled.Bytes())
	var jumped bytes.Buffer
	for k := range m {
		jumped.Reset()
		jumped.WriteString(k)
		if k == "id" {
			goto done
		}
	}
done:
	_ = sha256.Sum256(jumped.Bytes())
	var restarted bytes.Buffer
	for k := range m {
		restarted.Reset()
		restarted.WriteString(k)
	}
	restarted.Reset()
	_ = sha256.Sum256(restarted.Bytes())
	var replaced []byte
	for k := range m {
		replaced = replaced[:0]
		replaced = append(replaced, k...)
	}
	replaced = []byte("fixed")
	_ = sha256.Sum256(replaced)
	var constant bytes.Buffer
	for range m {
		constant.Reset()
		constant.WriteString("same")
	}
	_ = sha256.Sum256(constant.Bytes())
	var outside bytes.Buffer
	name := "fixed"
	var k string
	for k = range m {
		outside.Reset()
		outside.WriteString(name)
	}
	_ = sha256.Sum256(outside.Bytes())
	var assigned bytes.Buffer
	for k = range m {
		assigned.Reset()
		assigned.WriteString(k)
	}
	_ = sha256.Sum256(assigned.Bytes())
	var text strings.Builder
	for k := range m {
		var label = k + ":"
		text.Reset()
		text.WriteString(label)
	}
	_ = ed25519.Sign(key, []byte(text.String()))
	var dropped []byte
	for k := range m {
		dropped = nil
		dropped = append(dropped, k...)
	}
	_ = sha256.Sum256(dropped)
	var fresh []byte
	for k := range m {
		fresh = make([]byte, 0, len(k))
		fresh = append(fresh, k...)
	}
	_ = sha256.Sum256(fresh)
	var skipped bytes.Buffer
	for k := range m {
		for range k {
			continue
		}
		skipped.Reset()
		if k == "" {
			continue
		}
		skipped.WriteString(k)
	}
	_ = sha256.Sum256(skipped.Bytes())
	var runes bytes.Buffer
	for k := range m {
		runes.Reset()
		for _, r := range k {
			runes.WriteRune(r)
		}
	}
	_ = sha256.Sum256(runes.Bytes())
	var best bytes.Buffer
	latest := ""
	for version, data := range m {
		if version > latest {
			latest = version
			best.Reset()
			best.WriteString(data)
		}
	}
	_ = sha256.Sum256(best.Bytes())
	var guarded bytes.Buffer
	top := ""
	for version, data := range m {
		if version <= top {
			continue
		}
		top = version
		guarded.Reset()
		guarded.WriteString(data)
	}
	_ = sha256.Sum256(guarded.Bytes())
	var switched bytes.Buffer
	for k := range m {
		switch k {
		case "skip":
			continue
		}
		switched.Reset()
		switched.WriteString(k)
	}
	_ = sha256.Sum256(switched.Bytes())
	var crossed bytes.Buffer
groups:
	for range values {
		for k := range m {
			crossed.Reset()
			crossed.WriteString(k)
			if k == "id" {
				continue groups
			}
		}
		_ = sha256.Sum256(crossed.Bytes())
	}
	var separated bytes.Buffer
	for k := range m {
		sep := ","
		_ = k
		separated.Reset()
		separated.WriteString(sep)
	}
	_ = sha256.Sum256(separated.Bytes())
}

func reached(m map[string]string, values []string, done chan struct{}, key ed25519.PrivateKey) []byte {
	var chosen []byte
	pick := ""
	for version, data := range m {
		if version > pick {
			pick = version
			chosen = append(chosen[:0], data...)
		}
	}
	_ = sha256.Sum256(chosen)
	var reused []byte
	for k := range m {
		reused = append(reused[:0], k...)
	}
	_ = sha256.Sum256(reused)
	var shifted []byte
	for k := range m {
		shifted = append(shifted[:0], shifted[1:]...)
		shifted = append(shifted, k...)
	}
	_ = sha256.Sum256(shifted)
	var scratch bytes.Buffer
	for k := range m {
		scratch.WriteString(k)
	}
	defer func() { _ = ed25519.Sign(key, scratch.Bytes()) }()
	go func() { _ = sha256.Sum256(scratch.Bytes()) }()
	scratch.Reset()
	for _, k := range slices.Sorted(maps.Keys(m)) {
		scratch.WriteString(k)
	}
	var branch bytes.Buffer
	if len(values) > 0 {
		for k := range m {
			branch.WriteString(k)
		}
	} else {
		_ = sha256.Sum256(branch.Bytes())
	}
	var cased bytes.Buffer
	switch len(values) {
	case 0:
		for k := range m {
			cased.WriteString(k)
		}
	case 1:
		_ = sha256.Sum256(cased.Bytes())
	}
	var selected bytes.Buffer
	select {
	case <-done:
		for k := range m {
			selected.WriteString(k)
		}
	default:
		_ = sha256.Sum256(selected.Bytes())
	}
	var returned bytes.Buffer
	if len(values) > 1 {
		for k := range m {
			returned.WriteString(k)
		}
		return nil
	}
	_ = sha256.Sum256(returned.Bytes())
	var escaped bytes.Buffer
	if len(values) > 2 {
		for k := range m {
			escaped.WriteString(k)
		}
	}
	return ed25519.Sign(key, escaped.Bytes())
}

func revisited(m map[string]string, values []string, key ed25519.PrivateKey) []byte {
	var cycled bytes.Buffer
	for _, v := range values {
		if v == "" {
			for k := range m {
				cycled.WriteString(k)
			}
		} else {
			cycled.Reset()
		}
	}
	_ = sha256.Sum256(cycled.Bytes())
	var waited bytes.Buffer
	for k := range m {
		waited.WriteString(k)
	}
	finished := make(chan struct{})
	go func() {
		waited.Reset()
		close(finished)
	}()
	<-finished
	_ = sha256.Sum256(waited.Bytes())
	var fell bytes.Buffer
	switch len(values) {
	case 3:
		for k := range m {
			fell.WriteString(k)
		}
		fallthrough
	case 4:
		_ = sha256.Sum256(fell.Bytes())
	}
	var broken bytes.Buffer
	for {
		for k := range m {
			broken.WriteString(k)
		}
		break
	}
	_ = sha256.Sum256(broken.Bytes())
	var left bytes.Buffer
rounds:
	for range values {
		switch len(values) {
		case 0:
			for k := range m {
				left.WriteString(k)
			}
			break rounds
		}
	}
	_ = sha256.Sum256(left.Bytes())
	var ended bytes.Buffer
	switch len(values) {
	case 5:
		for k := range m {
			ended.WriteString(k)
		}
		break
	}
	_ = sha256.Sum256(ended.Bytes())
	var again bytes.Buffer
	for range values {
		for k := range m {
			again.WriteString(k)
		}
		continue
	}
	_ = sha256.Sum256(again.Bytes())
	var resumed bytes.Buffer
passes:
	for range values {
		for range values {
			for k := range m {
				resumed.WriteString(k)
			}
			continue passes
		}
	}
	_ = sha256.Sum256(resumed.Bytes())
	var logged bytes.Buffer
	for k := range m {
		logged.WriteString(k)
	}
	defer io.WriteString(os.Stdout, string(ed25519.Sign(key, logged.Bytes())))
	var each bytes.Buffer
	for range values {
		for k := range m {
			each.Reset()
			each.WriteString(k)
		}
	}
	_ = sha256.Sum256(each.Bytes())
	var skipped bytes.Buffer
	for _, v := range values {
		if v == "" {
			for k := range m {
				skipped.WriteString(k)
			}
			continue
		}
		skipped.Reset()
	}
	_ = sha256.Sum256(skipped.Bytes())
	var relabeled bytes.Buffer
outer:
	for range values {
		for range values {
			for k := range m {
				relabeled.WriteString(k)
			}
			continue outer
		}
		relabeled.Reset()
	}
	_ = sha256.Sum256(relabeled.Bytes())
	var current, best []byte
	top := ""
	for k := range m {
		current = append(current[:0], k...)
		if k > top {
			top = k
			best = append(best[:0], current...)
		}
	}
	_ = sha256.Sum256(best)
	var gone bytes.Buffer
	for k := range m {
		gone.WriteString(k)
	}
	goto finish
	_ = sha256.Sum256(gone.Bytes())
finish:
	var acc, copied []byte
	for k := range m {
		acc = append(acc, k...)
		copied = append(copied[:0], acc...)
	}
	var queued, started bytes.Buffer
	for k := range m {
		queued.WriteString(k)
		started.WriteString(k)
	}
	sealer := sha256.New()
	defer sealer.Write(queued.Bytes())
	go sealer.Write(started.Bytes())
	return ed25519.Sign(key, copied)
}

func canonicalize(*bytes.Buffer) {}

func canonicalized(*bytes.Buffer) []byte { return nil }

func canonicalBytes(*[]byte) {}

func inspect(bytes.Buffer) {}

func peek([]byte) {}

type holder struct{ log bytes.Buffer }

func rebuild(*holder) {}

func writerOf(*bytes.Buffer) io.Writer { return io.Discard }

func rebuilt(m map[string]string, values []string, h *holder) {
	var addressed bytes.Buffer
	for k := range m {
		addressed.WriteString(k)
	}
	canonicalize(&addressed)
	_ = sha256.Sum256(addressed.Bytes())
	pointed := new(bytes.Buffer)
	for k := range m {
		pointed.WriteString(k)
	}
	canonicalize(pointed)
	_ = sha256.Sum256(pointed.Bytes())
	var aliased bytes.Buffer
	for k := range m {
		aliased.WriteString(k)
	}
	alias := &aliased
	canonicalize(alias)
	_ = sha256.Sum256(aliased.Bytes())
	var sliced []byte
	for k := range m {
		sliced = append(sliced, k...)
	}
	canonicalBytes(&sliced)
	_ = sha256.Sum256(sliced)
	for k := range m {
		h.log.WriteString(k)
	}
	rebuild(h)
	_ = sha256.Sum256(h.log.Bytes())
	var wrapped bytes.Buffer
	for k := range m {
		wrapped.WriteString(k)
	}
	_ = sha256.Sum256(canonicalized(&wrapped))
	var piped bytes.Buffer
	for k := range m {
		piped.WriteString(k)
	}
	io.WriteString(writerOf(&piped), "end")
	_ = sha256.Sum256(piped.Bytes())
	_ = func() {
		var inner bytes.Buffer
		round := 0
	again:
		if round > 0 {
			inner.Reset()
		} else {
			for k := range m {
				inner.WriteString(k)
			}
		}
		round++
		if round < 2 {
			goto again
		}
		_ = sha256.Sum256(inner.Bytes())
	}
	var truncated bytes.Buffer
	for k := range m {
		truncated.WriteString(k)
	}
	truncated.Truncate(0)
	_ = sha256.Sum256(truncated.Bytes())
	var cut bytes.Buffer
	top := ""
	for k := range m {
		if k > top {
			top = k
			cut.Truncate(0)
			cut.WriteString(k)
		}
	}
	_ = sha256.Sum256(cut.Bytes())
	var looped bytes.Buffer
	pass := 0
retry:
	if pass > 0 {
		looped.Reset()
		for _, k := range slices.Sorted(maps.Keys(m)) {
			looped.WriteString(k)
		}
	} else {
		for k := range m {
			looped.WriteString(k)
		}
	}
	pass++
	if pass < 2 {
		goto retry
	}
	_ = sha256.Sum256(looped.Bytes())
}

func kept(m map[string]string, values []string) {
	goto begin
begin:
	spin := func() {
		turns := 0
	spun:
		turns++
		if turns < 2 {
			goto spun
		}
	}
	spin()
	var valued bytes.Buffer
	for k := range m {
		valued.WriteString(k)
	}
	inspect(valued)
	_ = sha256.Sum256(valued.Bytes())
	var viewed bytes.Buffer
	for k := range m {
		viewed.WriteString(k)
	}
	peek(viewed.Bytes())
	_ = sha256.Sum256(viewed.Bytes())
	derefd := new(bytes.Buffer)
	for k := range m {
		derefd.WriteString(k)
	}
	inspect(*derefd)
	_ = sha256.Sum256(derefd.Bytes())
	var bytesOnly []byte
	for k := range m {
		bytesOnly = append(bytesOnly, k...)
	}
	peek(bytesOnly)
	_ = sha256.Sum256(bytesOnly)
	var trimmed bytes.Buffer
	for k := range m {
		trimmed.WriteString(k)
	}
	trimmed.Truncate(1)
	_ = sha256.Sum256(trimmed.Bytes())
	var sized bytes.Buffer
	for k := range m {
		sized.WriteString(k)
	}
	sized.Truncate(len(values))
	_ = sha256.Sum256(sized.Bytes())
	var trailer bytes.Buffer
	for k := range m {
		trailer.WriteString(k)
	}
	io.WriteString(&trailer, "end")
	_ = sha256.Sum256(trailer.Bytes())
	var later bytes.Buffer
	later.Reset()
	for k := range m {
		later.WriteString(k)
	}
	n := 0
tail:
	_ = sha256.Sum256(later.Bytes())
	n++
	if n < 2 {
		goto tail
	}
}

type logged struct{ log *bytes.Buffer }

func finalize(logged) {}

func keep(holder) {}

func handed(m map[string]string, s logged, hv holder) {
	for k := range m {
		s.log.WriteString(k)
	}
	finalize(s)
	_ = sha256.Sum256(s.log.Bytes())
	for k := range m {
		hv.log.WriteString(k)
	}
	keep(hv)
	_ = sha256.Sum256(hv.log.Bytes())
	var early bytes.Buffer
	w := &early
	for k := range m {
		early.WriteString(k)
	}
	canonicalize(w)
	_ = sha256.Sum256(early.Bytes())
	var headed bytes.Buffer
	io.WriteString(&headed, "begin")
	for k := range m {
		headed.WriteString(k)
	}
	_ = sha256.Sum256(headed.Bytes())
	var lastOne bytes.Buffer
	for k := range m {
		lastOne.Truncate(0)
		lastOne.WriteString(k)
	}
	_ = sha256.Sum256(lastOne.Bytes())
	pt := new(bytes.Buffer)
	for k := range m {
		pt.WriteString(k)
	}
	pt.Truncate(0)
	_ = sha256.Sum256(pt.Bytes())
	pw := new(bytes.Buffer)
	for k := range m {
		pw.WriteString(k)
	}
	_ = sha256.Sum256(canonicalized(pw))
}

func enclosed(m map[string]string) {
	var outer bytes.Buffer
	w := &outer
	_ = func() {
		for k := range m {
			outer.WriteString(k)
		}
		canonicalize(w)
		_ = sha256.Sum256(outer.Bytes())
	}
}

func cycled(m map[string]string) {
	var cyc bytes.Buffer
	for k := range m {
		cyc.WriteString(k)
	}
	done := false
again:
	if done {
		_ = sha256.Sum256(cyc.Bytes())
	}
	if !done {
		cyc.Reset()
		for _, k := range slices.Sorted(maps.Keys(m)) {
			cyc.WriteString(k)
		}
		done = true
		goto again
	}
}

func spun(m map[string]string) {
	var after bytes.Buffer
	for k := range m {
		after.WriteString(k)
	}
	_ = sha256.Sum256(after.Bytes())
	n := 0
spin:
	after.Reset()
	n++
	if n < 2 {
		goto spin
	}
}

func branched(m map[string]string) {
	var branched bytes.Buffer
	if len(m) > 0 {
		for k := range m {
			branched.WriteString(k)
		}
	} else {
	rewind:
		branched.Reset()
		if len(m) < 0 {
			goto rewind
		}
	}
	_ = sha256.Sum256(branched.Bytes())
}
`

func TestMapOrderHashReportsEntriesThatReachDigestsInMapOrder(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "map-order-hash", mapOrderHashInput)
	fed := "this map range writes entries to a hash in iteration order, so the digest differs between runs"
	built := func(name, digest string) string {
		return "this map range builds " +
			name +
			" in iteration order, and " +
			digest +
			" then digests it, so the result differs between runs"
	}
	last := func(name, digest string) string {
		return "this map range resets " +
			name +
			" for each entry, so after the loop it holds only the last entry in iteration order, and " +
			digest +
			" then digests it, so the result differs between runs"
	}
	want := []struct {
		text, message string
	}{
		{"m", fed},
		{"maps.Keys(m)", fed},
		{"maps.Values(m)", fed},
		{"m", fed},
		{"m", built("payload", "ed25519.Sign")},
		{"maps.All(m)", built("text", "sha256.Sum256")},
		{"m", built("raw", "ecdsa.SignASN1")},
		{"m", built("streamed", "a hash's Write")},
		{"m", built("inner", "ed25519.Sign")},
		{"m", fed},
		{"m", fed},
		{"m", built("multi", "sha256.Sum256")},
		{"counts", built("canonical", "sha256.Sum256")},
		{"m", built("trailed", "ed25519.Sign")},
		{"m", built("s.log", "ed25519.Sign")},
		{"m", last("buf", "sha256.Sum256")},
		{"m", last("line", "ed25519.Sign")},
		{"maps.Keys(m)", last("nested", "sha256.Sum256")},
		{"m", last("assigned", "sha256.Sum256")},
		{"m", last("text", "ed25519.Sign")},
		{"m", last("dropped", "sha256.Sum256")},
		{"m", last("fresh", "sha256.Sum256")},
		{"m", last("skipped", "sha256.Sum256")},
		{"m", last("runes", "sha256.Sum256")},
		{"m", last("reused", "sha256.Sum256")},
		{"m", built("shifted", "sha256.Sum256")},
		{"m", built("escaped", "ed25519.Sign")},
		{"m", built("broken", "sha256.Sum256")},
		{"m", built("left", "sha256.Sum256")},
		{"m", built("ended", "sha256.Sum256")},
		{"m", built("again", "sha256.Sum256")},
		{"m", built("resumed", "sha256.Sum256")},
		{"m", built("logged", "ed25519.Sign")},
		{"m", last("each", "sha256.Sum256")},
		{"m", built("copied", "ed25519.Sign")},
		{"m", built("valued", "sha256.Sum256")},
		{"m", built("viewed", "sha256.Sum256")},
		{"m", built("derefd", "sha256.Sum256")},
		{"m", built("bytesOnly", "sha256.Sum256")},
		{"m", built("trimmed", "sha256.Sum256")},
		{"m", built("sized", "sha256.Sum256")},
		{"m", built("trailer", "sha256.Sum256")},
		{"m", built("later", "sha256.Sum256")},
		{"m", built("hv.log", "sha256.Sum256")},
		{"m", built("headed", "sha256.Sum256")},
		{"m", last("lastOne", "sha256.Sum256")},
		{"m", built("after", "sha256.Sum256")},
		{"m", built("branched", "sha256.Sum256")},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		for _, d := range diagnostics {
			t.Log(strings.Count(mapOrderHashInput[:d.Range.Start], "\n") + 1, d.Message)
		}
		t.Fatalf("map-order-hash diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		reported := mapOrderHashInput[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.RuleID != "map-order-hash" ||
			diagnostic.MessageKey != "map-order-hash" ||
			reported != want[index].text ||
			diagnostic.Message != want[index].message {
			t.Fatalf("diagnostic[%d] = %#v covering %q", index, diagnostic, reported)
		}
	}
	output := runOnePedanticRule(t, "map-order-hash", mapOrderOutputInput)
	if got := len(output.Files[0].Diagnostics); got != 4 {
		t.Fatalf("map-order-hash diagnostics on the output fixture = %d, want 4", got)
	}
}

func assertMapOrderDiagnostics(
	t *testing.T,
	diagnostics []rules.Diagnostic,
	ruleID string,
	want []struct {
		text, sink string
	},
) {
	t.Helper()
	if len(diagnostics) != len(want) {
		t.Fatalf("%s diagnostics = %#v", ruleID, diagnostics)
	}
	for index, diagnostic := range diagnostics {
		reported := mapOrderOutputInput[diagnostic.Range.Start:diagnostic.Range.End]
		message := "this map range writes entries to " +
			want[index].sink +
			" in iteration order, which differs between runs"
		if diagnostic.RuleID != ruleID ||
			diagnostic.MessageKey != ruleID ||
			reported != want[index].text ||
			diagnostic.Message != message {
			t.Fatalf("diagnostic[%d] = %#v covering %q", index, diagnostic, reported)
		}
	}
}

func TestMapOrderOutputRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.Rule{rules.NewMapOrderOutputRule(), rules.NewMapOrderHashRule()} {
		if _, err := rule.(rules.TypesRule).RunTypes(nil, &ast.RangeStmt{}); err == nil {
			t.Fatalf("%s accepted a missing context", rule.Metadata().ID)
		}
	}
}
