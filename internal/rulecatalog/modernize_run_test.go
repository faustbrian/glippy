package rulecatalog

import (
	"errors"
	"fmt"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/analysistest"
	"golang.org/x/tools/go/analysis/passes/modernize"
)

func TestModernizeRunDropsFixesThatEditAnotherFile(t *testing.T) {
	t.Parallel()

	files := token.NewFileSet()
	home := files.AddFile("home.go", -1, 10)
	other := files.AddFile("other.go", -1, 10)
	analyzer := &goanalysis.Analyzer{
		Name: "crossfile",
		Doc: "reports a fix that edits another file",
		Run: func(pass *goanalysis.Pass) (any, error) {
			pass.Report(
				goanalysis.Diagnostic{
					Pos: home.Pos(1),
					Message: "cross-file fix",
					SuggestedFixes: []goanalysis.SuggestedFix{
						{
							Message: "edit elsewhere",
							TextEdits: []goanalysis.TextEdit{
								{
									Pos: other.Pos(1),
									End: other.Pos(2),
								},
							},
						},
					},
				},
			)
			return nil, nil
		},
	}
	reported := make([]goanalysis.Diagnostic, 0)
	pass := &goanalysis.Pass{
		Fset: files,
		Report: func(diagnostic goanalysis.Diagnostic) {
			reported = append(reported, diagnostic)
		},
	}
	run := modernizeRun([]*goanalysis.Analyzer{analyzer}, map[string]bool{"crossfile": true})
	if _, err := run(pass); err != nil {
		t.Fatal(err)
	}
	if len(reported) != 1 ||
		reported[0].Category != "crossfile" ||
		len(reported[0].SuggestedFixes) != 0 {
		t.Fatalf("cross-file diagnostics = %#v", reported)
	}
}

func TestModernizeRunPassesEveryFixInUpstreamOrder(t *testing.T) {
	t.Parallel()

	files := token.NewFileSet()
	home := files.AddFile("home.go", -1, 10)
	other := files.AddFile("other.go", -1, 10)
	edit := func(file *token.File) []goanalysis.TextEdit {
		return []goanalysis.TextEdit{{Pos: file.Pos(1), End: file.Pos(2)}}
	}
	analyzer := &goanalysis.Analyzer{
		Name: "alternatives",
		Doc: "reports three alternative fixes",
		Run: func(pass *goanalysis.Pass) (any, error) {
			pass.Report(
				goanalysis.Diagnostic{
					Pos: home.Pos(1),
					Message: "alternatives",
					SuggestedFixes: []goanalysis.SuggestedFix{
						{Message: "first", TextEdits: edit(home)},
						{Message: "second", TextEdits: edit(other)},
						{Message: "third", TextEdits: edit(home)},
					},
				},
			)
			return nil, nil
		},
	}
	reported := make([]goanalysis.Diagnostic, 0)
	pass := &goanalysis.Pass{
		Fset: files,
		Report: func(diagnostic goanalysis.Diagnostic) {
			reported = append(reported, diagnostic)
		},
	}
	run := modernizeRun([]*goanalysis.Analyzer{analyzer}, map[string]bool{"alternatives": true})
	if _, err := run(pass); err != nil {
		t.Fatal(err)
	}
	if len(reported) != 1 ||
		len(reported[0].SuggestedFixes) != 2 ||
		reported[0].SuggestedFixes[0].Message != "modernize:alternatives:0" ||
		reported[0].SuggestedFixes[1].Message != "modernize:alternatives:2" {
		t.Fatalf("alternative diagnostics = %#v", reported)
	}
}

func TestModernizeRunWrapsAnalyzerErrors(t *testing.T) {
	t.Parallel()

	analyzer := &goanalysis.Analyzer{
		Name: "failing",
		Doc: "fails",
		Run: func(*goanalysis.Pass) (any, error) {
			return nil, errors.New("broken")
		},
	}
	run := modernizeRun([]*goanalysis.Analyzer{analyzer}, map[string]bool{"failing": true})
	_, err := run(&goanalysis.Pass{Fset: token.NewFileSet()})
	if err == nil || !strings.Contains(err.Error(), "modernize failing: broken") {
		t.Fatalf("modernizeRun() error = %v", err)
	}
}

type modernizeRunFact struct{}

func (*modernizeRunFact) AFact() {}

func TestModernizeRunKeepsFactExportersButDropsTheirFindings(t *testing.T) {
	t.Parallel()

	files := token.NewFileSet()
	home := files.AddFile("home.go", -1, 10)
	ran := make([]string, 0)
	reporting := func(name string, facts []goanalysis.Fact) *goanalysis.Analyzer {
		return &goanalysis.Analyzer{
			Name: name,
			Doc: "reports and records that it ran",
			FactTypes: facts,
			Run: func(pass *goanalysis.Pass) (any, error) {
				ran = append(ran, name)
				pass.Report(goanalysis.Diagnostic{Pos: home.Pos(1), Message: name})
				return nil, nil
			},
		}
	}
	reported := make([]string, 0)
	pass := &goanalysis.Pass{
		Fset: files,
		Report: func(diagnostic goanalysis.Diagnostic) {
			reported = append(reported, diagnostic.Category)
		},
	}
	run := modernizeRun(
		[]*goanalysis.Analyzer{
			reporting("exporter", []goanalysis.Fact{new(modernizeRunFact)}),
			reporting("plain", nil),
			reporting("chosen", nil),
		},
		map[string]bool{"chosen": true},
	)
	if _, err := run(pass); err != nil {
		t.Fatal(err)
	}
	if strings.Join(ran, ",") != "exporter,chosen" || strings.Join(reported, ",") != "chosen" {
		t.Fatalf("modernizeRun() ran %#v, reported %#v", ran, reported)
	}
}

// modernizeIgnoredExpectations swallows analysistest's want mismatches: the
// counting analyzer runs every suite analyzer over every testdata package,
// so other analyzers' findings never match a package's expectations.
type modernizeIgnoredExpectations struct{}

func (modernizeIgnoredExpectations) Errorf(string, ...any) {}

// The pinned x/tools module's own modernize testdata exercises every fix
// shape upstream offers. An upgrade that adds an alternative fix not yet in
// modernizeAlternativeFixes fails here, before it fails a user's run.
func TestModernizeAlternativeFixesCoverUpstreamTestdata(t *testing.T) {
	if testing.Short() {
		t.Skip("loads the x/tools modernize testdata")
	}
	// As upstream's plusbuild test does, so its files are not ignored.
	t.Setenv("GOOS", "linux")
	t.Setenv("GOARCH", "amd64")
	output, err := exec.
		Command("go", "list", "-m", "-f", "{{.Dir}}", "golang.org/x/tools").
		Output()
	if err != nil {
		t.Fatalf("resolve golang.org/x/tools: %v", err)
	}
	testdata := filepath.Join(
		strings.TrimSpace(string(output)),
		"go",
		"analysis",
		"passes",
		"modernize",
		"testdata",
	)
	entries, err := os.ReadDir(filepath.Join(testdata, "src"))
	if err != nil {
		t.Fatal(err)
	}
	patterns := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			patterns = append(patterns, entry.Name() + "/...")
		}
	}
	counter, err := modernizeComposite(modernize.Suite)
	if err != nil {
		t.Fatal(err)
	}
	var mutex sync.Mutex
	most := make(map[string]int, len(modernize.Suite))
	counter.Run = func(pass *goanalysis.Pass) (any, error) {
		for _, analyzer := range modernize.Suite {
			subpass := *pass
			subpass.Analyzer = analyzer
			name := analyzer.Name
			subpass.Report = func(diagnostic goanalysis.Diagnostic) {
				mutex.Lock()
				defer mutex.Unlock()
				most[name] = max(most[name], len(diagnostic.SuggestedFixes))
			}
			if _, err := analyzer.Run(&subpass); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
		return nil, nil
	}
	results := analysistest.Run(modernizeIgnoredExpectations{}, testdata, counter, patterns...)
	if len(results) == 0 {
		t.Fatal("the modernize testdata loaded no package")
	}
	for _, result := range results {
		if result.Err != nil {
			t.Fatalf("%s: %v", result.Pass.Pkg.Path(), result.Err)
		}
	}
	if len(most) != len(modernize.Suite) || most["omitzero"] != 2 {
		t.Fatalf("modernize testdata fix counts = %#v", most)
	}
	for name, count := range most {
		if allowed := 1 + len(modernizeAlternativeFixes[name]); count > allowed {
			t.Errorf(
				"%s offers %d fixes on one diagnostic; modernizeAlternativeFixes declares %d",
				name,
				count,
				allowed,
			)
		}
	}
}
