package rulecatalog_test

import (
	"context"
	"math/bits"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestManualBitLengthReportsWidthMinusLeadingZeros(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"math/bits"
	mathbits "math/bits"
)

type width int

func lengths(small uint8, medium uint16, word uint32, wide uint64, native uint) []int {
	return []int{
		8 - bits.LeadingZeros8(small),
		16 - bits.LeadingZeros16(medium),
		32 - bits.LeadingZeros32(word),
		64 - bits.LeadingZeros64(wide),
		bits.UintSize - bits.LeadingZeros(native),
		(4 * 4) - (bits.LeadingZeros16(medium)),
		mathbits.UintSize - mathbits.LeadingZeros(native),
		int(width(32)) - bits.LeadingZeros32(word + 1),
	}
}
`
	result := runOnePedanticRule(t, "manual-bit-length", input)
	wantText := []string{
		"8 - bits.LeadingZeros8(small)",
		"16 - bits.LeadingZeros16(medium)",
		"32 - bits.LeadingZeros32(word)",
		"64 - bits.LeadingZeros64(wide)",
		"bits.UintSize - bits.LeadingZeros(native)",
		"(4 * 4) - (bits.LeadingZeros16(medium))",
		"mathbits.UintSize - mathbits.LeadingZeros(native)",
		"int(width(32)) - bits.LeadingZeros32(word + 1)",
	}
	wantReplacement := []string{
		"bits.Len8(small)",
		"bits.Len16(medium)",
		"bits.Len32(word)",
		"bits.Len64(wide)",
		"bits.Len(native)",
		"bits.Len16(medium)",
		"mathbits.Len(native)",
		"bits.Len32(word + 1)",
	}
	assertRuleRanges(t, input, result, "manual-bit-length", "manual-bit-length", wantText)
	for index, diagnostic := range result.Files[0].Diagnostics {
		qualifier := wantReplacement[index][:strings.Index(wantReplacement[index], ".")]
		lengthName := wantReplacement[index][len(qualifier) +
			1:strings.Index(wantReplacement[index], "(")]
		if !strings.HasSuffix(diagnostic.Message, "computes bits." + lengthName) ||
			diagnostic.Help != "use " + qualifier + "." + lengthName + " directly" ||
			len(diagnostic.WithheldFixes) != 0 ||
			!reflect.DeepEqual(
				diagnostic.Fixes,
				[]rules.Fix{
					{
						Name: "use-bits-len",
						Safety: rules.FixSafe,
						Edits: []rules.Edit{
							{
								Range: diagnostic.Range,
								NewText: wantReplacement[index],
							},
						},
					},
				},
			) {
			t.Fatalf("manual-bit-length diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestManualBitLengthIgnoresOtherWidthsAndShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"math/bits"
	"strconv"
)

const byteWidth = 8

type counter struct{}

func (counter) LeadingZeros8(uint8) int { return 0 }

func LeadingZeros8(uint8) int { return 0 }

func shapes(small uint8, word uint32, wide uint64, native uint, local counter, size int) []int {
	zeros := bits.LeadingZeros8(small)
	return []int{
		32 - bits.LeadingZeros8(small),
		8 - bits.LeadingZeros64(wide),
		64 - bits.LeadingZeros(native),
		32 - bits.LeadingZeros(native),
		size - bits.LeadingZeros8(small),
		bits.LeadingZeros8(small) - 8,
		8 + bits.LeadingZeros8(small),
		8 - zeros,
		8 - local.LeadingZeros8(small),
		8 - LeadingZeros8(small),
		8 - bits.TrailingZeros8(small),
		byteWidth - bits.LeadingZeros8(small),
		bits.UintSize - bits.LeadingZeros64(wide),
		strconv.IntSize - bits.LeadingZeros64(wide),
		len([8]bool{}) - bits.LeadingZeros8(small),
		32 - bits.OnesCount32(word),
		bits.Len8(small),
		7 - bits.LeadingZeros8(small),
		// Only the inner subtraction is exact, and it alone reports.
		8 - bits.LeadingZeros8(small) - 1 + 1 - 8,
	}
}
`
	result := runOnePedanticRule(t, "manual-bit-length", input)
	assertRuleRanges(
		t,
		input,
		result,
		"manual-bit-length",
		"manual-bit-length",
		[]string{"8 - bits.LeadingZeros8(small)"},
	)
}

func TestManualBitLengthKeepsCommentsInsideTheOperand(t *testing.T) {
	t.Parallel()

	input := `package sample

import "math/bits"

func width(small uint8) int {
	return 8 - bits.LeadingZeros8(small /* kept */ + 1)
}
`
	result := runOnePedanticRule(t, "manual-bit-length", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("manual-bit-length operand comment result = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	if len(diagnostic.WithheldFixes) != 0 ||
		len(diagnostic.Fixes) != 1 ||
		len(diagnostic.Fixes[0].Edits) != 1 ||
		diagnostic.Fixes[0].Edits[0].NewText != "bits.Len8(small /* kept */ + 1)" {
		t.Fatalf("manual-bit-length operand comment diagnostic = %#v", diagnostic)
	}
}

func TestManualBitLengthWithholdsFixThatWouldDropComments(t *testing.T) {
	t.Parallel()

	input := `package sample

import "math/bits"

func width(small uint8) int {
	return 8 - /* operand width */ bits.LeadingZeros8(small)
}
`
	result := runOnePedanticRule(t, "manual-bit-length", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("manual-bit-length comment result = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	if len(diagnostic.Fixes) != 0 ||
		!reflect.DeepEqual(
			diagnostic.WithheldFixes,
			[]rules.WithheldFix{
				{
					Name: "use-bits-len",
					Reason: rules.FixWithheldComments,
					Message: "replacing this subtraction would remove comments",
				},
			},
		) {
		t.Fatalf("manual-bit-length comment diagnostic = %#v", diagnostic)
	}
}

// The fix is safe because math/bits defines each leading-zero count as the
// width minus the bit length; this checks the identity the rule relies on.
func TestManualBitLengthReplacementIsExact(t *testing.T) {
	t.Parallel()

	for value := range 1 << 16 {
		if 8 - bits.LeadingZeros8(uint8(value)) != bits.Len8(uint8(value)) ||
			16 - bits.LeadingZeros16(uint16(value)) != bits.Len16(uint16(value)) {
			t.Fatalf("identity fails for %d", value)
		}
	}
	for shift := range 64 {
		for _, value := range []uint64{0, 1 << shift, 1 << shift - 1, ^uint64(0) >> shift} {
			if 64 - bits.LeadingZeros64(value) != bits.Len64(value) ||
				32 - bits.LeadingZeros32(uint32(value)) !=
					bits.Len32(uint32(value)) ||
				bits.UintSize - bits.LeadingZeros(uint(value)) !=
					bits.Len(uint(value)) {
				t.Fatalf("identity fails for %d", value)
			}
		}
	}
}

func TestManualBitLengthHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/manualbitlength\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import "math/bits"

func suppressed(value uint8) int {
	//glippy:ignore manual-bit-length -- mirrors the specification formula
	return 8 - bits.LeadingZeros8(value)
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import "math/bits"

func generated(value uint8) int { return 8 - bits.LeadingZeros8(value) }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import "math/bits"

func invalid(value uint8) int {
	var broken string = 1
	_ = broken
	return 8 - bits.LeadingZeros8(value)
}
`,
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
				"manual-bit-length": rules.SeverityError,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("manual-bit-length policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != "manual-bit-length" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed manual-bit-length result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded manual-bit-length result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestManualBitLengthMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"manual-bit-length": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 manual-bit-length selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("manual-bit-length")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetStyle}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{rules.NodeBinaryExpr},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryStyle, rules.CategoryMaintainability},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 1 ||
		metadata.Fixes[0].Name != "use-bits-len" ||
		metadata.Fixes[0].Safety != rules.FixSafe {
		t.Fatalf("manual-bit-length metadata = %#v, found = %v", metadata, found)
	}
}

func TestManualBitLengthRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewManualBitLengthRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkManualBitLengthPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"manual-bit-length",
		"package sample\nimport \"math/bits\"\nfunc run(value uint8) int { return 8 - bits.LeadingZeros8(value) }\n",
	)
}
