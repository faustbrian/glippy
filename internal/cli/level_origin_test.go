package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const levelSource = "package sample\n\nfunc run(value int) {\n\tvalue = value\n}\n"

// levelModule writes a module with one self-assignment and the given
// configuration, and returns its root and source path.
func levelModule(t *testing.T, configuration string) (string, string) {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/sample\n\ngo 1.25.0\n",
		".glippy.toml": configuration,
		"sample.go": levelSource,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600);
			err != nil {
			t.Fatal(err)
		}
	}
	return root, filepath.Join(root, "sample.go")
}

// lintShort runs lint with the short reporter and returns its output.
func lintShort(t *testing.T, arguments ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	Run(
		append([]string{"lint", "--reporter=short"}, arguments...),
		bytes.NewReader(nil),
		&stdout,
		&stderr,
	)
	if stderr.Len() != 0 {
		t.Fatalf("lint %q stderr = %q", arguments, stderr.String())
	}
	return stdout.String()
}

// between returns the text of output between before and after.
func between(t *testing.T, output, before, after string) string {
	t.Helper()
	start := strings.Index(output, before)
	if start < 0 {
		t.Fatalf("output has no %q:\n%s", before, output)
	}
	start += len(before)
	end := strings.Index(output[start:], after)
	if end < 0 {
		t.Fatalf("output has no %q after %q:\n%s", after, before, output)
	}
	return output[start:start + end]
}

func TestRunLintSaysWhereALevelCameFromAndItsAdviceSilencesIt(t *testing.T) {
	t.Parallel()

	configuration := "version = 1\n\n[lint]\nprofile = \"default\"\n"
	root, path := levelModule(t, configuration)
	output := lintShort(t, path)
	if !strings.Contains(
		output,
		"  note: `self-assignment` is set to warn by profile `default` through group `correctness`\n",
	) {
		t.Fatalf("profile origin missing:\n%s", output)
	}

	// The printed suppression, placed on the line before the finding,
	// silences it.
	directive := strings.Replace(
		between(t, output, "add `", "` on the line before it"),
		"<reason>",
		"accepted in this test",
		1,
	)
	suppressed := strings.Replace(
		levelSource,
		"\tvalue = value",
		"\t" + directive + "\n\tvalue = value",
		1,
	)
	if err := os.WriteFile(path, []byte(suppressed), 0o600); err != nil {
		t.Fatal(err)
	}
	if again := lintShort(t, path); strings.Contains(again, "self-assignment") {
		t.Fatalf(
			"printed suppression %q did not silence the finding:\n%s",
			directive,
			again,
		)
	}
	if err := os.WriteFile(path, []byte(levelSource), 0o600); err != nil {
		t.Fatal(err)
	}

	// The printed configuration line under [lint.rules] silences it too.
	line := between(t, output, "or set `", "` under `[lint.rules]` in .glippy.toml")
	configured := configuration + "\n[lint.rules]\n" + line + "\n"
	if err := os.WriteFile(filepath.Join(root, ".glippy.toml"), []byte(configured), 0o600);
		err != nil {
		t.Fatal(err)
	}
	if again := lintShort(t, path); strings.Contains(again, "self-assignment") {
		t.Fatalf("printed configuration %q did not silence the finding:\n%s", line, again)
	}
}

func TestRunLintNamesConfigurationAndCommandLineOrigins(t *testing.T) {
	t.Parallel()

	_, path := levelModule(
		t,
		"version = 1\n\n[lint]\nprofile = \"default\"\n\n[lint.rules]\nself-assignment = \"error\"\n",
	)
	if output := lintShort(t, path);
		!strings.Contains(
			output,
			"  note: `self-assignment` is set to error by `[lint.rules]` in .glippy.toml\n",
		) {
		t.Fatalf("configuration origin missing:\n%s", output)
	}
	for flag, origin := range
		map[string]string{
			"-Wself-assignment": "`-W self-assignment`",
			"-Dcorrectness": "`-D correctness`",
		} {
		output := lintShort(t, flag, path)
		if !strings.Contains(output, "by " + origin + "\n") {
			t.Fatalf("%s origin missing:\n%s", flag, output)
		}
		// The printed command-line advice silences the finding.
		allow := between(t, output, "or pass `", "` after")
		fields := strings.Fields(allow)
		if again := lintShort(t, flag, fields[0] + fields[1], path);
			strings.Contains(again, "self-assignment") {
			t.Fatalf(
				"printed advice %q after %s did not silence the finding:\n%s",
				allow,
				flag,
				again,
			)
		}
	}
}

// levelLines returns the short note and help a rule's first finding gets
// when its level comes from origin, which the configuration can turn off.
func levelLines(ruleID, severity, origin string) string {
	return "  note: `" +
		ruleID +
		"` is set to " +
		severity +
		" by " +
		origin +
		"\n" +
		"  help: to allow it here, add `//glippy:ignore " +
		ruleID +
		" -- <reason>` on the line before it, or set `" +
		ruleID +
		" = \"off\"` under `[lint.rules]` in .glippy.toml\n"
}

const defaultProfileOrigin = "profile `default` through group `correctness`"
