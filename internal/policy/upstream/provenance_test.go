package upstream_test

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/sumdb/dirhash"

	glippyformat "github.com/faustbrian/glippy/internal/format"
	"github.com/faustbrian/glippy/internal/source"
)

const (
	upstreamModule = "github.com/faustbrian/go-analysis"
	upstreamVersion = "v1.4.0"
	// upstreamSum is the go.sum hash of the module the manifest was built from.
	upstreamSum = "h1:2WxC506b/B9+WhDWE6gF6XpICfAjlRowZ+xuSnPAqxw="
	upstreamImport = upstreamModule + "/"
	localImport = "github.com/faustbrian/glippy/internal/policy/upstream/"
	manifestName = "PROVENANCE"
)

// ownFiles are Glippy files in this tree that have no upstream counterpart
// and no manifest entry. A fixture that exercises a recorded divergence is
// also Glippy's own, but the manifest records its digest like any other.
var ownFiles = []string{"doc.go", "provenance_test.go", manifestName}

type provenanceEntry struct {
	path string
	kind string
	digest string
}

// tokenDigest hashes a Go file's token stream: every token kind and literal,
// comments included, without whitespace. Statement separators are hashed
// alike whether written as ";" or produced by a line break, and a separator
// or comma directly before ")" or "}" is dropped, so only the formatter's
// layout choices (line breaks and trailing commas in broken lists) are
// ignored; every token that can change the program is hashed.
func tokenDigest(contents []byte) (string, error) {
	fileSet := token.NewFileSet()
	file := fileSet.AddFile("input.go", -1, len(contents))
	var scan scanner.Scanner
	var scanErr error
	scan.Init(
		file,
		contents,
		func(position token.Position, message string) {
			scanErr = fmt.Errorf("%s: %s", position, message)
		},
		scanner.ScanComments,
	)
	hash := sha256.New()
	pending := token.ILLEGAL
	for {
		_, kind, literal := scan.Scan()
		if kind == token.EOF {
			break
		}
		closesList := kind == token.RPAREN || kind == token.RBRACE
		if pending != token.ILLEGAL && !closesList {
			fmt.Fprintf(hash, "%d\x00\x00", pending)
		}
		pending = token.ILLEGAL
		if kind == token.COMMA || kind == token.SEMICOLON {
			pending = kind
			continue
		}
		fmt.Fprintf(hash, "%d\x00%s\x00", kind, literal)
	}
	if scanErr != nil {
		return "", scanErr
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func byteDigest(contents []byte) string {
	digest := sha256.Sum256(contents)
	return hex.EncodeToString(digest[:])
}

// isPortedGo reports whether a path is a Go source Glippy formats. Fixtures
// under testdata stay byte-for-byte upstream copies.
func isPortedGo(path string) bool {
	return strings.HasSuffix(path, ".go") &&
		!slices.Contains(strings.Split(path, "/"), "testdata")
}

func readManifest(t *testing.T) []provenanceEntry {
	t.Helper()
	contents, err := os.ReadFile(manifestName)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(contents), "\n"), "\n")
	header := []string{
		"module\t" + upstreamModule,
		"version\t" + upstreamVersion,
		"sum\t" + upstreamSum,
	}
	if len(lines) < len(header) || !slices.Equal(lines[:len(header)], header) {
		t.Fatalf(
			"%s header = %q, want %q",
			manifestName,
			lines[:min(len(lines), 3)],
			header,
		)
	}
	var entries []provenanceEntry
	for _, line := range lines[len(header):] {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 || (fields[1] != "tokens" && fields[1] != "bytes") {
			t.Fatalf("malformed %s line %q", manifestName, line)
		}
		entries = append(
			entries,
			provenanceEntry{path: fields[0], kind: fields[1], digest: fields[2]},
		)
	}
	return entries
}

// TestUpstreamProvenance proves every ported file still matches the upstream
// file recorded in PROVENANCE and that no unrecorded file was added.
func TestUpstreamProvenance(t *testing.T) {
	t.Parallel()

	entries := readManifest(t)
	recorded := make(map[string]bool, len(entries))
	for _, entry := range entries {
		recorded[entry.path] = true
		contents, err := os.ReadFile(filepath.FromSlash(entry.path))
		if err != nil {
			t.Fatal(err)
		}
		got := byteDigest(contents)
		if entry.kind == "tokens" {
			upstreamContents := bytes.ReplaceAll(
				contents,
				[]byte(localImport),
				[]byte(upstreamImport),
			)
			got, err = tokenDigest(upstreamContents)
			if err != nil {
				t.Fatalf("%s: %v", entry.path, err)
			}
		}
		if got != entry.digest {
			t.Errorf(
				"%s no longer matches its digest recorded from %s %s or a reviewed divergence",
				entry.path,
				upstreamModule,
				upstreamVersion,
			)
		}
	}
	err := filepath.WalkDir(
		".",
		func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			slashed := filepath.ToSlash(path)
			if !recorded[slashed] && !slices.Contains(ownFiles, slashed) {
				t.Errorf("%s is not recorded in %s", slashed, manifestName)
			}
			return nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
}

// TestPortFromUpstream copies the packages named in GLIPPY_POLICY_PORT from
// the go-analysis module directory in GLIPPY_POLICY_UPSTREAM, rewrites their
// import paths, formats their Go sources with Glippy, and records them in
// PROVENANCE. It is a maintainer command and skips otherwise.
func TestPortFromUpstream(t *testing.T) {
	upstream := os.Getenv("GLIPPY_POLICY_UPSTREAM")
	packages := os.Getenv("GLIPPY_POLICY_PORT")
	if upstream == "" || packages == "" {
		t.Skip("set GLIPPY_POLICY_UPSTREAM and GLIPPY_POLICY_PORT to port packages")
	}
	moduleHash, err := dirhash.HashDir(
		upstream,
		upstreamModule + "@" + upstreamVersion,
		dirhash.Hash1,
	)
	if err != nil {
		t.Fatal(err)
	}
	if moduleHash != upstreamSum {
		t.Fatalf("%s hashes to %s, not the recorded %s", upstream, moduleHash, upstreamSum)
	}
	entries := make(map[string]provenanceEntry)
	if _, err := os.Stat(manifestName); err == nil {
		for _, entry := range readManifest(t) {
			entries[entry.path] = entry
		}
	}
	for _, directory := range strings.Split(packages, ",") {
		root := filepath.Join(upstream, filepath.FromSlash(directory))
		err := filepath.WalkDir(
			root,
			func(path string, entry fs.DirEntry, err error) error {
				if err != nil || entry.IsDir() {
					return err
				}
				relative, err := filepath.Rel(upstream, path)
				if err != nil {
					return err
				}
				slashed := filepath.ToSlash(relative)
				contents, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				recorded := provenanceEntry{
					path: slashed,
					kind: "bytes",
					digest: byteDigest(contents),
				}
				local := contents
				if isPortedGo(slashed) {
					recorded.kind = "tokens"
					recorded.digest, err = tokenDigest(contents)
					if err != nil {
						return err
					}
					local = bytes.ReplaceAll(
						contents,
						[]byte(upstreamImport),
						[]byte(localImport),
					)
					local, err = formatGo(slashed, local)
					if err != nil {
						return err
					}
				}
				entries[slashed] = recorded
				if err := os.MkdirAll(filepath.Dir(relative), 0o755); err != nil {
					return err
				}
				return os.WriteFile(relative, local, 0o644)
			},
		)
		if err != nil {
			t.Fatal(err)
		}
	}
	paths := make([]string, 0, len(entries))
	for path := range entries {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	var manifest bytes.Buffer
	writer := bufio.NewWriter(&manifest)
	fmt.Fprintf(
		writer,
		"module\t%s\nversion\t%s\nsum\t%s\n",
		upstreamModule,
		upstreamVersion,
		upstreamSum,
	)
	for _, path := range paths {
		entry := entries[path]
		fmt.Fprintf(writer, "%s\t%s\t%s\n", entry.path, entry.kind, entry.digest)
	}
	if err := writer.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestName, manifest.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func formatGo(path string, contents []byte) ([]byte, error) {
	file, err := source.Load(path, contents)
	if err != nil {
		return nil, err
	}
	return glippyformat.File(
		file,
		glippyformat.Options{Width: 100, TabWidth: 8, FitBudget: 1_000},
	)
}
