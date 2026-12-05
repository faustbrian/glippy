package rulecatalog_test

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// deprecatedIdentifierUseFixture follows Staticcheck's SA1019 test data and
// adds the uses Staticcheck misses: a promoted field, a pointer method on a
// value, a field of a generic struct, and a key of an elided struct literal.
var deprecatedIdentifierUseFixture = map[string]string{
	"another/another.go": `// Package another is a nice package.
//
// Deprecated: Alas, it is deprecated.
package another

func Fn() {}
`,
	"assist/assist.go": `// Package assist is a nice package.
//
// Deprecated: Alas, it is deprecated.
package assist
`,
	"external/external.go": `package external

type SD struct {
	// Deprecated: external don't use me
	D string
}

type SN struct {
	// Not deprecated, but named the same
	D string
}

type Outer struct{ SD }

// Deprecated: use New2.
func New() SD { return SD{} }

// Deprecated: use Value2.
var Value = 1

// Deprecated: use Limit2.
const Limit = 2

type T struct{}

// Deprecated: use T.N.
func (T) M() {}

func (T) N() {}

type I interface {
	// Deprecated: use J.
	Old()
}

// Deprecated: everything here is retired.
var (
	A = 1
	B = 2
)

var (
	// Deprecated: use D.
	C = 3
	D = 4
)
`,
	"generic/generic.go": `package generic

type S[T any] struct {
	Field1 T
	// Deprecated: don't use me
	Field2 T
}

func (S[T]) Foo() {}

// Deprecated: don't use me
func (S[T]) Bar() {}

// Deprecated: don't use me
func (S[T]) Baz() {}

func (S[T]) Qux() {}

type S2[T any] struct {
	Field1 T
	// Deprecated: don't use me
	Field2 string
}

type S3[T, U any] struct {
	Field1 T
	Field2 U
	// Deprecated: don't use me
	Field3 string
}
`,
	"go.mod": `module example.com/app

go 1.25.0
`,
	"later/later.go": `//go:build go1.26

package later

import (
	"crypto/rand"
	"crypto/rsa"
)

func Encrypt() { _, _ = rsa.EncryptPKCS1v15(rand.Reader, nil, nil) }
`,
	"pkg/pkg.go": `// Deprecated: this package is deprecated.
package pkg

import (
	"archive/zip"
	"crypto/rand"
	"crypto/rsa"
	"io/ioutil"
	"strings"

	_ "example.com/app/assist"
	foo "example.com/app/another"
	. "example.com/app/external"
	ext "example.com/app/external"
	"example.com/app/generic"
)

func init() {
	foo.Fn()
	var s S
	_ = s.Field
	_ = ext.SD{D: "used"}
	_ = ext.SN{D: "also"}
	_ = map[string]string{"left": "right"}
	_ = []ext.SD{{D: "elided"}}
	_ = ext.New()
	_ = New()
	_ = ext.Value + ext.Limit + ext.A + ext.B + ext.C + ext.D
	var o ext.Outer
	_ = o.D
	var t ext.T
	t.M()
	t.N()
	_ = ext.T.M
	var i ext.I
	i.Old()
	_, _ = ioutil.ReadAll(nil)
	_ = strings.Title("x")
	var h zip.FileHeader
	_ = h.CompressedSize
	_ = h.ModTime()
	var f zip.File
	_ = f.CompressedSize
	_, _ = rsa.EncryptPKCS1v15(rand.Reader, nil, nil)
}

// Deprecated: wrappers may use deprecated API.
func wrapper() { _ = ext.New() }

func generics() {
	var x generic.S[int]
	x.Foo()
	x.Bar()
	x.Baz()
	x.Qux()
	_ = x.Field1
	_ = x.Field2
	_ = generic.S2[int]{Field1: 1, Field2: "x"}
	_ = generic.S3[int, bool]{Field1: 1, Field3: "x"}
}

type S struct {
	// Deprecated: this is deprecated.
	Field int
}
`,
	"pkg/pkg_external_test.go": `package pkg_test

import (
	"testing"

	"example.com/app/pkg"
)

func TestBar(t *testing.T) {
	var s pkg.S
	_ = s.Field
}
`,
	"pkg/pkg_internal_test.go": `package pkg

import "testing"

func TestBar(t *testing.T) {
	var s S
	_ = s.Field
}
`,
}

func TestDeprecatedIdentifierUseReportsLikeStaticcheck(t *testing.T) {
	t.Parallel()

	result := runDeprecatedIdentifierUse(t, deprecatedIdentifierUseFixture)
	got := deprecatedIdentifierUseFindings(t, deprecatedIdentifierUseFixture, result)
	want := []string{
		"later/later.go:10:25 crypto/rsa.EncryptPKCS1v15 has been deprecated since Go 1.26 because it shouldn't be used: PKCS #1 v1.5",
		"pkg/pkg.go:8:2 io/ioutil has been deprecated since Go 1.19: As of Go 1.16",
		"pkg/pkg.go:11:4 example.com/app/assist is deprecated: Alas, it is deprecated.",
		"pkg/pkg.go:12:6 example.com/app/another is deprecated: Alas, it is deprecated.",
		"pkg/pkg.go:22:13 (example.com/app/external.SD).D is deprecated: external don't use me",
		"pkg/pkg.go:25:16 (example.com/app/external.SD).D is deprecated: external don't use me",
		"pkg/pkg.go:26:6 example.com/app/external.New is deprecated: use New2.",
		"pkg/pkg.go:28:6 example.com/app/external.Value is deprecated: use Value2.",
		"pkg/pkg.go:28:18 example.com/app/external.Limit is deprecated: use Limit2.",
		"pkg/pkg.go:28:30 example.com/app/external.A is deprecated: everything here is retired.",
		"pkg/pkg.go:28:38 example.com/app/external.B is deprecated: everything here is retired.",
		"pkg/pkg.go:28:46 example.com/app/external.C is deprecated: use D.",
		"pkg/pkg.go:30:6 (example.com/app/external.SD).D is deprecated: external don't use me",
		"pkg/pkg.go:32:2 (example.com/app/external.T).M is deprecated: use T.N.",
		"pkg/pkg.go:34:12 (example.com/app/external.T).M is deprecated: use T.N.",
		"pkg/pkg.go:36:2 (example.com/app/external.I).Old is deprecated: use J.",
		"pkg/pkg.go:38:6 strings.Title has been deprecated since Go 1.18 and an alternative has been available since Go 1.0: The rule Title",
		"pkg/pkg.go:40:6 (archive/zip.FileHeader).CompressedSize has been deprecated since Go 1.1: Use CompressedSize64 instead.",
		"pkg/pkg.go:41:6 (*archive/zip.FileHeader).ModTime has been deprecated since Go 1.10: Use [Modified] instead.",
		"pkg/pkg.go:43:6 (archive/zip.FileHeader).CompressedSize has been deprecated since Go 1.1: Use CompressedSize64 instead.",
		"pkg/pkg.go:53:2 (example.com/app/generic.S[T]).Bar is deprecated: don't use me",
		"pkg/pkg.go:54:2 (example.com/app/generic.S[T]).Baz is deprecated: don't use me",
		"pkg/pkg.go:57:6 (example.com/app/generic.S[int]).Field2 is deprecated: don't use me",
		"pkg/pkg.go:58:33 (example.com/app/generic.S2[int]).Field2 is deprecated: don't use me",
		"pkg/pkg.go:59:39 (example.com/app/generic.S3[int, bool]).Field3 is deprecated: don't use me",
	}
	if len(got) != len(want) {
		t.Fatalf("deprecated-identifier-use findings =\n%s", strings.Join(got, "\n"))
	}
	for index := range want {
		if !strings.HasPrefix(got[index], want[index]) {
			t.Fatalf(
				"deprecated-identifier-use finding %d = %q, want prefix %q",
				index,
				got[index],
				want[index],
			)
		}
	}
}

func TestDeprecatedIdentifierUseWaitsForTheDeprecatingGoVersion(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"app/app.go": "package app\n\nimport (\n\t\"crypto/rand\"\n\t\"crypto/rsa\"\n\t\"go/ast\"\n)\n\nvar _ ast.MergeMode\n\nfunc Encrypt() { _, _ = rsa.EncryptPKCS1v15(rand.Reader, nil, nil) }\n",
	}
	result := runDeprecatedIdentifierUse(t, files)
	got := deprecatedIdentifierUseFindings(t, files, result)
	if len(got) != 1 ||
		!strings.HasPrefix(
			got[0],
			"app/app.go:9:7 go/ast.MergeMode has been deprecated since Go 1.25",
		) {
		t.Fatalf("deprecated-identifier-use findings = %q", got)
	}
}

func TestDeprecatedIdentifierUseMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("deprecated-identifier-use")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetMigration}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!metadata.RequiresDependencySyntax ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryMigration, rules.CategoryMaintainability},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("deprecated-identifier-use metadata = %#v, found = %v", metadata, found)
	}
}

func deprecatedIdentifierUseFindings(
	t *testing.T,
	files map[string]string,
	result analysis.PackageResult,
) []string {
	t.Helper()
	got := make([]string, 0)
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			if diagnostic.RuleID != "deprecated-identifier-use" ||
				diagnostic.MessageKey != "deprecated-identifier-use" ||
				diagnostic.Help !=
					"use the replacement the deprecation notice names" ||
				len(diagnostic.Fixes) != 0 {
				t.Fatalf("deprecated-identifier-use diagnostic = %#v", diagnostic)
			}
			name, content := "", ""
			for candidate, body := range files {
				if strings.HasSuffix(filepath.ToSlash(file.Path), "/" + candidate) {
					name, content = candidate, body
				}
			}
			before := content[:diagnostic.Range.Start]
			got = append(
				got,
				fmt.Sprintf(
					"%s:%d:%d %s",
					name,
					strings.Count(before, "\n") + 1,
					diagnostic.Range.Start - strings.LastIndex(before, "\n"),
					diagnostic.Message,
				),
			)
		}
	}
	return got
}

func runDeprecatedIdentifierUse(t *testing.T, files map[string]string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/app\n\ngo 1.25.0\n")
	for name, content := range files {
		writeFixture(t, filepath.Join(root, filepath.FromSlash(name)), content)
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
				"deprecated-identifier-use": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"deprecated-identifier-use load = diagnostics %#v, source problems %#v",
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}
