package analysis

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestPackageBuildReportsUnreadableEmbedInput(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("pkg.go", "package pkg\n")
	write("locked/inner/file.txt", "file")
	write("closed/inner/file.txt", "file")
	if err := os.Symlink(filepath.Join(root, "missing"), filepath.Join(root, "dangling"));
		err != nil {
		t.Fatal(err)
	}
	// locked/inner can be searched but not listed, so the walk's read
	// fails; closed/inner can be neither, so the go.mod check fails.
	if err := os.Chmod(filepath.Join(root, "locked", "inner"), 0o100); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "closed", "inner"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			_ = os.Chmod(filepath.Join(root, "locked", "inner"), 0o700)
			_ = os.Chmod(filepath.Join(root, "closed", "inner"), 0o700)
		},
	)
	source := filepath.Join(root, "pkg.go")
	for _, test := range
		[]struct {
			name string
			pkg *packages.Package
			message string
		}{
			{
				"no sources",
				&packages.Package{
					ID: "p",
					EmbedPatterns: []string{filepath.Join(root, "x")},
				},
				"no source files",
			},
			{
				"relative pattern",
				&packages.Package{
					ID: "p",
					GoFiles: []string{source},
					EmbedPatterns: []string{"relative"},
				},
				"relative",
			},
			{
				"bad glob",
				&packages.Package{
					ID: "p",
					GoFiles: []string{source},
					EmbedPatterns: []string{filepath.Join(root, "[")},
				},
				"syntax error in pattern",
			},
			{
				"dangling link",
				&packages.Package{
					ID: "p",
					GoFiles: []string{source},
					EmbedPatterns: []string{filepath.Join(root, "dangl*")},
				},
				"dangling",
			},
			{
				"unreadable directory",
				&packages.Package{
					ID: "p",
					GoFiles: []string{source},
					EmbedPatterns: []string{filepath.Join(root, "locked")},
				},
				"locked/inner",
			},
			{
				"unsearchable directory",
				&packages.Package{
					ID: "p",
					GoFiles: []string{source},
					EmbedPatterns: []string{filepath.Join(root, "closed")},
				},
				"closed/inner",
			},
		} {
		build, err := packageBuild(test.pkg)
		if err == nil ||
			!strings.Contains(err.Error(), test.message) ||
			build.Module != "" {
			t.Fatalf("%s: packageBuild = %#v, %v", test.name, build, err)
		}
	}
	build, err := packageBuild(
		&packages.Package{
			ID: "p",
			Module: &packages.Module{Path: "example.com/p"},
			Imports: map[string]*packages.Package{
				"example.com/plain": {
					Module: &packages.Module{Path: "example.com/plain"},
				},
				"fmt": {},
				"example.com/pinned": {
					Module: &packages.Module{
						Path: "example.com/pinned",
						Replace: &packages.Module{
							Path: "example.com/fork",
							Version: "v1.0.0",
						},
					},
				},
				"example.com/z": {
					Module: &packages.Module{
						Path: "example.com/z",
						Replace: &packages.Module{Path: "../z"},
					},
				},
				"example.com/a": {
					Module: &packages.Module{
						Path: "example.com/a",
						Replace: &packages.Module{Path: "./a"},
					},
				},
			},
		},
	)
	if err != nil ||
		build.Module != "example.com/p" ||
		len(build.LocalReplacements) != 2 ||
		build.LocalReplacements[0].ImportPath != "example.com/a" ||
		build.LocalReplacements[1].Directory != "../z" {
		t.Fatalf("packageBuild replacements = %#v, %v", build, err)
	}
}

func TestPackageSelectionRejectsUnreadableEmbedInput(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	source := filepath.Join(root, "pkg.go")
	if err := os.WriteFile(source, []byte("package pkg\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := addPackageSelectionComponents(
		func(cache.Component) error {
			return nil
		},
		PackageLoadOptions{Dir: root},
		[]*packages.Package{
			{
				ID: "p",
				GoFiles: []string{source},
				EmbedPatterns: []string{filepath.Join(root, "[")},
			},
		},
		newPackageBuildMemo(),
		nil,
	)
	if err == nil || !strings.Contains(err.Error(), "syntax error in pattern") {
		t.Fatalf("addPackageSelectionComponents = %v", err)
	}
}

func TestPackageRulesAbstainWithoutBuildFacts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for name, content := range
		map[string]string{
			"go.mod": "module example.com/site\n\ngo 1.25.0\n",
			"site.go": "package site\n\nimport \"embed\"\n\n//go:embed static\nvar content embed.FS\n",
			"static/.env": "secret",
			"static/index.html": "index",
		} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := LoadPackages(
		t.Context(),
		PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Requirement: rules.RequireTypes,
			ModuleMode: ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(rules.NewEmbedDropsDotfilesRule())
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(
		rules.PresetCorrectness,
		map[string]rules.Severity{"embed-drops-dotfiles": rules.SeverityWarn},
	)
	if err != nil {
		t.Fatal(err)
	}
	// Seed the memo with a failure, as when the package tree cannot be read.
	for _, pkg := range loaded.Packages {
		loaded.builds.entries[pkg] = packageBuildEntry{err: errors.New("unreadable")}
	}
	diagnostics, abstentions, err := runTypes(t.Context(), loaded, registry, selection)
	if err != nil ||
		len(diagnostics) != 0 ||
		len(abstentions) != 1 ||
		abstentions[0].RuleID != "embed-drops-dotfiles" {
		t.Fatalf("runTypes = %#v, %#v, %v", diagnostics, abstentions, err)
	}
	build, err := loaded.builds.get(loaded.Packages[0])
	if err == nil || build.Module != "" {
		t.Fatalf("memoized failure = %#v, %v", build, err)
	}
}

func TestPackageSessionReloadSharesBuildFacts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	sitePath := filepath.Join(root, "site.go")
	original := "package site\n\nimport \"embed\"\n\n//go:embed static\nvar content embed.FS\n"
	if err := os.MkdirAll(filepath.Join(root, "static"), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, content := range
		map[string]string{
			filepath.Join(root, "go.mod"): "module example.com/site\n\ngo 1.25.0\n",
			sitePath: original,
			filepath.Join(root, "static", ".env"): "secret",
			filepath.Join(root, "static", "index.html"): "index",
		} {
		writePackageSessionFixture(t, path, content)
	}
	session := NewPackageSession()
	options := PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		Requirement: rules.RequireTypes,
		ModuleMode: ModuleReadonly,
	}
	if _, err := session.load(t.Context(), "1.25", options); err != nil {
		t.Fatal(err)
	}
	options.Overlay = map[string][]byte{sitePath: []byte(original + "\nvar _ = 1\n")}
	loaded, err := session.load(t.Context(), "1.25", options)
	if err != nil {
		t.Fatal(err)
	}
	if statistics := session.Statistics(); statistics.IncrementalLoads != 1 {
		t.Fatalf("session statistics = %#v, want an incremental reload", statistics)
	}
	if loaded.builds == nil {
		t.Fatal("reloaded packages have no build memo")
	}
	if err := addPackageSelectionComponents(
		func(cache.Component) error {
			return nil
		},
		options,
		loaded.Packages,
		loaded.builds,
		nil,
	);
		err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(rules.NewEmbedDropsDotfilesRule())
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(
		rules.PresetCorrectness,
		map[string]rules.Severity{"embed-drops-dotfiles": rules.SeverityWarn},
	)
	if err != nil {
		t.Fatal(err)
	}
	diagnostics, _, err := runTypes(t.Context(), loaded, registry, selection)
	if err != nil || len(diagnostics) != 1 {
		t.Fatalf("runTypes = %#v, %v", diagnostics, err)
	}
	if loaded.builds.walks != len(loaded.Packages) {
		t.Fatalf(
			"walks = %d for %d packages, want one each",
			loaded.builds.walks,
			len(loaded.Packages),
		)
	}
}
