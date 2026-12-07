package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/config"
)

const levelSource = "package sample\n\nfunc run(value int) {\n\tvalue = value\n}\n"

// writeLevelFiles writes files below root.
func writeLevelFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// levelModule writes a module with one self-assignment and the given
// configuration, and returns its root and source path. An empty
// configuration writes no configuration file.
func levelModule(t *testing.T, configuration string) (string, string) {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/sample\n\ngo 1.25.0\n",
		"sample.go": levelSource,
	}
	if configuration != "" {
		files[".glippy.toml"] = configuration
	}
	writeLevelFiles(t, root, files)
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

// expectSilenced fails when lint with arguments still reports ruleID.
func expectSilenced(t *testing.T, ruleID, advice string, arguments ...string) {
	t.Helper()
	if again := lintShort(t, arguments...); strings.Contains(again, ruleID) {
		t.Fatalf("printed advice %q did not silence %s:\n%s", advice, ruleID, again)
	}
}

// expectReported fails when lint with arguments does not report ruleID.
func expectReported(t *testing.T, ruleID string, arguments ...string) string {
	t.Helper()
	output := lintShort(t, arguments...)
	if !strings.Contains(output, "warn[" + ruleID + "]") &&
		!strings.Contains(output, "error[" + ruleID + "]") {
		t.Fatalf("lint %q does not report %s:\n%s", arguments, ruleID, output)
	}
	return output
}

// configuredLine returns the [lint.rules] line the rule-level help prints,
// and the file it names.
func configuredLine(t *testing.T, output string) (string, string) {
	t.Helper()
	line := between(t, output, "to allow the rule, set `", "` under `[lint.rules]` in `")
	file := between(t, output, "` under `[lint.rules]` in `", "`")
	return line, file
}

func TestRunLintSaysWhereALevelCameFromAndItsAdviceSilencesIt(t *testing.T) {
	t.Parallel()

	configuration := "version = 1\n\n[lint]\nprofile = \"default\"\n"
	root, path := levelModule(t, configuration)
	output := expectReported(t, "self-assignment", path)
	line, file := configuredLine(t, output)
	if filepath.Base(file) != ".glippy.toml" {
		t.Fatalf("help names %q, want the loaded .glippy.toml:\n%s", file, output)
	}
	if !strings.Contains(
		output,
		"  note: `self-assignment` is set to warn by profile `default` through group `correctness` in `" +
			file +
			"`\n",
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
	expectSilenced(t, "self-assignment", directive, path)
	if err := os.WriteFile(path, []byte(levelSource), 0o600); err != nil {
		t.Fatal(err)
	}

	// The printed configuration line under [lint.rules] silences it too.
	writeLevelFiles(
		t,
		root,
		map[string]string{".glippy.toml": configuration + "\n[lint.rules]\n" + line + "\n"},
	)
	expectSilenced(t, "self-assignment", line, path)
}

func TestRunLintNamesTheConfigurationFileItLoaded(t *testing.T) {
	t.Parallel()

	t.Run(
		"no configuration",
		func(t *testing.T) {
			t.Parallel()
			root, path := levelModule(t, "")
			output := expectReported(t, "self-assignment", path)
			line := between(
				t,
				output,
				"to allow the rule, create `.glippy.toml` beside go.mod (or the project root) with `version = 1` and `",
				"` under `[lint.rules]`\n",
			)
			if !strings.Contains(
				output,
				"  note: `self-assignment` is set to warn by profile `default` through group `correctness`\n",
			) {
				t.Fatalf("default origin missing:\n%s", output)
			}
			writeLevelFiles(
				t,
				root,
				map[string]string{
					".glippy.toml": "version = 1\n\n[lint.rules]\n" +
						line +
						"\n",
				},
			)
			expectSilenced(t, "self-assignment", line, path)
		},
	)
	t.Run(
		"legacy .gox.toml",
		func(t *testing.T) {
			t.Parallel()
			root, path := levelModule(t, "")
			configuration := "version = 1\n\n[lint]\nprofile = \"default\"\n"
			writeLevelFiles(t, root, map[string]string{".gox.toml": configuration})
			output := expectReported(t, "self-assignment", path)
			line, file := configuredLine(t, output)
			if filepath.Base(file) != ".gox.toml" {
				t.Fatalf("help names %q, want .gox.toml:\n%s", file, output)
			}
			writeLevelFiles(
				t,
				root,
				map[string]string{
					".gox.toml": configuration +
						"\n[lint.rules]\n" +
						line +
						"\n",
				},
			)
			expectSilenced(t, "self-assignment", line, path)
		},
	)
	t.Run(
		"--config other.toml",
		func(t *testing.T) {
			t.Parallel()
			root, path := levelModule(t, "version = 1\n")
			other := filepath.Join(root, "settings", "other.toml")
			configuration := "version = 1\n\n[lint.rules]\nself-assignment = \"error\"\n"
			writeLevelFiles(
				t,
				root,
				map[string]string{"settings/other.toml": configuration},
			)
			output := expectReported(t, "self-assignment", "--config=" + other, path)
			line, file := configuredLine(t, output)
			if file != other {
				t.Fatalf("help names %q, want %q:\n%s", file, other, output)
			}
			writeLevelFiles(
				t,
				root,
				map[string]string{
					"settings/other.toml": "version = 1\n\n[lint.rules]\n" +
						line +
						"\n",
				},
			)
			expectSilenced(t, "self-assignment", line, "--config=" + other, path)
		},
	)
}

func TestRunLintNamesConfigurationAndCommandLineOrigins(t *testing.T) {
	t.Parallel()

	_, path := levelModule(t, "version = 1\n\n[lint]\npreset = \"correctness\"\n")
	if output := lintShort(t, path);
		!strings.Contains(
			output,
			"set to warn by `lint.preset` through group `correctness` in `",
		) {
		t.Fatalf("singular preset key missing:\n%s", output)
	}
	root, path := levelModule(
		t,
		"version = 1\n\n[lint]\nprofile = \"default\"\n\n[lint.rules]\nself-assignment = \"error\"\n",
	)
	want := "  note: `self-assignment` is set to error by `[lint.rules]` in `" +
		filepath.Join(root, ".glippy.toml") +
		"`\n"
	if output := lintShort(t, path); !strings.Contains(output, want) {
		t.Fatalf("configuration origin missing %q:\n%s", want, output)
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
		allow := between(t, output, "to allow the rule, pass `", "` after")
		fields := strings.Fields(allow)
		expectSilenced(t, "self-assignment", allow, flag, fields[0] + fields[1], path)
	}

	// -F cannot be lowered from the command line; --except drops the rule.
	output := lintShort(t, "-Fself-assignment", path)
	except := between(t, output, "to allow the rule, pass `", "`\n")
	if except != "--except=self-assignment" {
		t.Fatalf("-F advice = %q:\n%s", except, output)
	}
	expectSilenced(t, "self-assignment", except, "-Fself-assignment", except, path)
}

func TestRunLintAdviceForOverridesOnlyAndRaisedLevels(t *testing.T) {
	t.Parallel()

	t.Run(
		"later override wins",
		func(t *testing.T) {
			t.Parallel()
			base := "version = 1\n\n" +
				"[[lint.overrides]]\npaths = [\"**\"]\n\n[lint.overrides.rules]\nself-assignment = \"warn\"\n\n" +
				"[[lint.overrides]]\npaths = [\"sample.go\"]\n\n[lint.overrides.rules]\n"
			root, path := levelModule(t, base + "self-assignment = \"error\"\n")
			output := expectReported(t, "self-assignment", path)
			if !strings.Contains(
				output,
				"is set to error by `[[lint.overrides]]` for `sample.go` in `",
			) {
				t.Fatalf("later override origin missing:\n%s", output)
			}
			line := between(
				t,
				output,
				"to allow the rule for these files, set `",
				"` in the `[lint.overrides.rules]` of that entry in `",
			)
			writeLevelFiles(
				t,
				root,
				map[string]string{".glippy.toml": base + line + "\n"},
			)
			expectSilenced(t, "self-assignment", line, path)
		},
	)
	t.Run(
		"only",
		func(t *testing.T) {
			t.Parallel()
			configuration := "version = 1\n\n[lint.rules]\n"
			root, path := levelModule(
				t,
				configuration + "self-assignment = \"error\"\n",
			)
			output := expectReported(
				t,
				"self-assignment",
				"--only=self-assignment",
				path,
			)
			advice := between(t, output, "to allow the rule, set ", "\n")
			if !strings.HasSuffix(advice, " and leave it out of `--only`") {
				t.Fatalf("--only advice = %q:\n%s", advice, output)
			}
			line, _ := configuredLine(t, output)
			writeLevelFiles(
				t,
				root,
				map[string]string{".glippy.toml": configuration + line + "\n"},
			)
			// The configuration line alone does not silence a rule --only lists.
			expectReported(t, "self-assignment", "--only=self-assignment", path)
			expectSilenced(t, "self-assignment", advice, path)
		},
	)
	t.Run(
		"warnings-as-errors",
		func(t *testing.T) {
			t.Parallel()
			configuration := "version = 1\n\n[lint]\nprofile = \"default\"\nwarnings-as-errors = true\n"
			root, path := levelModule(t, configuration)
			output := expectReported(t, "self-assignment", path)
			if !strings.Contains(output, "error[self-assignment]") ||
				!strings.Contains(
					output,
					"is set to warn by profile `default` through group `correctness` in `",
				) ||
				!strings.Contains(
					output,
					" and raised to error by `lint.warnings-as-errors`\n",
				) {
				t.Fatalf("raised origin missing:\n%s", output)
			}
			line, _ := configuredLine(t, output)
			writeLevelFiles(
				t,
				root,
				map[string]string{
					".glippy.toml": configuration +
						"\n[lint.rules]\n" +
						line +
						"\n",
				},
			)
			expectSilenced(t, "self-assignment", line, path)
		},
	)
	t.Run(
		"promoted policy rule",
		func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			path := filepath.Join(root, "sample.go")
			rules := "version = 1\n\n[lint.rules]\n"
			promotion := "\n[lint.policy.promotions.\"lifecycle/no-init\"]\nversion = \"1.0.0\"\nevidence = \"no findings on main\"\n"
			writeLevelFiles(
				t,
				root,
				map[string]string{
					"go.mod": "module example.com/sample\n\ngo 1.25.0\n",
					"sample.go": "package sample\n\nfunc init() {}\n",
					".glippy.toml": rules +
						"\"lifecycle/no-init\" = \"error\"\n" +
						promotion,
				},
			)
			output := expectReported(t, "lifecycle/no-init", path)
			advice := between(t, output, "to allow the rule, set ", "\n")
			if advice !=
				"`\"lifecycle/no-init\" = \"off\"` under `[lint.rules]` in `" +
					filepath.Join(root, ".glippy.toml") +
					"` and remove its `[lint.policy.promotions.\"lifecycle/no-init\"]` record" {
				t.Fatalf("promotion advice = %q:\n%s", advice, output)
			}
			line, _ := configuredLine(t, output)
			writeLevelFiles(
				t,
				root,
				map[string]string{".glippy.toml": rules + line + "\n"},
			)
			expectSilenced(t, "lifecycle/no-init", advice, path)
		},
	)
	t.Run(
		"origins differ across files",
		func(t *testing.T) {
			t.Parallel()
			root, path := levelModule(
				t,
				"version = 1\n\n[lint]\nprofile = \"default\"\n\n" +
					"[[lint.overrides]]\npaths = [\"other.go\"]\n\n[lint.overrides.rules]\nself-assignment = \"error\"\n",
			)
			writeLevelFiles(
				t,
				root,
				map[string]string{
					"other.go": strings.Replace(levelSource, "run", "other", 1),
				},
			)
			output := lintShort(t, path, filepath.Join(root, "other.go"))
			if strings.Count(output, "note: `self-assignment` is set to") != 2 ||
				!strings.Contains(
					output,
					"is set to error by `[[lint.overrides]]` for `other.go` in `",
				) ||
				!strings.Contains(
					output,
					"is set to warn by profile `default` through group `correctness` in `",
				) {
				t.Fatalf("per-file origins missing:\n%s", output)
			}
		},
	)
}

// levelLines returns the short note and help a rule's first finding gets
// when its level comes from origin, which the configuration can turn off.
func levelLines(ruleID, severity, origin, file string) string {
	allow := "  help: to allow the rule, create `.glippy.toml` beside go.mod (or the project root) with `version = 1` and `" +
		ruleID +
		" = \"off\"` under `[lint.rules]`\n"
	if file != "" {
		origin += " in `" + file + "`"
		allow = "  help: to allow the rule, set `" +
			ruleID +
			" = \"off\"` under `[lint.rules]` in `" +
			file +
			"`\n"
	}
	return "  note: `" +
		ruleID +
		"` is set to " +
		severity +
		" by " +
		origin +
		"\n" +
		"  help: to allow this finding, add `//glippy:ignore " +
		ruleID +
		" -- <reason>` on the line before it\n" +
		allow
}

// onlyLevelLines is levelLines for a rule that --only lists, which stays on
// until it is left out of --only too.
func onlyLevelLines(ruleID, severity, origin, file string) string {
	lines := levelLines(ruleID, severity, origin, file)
	return strings.TrimSuffix(lines, "\n") + " and leave it out of `--only`\n"
}

// defaultLevelLines returns levelLines for a rule that the implicit default
// profile enables. Its note names no file, because the configuration chose no
// profile, but the help still names the file to set the rule in.
func defaultLevelLines(ruleID, file string) string {
	lines := levelLines(ruleID, "warn", defaultProfileOrigin, file)
	if file == "" {
		return lines
	}
	return strings.Replace(
		lines,
		defaultProfileOrigin + " in `" + file + "`",
		defaultProfileOrigin,
		1,
	)
}

const defaultProfileOrigin = "profile `default` through group `correctness`"

func TestConfigDisplayPathIsRelativeBelowTheWorkingDirectory(t *testing.T) {
	t.Parallel()

	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	below := filepath.Join(workingDirectory, "settings", ".glippy.toml")
	elsewhere := filepath.Join(filepath.Dir(workingDirectory), ".glippy.toml")
	for path, want := range
		map[string]string{
			"": "",
			below: filepath.Join("settings", ".glippy.toml"),
			elsewhere: elsewhere,
		} {
		if got := configDisplayPath(config.Selection{Path: path}); got != want {
			t.Fatalf("configDisplayPath(%q) = %q, want %q", path, got, want)
		}
	}
}
