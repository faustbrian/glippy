package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestGlobalLoggerInLibraryReportsDefaultLoggers(t *testing.T) {
	t.Parallel()

	findings := runToolingFixture(
		t,
		"global-logger-in-library",
		map[string]string{
			"go.mod": "module example.com/logging\n\ngo 1.25.0\n",
			"store/store.go": `package store

import (
	"log"
	"log/slog"
	"os"
)

func Save() {
	log.Printf("saving") //@ diag
	slog.Info("saving") //@ diag
	logger := slog.Default() //@ diag
	log.SetFlags(0) //@ diag
	own := log.New(os.Stderr, "", 0)
	own.Printf("saving")
	handler := slog.New(slog.NewTextHandler(os.Stderr, nil))
	handler.Info("saving", slog.String("key", "value"), slog.Int("count", 1))
	_ = slog.LevelInfo
	logger.Info("saving")
	_ = os.Getenv("LOG_LEVEL")
}
`,
			"store/store_test.go": `package store

import (
	"log"
	"testing"
)

func TestSave(t *testing.T) { log.Printf("testing") }
`,
			"main.go": `package main

import "log"

func main() { log.Fatal("stop") }
`,
		},
	)
	requireToolingFinding(
		t,
		findings,
		"store/store.go:10",
		"log.Printf writes through the process-wide default logger from library package store; take a logger from the caller",
		"log.Printf",
	)
	requireToolingFinding(
		t,
		findings,
		"store/store.go:11",
		"slog.Info writes through the process-wide default logger from library package store; take a logger from the caller",
		"slog.Info",
	)
}

func TestGlobalLoggerInLibraryRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewGlobalLoggerInLibraryRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("global-logger-in-library accepted a missing context")
	}
}
