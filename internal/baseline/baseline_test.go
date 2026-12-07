package baseline_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/baseline"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestParseRejectsUnknownOrNoncanonicalBaselineData(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		input string
		want string
	}{
		{
			name: "unknown field",
			input: `{"schema_version":1,"entries":[],"extra":true}`,
			want: "unknown field",
		},
		{
			name: "version",
			input: `{"schema_version":3,"entries":[]}`,
			want: "unsupported baseline schema version",
		},
		{
			name: "unknown rule",
			input: baselineJSON("missing", "file.go", strings.Repeat("a", 64), 1),
			want: "unknown rule",
		},
		{
			name: "absolute path",
			input: baselineJSON("known", "/file.go", strings.Repeat("a", 64), 1),
			want: "portable relative path",
		},
		{
			name: "parent path",
			input: baselineJSON("known", "../file.go", strings.Repeat("a", 64), 1),
			want: "portable relative path",
		},
		{
			name: "windows volume path",
			input: baselineJSON("known", "C:/file.go", strings.Repeat("a", 64), 1),
			want: "portable relative path",
		},
		{
			name: "uppercase fingerprint",
			input: baselineJSON("known", "file.go", strings.Repeat("A", 64), 1),
			want: "lowercase SHA-256",
		},
		{
			name: "zero count",
			input: baselineJSON("known", "file.go", strings.Repeat("a", 64), 0),
			want: "must be positive",
		},
		{
			name: "invalid expiry",
			input: strings.Replace(
				baselineJSON("known", "file.go", strings.Repeat("a", 64), 1),
				`"count":1`,
				`"count":1,"expires_on":"2026-02-30"`,
				1,
			),
			want: "valid YYYY-MM-DD",
		},
		{
			name: "duplicate",
			input: `{"schema_version":1,"entries":[` +
				baselineEntryJSON("known", "file.go", strings.Repeat("a", 64), 1) +
				`,` +
				baselineEntryJSON("known", "file.go", strings.Repeat("a", 64), 1) +
				`]}`,
			want: "duplicate baseline entry",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				_, err := baseline.Parse(
					".glippy-baseline.json",
					[]byte(test.input),
					baseline.ParseOptions{KnownRules: []string{"known"}},
				)
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf(
						"Parse() error = %v, want containing %q",
						err,
						test.want,
					)
				}
			},
		)
	}
}

func TestGenerateAggregatesPortableStructuralFingerprintsDeterministically(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := loadBaselineFile(t, filepath.Join(root, "pkg", "file.go"))
	diagnostic := baselineDiagnostic(
		file,
		"call-rule",
		"call",
		source.Range{Start: 26, End: 34},
	)
	document, err := baseline.Generate(
		root,
		[]baseline.InputFile{
			{File: file, Diagnostics: []rules.Diagnostic{diagnostic, diagnostic}},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if document.SchemaVersion != baseline.SchemaVersion || len(document.Entries) != 1 {
		t.Fatalf("Generate() = %#v", document)
	}
	entry := document.Entries[0]
	if entry.RuleID != "call-rule" ||
		entry.Path != "pkg/file.go" ||
		entry.MessageKey != "call" ||
		len(entry.SourceFingerprint) != 64 ||
		entry.Count != 2 {
		t.Fatalf("Generate() entry = %#v", entry)
	}
	encoded, err := baseline.Encode(document)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte("target()")) || !bytes.HasSuffix(encoded, []byte("\n")) {
		t.Fatalf("Encode() leaked source or omitted final newline: %q", encoded)
	}
	parsed, err := baseline.Parse(
		".glippy-baseline.json",
		encoded,
		baseline.ParseOptions{KnownRules: []string{"call-rule"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	reencoded, err := baseline.Encode(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(encoded, reencoded) {
		t.Fatalf("baseline encoding is not deterministic:\n%s\n%s", encoded, reencoded)
	}
}

func TestApplyConsumesExactCountsAndReportsStaleEntries(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := loadBaselineFile(t, filepath.Join(root, "pkg", "file.go"))
	diagnostic := baselineDiagnostic(
		file,
		"call-rule",
		"call",
		source.Range{Start: 26, End: 34},
	)
	document, err := baseline.Generate(
		root,
		[]baseline.InputFile{
			{File: file, Diagnostics: []rules.Diagnostic{diagnostic, diagnostic}},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	document.Entries[0].Count = 2
	result, err := baseline.Apply(
		root,
		document,
		[]baseline.InputFile{{File: file, Diagnostics: []rules.Diagnostic{diagnostic}}},
		baseline.ApplyOptions{ReportStale: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 0 ||
		len(result.Files[0].Baselined) != 1 ||
		len(result.Problems) != 1 ||
		result.Problems[0].Kind != baseline.ProblemStale ||
		result.Problems[0].Remaining != 1 {
		t.Fatalf("Apply() = %#v", result)
	}
}

func TestApplyDoesNotHideChangedOrExpiredDiagnostics(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := loadBaselineFile(t, filepath.Join(root, "pkg", "file.go"))
	diagnostic := baselineDiagnostic(
		file,
		"call-rule",
		"call",
		source.Range{Start: 26, End: 34},
	)
	document, err := baseline.Generate(
		root,
		[]baseline.InputFile{{File: file, Diagnostics: []rules.Diagnostic{diagnostic}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	document.Entries[0].ExpiresOn = "2026-08-13"
	result, err := baseline.Apply(
		root,
		document,
		[]baseline.InputFile{{File: file, Diagnostics: []rules.Diagnostic{diagnostic}}},
		baseline.ApplyOptions{ReportStale: true, ExpiryCutoff: "2026-08-13"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files[0].Diagnostics) != 1 ||
		len(result.Files[0].Baselined) != 0 ||
		len(result.Problems) != 1 ||
		result.Problems[0].Kind != baseline.ProblemExpired {
		t.Fatalf("Apply() expired = %#v", result)
	}

	other := loadBaselineFileWithSource(
		t,
		filepath.Join(root, "pkg", "file.go"),
		"package sample\nfunc run(){changed()}\n",
	)
	changedDiagnostic := baselineDiagnostic(
		other,
		"call-rule",
		"call",
		source.Range{Start: 26, End: 35},
	)
	result, err = baseline.Apply(
		root,
		document,
		[]baseline.InputFile{
			{File: other, Diagnostics: []rules.Diagnostic{changedDiagnostic}},
		},
		baseline.ApplyOptions{ReportStale: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files[0].Diagnostics) != 1 ||
		len(result.Problems) != 1 ||
		result.Problems[0].Kind != baseline.ProblemStale {
		t.Fatalf("Apply() changed = %#v", result)
	}
}

func TestApplyDoesNotReportEntriesOutsideAnalyzedFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := loadBaselineFile(t, filepath.Join(root, "pkg", "file.go"))
	diagnostic := baselineDiagnostic(
		file,
		"call-rule",
		"call",
		source.Range{Start: 26, End: 34},
	)
	document, err := baseline.Generate(
		root,
		[]baseline.InputFile{{File: file, Diagnostics: []rules.Diagnostic{diagnostic}}},
	)
	if err != nil {
		t.Fatal(err)
	}

	result, err := baseline.Apply(
		root,
		document,
		nil,
		baseline.ApplyOptions{ReportStale: true, ExpiryCutoff: "2026-08-13"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Problems) != 0 {
		t.Fatalf(
			"Apply() problems = %#v, want none outside analyzed files",
			result.Problems,
		)
	}
}

func TestApplyIncompleteDoesNotInferProblemsForUnobservedEntries(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := loadBaselineFile(t, filepath.Join(root, "pkg", "file.go"))
	diagnostic := baselineDiagnostic(
		file,
		"call-rule",
		"call",
		source.Range{Start: 26, End: 34},
	)
	document, err := baseline.Generate(
		root,
		[]baseline.InputFile{{File: file, Diagnostics: []rules.Diagnostic{diagnostic}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			name string
			document baseline.Document
			options baseline.ApplyOptions
		}{
			{
				name: "stale",
				document: document,
				options: baseline.ApplyOptions{ReportStale: true, Incomplete: true},
			},
			{
				name: "expired",
				document: func() baseline.Document {
					expired := document
					expired.Entries = slices.Clone(document.Entries)
					expired.Entries[0].ExpiresOn = "2026-08-13"
					return expired
				}(),
				options: baseline.ApplyOptions{
					ReportStale: true,
					ExpiryCutoff: "2026-08-13",
					Incomplete: true,
				},
			},
		} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				result, err := baseline.Apply(
					root,
					test.document,
					[]baseline.InputFile{{File: file}},
					test.options,
				)
				if err != nil {
					t.Fatal(err)
				}
				if len(result.Problems) != 0 {
					t.Fatalf(
						"Apply(incomplete) problems = %#v",
						result.Problems,
					)
				}
			},
		)
	}
}

func FuzzParseCanonicalRoundTrip(f *testing.F) {
	f.Add([]byte(`{"schema_version":1,"entries":[]}`))
	f.Add([]byte(`{"schema_version":2,"entries":null}`))
	f.Fuzz(
		func(t *testing.T, input []byte) {
			document, err := baseline.Parse(
				".glippy-baseline.json",
				input,
				baseline.ParseOptions{KnownRules: []string{"known"}},
			)
			if err != nil {
				return
			}
			encoded, err := baseline.Encode(document)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := baseline.Parse(
				".glippy-baseline.json",
				encoded,
				baseline.ParseOptions{KnownRules: []string{"known"}},
			);
				err != nil {
				t.Fatalf("canonical baseline failed to parse: %v", err)
			}
		},
	)
}

func baselineJSON(ruleID, path, fingerprint string, count int) string {
	return `{"schema_version":1,"entries":[` +
		baselineEntryJSON(ruleID, path, fingerprint, count) +
		`]}`
}

func baselineEntryJSON(ruleID, path, fingerprint string, count int) string {
	return `{"rule_id":"` +
		ruleID +
		`","path":"` +
		path +
		`","message_key":"call","source_fingerprint":"` +
		fingerprint +
		`","count":` +
		strconv.Itoa(count) +
		`}`
}

func loadBaselineFile(t *testing.T, path string) *source.File {
	t.Helper()
	return loadBaselineFileWithSource(t, path, "package sample\nfunc run(){target()}\n")
}

func loadBaselineFileWithSource(t *testing.T, path, input string) *source.File {
	t.Helper()
	file, err := source.Load(path, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func baselineDiagnostic(
	file *source.File,
	ruleID, messageKey string,
	range_ source.Range,
) rules.Diagnostic {
	return rules.Diagnostic{
		RuleID: ruleID,
		Severity: rules.SeverityWarn,
		MessageKey: messageKey,
		Message: "call requires review",
		Path: file.Path(),
		Digest: file.Digest(),
		Range: range_,
	}
}

func TestBaselineRoundTripsCategoryPrefixedPolicyRuleIDs(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := loadBaselineFile(t, filepath.Join(root, "internal", "bootstrap", "file.go"))
	diagnostic := baselineDiagnostic(
		file,
		"context/no-background",
		"nobackground",
		source.Range{Start: 26, End: 34},
	)
	document, err := baseline.Generate(
		root,
		[]baseline.InputFile{{File: file, Diagnostics: []rules.Diagnostic{diagnostic}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := baseline.Encode(document)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := baseline.Parse(
		".glippy-baseline.json",
		encoded,
		baseline.ParseOptions{KnownRules: []string{"context/no-background"}},
	)
	if err != nil {
		t.Fatalf("Parse() rejected a policy rule ID: %v", err)
	}
	if len(parsed.Entries) != 1 || parsed.Entries[0].RuleID != "context/no-background" {
		t.Fatalf("Parse() entries = %#v", parsed.Entries)
	}

	_, err = baseline.Parse(
		".glippy-baseline.json",
		encoded,
		baseline.ParseOptions{KnownRules: []string{"context/no-stored-context"}},
	)
	if err == nil || !strings.Contains(err.Error(), `unknown rule "context/no-background"`) {
		t.Fatalf("Parse() error = %v, want unknown policy rule", err)
	}
}

// zeroWidthEntries generates a baseline for findings reported at a position,
// as policy analyzers report them, in a file with the given source.
func zeroWidthEntries(t *testing.T, input string, offsets ...int) []baseline.Entry {
	t.Helper()
	root := t.TempDir()
	file, _ := source.Load(filepath.Join(root, "file.go"), []byte(input))
	if file == nil {
		t.Fatal("source.Load returned no file")
	}
	diagnostics := make([]rules.Diagnostic, 0, len(offsets))
	for _, offset := range offsets {
		diagnostics = append(
			diagnostics,
			baselineDiagnostic(
				file,
				"context/no-background",
				"nobackground",
				source.Range{Start: offset, End: offset},
			),
		)
	}
	document, err := baseline.Generate(
		root,
		[]baseline.InputFile{{File: file, Diagnostics: diagnostics}},
	)
	if err != nil {
		t.Fatal(err)
	}
	return document.Entries
}

func TestGenerateSeparatesZeroWidthFindingsByDeclaration(t *testing.T) {
	t.Parallel()

	const input = "package sample\n\n" +
		"type Cache struct{}\n\n" +
		"func (c *Cache) Load() { target(); target() }\n\n" +
		"func refresh() { target() }\n"
	reconcile := strings.Index(input, "target()")
	reconcileAgain := strings.Index(input, "target() }")
	transaction := strings.LastIndex(input, "target()")
	if entries := zeroWidthEntries(t, input, reconcile, reconcileAgain);
		len(entries) != 1 || entries[0].Count != 2 {
		t.Fatalf("one declaration's two findings: entries = %#v", entries)
	}
	separate := zeroWidthEntries(t, input, reconcile, transaction)
	if len(separate) != 2 || separate[0].Count != 1 || separate[1].Count != 1 {
		t.Fatalf("two declarations: entries = %#v", separate)
	}

	// Moving the code or editing another declaration keeps the fingerprints.
	const moved = "package sample\n\n// Cache keeps rows.\n" +
		"type Cache struct{ rows int }\n\n\n" +
		"func (c *Cache) Load() { target(); target() }\n\n" +
		"func refresh() { target() }\n"
	again := zeroWidthEntries(
		t,
		moved,
		strings.Index(moved, "target()"),
		strings.LastIndex(moved, "target()"),
	)
	if !slices.Equal(separate, again) {
		t.Fatalf("unrelated edit changed entries:\n%#v\n%#v", separate, again)
	}
}

func TestApplyReportsZeroWidthFindingInAnotherDeclaration(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	const input = "package sample\n\n" +
		"func first() { target() }\n\n" +
		"func second() { target() }\n"
	file := loadBaselineFileWithSource(t, filepath.Join(root, "file.go"), input)
	at := func(offset int) rules.Diagnostic {
		return baselineDiagnostic(
			file,
			"context/no-background",
			"nobackground",
			source.Range{Start: offset, End: offset},
		)
	}
	first := at(strings.Index(input, "target()"))
	second := at(strings.LastIndex(input, "target()"))
	document, err := baseline.Generate(
		root,
		[]baseline.InputFile{{File: file, Diagnostics: []rules.Diagnostic{first}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err := baseline.Apply(
		root,
		document,
		[]baseline.InputFile{{File: file, Diagnostics: []rules.Diagnostic{second}}},
		baseline.ApplyOptions{ReportStale: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files[0].Diagnostics) != 1 || len(result.Problems) != 1 {
		t.Fatalf("Apply() = %#v", result)
	}
}

func TestGenerateNamesZeroWidthDeclarationKinds(t *testing.T) {
	t.Parallel()

	// Every finding is at the same token, so only the declaration name
	// separates the fingerprints, and each must match its pinned name.
	const input = "package target\n\n" +
		"import target \"context\"\n\n" +
		"type (\n\tA target\n\tB target\n)\n\n" +
		"type C target\n\n" +
		"var x, y = target, 1\n\n" +
		"func (A) Run() { target() }\n\n" +
		"func (*C) Run() { target() }\n\n" +
		"func () Run() { target() }\n\n" +
		"func Run() { target() }\n"
	names := []string{
		"file",
		"import \"context\"",
		"type A",
		"type B",
		"type C",
		"var x,y",
		"func (A).Run",
		"func (*C).Run",
		"func ().Run",
		"func Run",
	}
	var offsets []int
	for rest, base := input, 0; ; {
		index := strings.Index(rest, "target")
		if index < 0 {
			break
		}
		offsets = append(offsets, base + index)
		base += index + len("target")
		rest = rest[index + len("target"):]
	}
	entries := zeroWidthEntries(t, input, offsets...)
	want := make([]string, 0, len(names))
	for _, name := range names {
		hash := sha256.Sum256(
			[]byte("glippy-baseline-source-v2\x00" + name + "\x00token\x00target"),
		)
		want = append(want, hex.EncodeToString(hash[:]))
	}
	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Count != 1 {
			t.Fatalf("entry = %#v", entry)
		}
		got = append(got, entry.SourceFingerprint)
	}
	slices.Sort(want)
	if len(offsets) != len(names) || !slices.Equal(got, want) {
		t.Fatalf("fingerprints = %v, want %v", got, want)
	}
}

func TestGenerateGivesZeroWidthFindingsInUnparsedFilesTheFileScope(t *testing.T) {
	t.Parallel()

	const input = "package sample\nfunc first( { target() }\nfunc second( { target() }\n"
	entries := zeroWidthEntries(
		t,
		input,
		strings.Index(input, "target"),
		strings.LastIndex(input, "target"),
	)
	if len(entries) != 1 || entries[0].Count != 2 {
		t.Fatalf("entries = %#v", entries)
	}
}

func TestGenerateSeparatesRepeatedSpansByDeclaration(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	const input = "package sample\n\n" +
		"func first() { target() }\n\n" +
		"func second() { target() }\n"
	file := loadBaselineFileWithSource(t, filepath.Join(root, "file.go"), input)
	at := func(offset int) rules.Diagnostic {
		return baselineDiagnostic(
			file,
			"call-rule",
			"call",
			source.Range{Start: offset, End: offset + len("target()")},
		)
	}
	document, err := baseline.Generate(
		root,
		[]baseline.InputFile{
			{
				File: file,
				Diagnostics: []rules.Diagnostic{
					at(strings.Index(input, "target()")),
					at(strings.LastIndex(input, "target()")),
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if document.SchemaVersion != 2 || len(document.Entries) != 2 {
		t.Fatalf("Generate() = %#v", document)
	}
}

func TestApplyKeepsLegacySpanFingerprints(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := loadBaselineFile(t, filepath.Join(root, "file.go"))
	diagnostic := baselineDiagnostic(
		file,
		"call-rule",
		"call",
		source.Range{Start: 26, End: 34},
	)
	// SHA-256 of "glippy-baseline-source-v1\x00target()", as Glippy 1.4
	// generated it.
	document, err := baseline.Parse(
		".glippy-baseline.json",
		[]byte(
			baselineJSON(
				"call-rule",
				"file.go",
				"7016433ce83d8f902a42313a0e3e3beb1971c1e56b7f9ff521273074c128a8f1",
				1,
			),
		),
		baseline.ParseOptions{KnownRules: []string{"call-rule"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err := baseline.Apply(
		root,
		document,
		[]baseline.InputFile{{File: file, Diagnostics: []rules.Diagnostic{diagnostic}}},
		baseline.ApplyOptions{ReportStale: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files[0].Baselined) != 1 || len(result.Problems) != 0 {
		t.Fatalf("Apply() = %#v", result)
	}
}

func TestGenerateKeepsGroupedSpecificationIdentityWhenTheGroupGrows(t *testing.T) {
	t.Parallel()

	const before = "package sample\n\nimport (\n\t\"context\"\n\t\"fmt\"\n)\n"
	const after = "package sample\n\nimport (\n\t\"context\"\n\t\"errors\"\n\t\"fmt\"\n)\n"
	first := zeroWidthEntries(t, before, strings.Index(before, "\"context\""))
	second := zeroWidthEntries(t, after, strings.Index(after, "\"context\""))
	if !slices.Equal(first, second) {
		t.Fatalf("adding an import changed the entry:\n%#v\n%#v", first, second)
	}
	// The import keyword is in no specification, so it names the group.
	group := zeroWidthEntries(t, before, strings.Index(before, "import"))
	if len(group) != 1 || group[0].SourceFingerprint == first[0].SourceFingerprint {
		t.Fatalf("group entry = %#v", group)
	}
}

func TestGenerateSeparatesDocCommentFindingsByDeclaration(t *testing.T) {
	t.Parallel()

	const input = "package sample\n\n" +
		"// Deprecated:\nfunc first() {}\n\n" +
		"// Deprecated:\nfunc second() {}\n\n" +
		"const (\n\t// Deprecated:\n\tA = 1\n\t// Deprecated:\n\tB = 2\n)\n"
	var offsets []int
	for rest, base := input, 0; ; {
		index := strings.Index(rest, "// Deprecated:")
		if index < 0 {
			break
		}
		offsets = append(offsets, base + index)
		base += index + 1
		rest = rest[index + 1:]
	}
	entries := zeroWidthEntries(t, input, offsets...)
	if len(offsets) != 4 || len(entries) != 4 {
		t.Fatalf("doc comment findings: offsets %v, entries %#v", offsets, entries)
	}
}

func TestGenerateIgnoresMessageWording(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	const input = "package sample\n\nfunc first() { target() }\n"
	file := loadBaselineFileWithSource(t, filepath.Join(root, "file.go"), input)
	offset := strings.Index(input, "target")
	generate := func(message string) baseline.Entry {
		t.Helper()
		diagnostic := baselineDiagnostic(
			file,
			"context/no-background",
			"nobackground",
			source.Range{Start: offset, End: offset},
		)
		diagnostic.Message = message
		document, err := baseline.Generate(
			root,
			[]baseline.InputFile{
				{File: file, Diagnostics: []rules.Diagnostic{diagnostic}},
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return document.Entries[0]
	}
	if generate("first wording") != generate("other.go:12:3 second wording") {
		t.Fatal("message wording changed the fingerprint")
	}
}

func TestGenerateSharesIdentityOfSameNamedDeclarations(t *testing.T) {
	t.Parallel()

	const input = "package sample\n\n" +
		"func init() { target() }\n\n" +
		"func init() { target() }\n"
	entries := zeroWidthEntries(
		t,
		input,
		strings.Index(input, "target"),
		strings.LastIndex(input, "target"),
	)
	if len(entries) != 1 || entries[0].Count != 2 {
		t.Fatalf("entries = %#v", entries)
	}
}

func TestGenerateIdentifiesZeroWidthFindingsByToken(t *testing.T) {
	t.Parallel()

	const input = "package sample\n\nfunc first() { a := 1 + 2; _ = a }"
	entries := zeroWidthEntries(
		t,
		input,
		strings.Index(input, "a :="),
		strings.Index(input, ":="),
		strings.Index(input, "+"),
		strings.Index(input, "1"),
		len(input),
	)
	if len(entries) != 5 {
		t.Fatalf("entries = %#v", entries)
	}
}

// widenedInput holds two self-assignments in separate declarations. Glippy
// 1.x reported them at their start alone; later releases underline the whole
// statement from the same start.
const widenedInput = "package sample\n\n" +
	"func first(value int) { value = value; value = value }\n\n" +
	"func second(value int) { value = value }\n"

func widenedDiagnostics(file *source.File, width int) []rules.Diagnostic {
	diagnostics := make([]rules.Diagnostic, 0, 3)
	for offset := 0; ; {
		index := strings.Index(widenedInput[offset:], "value = value")
		if index < 0 {
			return diagnostics
		}
		start := offset + index
		diagnostic := baselineDiagnostic(
			file,
			"self-assignment",
			"assign",
			source.Range{Start: start, End: start + width},
		)
		diagnostic.WidenedFromPoint = width > 0
		diagnostics = append(diagnostics, diagnostic)
		offset = start + 1
	}
}

func TestApplyMatchesPointBaselinesAfterTheRangeWidens(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := loadBaselineFileWithSource(t, filepath.Join(root, "file.go"), widenedInput)
	points := widenedDiagnostics(file, 0)
	widened := widenedDiagnostics(file, len("value = value"))
	// The baseline was generated before the range widened, and covers the
	// two findings in first only.
	document, err := baseline.Generate(
		root,
		[]baseline.InputFile{{File: file, Diagnostics: points[:2]}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(document.Entries) != 1 || document.Entries[0].Count != 2 {
		t.Fatalf("Generate() = %#v", document)
	}
	result, err := baseline.Apply(
		root,
		document,
		[]baseline.InputFile{{File: file, Diagnostics: widened}},
		baseline.ApplyOptions{ReportStale: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	applied := result.Files[0]
	if len(applied.Baselined) != 2 ||
		applied.Baselined[0].Range != widened[0].Range ||
		applied.Baselined[1].Range != widened[1].Range ||
		len(applied.Diagnostics) != 1 ||
		applied.Diagnostics[0].Range != widened[2].Range ||
		len(result.Problems) != 0 {
		t.Fatalf("Apply() = %#v", result)
	}

	// A baseline generated after the change uses the span and still
	// matches exactly.
	current, err := baseline.Generate(
		root,
		[]baseline.InputFile{{File: file, Diagnostics: widened[:2]}},
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err = baseline.Apply(
		root,
		current,
		[]baseline.InputFile{{File: file, Diagnostics: widened}},
		baseline.ApplyOptions{ReportStale: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files[0].Baselined) != 2 ||
		len(result.Files[0].Diagnostics) != 1 ||
		len(result.Problems) != 0 {
		t.Fatalf("Apply(current) = %#v", result)
	}
}

func TestApplyMatchesLegacyPointBaselinesAfterTheRangeWidens(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := loadBaselineFileWithSource(t, filepath.Join(root, "file.go"), widenedInput)
	widened := widenedDiagnostics(file, len("value = value"))
	// Glippy 1.5 and earlier fingerprinted a point finding by its empty span.
	sum := sha256.Sum256([]byte("glippy-baseline-source-v1\x00"))
	document, err := baseline.Parse(
		".glippy-baseline.json",
		[]byte(baselineJSON("self-assignment", "file.go", hex.EncodeToString(sum[:]), 2)),
		baseline.ParseOptions{KnownRules: []string{"self-assignment"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	document.Entries[0].MessageKey = "assign"
	result, err := baseline.Apply(
		root,
		document,
		[]baseline.InputFile{{File: file, Diagnostics: widened}},
		baseline.ApplyOptions{ReportStale: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files[0].Baselined) != 2 ||
		len(result.Files[0].Diagnostics) != 1 ||
		len(result.Problems) != 0 {
		t.Fatalf("Apply() = %#v", result)
	}
}

func TestApplyReportsExpiredPointBaselinesAfterTheRangeWidens(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := loadBaselineFileWithSource(t, filepath.Join(root, "file.go"), widenedInput)
	points := widenedDiagnostics(file, 0)
	widened := widenedDiagnostics(file, len("value = value"))
	document, err := baseline.Generate(
		root,
		[]baseline.InputFile{{File: file, Diagnostics: points[2:]}},
	)
	if err != nil {
		t.Fatal(err)
	}
	document.Entries[0].ExpiresOn = "2026-01-01"
	result, err := baseline.Apply(
		root,
		document,
		[]baseline.InputFile{{File: file, Diagnostics: widened}},
		baseline.ApplyOptions{ExpiryCutoff: "2026-06-01", Incomplete: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files[0].Baselined) != 0 ||
		len(result.Files[0].Diagnostics) != 3 ||
		len(result.Problems) != 1 ||
		result.Problems[0].Kind != baseline.ProblemExpired {
		t.Fatalf("Apply() = %#v", result)
	}
}

func TestGenerateRejectsDiagnosticsWithoutSourceIdentity(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := loadBaselineFileWithSource(t, filepath.Join(root, "file.go"), widenedInput)
	valid := widenedDiagnostics(file, 0)[0]
	noRule := valid
	noRule.RuleID = ""
	otherFile := valid
	otherFile.Path = filepath.Join(root, "other.go")
	outOfRange := valid
	outOfRange.Range = source.Range{Start: 0, End: len(widenedInput) + 1}
	tests := []struct {
		name string
		diagnostic rules.Diagnostic
		want string
	}{
		{name: "rule", diagnostic: noRule, want: "no rule ID or message key"},
		{name: "path", diagnostic: otherFile, want: "source identity does not match"},
		{name: "range", diagnostic: outOfRange, want: "invalid source range"},
	}
	for _, test := range tests {
		_, err := baseline.Generate(
			root,
			[]baseline.InputFile{
				{File: file, Diagnostics: []rules.Diagnostic{test.diagnostic}},
			},
		)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s: Generate() error = %v, want %q", test.name, err, test.want)
		}
	}
	_, err := baseline.Apply(
		root,
		baseline.Document{
			SchemaVersion: baseline.SchemaVersion,
			Entries: []baseline.Entry{},
		},
		[]baseline.InputFile{{File: file, Diagnostics: []rules.Diagnostic{noRule}}},
		baseline.ApplyOptions{},
	)
	if err == nil || !strings.Contains(err.Error(), "no rule ID") {
		t.Fatalf("Apply() error = %v", err)
	}
}

func TestApplyKeepsPointEntriesFromOwningFindingsThatAlwaysHadASpan(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	file := loadBaselineFileWithSource(t, filepath.Join(root, "file.go"), widenedInput)
	points := widenedDiagnostics(file, 0)
	// The same rule, message key, declaration and start token, but the rule
	// reported this finding with its span; it was never a point.
	ranged := widenedDiagnostics(file, len("value"))
	for index := range ranged {
		ranged[index].WidenedFromPoint = false
	}
	for _, version := range []int{baseline.SchemaVersion, baseline.LegacySchemaVersion} {
		document, err := baseline.Generate(
			root,
			[]baseline.InputFile{{File: file, Diagnostics: points[:1]}},
		)
		if err != nil {
			t.Fatal(err)
		}
		if version == baseline.LegacySchemaVersion {
			sum := sha256.Sum256([]byte("glippy-baseline-source-v1\x00"))
			document.SchemaVersion = version
			document.Entries[0].SourceFingerprint = hex.EncodeToString(sum[:])
		}
		result, err := baseline.Apply(
			root,
			document,
			[]baseline.InputFile{{File: file, Diagnostics: ranged[:1]}},
			baseline.ApplyOptions{ReportStale: true},
		)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Files[0].Baselined) != 0 ||
			len(result.Files[0].Diagnostics) != 1 ||
			len(result.Problems) != 1 ||
			result.Problems[0].Kind != baseline.ProblemStale {
			t.Fatalf("schema %d: Apply() = %#v", version, result)
		}
	}
}
