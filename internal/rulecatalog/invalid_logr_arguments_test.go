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

const fakeLogr = `package logr

type Logger struct{}

func (Logger) Info(msg string, keysAndValues ...any) {}

func (Logger) Error(err error, msg string, keysAndValues ...any) {}

func (l Logger) WithValues(keysAndValues ...any) Logger { return l }

func (l Logger) V(level int) Logger { return l }

func (l Logger) WithName(name string) Logger { return l }
`

const invalidLogrInput = `package sample

import (
	"errors"

	"github.com/go-logr/logr"
)

type key string

type other struct{}

func (other) Info(msg string, keysAndValues ...any) {}

type Logger struct{}

func (Logger) Info(msg string, keysAndValues ...any) {}

type embedded struct{ logr.Logger }

func pair() (string, any) { return "k", 1 }

func triple() (error, string, any) { return nil, "m", 1 }

func generic[K any](logger logr.Logger, key K) { logger.Info("generic", key, 1) }

func logs(logger logr.Logger, err error, value any, extra []any) {
	logger.Info("odd", "method")
	logger.Error(err, "odd", "a", 1, "b")
	logger.V(1).WithValues("c")
	logger.Info("number key", 1, "value")
	logger.Error(err, "struct key", other{}, "value")
	logger.Error(err, "interface key", err, "value")
	logger.Info("named key", key("b"), 2)
	logr.Logger.Info(logger, "expression", "k")
	logger.Info("odd int", "k", 1, 2)
	embedded{logger}.Info("embedded", "k")
	logger.Info("fine", "a", 1, value, 3)
	logr.Logger.Info(logger, "expression fine", "k", 1)
	logger.WithValues(pair())
	logger.Error(triple())
	Logger{}.Info("local", "odd")
	logger.Info("spread", extra...)
	logger.Info("none")
	logger.Error(errors.New("x"), "pairs", "a", 1)
	_ = logger.WithName("name")
	other{}.Info("other", "odd")
}
`

func TestInvalidLogrArgumentsReportsMalformedPairs(t *testing.T) {
	t.Parallel()

	diagnostics := runInvalidLogrArguments(t)
	want := []struct {
		line, target, key, message string
	}{
		{
			`logger.Info("odd", "method")`,
			`"method"`,
			"logr-odd-key-values",
			"Info has an odd number of key and value arguments, so the last key has no value",
		},
		{
			`logger.Error(err, "odd", "a", 1, "b")`,
			`"b"`,
			"logr-odd-key-values",
			"Error has an odd number of key and value arguments, so the last key has no value",
		},
		{
			`logger.V(1).WithValues("c")`,
			`"c"`,
			"logr-odd-key-values",
			"WithValues has an odd number of key and value arguments, so the last key has no value",
		},
		{
			`logger.Info("number key", 1, "value")`,
			`1`,
			"logr-non-string-key",
			"argument in key position has type int, not string",
		},
		{
			`logger.Error(err, "struct key", other{}, "value")`,
			`other{}`,
			"logr-non-string-key",
			"argument in key position has type other, not string",
		},
		{
			`logger.Error(err, "interface key", err, "value")`,
			`err`,
			"logr-non-string-key",
			"argument in key position has type error, not string",
		},
		{
			`logger.Info("named key", key("b"), 2)`,
			`key("b")`,
			"logr-non-string-key",
			"argument in key position has type key, not string",
		},
		{
			`logr.Logger.Info(logger, "expression", "k")`,
			`"k"`,
			"logr-odd-key-values",
			"Info has an odd number of key and value arguments, so the last key has no value",
		},
		{
			`logger.Info("odd int", "k", 1, 2)`,
			`2`,
			"logr-odd-key-values",
			"Info has an odd number of key and value arguments, so the last key has no value",
		},
		{
			`embedded{logger}.Info("embedded", "k")`,
			`"k"`,
			"logr-odd-key-values",
			"Info has an odd number of key and value arguments, so the last key has no value",
		},
	}
	if len(diagnostics) != len(want) {
		t.Fatalf("diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		line := strings.Index(invalidLogrInput, want[index].line)
		start := line + strings.LastIndex(want[index].line, want[index].target)
		if want[index].target == "err" {
			start = line + strings.Index(want[index].line, "err, \"value\"")
		}
		end := start + len(want[index].target)
		if diagnostic.RuleID != "invalid-logr-arguments" ||
			diagnostic.MessageKey != want[index].key ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != end ||
			diagnostic.Message != want[index].message {
			t.Fatalf("diagnostic[%d] = %#v, want start %d", index, diagnostic, start)
		}
	}
}

func TestInvalidLogrArgumentsRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewInvalidLogrArgumentsRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, nil); err == nil {
		t.Fatal("RunTypes(nil, nil) error = nil")
	}
}

func runInvalidLogrArguments(t *testing.T) []rules.Diagnostic {
	t.Helper()
	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/sample\n\ngo 1.25.0\n\nrequire github.com/go-logr/logr v1.0.0\n\nreplace github.com/go-logr/logr => ./logr\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "logr", "go.mod"),
		"module github.com/go-logr/logr\n\ngo 1.25.0\n",
	)
	writeFixture(t, filepath.Join(root, "logr", "logr.go"), fakeLogr)
	writeFixture(t, filepath.Join(root, "sample.go"), invalidLogrInput)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"invalid-logr-arguments": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 || len(result.Files) != 1 {
		t.Fatalf("fixture = %#v, %v", result, err)
	}
	return result.Files[0].Diagnostics
}
