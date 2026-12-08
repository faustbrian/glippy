package parity

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// UpstreamVersion is the NilAway module version the fixtures were copied from.
const UpstreamVersion = "go.uber.org/nilaway v0.0.0-20260918162853-acb8859b9031"

// UpstreamExpectations is the number of want patterns each ported category
// has upstream. A category whose fixtures have all landed has exactly this
// many expectations.
var UpstreamExpectations = map[string]int{
	"abnormalflow": 2,
	"anonymousfunction": 43,
	"arrays": 12,
	"channels": 40,
	"consts": 1,
	"contracts": 124,
	"deepnil": 52,
	"errorreturn": 118,
	"functioncontracts": 20,
	"generics": 0,
	"globalvars": 12,
	"goquirks": 6,
	"helloworld": 0,
	"inference": 3,
	"loopflow": 4,
	"looprange": 14,
	"maps": 82,
	"methodimplementation": 53,
	"multifilepackage": 2,
	"multipleassignment": 25,
	"namedreturn": 27,
	"nilabletypes": 16,
	"nilcheck": 50,
	"receivers": 45,
	"simpleflow": 7,
	"slices": 169,
	"structinit": 38,
	"structinitv2": 115,
	"templ": 1,
	"transitivefacts": 2,
	"trustedfunc": 123,
	"zap": 0,
}

// Excluded lists the upstream fixture directories that are not ported, by
// path below the fixture root, with the reason. Most test NilAway's own
// configuration, annotation syntax or output format rather than which nil
// flows it finds; the rest are packages NilAway's own tests never run, so
// nothing checks their expectations.
var Excluded = map[string]string{
	"go.uber.org/annotationparse": "tests NilAway's nilable and nonnil annotation comment syntax, which glippy does not adopt",
	"go.uber.org/nolint": "tests NilAway's own nolint directive; glippy has its own suppression syntax",
	"go.uber.org/ignoregenerated": "tests NilAway's flag that skips files whose doc comments hold configured markers such as @generated",
	"excludetestfiles": "tests NilAway's flag for skipping test files",
	"excludetestfilesbaseline": "baseline for NilAway's flag for skipping test files",
	"grouping": "tests NilAway's flag that groups diagnostics sharing a nil source into one message",
	"ignoredpkg1": "tests NilAway's flag for excluding packages",
	"ignoredpkg2": "tests NilAway's flag for excluding packages",
	"prettyprint": "tests NilAway's colored message format",
	"printfullfilepath": "tests NilAway's flag for printing full file paths",
	"structinitv2/global": "NilAway's tests never run this package, so its expectations are unchecked",
	"structinitv2/returnprojection": "NilAway's tests never run this package, so its expectations are unchecked",
}

// SupportDirectories hold packages the fixtures import. They carry no
// expectations of their own.
var SupportDirectories = []string{"stubs"}

// Manifest maps each fixture file's path below the fixture root to the
// SHA-256 of its upstream content.
type Manifest map[string]string

// ReadManifest parses the manifest file, which lists one fixture per line as
// "<sha256>  <path>", the format shasum -a 256 prints. Blank lines and lines
// starting with # are skipped.
func ReadManifest(reader io.Reader) (Manifest, error) {
	manifest := Manifest{}
	lines := bufio.NewScanner(reader)
	for number := 1; lines.Scan(); number++ {
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		digest, path, ok := strings.Cut(line, "  ")
		if !ok || len(digest) != sha256.Size * 2 || path == "" {
			return nil, fmt.Errorf(
				"manifest line %d: want \"<sha256>  <path>\"",
				number,
			)
		}
		if _, duplicate := manifest[path]; duplicate {
			return nil, fmt.Errorf("manifest line %d: %s is listed twice", number, path)
		}
		manifest[path] = digest
	}
	return manifest, lines.Err()
}

// Verify checks that the files below root are exactly the manifest's files
// with the manifest's content, so every fixture is attributed to its upstream
// file and none was edited after it was copied.
func (manifest Manifest) Verify(root string) []string {
	var problems []string
	seen := map[string]bool{}
	err := filepath.WalkDir(
		root,
		func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			relative = filepath.ToSlash(relative)
			seen[relative] = true
			want, listed := manifest[relative]
			if !listed {
				problems = append(
					problems,
					fmt.Sprintf("%s is not in the manifest", relative),
				)
				return nil
			}
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			digest := sha256.Sum256(content)
			if got := hex.EncodeToString(digest[:]); got != want {
				problems = append(
					problems,
					fmt.Sprintf("%s differs from its upstream copy", relative),
				)
			}
			return nil
		},
	)
	if err != nil {
		problems = append(problems, err.Error())
	}
	for _, path := range slices.Sorted(maps.Keys(manifest)) {
		if !seen[path] {
			problems = append(
				problems,
				fmt.Sprintf("manifest lists %s, which is missing", path),
			)
		}
	}
	return problems
}

// CheckCategories compares the parsed expectations with the upstream counts.
// It returns a problem for a category that is unknown or has more
// expectations than upstream, and the categories that are not yet complete.
func CheckCategories(
	root string,
	expectations []Expectation,
	fixtureDirectories []string,
) (incomplete []string, problems []string) {
	counts := map[string]int{}
	for _, expectation := range expectations {
		counts[Category(expectation.File)]++
	}
	present := map[string]bool{}
	for _, directory := range fixtureDirectories {
		if slices.Contains(SupportDirectories, directory) {
			continue
		}
		category := Category(directory + "/")
		if _, known := UpstreamExpectations[category]; !known {
			problems = append(
				problems,
				fmt.Sprintf("%s has no upstream expectation count", directory),
			)
			continue
		}
		present[category] = true
	}
	for _, category := range slices.Sorted(maps.Keys(UpstreamExpectations)) {
		want := UpstreamExpectations[category]
		switch got := counts[category]; {
		case got > want:
			problems = append(
				problems,
				fmt.Sprintf(
					"%s has %d expectations, more than the %d upstream has",
					category,
					got,
					want,
				),
			)
		case !present[category] || got < want:
			incomplete = append(incomplete, category)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(Excluded)) {
		if _, err := os.Stat(filepath.Join(root, path)); err == nil {
			problems = append(problems, fmt.Sprintf("%s is excluded but present", path))
		}
	}
	return incomplete, problems
}
