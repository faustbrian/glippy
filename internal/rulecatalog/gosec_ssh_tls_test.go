package rulecatalog_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// sshFixture adds a stub golang.org/x/crypto/ssh package with the shapes the
// SSH rules read, so fixtures build without a network dependency.
func sshFixture(source string) map[string]string {
	return map[string]string{
		"sample.go": source,
		"go.mod": "module example.com/security\n\ngo 1.25.0\n\nrequire golang.org/x/crypto v0.0.0\n\nreplace golang.org/x/crypto => ./x/crypto\n",
		"x/crypto/go.mod": "module golang.org/x/crypto\n\ngo 1.25.0\n",
		"x/crypto/ssh/ssh.go": `package ssh

import "net"

type PublicKey interface{ Marshal() []byte }

type ConnMetadata interface{ User() string }

type Permissions struct{ Extensions map[string]string }

type HostKeyCallback func(hostname string, remote net.Addr, key PublicKey) error

type ClientConfig struct {
	User string
	HostKeyCallback HostKeyCallback
}

type ServerConfig struct {
	PublicKeyCallback func(ConnMetadata, PublicKey) (*Permissions, error)
	NoClientAuth bool
	hostKeys []PublicKey
}

type ServerAuthCallbacks struct {
	PasswordCallback func(ConnMetadata, []byte) (*Permissions, error)
	PublicKeyCallback func(ConnMetadata, PublicKey) (*Permissions, error)
	KeyboardInteractiveCallback func(ConnMetadata) (*Permissions, error)
	GSSAPIWithMICConfig *Permissions
}

type ClientHooks struct {
	PublicKeyCallback func(ConnMetadata, PublicKey) (*Permissions, error)
}

func InsecureIgnoreHostKey() HostKeyCallback { return nil }

func FixedHostKey(key PublicKey) HostKeyCallback { return nil }
`,
	}
}

func TestSSHInsecureHostKeyReportsReferences(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	remote "golang.org/x/crypto/ssh"
)

func configs(key remote.PublicKey) {
	_ = &remote.ClientConfig{HostKeyCallback: remote.InsecureIgnoreHostKey()}
	callback := remote.InsecureIgnoreHostKey
	_ = callback
	_ = &remote.ClientConfig{HostKeyCallback: remote.FixedHostKey(key)}
}
`
	result := runSecurityRule(t, "ssh-insecure-host-key", sshFixture(input))
	assertRuleRanges(
		t,
		input,
		result,
		"ssh-insecure-host-key",
		"ssh-insecure-host-key",
		[]string{"remote.InsecureIgnoreHostKey", "remote.InsecureIgnoreHostKey"},
	)
}

func TestSSHInsecureHostKeyIgnoresOtherPackagesDotImportsAndTests(t *testing.T) {
	t.Parallel()

	files := sshFixture(
		`package sample

import . "golang.org/x/crypto/ssh"

type local struct{}

func (local) InsecureIgnoreHostKey() HostKeyCallback { return nil }

func configs() {
	_ = &ClientConfig{HostKeyCallback: InsecureIgnoreHostKey()}
	_ = local{}.InsecureIgnoreHostKey()
}
`,
	)
	files["sample_test.go"] = "package sample\n\nimport \"golang.org/x/crypto/ssh\"\n\nvar testCallback = ssh.InsecureIgnoreHostKey()\n"
	result := runSecurityRule(t, "ssh-insecure-host-key", files)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("ssh-insecure-host-key reported %#v", file.Diagnostics)
		}
	}
}

func TestSSHStatefulPublicKeyCallbackReportsOuterWrites(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"example.com/security/auth"

	"golang.org/x/crypto/ssh"
)

var lastKey ssh.PublicKey

type server struct {
	current ssh.PublicKey
	session struct{ key ssh.PublicKey }
}

type embedded struct{ ssh.ServerConfig }

func setup(srv *server, seen chan ssh.PublicKey) {
	keys := make(map[string]ssh.PublicKey)
	list := make([]ssh.PublicKey, 1)
	count := 0
	config := &ssh.ServerConfig{}
	config.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		lastKey = key
		return nil, nil
	}
	config.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		srv.session.key = key
		return nil, nil
	}
	config.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		keys[conn.User()] = key
		return nil, nil
	}
	_ = ssh.ServerConfig{
		PublicKeyCallback: func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			(*srv).current = key
			list[0] = key
			return nil, nil
		},
	}
	_ = &ssh.ServerConfig{
		NoClientAuth: false,
		PublicKeyCallback: func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			count++
			return nil, nil
		},
	}
	config.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		seen <- key
		return nil, nil
	}
	config.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		auth.LastKey = key
		return nil, nil
	}
	config.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		for _, lastKey = range keys {
		}
		return nil, nil
	}
	var wrapper embedded
	wrapper.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		count--
		return nil, nil
	}
	callbacks := ssh.ServerAuthCallbacks{}
	callbacks.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		lastKey = key
		return nil, nil
	}
	_ = ssh.ServerAuthCallbacks{
		PublicKeyCallback: func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			list[0] = key
			return nil, nil
		},
	}
	_ = []*ssh.ServerAuthCallbacks{{nil, func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		count++
		return nil, nil
	}, nil, nil}}
	_ = count
}
`
	files := sshFixture(input)
	files["auth/auth.go"] = "package auth\n\nimport \"golang.org/x/crypto/ssh\"\n\nvar LastKey ssh.PublicKey\n"
	result := runSecurityRule(t, "ssh-stateful-public-key-callback", files)
	assertRuleRanges(
		t,
		input,
		result,
		"ssh-stateful-public-key-callback",
		"ssh-stateful-public-key-callback",
		[]string{
			"lastKey = key",
			"srv.session.key = key",
			"keys[conn.User()] = key",
			"(*srv).current = key",
			"count++",
			"seen <- key",
			"auth.LastKey = key",
			"for _, lastKey = range keys {\n\t\t}",
			"count--",
			"lastKey = key",
			"list[0] = key",
			"count++",
		},
	)
}

func TestSSHStatefulPublicKeyCallbackIgnoresLocalState(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"example.com/security/auth"

	"golang.org/x/crypto/ssh"
)

type otherConfig struct {
	PublicKeyCallback func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error)
}

var lastKey ssh.PublicKey

func check(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
	lastKey = key
	return nil, nil
}

func setup(authorized map[string]bool, callback func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error)) {
	config := &ssh.ServerConfig{}
	config.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (result *ssh.Permissions, err error) {
		permissions := &ssh.Permissions{Extensions: map[string]string{}}
		permissions.Extensions["key"] = string(key.Marshal())
		var local int
		local++
		_ = local
		result = permissions
		_ = func() { lastKey = key }
		if authorized[string(key.Marshal())] {
			return result, nil
		}
		_, _ = conn, key
		return nil, nil
	}
	config.PublicKeyCallback = check
	config.PublicKeyCallback = callback
	config.NoClientAuth = true
	config.PublicKeyCallback, config.NoClientAuth = nil, false
	config.PublicKeyCallback = nil
	_ = &otherConfig{PublicKeyCallback: func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		lastKey = key
		return nil, nil
	}}
	_ = ssh.ServerAuthCallbacks{nil, check, nil, nil}
	_ = ssh.ServerAuthCallbacks{func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
		lastKey = nil
		return nil, nil
	}, nil, nil, nil}
	hooks := ssh.ClientHooks{}
	hooks.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		lastKey = key
		return nil, nil
	}
	auth.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		lastKey = key
		return nil, nil
	}
	other := otherConfig{}
	other.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		lastKey = key
		return nil, nil
	}
	_ = &ssh.ServerConfig{PublicKeyCallback: check}
	var cfg ssh.ServerConfig
	cfg.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		*new(int) = 1
		return nil, nil
	}
	cfg.NoClientAuth = !cfg.NoClientAuth
}
`
	files := sshFixture(input)
	files["auth/auth.go"] = "package auth\n\nimport \"golang.org/x/crypto/ssh\"\n\nvar PublicKeyCallback func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error)\n"
	files["sample_test.go"] = "package sample\n\nimport \"golang.org/x/crypto/ssh\"\n\nvar testKey ssh.PublicKey\n\nvar testConfig = &ssh.ServerConfig{PublicKeyCallback: func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {\n\ttestKey = key\n\treturn nil, nil\n}}\n"
	result := runSecurityRule(t, "ssh-stateful-public-key-callback", files)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("ssh-stateful-public-key-callback reported %#v", file.Diagnostics)
		}
	}
}

func TestTLSVerifyPeerResumptionReportsUnprotectedCallbacks(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"crypto/tls"
	"crypto/x509"
)

func check(raw [][]byte, chains [][]*x509.Certificate) error { return nil }

func configs(disabled bool, cache tls.ClientSessionCache, auth tls.ClientAuthType) {
	_ = &tls.Config{VerifyPeerCertificate: check, ClientSessionCache: tls.NewLRUClientSessionCache(0)}
	_ = tls.Config{VerifyPeerCertificate: check, ClientAuth: tls.RequireAndVerifyClientCert, SessionTicketsDisabled: disabled, VerifyConnection: nil}
	_ = []*tls.Config{{ClientAuth: auth, VerifyPeerCertificate: check}}
	_ = &tls.Config{VerifyPeerCertificate: check, ClientSessionCache: cache}
	_ = &tls.Config{InsecureSkipVerify: true, VerifyPeerCertificate: check}
	_ = &tls.Config{VerifyPeerCertificate: check, ClientAuth: tls.NoClientCert, ClientSessionCache: nil}
	_ = &tls.Config{VerifyPeerCertificate: check, ClientSessionCache: cache, SessionTicketsDisabled: true}
	_ = &tls.Config{VerifyPeerCertificate: check, ClientSessionCache: cache, VerifyConnection: func(tls.ConnectionState) error { return nil }}
	_ = &tls.Config{VerifyPeerCertificate: nil, ClientSessionCache: cache}
	_ = &tls.Config{ServerName: "example.com"}
	_ = &x509.VerifyOptions{}
}
`
	files := map[string]string{"sample.go": input}
	result := runSecurityRule(t, "tls-verify-peer-resumption", files)
	assertRuleRanges(
		t,
		input,
		result,
		"tls-verify-peer-resumption",
		"tls-verify-peer-resumption",
		[]string{
			"VerifyPeerCertificate: check",
			"VerifyPeerCertificate: check",
			"VerifyPeerCertificate: check",
			"VerifyPeerCertificate: check",
		},
	)
}

func TestGosecSSHAndTLSRulesIgnoreTests(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"tls-verify-peer-resumption",
		map[string]string{
			"sample.go": "package sample\n",
			"sample_test.go": "package sample\n\nimport (\n\t\"crypto/tls\"\n\t\"crypto/x509\"\n)\n\nvar testConfig = &tls.Config{VerifyPeerCertificate: func([][]byte, [][]*x509.Certificate) error { return nil }}\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("tls-verify-peer-resumption reported %#v", file.Diagnostics)
		}
	}
}

func TestGosecSSHAndTLSMetadata(t *testing.T) {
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
		}{
			{"ssh-insecure-host-key", []rules.NodeKind{rules.NodeSelectorExpr}, 3},
			{
				"ssh-stateful-public-key-callback",
				[]rules.NodeKind{rules.NodeCompositeLit, rules.NodeAssignStmt},
				4,
			},
			{"tls-verify-peer-resumption", []rules.NodeKind{rules.NodeCompositeLit}, 4},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetSuspicious},
			) ||
			!reflect.DeepEqual(metadata.NodeInterests, test.interests) ||
			len(metadata.KnownLimitations) != test.limitations ||
			!strings.Contains(metadata.Documentation, "gosec") {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
	for _, rule := range
		[]rules.Rule{
			rules.NewSSHInsecureHostKeyRule(),
			rules.NewSSHStatefulPublicKeyCallbackRule(),
			rules.NewTLSVerifyPeerResumptionRule(),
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
