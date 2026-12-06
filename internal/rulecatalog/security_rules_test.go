package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestTLSInsecureSkipVerifyReportsConstantTrue(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
)

type wrapper struct{ tls *tls.Config }

func literal() *tls.Config {
	return &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}
}

func value() tls.Config {
	return tls.Config{InsecureSkipVerify: !false}
}

func transport() *http.Transport {
	return &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
}

func assigned(w *wrapper) {
	w.tls = &tls.Config{}
	w.tls.InsecureSkipVerify = true
}

func nilVerifier() *tls.Config {
	return &tls.Config{InsecureSkipVerify: true, VerifyConnection: nil}
}

func convertedNilVerifier() *tls.Config {
	return &tls.Config{InsecureSkipVerify: true, VerifyConnection: (func(tls.ConnectionState) error)(nil)}
}

func declared() tls.Config {
	var config tls.Config
	config.InsecureSkipVerify, config.ServerName = true, "example.com"
	return config
}

type endpoints struct{ client, server *tls.Config }

func otherConfigVerified(e *endpoints, check func(tls.ConnectionState) error) {
	e.client.InsecureSkipVerify = true
	e.server.VerifyConnection = check
}

type embedded struct{ *tls.Config }

func promoted(c embedded) {
	c.InsecureSkipVerify = true
}

func both(a, b *tls.Config) {
	a.InsecureSkipVerify, b.InsecureSkipVerify = true, true
}

func switched(pinned bool, pin func([][]byte, [][]*x509.Certificate) error) *tls.Config {
	var cfg *tls.Config
	switch {
	case pinned:
		cfg = &tls.Config{InsecureSkipVerify: !false, VerifyPeerCertificate: pin}
	default:
		cfg = &tls.Config{InsecureSkipVerify: true}
	}
	return cfg
}

func rebound(check func(tls.ConnectionState) error) *tls.Config {
	cfg := &tls.Config{VerifyConnection: check}
	cfg = &tls.Config{InsecureSkipVerify: true}
	return cfg
}

func verifierFirst(a, other *tls.Config, check func(tls.ConnectionState) error) {
	a.VerifyConnection = check
	a = other
	a.InsecureSkipVerify = true
}

type host struct{ tls *tls.Config }

func prefixRebound(h, other *host, check func(tls.ConnectionState) error) {
	h.tls.VerifyConnection = check
	h = other
	h.tls.InsecureSkipVerify = true
}

func copiedFirst(check func(tls.ConnectionState) error) (tls.Config, tls.Config) {
	base := tls.Config{InsecureSkipVerify: true}
	clone := base
	base.VerifyConnection = check
	return base, clone
}

type inner struct{ *tls.Config }

type outer struct{ inner }

func twoLevels(o outer) {
	o.InsecureSkipVerify = true
}

type outerPinned struct{ innerPinned }

type innerPinned struct{ *tls.Config }

type pinned struct{ *tls.Config }

type holder struct{ tls *tls.Config }

func assignedWithVerification(check func(tls.ConnectionState) error) *tls.Config {
	config := &tls.Config{}
	config.InsecureSkipVerify = true
	config.VerifyConnection = check
	return config
}

func literalThenVerifier(pin func([][]byte, [][]*x509.Certificate) error) *tls.Config {
	cfg := &tls.Config{InsecureSkipVerify: true}
	cfg.VerifyPeerCertificate = pin
	return cfg
}

func verifierLiteralThenSkip(check func(tls.ConnectionState) error) *tls.Config {
	var cfg = &tls.Config{VerifyConnection: check}
	cfg.InsecureSkipVerify = true
	return cfg
}

func fieldBound(h *holder, check func(tls.ConnectionState) error) {
	h.tls = &tls.Config{InsecureSkipVerify: true}
	h.tls.VerifyConnection = check
}

func promotedVerified(p pinned, check func(tls.ConnectionState) error) {
	p.InsecureSkipVerify = true
	p.VerifyConnection = check
}

func twoLevelsVerified(o outerPinned, check func(tls.ConnectionState) error) {
	o.InsecureSkipVerify = true
	o.VerifyConnection = check
}
`
	result := runSecurityRule(
		t,
		"tls-insecure-skip-verify",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"tls-insecure-skip-verify",
		"insecure-skip-verify",
		[]string{
			"InsecureSkipVerify: true",
			"InsecureSkipVerify: !false",
			"InsecureSkipVerify: true",
			"w.tls.InsecureSkipVerify",
			"InsecureSkipVerify: true",
			"InsecureSkipVerify: true",
			"config.InsecureSkipVerify",
			"e.client.InsecureSkipVerify",
			"c.InsecureSkipVerify",
			"a.InsecureSkipVerify",
			"b.InsecureSkipVerify",
			"InsecureSkipVerify: true",
			"InsecureSkipVerify: true",
			"a.InsecureSkipVerify",
			"h.tls.InsecureSkipVerify",
			"InsecureSkipVerify: true",
			"o.InsecureSkipVerify",
			"config.InsecureSkipVerify",
			"InsecureSkipVerify: true",
			"cfg.InsecureSkipVerify",
			"InsecureSkipVerify: true",
			"p.InsecureSkipVerify",
			"o.InsecureSkipVerify",
		},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"TLS certificate verification is switched off, so any certificate is accepted" ||
			diagnostic.Help !=
				"trust the server's certificate authority through RootCAs, set VerifyConnection in the same tls.Config literal, or suppress with the reason" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("tls-insecure-skip-verify diagnostic = %#v", diagnostic)
		}
	}
}

func TestTLSInsecureSkipVerifyIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"tls-insecure-skip-verify",
		map[string]string{
			"sample.go": `package sample

import (
	"crypto/tls"
	"crypto/x509"
)

type options struct{ InsecureSkipVerify bool }

func configured(insecure bool) *tls.Config {
	return &tls.Config{InsecureSkipVerify: insecure}
}

func explicitFalse() *tls.Config {
	return &tls.Config{InsecureSkipVerify: false}
}

func customVerification(check func(tls.ConnectionState) error) *tls.Config {
	return &tls.Config{InsecureSkipVerify: true, VerifyConnection: check}
}

func peerVerification() *tls.Config {
	return &tls.Config{
		InsecureSkipVerify: true,
		VerifyPeerCertificate: func([][]byte, [][]*x509.Certificate) error { return nil },
	}
}

func otherType() options {
	value := options{InsecureSkipVerify: true}
	value.InsecureSkipVerify = true
	return value
}

`,
			"sample_test.go": `package sample

import (
	"crypto/tls"
	"testing"
)

func TestServer(t *testing.T) {
	_ = &tls.Config{InsecureSkipVerify: true}
}
`,
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"tls-insecure-skip-verify near misses in %s = %#v",
				file.Path,
				file.Diagnostics,
			)
		}
	}
}

func TestWorldWritableChmodReportsOthersWriteBit(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io/fs"
	operating "os"
)

const shared = 0o666

func change(path string, file *operating.File, root *operating.Root) {
	_ = operating.Chmod(path, 0o777)
	_ = operating.Chmod(path, shared)
	_ = file.Chmod(0o602)
	_ = root.Chmod("name", fs.FileMode(0o1777))
	_ = operating.Chmod(path, 0o750|0o002)
	_ = operating.Chmod("app.conf", operating.ModeSticky|0o666)
}
`
	result := runSecurityRule(t, "world-writable-chmod", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"world-writable-chmod",
		"world-writable-mode",
		[]string{
			"0o777",
			"shared",
			"0o602",
			"fs.FileMode(0o1777)",
			"0o750|0o002",
			"operating.ModeSticky|0o666",
		},
	)
	want := []string{
		"mode 0o777 lets every user write to the file",
		"mode 0o666 lets every user write to the file",
		"mode 0o602 lets every user write to the file",
		"mode 0o1777 lets every user write to the file",
		"mode 0o752 lets every user write to the file",
		"mode 0o666 lets every user write to the file",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != want[index] ||
			diagnostic.Help !=
				"drop the others-write bit, for example 0o644 for a file or 0o755 for a directory" {
			t.Fatalf("world-writable-chmod diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestWorldWritableChmodIgnoresNearMisses(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"world-writable-chmod",
		map[string]string{
			"sample.go": `package sample

import "os"

type store struct{}

func (store) Chmod(path string, mode os.FileMode) error { return nil }

func change(path string, mode os.FileMode, info os.FileInfo) {
	_ = os.Chmod(path, 0o644)
	_ = os.Chmod(path, 0o770)
	_ = os.Chmod(path, mode)
	_ = os.Chmod(path, info.Mode().Perm()&^0o222)
	_ = os.Chmod(path, os.ModeSticky|0o777)
	_ = os.WriteFile(path, nil, 0o666)
	_ = os.MkdirAll(path, 0o777)
	_, _ = os.OpenFile(path, os.O_CREATE, 0o666)
	_ = store{}.Chmod(path, 0o777)
}
`,
			"sample_test.go": "package sample\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestShared(t *testing.T) { _ = os.Chmod(t.TempDir(), 0o777) }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("world-writable-chmod near misses = %#v", file.Diagnostics)
		}
	}
}

func TestPermissiveFileModeReportsWideModes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io/ioutil"
	"os"
	"syscall"
)

const createFlags = os.O_CREATE | os.O_WRONLY

func write(path string, root *os.Root, file *os.File) {
	_ = os.WriteFile(path, nil, 0o644)
	_ = ioutil.WriteFile(path, nil, 0o640)
	_, _ = os.OpenFile(path, createFlags, 0o660)
	_, _ = os.OpenFile(path, syscall.O_CREAT, 0o662)
	_, _ = os.OpenFile(path, os.O_CREATE, 0o640)
	_ = os.Chmod(path, 0o710)
	_ = file.Chmod(0o666)
	_ = os.Mkdir(path, 0o755)
	_ = os.MkdirAll(path, 0o777)
	_ = root.Mkdir("child", 0o770)
	_ = root.WriteFile("child", nil, 0o604)
}
`
	result := runSecurityRule(t, "permissive-file-mode", map[string]string{"sample.go": input})
	want := []struct {
		key, text, message string
	}{
		{"permissive-file-mode", "0o644", "file mode 0o644 grants more than 0o600"},
		{"permissive-file-mode", "0o640", "file mode 0o640 grants more than 0o600"},
		{"permissive-file-mode", "0o660", "file mode 0o660 grants more than 0o600"},
		{"permissive-file-mode", "0o662", "file mode 0o662 grants more than 0o600"},
		{"permissive-file-mode", "0o640", "file mode 0o640 grants more than 0o600"},
		{"permissive-mode", "0o710", "mode 0o710 grants more than 0o600"},
		{"permissive-mode", "0o666", "mode 0o666 grants more than 0o600"},
		{
			"permissive-directory-mode",
			"0o755",
			"directory mode 0o755 grants more than 0o750",
		},
		{
			"permissive-directory-mode",
			"0o777",
			"directory mode 0o777 grants more than 0o750",
		},
		{
			"permissive-directory-mode",
			"0o770",
			"directory mode 0o770 grants more than 0o750",
		},
		{"permissive-file-mode", "0o604", "file mode 0o604 grants more than 0o600"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("permissive-file-mode diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		help := "use 0o600 or narrower"
		if diagnostic.MessageKey == "permissive-directory-mode" {
			help = "use 0o750 or narrower"
		}
		if diagnostic.MessageKey != want[index].key ||
			input[diagnostic.Range.Start:diagnostic.Range.End] != want[index].text ||
			diagnostic.Message != want[index].message ||
			diagnostic.Help != help {
			t.Fatalf("permissive-file-mode diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestPermissiveFileModeIgnoresNarrowAndUnknownModes(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"permissive-file-mode",
		map[string]string{
			"sample.go": `package sample

import "os"

func write(path string, mode os.FileMode) {
	_ = os.WriteFile(path, nil, 0o600)
	_ = os.WriteFile(path, nil, 0o400)
	_ = os.WriteFile(path, nil, 0o700)
	_ = os.Mkdir(path, 0o750)
	_ = os.MkdirAll(path, 0o700)
	_ = os.Chmod(path, mode)
	_, _ = os.Create(path)
	_, _ = os.CreateTemp("", "x")
	_, _ = os.OpenFile(path, os.O_RDONLY, 0o644)
	_, _ = os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o644)
}
`,
			"sample_test.go": "package sample\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestWrite(t *testing.T) { _ = os.WriteFile(\"x\", nil, 0o644) }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("permissive-file-mode near misses = %#v", file.Diagnostics)
		}
	}
}

func TestSecurityRulesHonorSuppressionsAndGeneratedFiles(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"tls-insecure-skip-verify",
		map[string]string{
			"suppressed.go": "package sample\n\nimport \"crypto/tls\"\n\nfunc suppressed() *tls.Config {\n\t//glippy:ignore tls-insecure-skip-verify -- the caller opted in\n\treturn &tls.Config{InsecureSkipVerify: true}\n}\n",
			"generated.go": "// Code generated by tool; DO NOT EDIT.\n\npackage sample\n\nimport \"crypto/tls\"\n\nfunc generated() *tls.Config { return &tls.Config{InsecureSkipVerify: true} }\n",
		},
	)
	suppressed := 0
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("suppressed or generated result = %#v", result)
		}
		suppressed += len(file.Suppressed)
	}
	if suppressed != 1 {
		t.Fatalf("suppressed = %d, result = %#v", suppressed, result)
	}
}

func TestSecurityRuleMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			id string
			interests []rules.NodeKind
			limitations int
			preset rules.Preset
		}{
			{
				"tls-insecure-skip-verify",
				[]rules.NodeKind{rules.NodeCompositeLit, rules.NodeAssignStmt},
				4,
				rules.PresetSuspicious,
			},
			{
				"world-writable-chmod",
				[]rules.NodeKind{rules.NodeCallExpr},
				5,
				rules.PresetSuspicious,
			},
			{
				"permissive-file-mode",
				[]rules.NodeKind{rules.NodeCallExpr},
				7,
				rules.PresetRestriction,
			},
			{
				"weak-hash",
				[]rules.NodeKind{rules.NodeSelectorExpr},
				4,
				rules.PresetRestriction,
			},
			{
				"weak-hmac",
				[]rules.NodeKind{rules.NodeCallExpr},
				3,
				rules.PresetRestriction,
			},
			{
				"weak-signature-hash",
				[]rules.NodeKind{rules.NodeCallExpr},
				4,
				rules.PresetSuspicious,
			},
			{
				"sql-value-interpolation",
				[]rules.NodeKind{rules.NodeCallExpr},
				7,
				rules.PresetSuspicious,
			},
			{
				"math-rand-token",
				[]rules.NodeKind{rules.NodeIndexExpr},
				5,
				rules.PresetSuspicious,
			},
			{
				"math-rand-use",
				[]rules.NodeKind{rules.NodeCallExpr},
				4,
				rules.PresetRestriction,
			},
			{
				"sql-string-building",
				[]rules.NodeKind{rules.NodeCallExpr},
				6,
				rules.PresetRestriction,
			},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{test.preset}) ||
			metadata.MinimumGoVersion != "1.25" ||
			metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(metadata.NodeInterests, test.interests) ||
			!reflect.DeepEqual(
				metadata.Categories,
				[]rules.Category{rules.CategorySafety, rules.CategorySuspicious},
			) ||
			metadata.RunOnGenerated ||
			metadata.RunDespiteTypeErrors ||
			len(metadata.Fixes) != 0 ||
			len(metadata.KnownLimitations) != test.limitations {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
}

func TestSecurityRulesRejectMissingInputs(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.Rule{
			rules.NewTLSInsecureSkipVerifyRule(),
			rules.NewWorldWritableChmodRule(),
			rules.NewPermissiveFileModeRule(),
			rules.NewWeakHashRule(),
			rules.NewWeakHMACRule(),
			rules.NewWeakSignatureHashRule(),
			rules.NewSQLValueInterpolationRule(),
			rules.NewMathRandTokenRule(),
			rules.NewMathRandUseRule(),
			rules.NewSQLStringBuildingRule(),
		} {
		typed, ok := rule.(rules.TypesRule)
		if !ok {
			t.Fatalf("%s is not a types rule", rule.Metadata().ID)
		}
		if _, err := typed.RunTypes(nil, nil); err == nil {
			t.Fatalf("%s accepted a missing context", rule.Metadata().ID)
		}
	}
}

func runSecurityRule(t *testing.T, ruleID string, files map[string]string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/security\n\ngo 1.25.0\n")
	for name, content := range files {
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
			Overrides: map[string]rules.Severity{ruleID: rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf(
			"%s package load = diagnostics %#v, source problems %#v",
			ruleID,
			result.LoadDiagnostics,
			result.SourceProblems,
		)
	}
	return result
}
