package config_test

import (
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

// TestDiscoverSelectsWorkspaceRootForMemberModule covers a module that a
// go.work above it uses: its files share the workspace root, and so the
// baseline path and keys, of glippy check run from the workspace root.
func TestDiscoverSelectsWorkspaceRootForMemberModule(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// files maps paths below the workspace to their contents; "" writes
		// a Glippy configuration, a name ending in "/" creates a directory,
		// and WORKSPACE in contents is the workspace path.
		files map[string]string
		// wantRoot and wantPath are relative to the workspace; wantPath ""
		// expects no configuration.
		wantRoot string
		wantPath string
		wantErr string
	}{
		{
			name: "member with workspace configuration",
			files: map[string]string{
				"go.work": "go 1.26.0\n\nuse ./a\n",
				config.Filename: "",
			},
			wantRoot: ".",
			wantPath: config.Filename,
		},
		{
			name: "member listed with a trailing separator in a use block",
			files: map[string]string{"go.work": "go 1.26.0\n\nuse (\n\t./b\n\ta/\n)\n"},
			wantRoot: ".",
		},
		{
			name: "member listed by absolute path",
			files: map[string]string{"go.work": "go 1.26.0\n\nuse WORKSPACE/a\n"},
			wantRoot: ".",
		},
		{
			name: "member with its own configuration",
			files: map[string]string{
				"go.work": "go 1.26.0\n\nuse ./a\n",
				config.Filename: "",
				"a/" + config.Filename: "",
			},
			wantRoot: "a",
			wantPath: "a/" + config.Filename,
		},
		{
			name: "module the workspace does not use",
			files: map[string]string{
				"go.work": "go 1.26.0\n\nuse ./b\n",
				config.Filename: "",
			},
			wantRoot: "a",
			wantPath: config.Filename,
		},
		{
			name: "member with conflicting configurations",
			files: map[string]string{
				"go.work": "go 1.26.0\n\nuse ./a\n",
				config.Filename: "",
				"a/" + config.LegacyFilename: "",
			},
			wantErr: "both .glippy.toml and .gox.toml",
		},
		{
			name: "malformed workspace",
			files: map[string]string{"go.work": "use (\n"},
			wantErr: "parse workspace",
		},
		{
			name: "unreadable workspace",
			files: map[string]string{"go.work/": ""},
			wantErr: "read workspace",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				workspace := t.TempDir()
				for name, contents := range test.files {
					path := filepath.Join(workspace, filepath.FromSlash(name))
					if strings.HasSuffix(name, "/") {
						if err := os.MkdirAll(path, 0o755); err != nil {
							t.Fatal(err)
						}
						continue
					}
					writeTestFile(t, path)
					if contents == "" {
						continue
					}
					contents = strings.ReplaceAll(
						contents,
						"WORKSPACE",
						filepath.ToSlash(workspace),
					)
					if err := os.WriteFile(path, []byte(contents), 0o600);
						err != nil {
						t.Fatal(err)
					}
				}
				writeTestFile(t, filepath.Join(workspace, "a", "go.mod"))
				inputPath := filepath.Join(workspace, "a", "pkg", "source.go")
				writeTestFile(t, inputPath)
				for _, discover := range
					[]func(
						string,
						string,
					) (
						config.Selection,
						error,
					){config.Discover, config.DiscoverFileContext} {
					selection, err := discover(inputPath, "")
					if test.wantErr != "" {
						if err == nil ||
							!strings.Contains(
								err.Error(),
								test.wantErr,
							) {
							t.Fatalf(
								"discover() error = %v, want %q",
								err,
								test.wantErr,
							)
						}
						continue
					}
					if err != nil {
						t.Fatal(err)
					}
					wantPath := ""
					if test.wantPath != "" {
						wantPath = filepath.Join(
							workspace,
							filepath.FromSlash(test.wantPath),
						)
					}
					if selection.Root !=
						filepath.Join(workspace, test.wantRoot) ||
						selection.Path != wantPath {
						t.Fatalf(
							"discover() = %#v, want root %q and configuration %q",
							selection,
							test.wantRoot,
							test.wantPath,
						)
					}
				}
			},
		)
	}
}
