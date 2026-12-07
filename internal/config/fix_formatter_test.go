package config_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/config"
	fixengine "github.com/faustbrian/glippy/internal/fix"
)

func TestParseFixFormatterSelectsThePostFixFormatterOutsideIdentity(t *testing.T) {
	t.Parallel()

	if config.Defaults().Lint.FixFormatter != fixengine.FormatterGlippy {
		t.Fatalf(
			"Defaults().Lint.FixFormatter = %v, want glippy",
			config.Defaults().Lint.FixFormatter,
		)
	}
	parse := func(lint string) (config.Config, error) {
		return config.Parse(
			"fix-formatter.toml",
			[]byte("version = 1\n[lint]\n" + lint),
			config.ParseOptions{},
		)
	}
	omitted, err := parse("")
	if err != nil {
		t.Fatal(err)
	}
	glippy, err := parse("fix-formatter = \"glippy\"\n")
	if err != nil {
		t.Fatal(err)
	}
	gofmt, err := parse("fix-formatter = \"gofmt\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if omitted.Lint.FixFormatter != fixengine.FormatterGlippy ||
		glippy.Lint.FixFormatter != fixengine.FormatterGlippy ||
		gofmt.Lint.FixFormatter != fixengine.FormatterGofmt {
		t.Fatalf(
			"FixFormatter = %v, %v, %v",
			omitted.Lint.FixFormatter,
			glippy.Lint.FixFormatter,
			gofmt.Lint.FixFormatter,
		)
	}
	if !bytes.Equal(omitted.CanonicalBytes(), gofmt.CanonicalBytes()) {
		t.Fatal("lint.fix-formatter changed configuration identity")
	}

	for _, invalid := range []string{"goimports", "Gofmt", ""} {
		_, err := parse("fix-formatter = \"" + invalid + "\"\n")
		want := `lint.fix-formatter must be "glippy" or "gofmt", got "` + invalid + `"`
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("Parse(fix-formatter %q) error = %v, want %q", invalid, err, want)
		}
	}
	if _, err := parse("fix-formatter = 1\n"); err == nil {
		t.Fatal("Parse() accepted a non-string lint.fix-formatter")
	}
}
