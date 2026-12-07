package main

import (
	"slices"
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, root, directory, contents string) {
	t.Helper()
	path := filepath.Join(root, directory, "staticcheck.conf")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

// ruleLine returns the line that sets rule in the table that starts at
// header.
func ruleLine(t *testing.T, toml, header, rule string) string {
	t.Helper()
	start := strings.Index(toml, header)
	if start < 0 {
		t.Fatalf("missing %q in\n%s", header, toml)
	}
	table := toml[start + len(header):]
	if end := strings.Index(table, "\n["); end >= 0 {
		table = table[:end]
	}
	for _, line := range strings.Split(table, "\n") {
		if strings.HasPrefix(line, `"` + rule + `" = `) {
			return line
		}
	}
	return ""
}

func TestMigrateConfigUsesStaticcheckDefaults(t *testing.T) {
	t.Parallel()

	migration, err := MigrateConfig(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// SA1012 is on by default, so nil-context also checks tests, and that is
	// the only rule option.
	if !strings.HasPrefix(migration.TOML, "[lint.rules]\n") ||
		!strings.HasSuffix(
			migration.TOML,
			"\n\n[lint.rule-options.\"nil-context\"]\ninclude-tests = true\n",
		) ||
		strings.Count(migration.TOML, "rule-options") != 1 ||
		strings.Contains(migration.TOML, "overrides") ||
		len(migration.Notes) != 0 ||
		len(migration.Unmigrated) != 0 {
		t.Fatalf("default migration = %#v", migration)
	}
	for rule, want := range
		map[string]string{
			"single-case-select": `"warn"`,
			"identical-operands": `"warn"`,
			"unused-identifier": `"warn"`,
		} {
		if got := ruleLine(t, migration.TOML, "[lint.rules]\n", rule);
			got != `"` + rule + `" = ` + want {
			t.Errorf("%s line = %q", rule, got)
		}
	}
	// Every rule of a covered or partial check is listed once, beside the
	// one option line.
	states := ruleStates(map[string]bool{}, checks)
	if lines := strings.Count(migration.TOML, " = "); lines != len(states) + 1 {
		t.Fatalf("rule lines = %d, want %d", lines, len(states))
	}
}

func TestMigrateConfigFollowsChecksAndInheritance(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(
		t,
		root,
		".",
		"checks = [\"all\", \"-S1000\", \"-sa4*\"]\nhttp_status_code_whitelist = [\"200\", \"422\"]\n",
	)
	writeConfig(
		t,
		root,
		"service",
		"checks = [\"inherit\", \"SA4000\", \"-ST*\"]\ninitialisms = [\"ID\"]\n",
	)
	writeConfig(
		t,
		root,
		"service/internal",
		"checks = [\"inherit\", \"-SA4000\"]\ndot_import_whitelist = [\"example.com/dsl\"]\n",
	)
	writeConfig(t, root, "other", "checks = [\"SA4000\"]\n")
	migration, err := MigrateConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	rules := "[lint.rules]\n"
	for rule, want := range
		map[string]string{
			"single-case-select": `"off"`,
			"identical-operands": `"off"`,
			"double-negation": `"off"`,
			"manual-copy-loop": `"warn"`,
			"http-status-literal": `"warn"`,
		} {
		if got := ruleLine(t, migration.TOML, rules, rule);
			got != `"` + rule + `" = ` + want {
			t.Errorf("root %s line = %q", rule, got)
		}
	}
	if !strings.Contains(
		migration.TOML,
		"[lint.rule-options.\"http-status-literal\"]\nallowed-codes = [\"200\", \"422\"]\n",
	) {
		t.Fatalf("migration lacks the status code options:\n%s", migration.TOML)
	}
	// Overrides are ordered by depth so a deeper one applies last, and each
	// lists what differs from its nearest configured parent.
	service := "[[lint.overrides]]\npaths = [\"service/**\"]\n\n[lint.overrides.rules]\n"
	internal := "[[lint.overrides]]\npaths = [\"service/internal/**\"]\n\n[lint.overrides.rules]\n"
	other := "[[lint.overrides]]\npaths = [\"other/**\"]\n\n[lint.overrides.rules]\n"
	if !(strings.Index(migration.TOML, other) < strings.Index(migration.TOML, service) &&
		strings.Index(migration.TOML, service) < strings.Index(migration.TOML, internal)) {
		t.Fatalf("override order:\n%s", migration.TOML)
	}
	for _, want := range
		[]struct {
			header, rule, line string
		}{
			{service, "identical-operands", `"identical-operands" = "warn"`},
			{service, "http-status-literal", `"http-status-literal" = "off"`},
			{service, "single-case-select", ""},
			{internal, "identical-operands", `"identical-operands" = "off"`},
			{internal, "http-status-literal", ""},
			{other, "identical-operands", `"identical-operands" = "warn"`},
			{other, "manual-copy-loop", `"manual-copy-loop" = "off"`},
		} {
		if got := ruleLine(t, migration.TOML, want.header, want.rule); got != want.line {
			t.Errorf(
				"%s %s line = %q, want %q",
				strings.Split(want.header, "\n")[1],
				want.rule,
				got,
				want.line,
			)
		}
	}
	// ST* is off in service and below, so its initialisms and
	// dot_import_whitelist need no option and report nothing.
	var wantNotes []string
	// S1000 is disabled at the root, but elaborate-sleep also ports S1037.
	wantUnmigrated := []string{
		"staticcheck.conf: elaborate-sleep stays on for S1037 and also reports the disabled S1000",
	}
	if !reflect.DeepEqual(migration.Notes, wantNotes) ||
		!reflect.DeepEqual(migration.Unmigrated, wantUnmigrated) {
		t.Fatalf("notes = %#v, unmigrated = %#v", migration.Notes, migration.Unmigrated)
	}
}

func TestMigrateConfigReportsWhatGlippyCannotExpress(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, ".", "http_status_code_whitelist = [\"200\"]\n")
	writeConfig(t, root, "api", "http_status_code_whitelist = [\"inherit\", \"422\"]\n")
	if err := os.WriteFile(
		filepath.Join(root, "api", "api.go"),
		[]byte("package api\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	migration, err := MigrateConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(
		migration.Unmigrated,
		[]string{
			"api/staticcheck.conf: http_status_code_whitelist differs from the module root's, and Glippy rule options apply to the whole module",
		},
	) ||
		strings.Contains(migration.TOML, "overrides") {
		t.Fatalf("migration = %#v", migration)
	}
}

func TestMigrateConfigRejectsInvalidFiles(t *testing.T) {
	t.Parallel()

	for name, contents := range
		map[string]string{"bad toml": "checks = [\n", "wrong type": "checks = \"all\"\n"} {
		root := t.TempDir()
		writeConfig(t, root, ".", contents)
		if _, err := MigrateConfig(root); err == nil {
			t.Errorf("%s: MigrateConfig() error = nil", name)
		}
	}
	if _, err := MigrateConfig(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("MigrateConfig(missing) error = nil")
	}
}

func TestMigrateConfigNotesWhatStaticcheckIgnores(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(
		t,
		root,
		".",
		"unknown = true\nhttp_status_code_whitelist = [\"0404\", \"OK\", \"422\", \"200\", \"422\"]\n",
	)
	migration, err := MigrateConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	wantNotes := []string{
		"staticcheck.conf: http_status_code_whitelist entry \"0404\" is not a decimal status code and never matches, as in Staticcheck",
		"staticcheck.conf: http_status_code_whitelist entry \"OK\" is not a decimal status code and never matches, as in Staticcheck",
		"staticcheck.conf: unknown is not a Staticcheck setting and is ignored, as Staticcheck ignores it",
	}
	if !reflect.DeepEqual(migration.Notes, wantNotes) ||
		!strings.Contains(migration.TOML, "allowed-codes = [\"200\", \"422\"]\n") {
		t.Fatalf("migration = %#v", migration)
	}
}

func TestMigrateConfigReportsSharedRulesAndSetsParityOptions(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, ".", "checks = [\"inherit\", \"ST1021\", \"-SA5009\"]\n")
	writeConfig(t, root, "docs", "checks = [\"inherit\", \"ST1020\", \"ST1022\"]\n")
	migration, err := MigrateConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	var gotRules []string
	for _, line := range migration.Unmigrated {
		gotRules = append(gotRules, strings.SplitN(line, " stays on", 2)[0])
	}
	if !reflect.DeepEqual(
		gotRules,
		[]string{
			"staticcheck.conf: exported-api-documentation",
			"staticcheck.conf: printf-arguments",
		},
	) {
		t.Fatalf("unmigrated = %#v", migration.Unmigrated)
	}
	if !strings.Contains(
		migration.TOML,
		"[lint.rule-options.\"exported-api-documentation\"]\nrequire-documentation = false\ninclude-members = false\ninclude-main = true\n",
	) {
		t.Fatalf("migration lacks the parity options:\n%s", migration.TOML)
	}
	// Without SA1012, nil-context needs no option.
	noContextRoot := t.TempDir()
	writeConfig(t, noContextRoot, ".", "checks = [\"inherit\", \"-SA1012\"]\n")
	noContext, err := MigrateConfig(noContextRoot)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(noContext.TOML, "nil-context\"]") {
		t.Fatalf("migration without SA1012 sets nil-context options:\n%s", noContext.TOML)
	}
	// Rule options apply module-wide, so SA1012 enabled only in a
	// subdirectory still sets include-tests.
	subdirectoryRoot := t.TempDir()
	writeConfig(t, subdirectoryRoot, ".", "checks = [\"inherit\", \"-SA1012\"]\n")
	writeConfig(t, subdirectoryRoot, "svc", "checks = [\"inherit\", \"SA1012\"]\n")
	subdirectory, err := MigrateConfig(subdirectoryRoot)
	if err != nil {
		t.Fatal(err)
	}
	if got := ruleLine(t, subdirectory.TOML, "[lint.rules]\n", "nil-context");
		got != `"nil-context" = "off"` ||
			!strings.Contains(subdirectory.TOML, "paths = [\"svc/**\"]") ||
			!strings.Contains(
				subdirectory.TOML[strings.Index(
					subdirectory.TOML,
					"paths = [\"svc/**\"]",
				):],
				`"nil-context" = "warn"`,
			) ||
			!strings.Contains(
				subdirectory.TOML,
				"[lint.rule-options.\"nil-context\"]\ninclude-tests = true\n",
			) {
		t.Fatalf("migration with SA1012 only in svc:\n%s", subdirectory.TOML)
	}
	// Without any documentation check the options are left out.
	plain, err := MigrateConfig(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain.TOML, "exported-api-documentation\"]") {
		t.Fatalf("default migration sets parity options:\n%s", plain.TOML)
	}
}

func TestMigrateConfigSkipsDirectoriesStaticcheckDoesNotLint(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for _, directory := range []string{"testdata", "vendor/x", ".git", "_old", "nested"} {
		writeConfig(t, root, directory, "checks = [\"-all\"]\n")
	}
	if err := os.WriteFile(
		filepath.Join(root, "nested", "go.mod"),
		[]byte("module nested\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	writeConfig(t, root, "odd[1]", "checks = [\"inherit\", \"-SA4000\"]\n")
	writeConfig(
		t,
		root,
		"same",
		"http_status_code_whitelist = [\"500\", \"404\", \"400\", \"200\"]\n",
	)
	writeConfig(
		t,
		root,
		"quiet",
		"checks = [\"inherit\", \"-ST1013\"]\nhttp_status_code_whitelist = [\"422\"]\n",
	)
	migration, err := MigrateConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(migration.TOML, "testdata") ||
		strings.Contains(migration.TOML, "vendor") ||
		strings.Contains(migration.TOML, "nested") ||
		strings.Contains(migration.TOML, "\"odd[1]") ||
		strings.Contains(migration.TOML, "same/**") ||
		!strings.Contains(migration.TOML, "paths = [\"quiet/**\"]") {
		t.Fatalf("migration TOML:\n%s", migration.TOML)
	}
	// A reordered default list is no change, and a different list is fine
	// where http-status-literal is off.
	if !reflect.DeepEqual(
		migration.Unmigrated,
		[]string{
			"odd[1]/staticcheck.conf: the directory name cannot be written as a Glippy path pattern",
		},
	) {
		t.Fatalf("unmigrated = %#v", migration.Unmigrated)
	}
}

func TestRunConfigCommand(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, ".", "initialisms = [\"ID\"]\nunknown = 1\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"config", root}, &stdout, &stderr);
		code != 0 ||
			!strings.HasPrefix(stdout.String(), "[lint.rules]\n") ||
			!strings.Contains(
				stdout.String(),
				"[lint.rule-options.\"identifier-naming\"]\ninitialisms = [\"ID\"]\n",
			) ||
			stderr.String() !=
				"note: staticcheck.conf: unknown is not a Staticcheck setting and is ignored, as Staticcheck ignores it\n" {
		t.Fatalf("run(config) = %d, %q, %q", code, stdout.String(), stderr.String())
	}
	writeConfig(t, root, "api", "http_status_code_whitelist = [\"422\"]\n")
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"config", root}, &stdout, &stderr);
		code != 1 ||
			!strings.Contains(stderr.String(), "not migrated: api/staticcheck.conf") {
		t.Fatalf("run(config, unmigrated) = %d, %q", code, stderr.String())
	}
	if code := run([]string{"config"}, &stdout, &stderr); code != 2 {
		t.Fatalf("run(config) without a directory = %d", code)
	}
}

func TestMigrateConfigWithoutARootFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, "legacy", "checks = [\"inherit\", \"-S1000\"]\n")
	migration, err := MigrateConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	override := "[[lint.overrides]]\npaths = [\"legacy/**\"]\n\n[lint.overrides.rules]\n"
	if got := ruleLine(t, migration.TOML, "[lint.rules]\n", "single-case-select");
		got != `"single-case-select" = "warn"` {
		t.Fatalf("root single-case-select line = %q", got)
	}
	if got := ruleLine(t, migration.TOML, override, "single-case-select");
		got != `"single-case-select" = "off"` {
		t.Fatalf("legacy single-case-select line = %q", got)
	}
}

func TestMigrateConfigReportsUnreadableFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(t, root, ".", "checks = [\"all\"]\n")
	path := filepath.Join(root, "staticcheck.conf")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err == nil {
		t.Skip("the file stays readable, as for the root user")
	}
	if _, err := MigrateConfig(root); err == nil {
		t.Fatal("MigrateConfig(unreadable) error = nil")
	}
}

func TestMigrateConfigComparesStatusCodesWithTheRoot(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(
		t,
		root,
		"x",
		"checks = [\"inherit\", \"-ST1013\"]\nhttp_status_code_whitelist = [\"422\"]\n",
	)
	writeConfig(t, root, "x/y", "checks = [\"inherit\", \"ST1013\"]\n")
	migration, err := MigrateConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(
		migration.Unmigrated,
		[]string{
			"x/y/staticcheck.conf: http_status_code_whitelist differs from the module root's, and Glippy rule options apply to the whole module",
		},
	) {
		t.Fatalf("unmigrated = %#v", migration.Unmigrated)
	}
}

func TestMigrateConfigReportsChildMixesAndChildOnlyOptions(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(
		t,
		root,
		"child",
		"checks = [\"inherit\", \"-S1000\", \"ST1020\", \"ST1021\", \"ST1022\"]\n",
	)
	migration, err := MigrateConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(
		migration.Unmigrated,
		[]string{
			"child/staticcheck.conf: elaborate-sleep stays on for S1037 and also reports the disabled S1000",
		},
	) {
		t.Fatalf("unmigrated = %#v", migration.Unmigrated)
	}
	if got := ruleLine(t, migration.TOML, "[lint.rules]\n", "exported-api-documentation");
		got != `"exported-api-documentation" = "off"` ||
			!strings.Contains(
				migration.TOML,
				"[lint.rule-options.\"exported-api-documentation\"]\n",
			) {
		t.Fatalf("migration TOML:\n%s", migration.TOML)
	}
}

func TestMigrateConfigMapsInitialismsAndDotImports(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeConfig(
		t,
		root,
		".",
		"checks = [\"inherit\", \"ST1003\"]\ninitialisms = [\"inherit\", \"GRPC\"]\ndot_import_whitelist = [\"example.com/dsl\", \"example.com/dsl\"]\n",
	)
	writeConfig(t, root, "same", "initialisms = [\"inherit\", \"ID\"]\n")
	writeConfig(t, root, "apis", "initialisms = [\"API\"]\n")
	writeConfig(t, root, "dsl", "dot_import_whitelist = [\"example.com/other\"]\n")
	writeConfig(
		t,
		root,
		"quiet",
		"checks = [\"inherit\", \"-ST1001\", \"-ST1003\"]\ninitialisms = []\ndot_import_whitelist = []\n",
	)
	migration, err := MigrateConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	initialisms := tomlStrings(
		distinctSorted(append(slices.Clone(defaultStaticcheckConfig.Initialisms), "GRPC")),
	)
	for _, want := range
		[]string{
			"[lint.rule-options.\"dot-import\"]\nallowed-imports = [\"example.com/dsl\"]\n",
			"[lint.rule-options.\"identifier-naming\"]\ninitialisms = " +
				initialisms +
				"\n",
		} {
		if !strings.Contains(migration.TOML, want) {
			t.Fatalf("migration lacks %q:\n%s", want, migration.TOML)
		}
	}
	if strings.Contains(migration.TOML, "http-status-literal\"]\nallowed-codes") {
		t.Fatalf("migration sets default status codes:\n%s", migration.TOML)
	}
	if !reflect.DeepEqual(
		migration.Unmigrated,
		[]string{
			"apis/staticcheck.conf: initialisms differs from the module root's, and Glippy rule options apply to the whole module",
			"dsl/staticcheck.conf: dot_import_whitelist differs from the module root's, and Glippy rule options apply to the whole module",
		},
	) {
		t.Fatalf("unmigrated = %#v", migration.Unmigrated)
	}
}
