// Package parity scores glippy's nil-safety findings against NilAway's test
// fixtures, which are the specification for the nilability engine. The
// fixtures live unmodified in testdata/fixtures/src; see testdata/manifest.sha256 for
// their origin and license.
package parity

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/nilability"
)

const fixtureRoot = "testdata/fixtures/src"

// TestScoreboard scores glippy's nil-safety findings against NilAway's
// fixtures and prints matched, missed and extra counts per category. It fails
// when a fixture or a data file is inconsistent, or when a category in the
// parity record has dropped below parity. Categories still being built never
// fail it.
func TestScoreboard(t *testing.T) {
	manifest := readManifest(t)
	for _, problem := range manifest.Verify(fixtureRoot) {
		t.Error(problem)
	}
	expectations, err := ReadExpectations(fixtureRoot)
	if err != nil {
		t.Fatal(err)
	}
	incomplete, problems := CheckCategories(fixtureRoot, expectations, fixtureDirectories(t))
	for _, problem := range problems {
		t.Error(problem)
	}
	overrides := readData(t, "classes.txt", ReadOverrides)
	classified, err := Classify(expectations, overrides)
	if err != nil {
		t.Fatal(err)
	}
	divergences := readData(t, "divergences.txt", ReadDivergences)
	tallies, err := Score(classified, nilabilityFindings(t), divergences)
	if err != nil {
		t.Error(err)
	}
	for category := range UpstreamExpectations {
		// A category without expectations still scores its extra findings.
		tallies[category] = tallies[category]
	}
	record := readData(t, "parity.txt", ReadRecord)
	t.Logf("NilAway parity against %s:\n%s", UpstreamVersion, Report(tallies, record))
	if len(incomplete) > 0 {
		t.Logf(
			"categories whose fixtures have not all been ported: %s",
			strings.Join(incomplete, ", "),
		)
	}
	for _, problem := range Regressions(tallies, record) {
		t.Error(problem)
	}
}

func readManifest(t *testing.T) Manifest {
	t.Helper()
	return readData(t, "manifest.sha256", ReadManifest)
}

func readData[T any](t *testing.T, name string, parse func(io.Reader) (T, error)) T {
	t.Helper()
	file, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	value, err := parse(file)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return value
}

// fixtureDirectories lists the ported upstream directories: each package
// below go.uber.org and each other top-level directory.
func fixtureDirectories(t *testing.T) []string {
	t.Helper()
	var directories []string
	entries, err := os.ReadDir(fixtureRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "go.uber.org" {
			directories = append(directories, entry.Name())
			continue
		}
		packages, err := os.ReadDir(filepath.Join(fixtureRoot, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range packages {
			directories = append(directories, "go.uber.org/" + entry.Name())
		}
	}
	return directories
}

func TestScoreMatchesByLineAndClass(t *testing.T) {
	expectations := []Classified{
		{
			Expectation{File: "go.uber.org/maps/maps.go", Line: 10, Index: 1},
			nilability.Dereference,
		},
		{
			Expectation{File: "go.uber.org/maps/maps.go", Line: 10, Index: 2},
			nilability.Dereference,
		},
		{
			Expectation{File: "go.uber.org/maps/maps.go", Line: 12, Index: 1},
			nilability.MapWrite,
		},
		{
			Expectation{File: "go.uber.org/slices/slices.go", Line: 3, Index: 1},
			nilability.SliceIndex,
		},
	}
	findings := []Finding{
		{File: "go.uber.org/maps/maps.go", Line: 10, Class: nilability.Dereference},
		{File: "go.uber.org/maps/maps.go", Line: 12, Class: nilability.Dereference},
		{File: "go.uber.org/slices/slices.go", Line: 3, Class: nilability.SliceIndex},
	}
	tallies, err := Score(expectations, findings, Divergences{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Tally{
		"maps": {Expected: 3, Matched: 1, Missed: 2, Extra: 1},
		"slices": {Expected: 1, Matched: 1},
	}
	if !equalTallies(tallies, want) {
		t.Fatalf("tallies = %+v, want %+v", tallies, want)
	}
}

func TestScoreCountsDivergencesApart(t *testing.T) {
	expectations := []Classified{
		{
			Expectation{File: "go.uber.org/maps/maps.go", Line: 10, Index: 1},
			nilability.Dereference,
		},
	}
	findings := []Finding{
		{File: "go.uber.org/maps/maps.go", Line: 11, Class: nilability.FieldAccess},
	}
	divergences := Divergences{
		Missed: map[string]string{
			"go.uber.org/maps/maps.go:10#1": "unsound upstream model",
		},
		Extra: map[string]string{
			"go.uber.org/maps/maps.go:11 nil-field-access": "glippy is stricter",
		},
	}
	tallies, err := Score(expectations, findings, divergences)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := tallies["maps"], (Tally{Expected: 1, Diverged: 2}); got != want {
		t.Fatalf("maps = %+v, want %+v", got, want)
	}
	if problems := Regressions(tallies, []string{"maps"}); problems != nil {
		t.Fatalf("diverged category regressed: %v", problems)
	}
}

func TestScoreRejectsStaleDivergences(t *testing.T) {
	expectations := []Classified{
		{
			Expectation{File: "go.uber.org/maps/maps.go", Line: 10, Index: 1},
			nilability.Dereference,
		},
	}
	findings := []Finding{
		{File: "go.uber.org/maps/maps.go", Line: 10, Class: nilability.Dereference},
	}
	divergences := Divergences{
		Missed: map[string]string{
			"go.uber.org/maps/maps.go:10#1": "now matched",
			"go.uber.org/maps/maps.go:99#1": "no such expectation",
		},
		Extra: map[string]string{
			"go.uber.org/maps/maps.go:20 nil-return": "never reported",
		},
	}
	_, err := Score(expectations, findings, divergences)
	if err == nil {
		t.Fatal("stale divergences were accepted")
	}
	for _, key := range
		[]string{
			"maps.go:10#1 is now matched",
			"maps.go:99#1 names no expectation",
			"maps.go:20 nil-return matches no finding",
		} {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("error %q does not report %q", err, key)
		}
	}
}

func TestRegressionsFailOnlyRecordedCategories(t *testing.T) {
	tallies := map[string]Tally{
		"maps": {Expected: 2, Matched: 2},
		"slices": {Expected: 2, Matched: 1, Missed: 1},
		"helloworld": {Extra: 1},
		"channels": {Expected: 4, Missed: 4},
	}
	got := Regressions(tallies, []string{"maps", "slices", "helloworld", "unknown"})
	want := []string{
		"slices regressed from parity: 1 missed, 0 extra",
		"helloworld regressed from parity: 0 missed, 1 extra",
		"parity record names unknown, which has no expectations or findings",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Regressions = %q, want %q", got, want)
	}
}

func TestParsePatterns(t *testing.T) {
	patterns, err := parsePatterns(" \"returned from `foo.*` in position 1\" `sliced into`")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"returned from `foo.*` in position 1", "sliced into"};
		!slices.Equal(patterns, want) {
		t.Fatalf("patterns = %q, want %q", patterns, want)
	}
	for _, text := range []string{"+1 \"x\"", "fact:\"x\"", "\"(\""} {
		if _, err := parsePatterns(text); err == nil {
			t.Errorf("parsePatterns(%q) accepted it", text)
		}
	}
}

func TestReadExpectationsFollowsAnalysistest(t *testing.T) {
	root := t.TempDir()
	source := "package p\n\n" +
		"func f() {\n" +
		"\tprint() //want \"dereferenced\" \"sliced into\"\n" +
		"\tprint() // No \"dereferenced\" wanted\n" +
		"\tprint() // note // want `accessed field`\n" +
		"}\n\n" +
		"//line ../q/q.go:20\n" +
		"func g() { print() } // want \"called\"\n"
	if err := os.MkdirAll(filepath.Join(root, "go.uber.org", "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(root, "go.uber.org", "p", "p.go"),
		[]byte(source),
		0o644,
	);
		err != nil {
		t.Fatal(err)
	}
	// A relative root, like the scoreboard's, exercises how relative
	// //line filenames resolve.
	t.Chdir(filepath.Dir(root))
	expectations, err := ReadExpectations(filepath.Base(root))
	if err != nil {
		t.Fatal(err)
	}
	want := []Expectation{
		{File: "go.uber.org/p/p.go", Line: 4, Index: 1, Pattern: "dereferenced"},
		{File: "go.uber.org/p/p.go", Line: 4, Index: 2, Pattern: "sliced into"},
		{File: "go.uber.org/p/p.go", Line: 6, Index: 1, Pattern: "accessed field"},
		{File: "go.uber.org/q/q.go", Line: 20, Index: 1, Pattern: "called"},
	}
	if !slices.Equal(expectations, want) {
		t.Fatalf("expectations = %+v, want %+v", expectations, want)
	}
	if got := Category(expectations[0].File); got != "p" {
		t.Fatalf("Category = %q, want p", got)
	}
}

func TestClassifyAppliesOverridesAndRejectsStaleOnes(t *testing.T) {
	expectations := []Expectation{
		{
			File: "a.go",
			Line: 1,
			Index: 1,
			Pattern: "unassigned variable `x` accessed field",
		},
		{File: "a.go", Line: 2, Index: 1, Pattern: "returned from `f.*` in position 0"},
		{File: "a.go", Line: 3, Index: 1, Pattern: "sliced into"},
	}
	stale := map[string]nilability.Class{
		"a.go:3#1": nilability.SliceIndex,
		"a.go:9#1": nilability.MapWrite,
	}
	_, err := Classify(expectations, stale)
	if err == nil {
		t.Fatal("Classify accepted stale overrides")
	}
	for _, part := range []string{"a.go:3#1 repeats", "a.go:9#1 names no expectation"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not report %q", err, part)
		}
	}
	classified, err := Classify(
		expectations,
		map[string]nilability.Class{"a.go:2#1": nilability.MethodCall},
	)
	if err != nil {
		t.Fatal(err)
	}
	var classes []nilability.Class
	for _, expectation := range classified {
		classes = append(classes, expectation.Class)
	}
	if want := []nilability.Class{
		nilability.FieldAccess,
		nilability.MethodCall,
		nilability.SliceIndex,
	};
		!slices.Equal(classes, want) {
		t.Fatalf("classes = %q, want %q", classes, want)
	}
}

func TestManifestVerifyReportsEditedExtraAndMissingFiles(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644);
			err != nil {
			t.Fatal(err)
		}
	}
	write("kept.go", "kept")
	write("edited.go", "edited")
	write("extra.go", "extra")
	digest := func(content string) string {
		sum := sha256.Sum256([]byte(content))
		return hex.EncodeToString(sum[:])
	}
	manifest := Manifest{
		"kept.go": digest("kept"),
		"edited.go": digest("original"),
		"missing.go": digest("missing"),
	}
	want := []string{
		"edited.go differs from its upstream copy",
		"extra.go is not in the manifest",
		"manifest lists missing.go, which is missing",
	}
	if got := manifest.Verify(root); !slices.Equal(got, want) {
		t.Fatalf("Verify = %q, want %q", got, want)
	}
}

func equalTallies(got, want map[string]Tally) bool {
	if len(got) != len(want) {
		return false
	}
	for category, tally := range want {
		if got[category] != tally {
			return false
		}
	}
	return true
}

func TestScoreCountsRepeatedExtras(t *testing.T) {
	read, err := ReadDivergences(
		strings.NewReader(
			"extra go.uber.org/maps/maps.go:11 nil-field-access x3 three in one statement\n",
		),
	)
	if err != nil {
		t.Fatal(err)
	}
	if read.ExtraCount["go.uber.org/maps/maps.go:11 nil-field-access"] != 3 ||
		read.Extra["go.uber.org/maps/maps.go:11 nil-field-access"] !=
			"three in one statement" {
		t.Fatalf("divergences = %+v", read)
	}
	finding := Finding{
		File: "go.uber.org/maps/maps.go",
		Line: 11,
		Class: nilability.FieldAccess,
	}
	for _, test := range
		[]struct {
			findings int
			extra int
			problem string
		}{{2, 0, "matches 2 findings, not 3"}, {3, 0, ""}, {4, 1, ""}} {
		findings := slices.Repeat([]Finding{finding}, test.findings)
		tallies, err := Score(nil, findings, read)
		switch {
		case test.problem == "" && err != nil:
			t.Fatalf("%d findings: %v", test.findings, err)
		case test.problem != "" &&
			(err == nil || !strings.Contains(err.Error(), test.problem)):
			t.Fatalf("%d findings: error %v, want %q", test.findings, err, test.problem)
		case test.problem == "" && tallies["maps"].Extra != test.extra:
			t.Fatalf(
				"%d findings: tally %+v, want %d extra",
				test.findings,
				tallies["maps"],
				test.extra,
			)
		}
	}
	if _, err := ReadDivergences(strings.NewReader("extra a.go:1 nil-field-access x1 one\n"));
		err == nil {
		t.Fatal("a count of one was accepted")
	}
}
