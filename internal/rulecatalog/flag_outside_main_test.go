package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestFlagOutsideMainReportsLibraryFlags(t *testing.T) {
	t.Parallel()

	findings := runToolingFixture(
		t,
		"flag-outside-main",
		map[string]string{
			"go.mod": "module example.com/flags\n\ngo 1.25.0\n",
			"lib/lib.go": `package lib

import "flag"

var verbose = flag.Bool("v", false, "verbose output") //@ diag

func Init() {
	flag.Parse() //@ diag
	_ = flag.CommandLine.Parse(nil) //@ diag
	set := flag.NewFlagSet("lib", flag.ContinueOnError)
	_ = set.Bool("v", false, "")
	_ = set.Parse(nil)
	_ = *verbose
}
`,
			"lib/lib_test.go": `package lib

import (
	"flag"
	"os"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files")

func TestMain(m *testing.M) {
	flag.Parse()
	os.Exit(m.Run())
}
`,
			"main.go": `package main

import "flag"

func main() { flag.Parse() }
`,
		},
	)
	requireToolingFinding(
		t,
		findings,
		"lib/lib.go:5",
		"flag.Bool uses the process-wide flag set from package lib; only package main should define and parse command-line flags",
		"flag.Bool",
	)
	requireToolingFinding(
		t,
		findings,
		"lib/lib.go:9",
		"flag.CommandLine uses the process-wide flag set from package lib; only package main should define and parse command-line flags",
		"flag.CommandLine",
	)
}

func TestFlagOutsideMainRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewFlagOutsideMainRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("flag-outside-main accepted a missing context")
	}
}
