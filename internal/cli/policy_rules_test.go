package cli

import (
	"bytes"
	"context"
	"errors"
	"go/ast"
	"os"
	"path/filepath"
	"strings"
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/rules"
)

// newCLIPolicyRegistry registers one go-analysis-style policy rule that
// reports package init functions outside [lint.policy] init-packages.
func newCLIPolicyRegistry(t *testing.T) *rules.Registry {
	t.Helper()
	factory := func(configured policy.Policy) (*goanalysis.Analyzer, error) {
		allowed := make(map[string]struct{}, len(configured.InitPackages))
		for _, packagePath := range configured.InitPackages {
			if strings.Contains(packagePath, " ") {
				return nil, errors.New("init-packages entries must be import paths")
			}
			allowed[packagePath] = struct{}{}
		}
		return &goanalysis.Analyzer{
			Name: "noinit",
			Doc: "Package init hides ordering, failure, and lifecycle ownership.",
			Run: func(pass *goanalysis.Pass) (any, error) {
				if _, ok := allowed[pass.Pkg.Path()]; ok {
					return nil, nil
				}
				for _, file := range pass.Files {
					for _, declaration := range file.Decls {
						function, ok := declaration.(*ast.FuncDecl)
						if ok && function.Name.Name == "init" {
							pass.Reportf(
								function.Name.Pos(),
								"lifecycle/no-init: package init",
							)
						}
					}
				}
				return nil, nil
			},
		}, nil
	}
	adapted, err := analysis.AdaptPolicyAnalyzerFactory(
		factory,
		analysis.AnalyzerAdapterOptions{
			Metadata: rules.Metadata{
				ID: "lifecycle/no-init",
				Summary: "reports package init functions",
				Documentation: "Package init hides ordering, failure, and lifecycle ownership.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetPolicy},
				MinimumGoVersion: "1.22",
				Requirement: rules.RequireTypes,
				NodeInterests: []rules.NodeKind{rules.NodeFile},
				RunOnGenerated: true,
				Categories: []rules.Category{rules.CategoryMaintainability},
				Examples: []rules.Example{
					{Incorrect: "func init() {}", Correct: "func New() {}"},
				},
			},
			ReadOnlyAudited: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func writePolicyProject(t *testing.T, policyTable string) (string, string) {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/policycli\n\ngo 1.26.0\n",
		".glippy.toml": "version = 1\n[lint]\npresets = []\nfail-on = \"error\"\n" +
			"[lint.rules]\n\"lifecycle/no-init\" = \"warn\"\n" +
			policyTable,
		"runtime.go": "package policycli\n\nfunc init() {}\n",
	}
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600);
			err != nil {
			t.Fatal(err)
		}
	}
	return root, filepath.Join(root, "runtime.go")
}

func TestLintPassesConfiguredPolicyToPolicyRules(t *testing.T) {
	t.Parallel()

	registry := newCLIPolicyRegistry(t)
	run := func(policyTable string) (int, string, string) {
		t.Helper()
		root, path := writePolicyProject(t, policyTable)
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		exitCode := runLintCheck(
			context.Background(),
			lintInvocation{
				configPath: filepath.Join(root, ".glippy.toml"),
				paths: []string{path},
			},
			&stdout,
			&stderr,
			registry,
		)
		return exitCode, stdout.String(), stderr.String()
	}

	exitCode, stdout, stderr := run("")
	if exitCode != ExitSuccess ||
		!strings.Contains(stdout, "warn[lifecycle/no-init]") ||
		stderr != "" {
		t.Fatalf(
			"unconfigured policy = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout,
			stderr,
		)
	}
	exitCode, stdout, stderr = run(
		"[lint.policy]\ninit-packages = [\"example.com/policycli\"]\n",
	)
	if exitCode != ExitSuccess || stdout != "" || stderr != "" {
		t.Fatalf(
			"allowed init package = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout,
			stderr,
		)
	}
	exitCode, stdout, stderr = run("[lint.policy]\ninit-packages = [\"not a path\"]\n")
	if exitCode != ExitInvalidInvocation ||
		stdout != "" ||
		!strings.Contains(
			stderr,
			"lint.policy: lifecycle/no-init: init-packages entries must be import paths",
		) {
		t.Fatalf("invalid policy = exit %d, stdout %q, stderr %q", exitCode, stdout, stderr)
	}
}

func TestConfigCheckValidatesPolicyForDisabledPolicyRules(t *testing.T) {
	t.Parallel()

	registry := newCLIPolicyRegistry(t)
	root := t.TempDir()
	configurationPath := filepath.Join(root, ".glippy.toml")
	if err := os.WriteFile(
		configurationPath,
		[]byte("version = 1\n[lint.policy]\ninit-packages = [\"not a path\"]\n"),
		0o600,
	);
		err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runConfig(
		context.Background(),
		[]string{"config", "check", "--config=" + configurationPath, root},
		&stdout,
		&stderr,
		registry,
	)
	if exitCode != ExitInvalidInvocation ||
		!strings.Contains(
			stderr.String(),
			"lint.policy: lifecycle/no-init: init-packages entries",
		) {
		t.Fatalf(
			"config check = exit %d, stdout %q, stderr %q",
			exitCode,
			stdout.String(),
			stderr.String(),
		)
	}
}
