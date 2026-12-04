package rulecatalog_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

var impossiblePlatformFixtures = map[string]string{
	"a_b_linux_amd64.go": `package pkg

import "runtime"

func pair() {
	if runtime.GOOS == "windows" {
	}
}
`,
	"dot_linux.go": `package pkg

import . "runtime"

func dot() {
	if GOOS != "windows" {
	}
}
`,
	"x_linux_y_amd64.go": `package pkg

import "runtime"

func fourParts() {
	if runtime.GOOS == "windows" {
	}
}
`,
	"api.pb_linux.go": `package pkg

import "runtime"

func dotted() {
	if runtime.GOOS == "windows" {
	}
}
`,
	"suffix_linux_test.go": `package pkg

import "runtime"

func suffixTest() {
	if runtime.GOOS == "windows" {
	}
}
`,
	"osonly.go": `//go:build linux || windows

package pkg

import "runtime"

func osOnly() {
	if runtime.GOARCH == "arm64" {
	}
}
`,
	"both_linux.go": `//go:build custom

package pkg

import "runtime"

func both() {
	if runtime.GOOS == "windows" {
	}
}
`,
	"unixlike.go": `//go:build linux || darwin || solaris

package pkg

import "runtime"

func unixlike() {
	if runtime.GOOS == "windows" {
	}
	if runtime.GOOS == "ios" {
	}
	if runtime.GOOS == "illumos" {
	}
}
`,
	"complex.go": `//go:build linux || windows

package pkg

import "runtime"

func complex() {
	if runtime.GOOS == "linux" {
	}
	if runtime.GOOS == "android" {
	}
	if runtime.GOOS == "windows" {
	}
	if runtime.GOOS == "darwin" {
	}
}
`,
	"f_linux.go": `package pkg

import "runtime"

func fileLinux() {
	if runtime.GOOS == "windows" {
	}
	if runtime.GOOS == "android" {
	}
	if runtime.GOOS == "linux" {
	}
}
`,
	"f_unix.go": `package pkg

import "runtime"

func fileUnix() {
	// "unix" is not a magic file name suffix, so all of these branches are fine
	if runtime.GOOS == "windows" {
	}
	if runtime.GOOS == "android" {
	}
	if runtime.GOOS == "linux" {
	}
}
`,
	"f_windows.go": `package pkg

import "runtime"

func fileWindows() {
	if runtime.GOOS == "windows" {
	}
	if runtime.GOOS == "linux" {
	}
}
`,
	"other.go": `//go:build !(linux || windows || unix)

package pkg

import "runtime"

func other() {
	if runtime.GOOS == "linux" {
	}
}
`,
	"tlinux.go": `//go:build linux

package pkg

import "runtime"

func linux() {
	if runtime.GOOS == "windows" {
	}
	if runtime.GOOS == "android" {
	}
	if runtime.GOOS == "linux" {
	}
}
`,
	"tunix.go": `//go:build unix

package pkg

import "runtime"

func unix() {
	if runtime.GOOS == "windows" {
	}
	if runtime.GOOS == "linux" {
	}
	if runtime.GOOS == "darwin" {
	}
}
`,
	"twindows.go": `//go:build windows

package pkg

import "runtime"

func windows() {
	if runtime.GOOS == "windows" {
	}
	if runtime.GOOS == "linux" {
	}
}
`,
	"unknown.go": `//go:build unix || windows

package pkg

import "runtime"

func unknown() {
	// don't flag this, we don't know what DomOS is.
	if runtime.GOOS == "DomOS" {
	}
}
`,
	"arch_amd64.go": `package pkg

import "runtime"

func arch() {
	if runtime.GOARCH == "arm64" {
	}
	if runtime.GOARCH == "amd64" {
	}
	if runtime.GOARCH == "riscv128" {
	}
}
`,
	"plat_linux_amd64.go": `package pkg

import "runtime"

const name = "linux"

func platform(dynamic string) {
	if (runtime.GOOS) == ("windows") {
	}
	if runtime.GOOS < "windows" {
	}
	if runtime.GOOS == dynamic {
	}
	if "windows" == runtime.GOOS {
	}
	if name == "windows" {
	}
	if len(dynamic) == 3 {
	}
	if runtime.GOOS == name {
	}
}
`,
	"custom.go": `//go:build linux && custom

package pkg

import "runtime"

func custom() {
	if runtime.GOOS == "linux" {
	}
	if runtime.GOOS == "windows" {
	}
}
`,
	"many.go": `//go:build linux && (custom || t2 || t3 || t4 || t5 || t6 || t7 || t8 || t9 || t10 || t11)

package pkg

import "runtime"

func many() {
	if runtime.GOOS == "windows" {
	}
}
`,
}

func runImpossiblePlatformComparison(
	t *testing.T,
	goos string,
	goarch string,
	tags []string,
) []string {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/platform\n\ngo 1.25.0\n")
	for name, content := range impossiblePlatformFixtures {
		writeFixture(t, filepath.Join(root, name), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"impossible-platform-comparison": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
			GOOS: goos,
			GOARCH: goarch,
			BuildTags: tags,
		},
	)
	if err != nil || len(result.LoadDiagnostics) != 0 {
		t.Fatalf(
			"impossible-platform-comparison %s/%s = %#v, %v",
			goos,
			goarch,
			result,
			err,
		)
	}
	found := make([]string, 0)
	for _, file := range result.Files {
		content := impossiblePlatformFixtures[filepath.Base(file.Path)]
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != "impossible-platform-comparison" ||
				diagnostic.Help !=
					"fix the build constraint or the compared platform" ||
				!strings.HasPrefix(
					strings.TrimPrefix(
						strings.TrimLeft(
							content[diagnostic.Range.Start:],
							"(",
						),
						"runtime.",
					),
					"GO",
				) {
				t.Fatalf(
					"impossible-platform-comparison diagnostic = %#v",
					diagnostic,
				)
			}
			if filepath.Base(file.Path) == "plat_linux_amd64.go" &&
				content[diagnostic.Range.Start:diagnostic.Range.End] !=
					`(runtime.GOOS) == ("windows")` {
				t.Fatalf(
					"impossible-platform-comparison plat diagnostic = %#v",
					diagnostic,
				)
			}
			if filepath.Base(file.Path) == "dot_linux.go" &&
				content[diagnostic.Range.Start:diagnostic.Range.End] !=
					`GOOS != "windows"` {
				t.Fatalf(
					"impossible-platform-comparison dot diagnostic = %#v",
					diagnostic,
				)
			}
			found = append(found, filepath.Base(file.Path) + ": " + diagnostic.Message)
		}
	}
	sort.Strings(found)
	return found
}

func TestImpossiblePlatformComparisonReportsStaticcheckPositives(t *testing.T) {
	t.Parallel()

	tests := []struct {
		goos, goarch string
		tags []string
		want []string
	}{
		{
			"linux",
			"amd64",
			[]string{"custom"},
			[]string{
				"a_b_linux_amd64.go: due to the file's build constraints, runtime.GOOS will never equal \"windows\"",
				"arch_amd64.go: due to the file's build constraints, runtime.GOARCH will never equal \"arm64\"",
				"both_linux.go: due to the file's build constraints, runtime.GOOS will never equal \"windows\"",
				"complex.go: due to the file's build constraints, runtime.GOOS will never equal \"darwin\"",
				"custom.go: due to the file's build constraints, runtime.GOOS will never equal \"windows\"",
				"dot_linux.go: due to the file's build constraints, runtime.GOOS will never equal \"windows\"",
				"f_linux.go: due to the file's build constraints, runtime.GOOS will never equal \"windows\"",
				"plat_linux_amd64.go: due to the file's build constraints, runtime.GOOS will never equal \"windows\"",
				"suffix_linux_test.go: due to the file's build constraints, runtime.GOOS will never equal \"windows\"",
				"tlinux.go: due to the file's build constraints, runtime.GOOS will never equal \"windows\"",
				"tunix.go: due to the file's build constraints, runtime.GOOS will never equal \"windows\"",
				"unixlike.go: due to the file's build constraints, runtime.GOOS will never equal \"windows\"",
			},
		},
		{
			"windows",
			"amd64",
			nil,
			[]string{
				"arch_amd64.go: due to the file's build constraints, runtime.GOARCH will never equal \"arm64\"",
				"complex.go: due to the file's build constraints, runtime.GOOS will never equal \"darwin\"",
				"f_windows.go: due to the file's build constraints, runtime.GOOS will never equal \"linux\"",
				"twindows.go: due to the file's build constraints, runtime.GOOS will never equal \"linux\"",
			},
		},
		{
			"plan9",
			"386",
			nil,
			[]string{
				"other.go: due to the file's build constraints, runtime.GOOS will never equal \"linux\"",
			},
		},
	}
	for _, test := range tests {
		test := test
		t.Run(
			test.goos,
			func(t *testing.T) {
				t.Parallel()
				if got := runImpossiblePlatformComparison(
					t,
					test.goos,
					test.goarch,
					test.tags,
				);
					!reflect.DeepEqual(got, test.want) {
					t.Fatalf(
						"impossible-platform-comparison %s = %q",
						test.goos,
						got,
					)
				}
			},
		)
	}
}

func TestImpossiblePlatformComparisonHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/platform\n\ngo 1.25.0\n")
	body := "\nimport \"runtime\"\n\nfunc check() bool {\n\treturn runtime.GOOS == \"windows\"\n}\n"
	writeFixture(
		t,
		filepath.Join(root, "suppressed_linux.go"),
		"package sample\n" +
			strings.Replace(
				body,
				"\treturn",
				"\t//glippy:ignore impossible-platform-comparison -- fixture\n\treturn",
				1,
			),
	)
	writeFixture(
		t,
		filepath.Join(root, "generated", "generated_linux.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage generated\n" + body,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid_linux.go"),
		"package invalid\n" + body + "\nvar broken string = 1\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"impossible-platform-comparison": rules.SeverityError,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
			GOOS: "linux",
			GOARCH: "amd64",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("impossible-platform-comparison policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed_linux.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf(
					"suppressed impossible-platform-comparison result = %#v",
					file,
				)
			}
		case "generated_linux.go", "invalid_linux.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf(
					"excluded impossible-platform-comparison result = %#v",
					file,
				)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestImpossiblePlatformComparisonMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"impossible-platform-comparison": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 impossible-platform-comparison selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("impossible-platform-comparison")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{rules.NodeBinaryExpr},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf(
			"impossible-platform-comparison metadata = %#v, found = %v",
			metadata,
			found,
		)
	}
}

func TestImpossiblePlatformComparisonRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewImpossiblePlatformComparisonRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, &ast.BinaryExpr{}); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, binary) = %#v, %v", findings, err)
	}
}

func BenchmarkImpossiblePlatformComparisonPackageAnalysis(b *testing.B) {
	root := b.TempDir()
	writeFixture(b, filepath.Join(root, "go.mod"), "module example.com/platform\n\ngo 1.25.0\n")
	writeFixture(
		b,
		filepath.Join(root, "sample_linux.go"),
		"package sample\n\nimport \"runtime\"\n\nfunc check() bool { return runtime.GOOS == \"windows\" }\n",
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		b.Fatal(err)
	}
	options := analysis.RunOptions{
		Presets: []rules.Preset{},
		Overrides: map[string]rules.Severity{
			"impossible-platform-comparison": rules.SeverityWarn,
		},
		SourceGoVersion: "go1.25",
	}
	load := analysis.PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		ModuleMode: analysis.ModuleReadonly,
		GOOS: "linux",
		GOARCH: "amd64",
	}
	b.ReportAllocs()
	for b.Loop() {
		result, runErr := analysis.RunPackages(
			context.Background(),
			registry,
			options,
			load,
		)
		if runErr != nil ||
			len(result.Files) != 1 ||
			len(result.Files[0].Diagnostics) != 1 {
			b.Fatalf("benchmark result = %#v, error = %v", result, runErr)
		}
	}
}
