package rulecatalog_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func assertNoDiagnostics(t *testing.T, ruleID string, files map[string]string) {
	t.Helper()
	result := runSecurityRule(t, ruleID, files)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("%s reported %#v", ruleID, file.Diagnostics)
		}
	}
}

func TestListenAllInterfacesReportsWildcardHosts(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"crypto/tls"
	"net"
	"net/http"
)

const public = "0.0.0.0:9000"

func listen(config *tls.Config, address string, handler http.Handler) {
	_, _ = net.Listen("tcp", ":8080")
	_, _ = net.Listen("tcp", public)
	_, _ = tls.Listen("tcp", "[::]:8443", config)
	_, _ = net.Listen("tcp", "127.0.0.1:8080")
	_, _ = net.Listen("tcp", "localhost:8080")
	_, _ = net.Listen("tcp", "0a0b0c0d:80")
	_, _ = net.Listen("tcp", address)
	_, _ = net.Listen("tcp", "missing-port")
	_, _ = net.ListenPacket("udp", ":53")
	var listener net.ListenConfig
	_, _ = listener.Listen(nil, "tcp", ":80")
	_ = http.ListenAndServe(":8081", handler)
	_ = http.ListenAndServeTLS("[::0]:8444", "cert.pem", "key.pem", handler)
	_ = &http.Server{Addr: "[0:0:0:0:0:0:0:0]:8082", Handler: handler}
	_ = &http.Server{Addr: "127.0.0.1:8083"}
	_ = http.Server{Handler: handler}
	_ = http.ListenAndServe("", handler)
	_ = &http.Server{Addr: ""}
	_ = http.ListenAndServe("10.0.0.1:80", handler)
	_ = http.StatusText(200)
	_ = []string{"0.0.0.0:1"}
}
`
	result := runSecurityRule(t, "listen-all-interfaces", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"listen-all-interfaces",
		"listen-all-interfaces",
		[]string{
			`":8080"`,
			"public",
			`"[::]:8443"`,
			`":8081"`,
			`"[::0]:8444"`,
			`"[0:0:0:0:0:0:0:0]:8082"`,
			`""`,
			`""`,
		},
	)
	if message := result.Files[0].Diagnostics[1].Message;
		message !=
			`the listener on "0.0.0.0:9000" accepts connections on every network interface` {
		t.Fatalf("listen-all-interfaces message = %q", message)
	}
}

func TestHTTPDirRootReportsTheRootPath(t *testing.T) {
	t.Parallel()

	input := `package sample

import "net/http"

const root = "/"

type Dir string

func handlers(directory string) {
	_ = http.FileServer(http.Dir("/"))
	_ = http.FileServer(http.Dir(root))
	_ = http.FileServer(http.Dir("/srv/public"))
	_ = http.FileServer(http.Dir(directory))
	_ = Dir("/")
	_ = string("/")
	_ = http.StatusText(200)
	_ = []string{"0.0.0.0:1"}
}
`
	result := runSecurityRule(t, "http-dir-root", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"http-dir-root",
		"http-dir-root",
		[]string{`http.Dir("/")`, "http.Dir(root)"},
	)
}

func TestPredictableTempFileReportsSharedTempPaths(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io/ioutil"
	"os"
	"path"
	"path/filepath"
)

func files(name string, data []byte, parts []string) {
	_, _ = os.Create("/tmp/report.csv")
	_ = os.WriteFile("/var/tmp/cache", data, 0o600)
	_ = ioutil.WriteFile("/usr/tmp/state", data, 0o600)
	_, _ = os.Create(os.TempDir() + "/" + name)
	_, _ = os.Create(filepath.Join(os.TempDir(), name))
	_, _ = os.Create(path.Join("/tmp", "nested", name))
	_, _ = os.Create(("/tmp/" + name))
	_, _ = os.Create("/tmp")
	_, _ = os.Create("/srv/tmp/report.csv")
	_, _ = os.Create("/tmpfile")
	_, _ = os.Create(name)
	_, _ = os.Create(filepath.Join(name, "/tmp"))
	_, _ = os.Create(filepath.Join(parts...))
	_, _ = os.Create(filepath.Join())
	_, _ = os.Create(filepath.Clean("/tmp/x"))
	_, _ = os.CreateTemp("", "report-*.csv")
	_, _ = os.Open("/tmp/report.csv")
}
`
	result := runSecurityRule(t, "predictable-temp-file", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"predictable-temp-file",
		"predictable-temp-file",
		[]string{
			`"/tmp/report.csv"`,
			`"/var/tmp/cache"`,
			`"/usr/tmp/state"`,
			`os.TempDir() + "/" + name`,
			"filepath.Join(os.TempDir(), name)",
			`path.Join("/tmp", "nested", name)`,
			`("/tmp/" + name)`,
			`"/tmp"`,
		},
	)
}

func TestWalkPathRaceReportsPathsFromTheCallback(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"io/fs"
	"io/ioutil"
	"os"
	"path/filepath"
)

func walks(dir string, files fs.FS, other string) {
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		return os.Remove(path)
	})
	_ = filepath.Walk(dir, func(current string, info os.FileInfo, err error) error {
		target := current + ".bak"
		var backup = filepath.Join(target, "copy")
		_ = os.Rename(other, backup)
		_, _ = ioutil.ReadFile(string(current))
		_ = os.Chmod(other, 0o600)
		_ = func() error { return os.Remove(current) }
		_, _ = os.Stat(current)
		return nil
	})
	_ = fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		data, _ := os.ReadFile(name)
		_ = data
		return nil
	})
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		copied, ok := path, true
		_, _ = copied, ok
		directory, file := filepath.Split(path)
		_ = os.MkdirAll(directory, 0o700)
		_ = file
		var pending string
		pending = path
		names := []string{""}
		names[0] = path
		_ = os.Remove(pending)
		_ = os.Remove(func() string { return path }())
		root, rootErr := os.OpenRoot(dir)
		_, _ = root, rootErr
		_ = os.Remove(dir)
		return nil
	})
}
`
	result := runSecurityRule(t, "walk-path-race", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"walk-path-race",
		"walk-path-race",
		[]string{
			"os.Remove(path)",
			"os.Rename(other, backup)",
			"ioutil.ReadFile(string(current))",
			"os.ReadFile(name)",
			"os.MkdirAll(directory, 0o700)",
		},
	)
	if message := result.Files[0].Diagnostics[2].Message;
		message !=
			"ioutil.ReadFile acts on a path the walk reported, which a symbolic link can redirect out of the tree" {
		t.Fatalf("walk-path-race message = %q", message)
	}
}

func TestWalkPathRaceIgnoresNamedAndUnnamedCallbacks(t *testing.T) {
	t.Parallel()

	assertNoDiagnostics(
		t,
		"walk-path-race",
		map[string]string{
			"sample.go": `package sample

import (
	"io/fs"
	"os"
	"path/filepath"
)

func remove(path string, entry fs.DirEntry, err error) error { return os.Remove(path) }

func walks(dir string) {
	_ = filepath.WalkDir(dir, remove)
	_ = filepath.WalkDir(dir, func(string, fs.DirEntry, error) error { return os.Remove(dir) })
	_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error { return nil })
	_, _ = filepath.Glob(dir)
}
`,
			"sample_test.go": "package sample\n\nimport (\n\t\"io/fs\"\n\t\"os\"\n\t\"path/filepath\"\n)\n\nfunc testWalk(dir string) {\n\t_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error { return os.Remove(path) })\n}\n",
		},
	)
}

func TestGosecFilesystemNetworkRulesIgnoreTests(t *testing.T) {
	t.Parallel()

	for _, id := range
		[]string{"listen-all-interfaces", "http-dir-root", "predictable-temp-file"} {
		assertNoDiagnostics(
			t,
			id,
			map[string]string{
				"sample.go": "package sample\n",
				"sample_test.go": "package sample\n\nimport (\n\t\"net\"\n\t\"net/http\"\n\t\"os\"\n)\n\nfunc testServe() {\n\t_, _ = net.Listen(\"tcp\", \":0\")\n\t_ = http.Dir(\"/\")\n\t_, _ = os.Create(\"/tmp/x\")\n}\n",
			},
		)
	}
}

func TestGosecFilesystemNetworkMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			id string
			limitations int
			interests []rules.NodeKind
		}{
			{
				"listen-all-interfaces",
				5,
				[]rules.NodeKind{rules.NodeCallExpr, rules.NodeCompositeLit},
			},
			{"http-dir-root", 3, []rules.NodeKind{rules.NodeCallExpr}},
			{"predictable-temp-file", 4, []rules.NodeKind{rules.NodeCallExpr}},
			{"walk-path-race", 5, []rules.NodeKind{rules.NodeCallExpr}},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetRestriction},
			) ||
			!reflect.DeepEqual(metadata.NodeInterests, test.interests) ||
			len(metadata.KnownLimitations) != test.limitations ||
			!strings.Contains(metadata.Documentation, "gosec") {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
	for _, rule := range
		[]rules.Rule{
			rules.NewListenAllInterfacesRule(),
			rules.NewHTTPDirRootRule(),
			rules.NewPredictableTempFileRule(),
			rules.NewWalkPathRaceRule(),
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
