package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/config"
)

func TestDiscoverSelectsConfigurationAtNearestProjectBoundary(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "go.mod"))
	configurationPath := filepath.Join(root, config.Filename)
	writeTestFile(t, configurationPath)
	inputPath := filepath.Join(root, "pkg", "source.go")
	writeTestFile(t, inputPath)

	selection, err := config.Discover(inputPath, "")
	if err != nil {
		t.Fatal(err)
	}
	if selection.Root != root || selection.Path != configurationPath || selection.Explicit {
		t.Fatalf("Discover() = %#v, want root and configuration at %q", selection, root)
	}
}

func TestDiscoverSupportsOneWindowOfLegacyConfigurationCompatibility(t *testing.T) {
	t.Parallel()

	t.Run(
		"legacy fallback",
		func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeTestFile(t, filepath.Join(root, "go.mod"))
			legacyPath := filepath.Join(root, config.LegacyFilename)
			writeTestFile(t, legacyPath)
			inputPath := filepath.Join(root, "source.go")
			writeTestFile(t, inputPath)

			selection, err := config.Discover(inputPath, "")
			if err != nil {
				t.Fatal(err)
			}
			if selection.Path != legacyPath {
				t.Fatalf(
					"Discover() path = %q, want legacy fallback %q",
					selection.Path,
					legacyPath,
				)
			}
		},
	)

	t.Run(
		"canonical and legacy conflict",
		func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeTestFile(t, filepath.Join(root, "go.mod"))
			writeTestFile(t, filepath.Join(root, config.Filename))
			writeTestFile(t, filepath.Join(root, config.LegacyFilename))
			inputPath := filepath.Join(root, "source.go")
			writeTestFile(t, inputPath)

			_, err := config.Discover(inputPath, "")
			if err == nil ||
				!strings.Contains(err.Error(), "both .glippy.toml and .gox.toml") {
				t.Fatalf(
					"Discover() error = %v, want deterministic identity conflict",
					err,
				)
			}
		},
	)

	t.Run(
		"explicit selection bypasses automatic conflict",
		func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeTestFile(t, filepath.Join(root, "go.mod"))
			canonicalPath := filepath.Join(root, config.Filename)
			writeTestFile(t, canonicalPath)
			writeTestFile(t, filepath.Join(root, config.LegacyFilename))
			inputPath := filepath.Join(root, "source.go")
			writeTestFile(t, inputPath)

			selection, err := config.Discover(inputPath, canonicalPath)
			if err != nil {
				t.Fatal(err)
			}
			if selection.Path != canonicalPath || !selection.Explicit {
				t.Fatalf(
					"Discover() = %#v, want exact explicit canonical path",
					selection,
				)
			}
		},
	)
}

func TestDiscoverSearchesForConfigurationOnlyAtOrAboveBoundary(t *testing.T) {
	t.Parallel()

	repositoryRoot := t.TempDir()
	if err := os.Mkdir(filepath.Join(repositoryRoot, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	repositoryConfiguration := filepath.Join(repositoryRoot, config.Filename)
	writeTestFile(t, repositoryConfiguration)
	moduleRoot := filepath.Join(repositoryRoot, "module")
	writeTestFile(t, filepath.Join(moduleRoot, "go.mod"))
	inputPath := filepath.Join(moduleRoot, "nested", "source.go")
	writeTestFile(t, inputPath)
	writeTestFile(t, filepath.Join(filepath.Dir(inputPath), config.Filename))

	selection, err := config.Discover(inputPath, "")
	if err != nil {
		t.Fatal(err)
	}
	if selection.Root != moduleRoot || selection.Path != repositoryConfiguration {
		t.Fatalf(
			"Discover() = %#v, want module root with repository configuration",
			selection,
		)
	}
}

func TestDiscoverUsesExplicitConfigurationWithoutAutomaticSelection(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "go.mod"))
	writeTestFile(t, filepath.Join(root, config.Filename))
	inputPath := filepath.Join(root, "pkg", "source.go")
	writeTestFile(t, inputPath)
	explicitPath := filepath.Join(root, "policy", "selected.toml")
	writeTestFile(t, explicitPath)

	selection, err := config.Discover(inputPath, explicitPath)
	if err != nil {
		t.Fatal(err)
	}
	if selection.Root != root || selection.Path != explicitPath || !selection.Explicit {
		t.Fatalf("Discover() = %#v, want exact explicit configuration", selection)
	}
}

func TestDiscoverUsesExplicitConfigurationWithoutProjectBoundary(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	inputPath := filepath.Join(directory, "source.go")
	writeTestFile(t, inputPath)
	explicitPath := filepath.Join(directory, "selected.toml")
	writeTestFile(t, explicitPath)

	selection, err := config.Discover(inputPath, explicitPath)
	if err != nil {
		t.Fatal(err)
	}
	if selection.Root != "" || selection.Path != explicitPath || !selection.Explicit {
		t.Fatalf("Discover() = %#v, want boundary-free explicit configuration", selection)
	}
}

func TestDiscoverDoesNotSelectConfigurationWithoutProjectBoundary(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	writeTestFile(t, filepath.Join(directory, config.Filename))
	inputPath := filepath.Join(directory, "nested", "source.go")
	writeTestFile(t, inputPath)

	selection, err := config.Discover(inputPath, "")
	if err != nil {
		t.Fatal(err)
	}
	if selection != (config.Selection{}) {
		t.Fatalf("Discover() = %#v, want no project selection", selection)
	}
}

func TestDiscoverRecognizesModuleWorkspaceAndRepositoryBoundaries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		marker string
		directory bool
	}{
		{name: "module", marker: "go.mod"},
		{name: "workspace", marker: "go.work"},
		{name: "repository directory", marker: ".git", directory: true},
		{name: "worktree file", marker: ".git"},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				root := t.TempDir()
				markerPath := filepath.Join(root, test.marker)
				if test.directory {
					if err := os.Mkdir(markerPath, 0o755); err != nil {
						t.Fatal(err)
					}
				} else {
					writeTestFile(t, markerPath)
				}
				configurationPath := filepath.Join(root, config.Filename)
				writeTestFile(t, configurationPath)
				inputPath := filepath.Join(root, "nested", "source.go")
				writeTestFile(t, inputPath)

				selection, err := config.Discover(inputPath, "")
				if err != nil {
					t.Fatal(err)
				}
				if selection.Root != root || selection.Path != configurationPath {
					t.Fatalf(
						"Discover() = %#v, want boundary %q",
						selection,
						root,
					)
				}
			},
		)
	}
}

func TestDiscoverRejectsUnusableInputAndConfigurationPaths(t *testing.T) {
	t.Parallel()

	t.Run(
		"missing input",
		func(t *testing.T) {
			t.Parallel()
			if _, err := config.Discover(filepath.Join(t.TempDir(), "missing.go"), "");
				err == nil {
				t.Fatal("Discover() error = nil, want missing-input failure")
			}
		},
	)

	t.Run(
		"missing explicit configuration",
		func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeTestFile(t, filepath.Join(root, "go.mod"))
			inputPath := filepath.Join(root, "source.go")
			writeTestFile(t, inputPath)
			if _, err := config.Discover(
				inputPath,
				filepath.Join(root, "missing.toml"),
			);
				err == nil {
				t.Fatal(
					"Discover() error = nil, want missing-configuration failure",
				)
			}
		},
	)

	t.Run(
		"configuration directory",
		func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeTestFile(t, filepath.Join(root, "go.mod"))
			if err := os.Mkdir(filepath.Join(root, config.Filename), 0o755);
				err != nil {
				t.Fatal(err)
			}
			inputPath := filepath.Join(root, "source.go")
			writeTestFile(t, inputPath)
			if _, err := config.Discover(inputPath, ""); err == nil {
				t.Fatal(
					"Discover() error = nil, want non-file configuration failure",
				)
			}
		},
	)
}

func TestDiscoverFileContextUsesNonexistentEditorPath(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "go.mod"))
	configurationPath := filepath.Join(root, config.Filename)
	writeTestFile(t, configurationPath)
	inputPath := filepath.Join(root, "new", "source.go")

	selection, err := config.DiscoverFileContext(inputPath, "")
	if err != nil {
		t.Fatal(err)
	}
	if selection.Root != root || selection.Path != configurationPath {
		t.Fatalf("DiscoverFileContext() = %#v, want editor path context", selection)
	}
}

func TestDiscoverFileContextRejectsDirectory(t *testing.T) {
	t.Parallel()

	if _, err := config.DiscoverFileContext(t.TempDir(), ""); err == nil {
		t.Fatal("DiscoverFileContext() error = nil, want directory rejection")
	}
}

func writeTestFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("version = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// writeWorkspaceTree writes the space-separated entries of tree below
// workspace: "dir/" is a directory, "name=use1,use2" a workspace file using
// those directories ("name=!" is malformed), and any other name a Glippy
// configuration. WORKSPACE in a use is the workspace path.
func writeWorkspaceTree(t *testing.T, workspace, tree string) {
	t.Helper()
	for _, entry := range strings.Fields(tree) {
		name, uses, isWorkspace := strings.Cut(entry, "=")
		path := filepath.Join(workspace, filepath.FromSlash(name))
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		writeTestFile(t, path)
		contents := "use (\n"
		if uses != "!" {
			uses = strings.ReplaceAll(uses, "WORKSPACE", filepath.ToSlash(workspace))
			contents = "go 1.26.0\n\nuse (\n\t" +
				strings.ReplaceAll(uses, ",", "\n\t") +
				"\n)\n"
		}
		if !isWorkspace {
			continue
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestDiscoverSelectsWorkspaceBaselineRootForMemberModule covers the
// baseline root of a module below a go.work: the go.work directory when it
// uses the module and nothing between them scopes the module on its own,
// while Root stays at the module.
func TestDiscoverSelectsWorkspaceBaselineRootForMemberModule(t *testing.T) {
	const legacy = " a/" + config.LegacyFilename
	// tree also takes "module:dir" (default "a"), "GOWORK:value", and
	// "explicit:path" settings. want is the baseline root and configuration
	// relative to the workspace, or "error:text".
	tests := []struct {
		name, tree, want string
	}{
		{"workspace configuration", "go.work=./a .glippy.toml", ". .glippy.toml"},
		{"use with a trailing separator", "go.work=./b,a/", "."},
		{"use by absolute path", "go.work=WORKSPACE/a", "."},
		{
			"member configuration",
			"go.work=./a .glippy.toml a/.glippy.toml",
			"a a/.glippy.toml",
		},
		{"member legacy configuration", "go.work=./a" + legacy, "a" + legacy},
		{
			"intermediate configuration",
			"go.work=./mid/a mid/.glippy.toml module:mid/a",
			"mid/a mid/.glippy.toml",
		},
		{"intermediate repository", "go.work=./mid/a mid/.git/ module:mid/a", "mid/a"},
		{"member repository", "go.work=./a a/.git/", "a"},
		{
			"nested workspace uses member",
			"go.work=./mid/a mid/go.work=./a module:mid/a",
			"mid",
		},
		{
			"nested workspace skips member",
			"go.work=./mid/a mid/go.work=./b module:mid/a",
			"mid/a",
		},
		{"unused module", "go.work=./b", "a"},
		{"module is a workspace", "go.work=./a a/go.work=.", "a"},
		{"GOWORK off", "go.work=./a GOWORK:off", "a"},
		{"GOWORK file", "go.work=./b dev.work=./a GOWORK:WORKSPACE/dev.work", "."},
		{
			"GOWORK elsewhere",
			"go.work=./a o/dev.work=../a GOWORK:WORKSPACE/o/dev.work",
			"a",
		},
		{
			"GOWORK missing",
			"go.work=./a GOWORK:WORKSPACE/missing.work",
			"error:read workspace",
		},
		{"GOWORK relative", "go.work=./a GOWORK:dev.work", "error:not an absolute path"},
		{
			"explicit configuration",
			"go.work=./a .glippy.toml explicit:.glippy.toml" + legacy,
			"a .glippy.toml",
		},
		{
			"conflicting configurations",
			"go.work=./a .glippy.toml" + legacy,
			"error:both .glippy.toml",
		},
		{"malformed workspace", "go.work=!", "error:parse workspace"},
		{"unreadable workspace", "go.work/", "error:read workspace"},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				workspace := t.TempDir()
				settings := map[string]string{"module": "a"}
				tree := make([]string, 0)
				for _, entry := range strings.Fields(test.tree) {
					key, value, found := strings.Cut(entry, ":")
					if !found {
						tree = append(tree, entry)
						continue
					}
					settings[key] = strings.ReplaceAll(
						value,
						"WORKSPACE",
						workspace,
					)
				}
				writeWorkspaceTree(t, workspace, strings.Join(tree, " "))
				module := filepath.Join(
					workspace,
					filepath.FromSlash(settings["module"]),
				)
				writeTestFile(t, filepath.Join(module, "go.mod"))
				inputPath := filepath.Join(module, "pkg", "source.go")
				writeTestFile(t, inputPath)
				t.Setenv("GOWORK", settings["GOWORK"])
				explicit := ""
				if settings["explicit"] != "" {
					explicit = filepath.Join(workspace, settings["explicit"])
				}
				wantErr, wantsErr := strings.CutPrefix(test.want, "error:")
				wantRoot, wantPath, _ := strings.Cut(test.want, " ")
				want := filepath.Join(workspace, filepath.FromSlash(wantRoot))
				if wantPath != "" {
					wantPath = filepath.Join(
						workspace,
						filepath.FromSlash(wantPath),
					)
				}
				for _, discover := range
					[]func(
						string,
						string,
					) (
						config.Selection,
						error,
					){config.Discover, config.DiscoverFileContext} {
					selection, err := discover(inputPath, explicit)
					if wantsErr {
						if err == nil ||
							!strings.Contains(err.Error(), wantErr) ||
							errors.Is(err, config.ErrWorkspace) !=
								(wantErr == "parse workspace") {
							t.Fatalf(
								"discover() error = %v, want %q",
								err,
								wantErr,
							)
						}
						continue
					}
					if err != nil ||
						selection.Root != module ||
						selection.BaselineRoot != want ||
						selection.PolicyRoot() != want ||
						selection.Path != wantPath {
						t.Fatalf(
							"discover() = %#v, %v, want %q",
							selection,
							err,
							test.want,
						)
					}
				}
			},
		)
	}
}

func TestDiscoverReportsWorkspaceMarkerInspectionFailure(t *testing.T) {
	workspace := t.TempDir()
	writeWorkspaceTree(t, workspace, "go.work=./a")
	writeTestFile(t, filepath.Join(workspace, "a", "go.mod"))
	inputPath := filepath.Join(workspace, "a", "source.go")
	writeTestFile(t, inputPath)
	restore := config.ReplaceWorkspaceInspection(
		func(string) (os.FileInfo, error) {
			return nil, os.ErrPermission
		},
	)
	defer restore()

	_, err := config.Discover(inputPath, "")
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("Discover() error = %v, want inspection failure", err)
	}
}

func TestSelectionPolicyRootDefaultsToRoot(t *testing.T) {
	t.Parallel()

	if root := (config.Selection{Root: "root"}).PolicyRoot(); root != "root" {
		t.Fatalf("PolicyRoot() = %q, want root", root)
	}
}
