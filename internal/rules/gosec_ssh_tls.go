package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

// sshPackagePath is the import path of the SSH implementation the rules in
// this file check.
const sshPackagePath = "golang.org/x/crypto/ssh"

type sshInsecureHostKeyRule struct{}

// NewSSHInsecureHostKeyRule constructs the rule for SSH clients that accept
// any host key.
func NewSSHInsecureHostKeyRule() Rule {
	return sshInsecureHostKeyRule{}
}

func (sshInsecureHostKeyRule) Metadata() Metadata {
	return securityMetadata(
		"ssh-insecure-host-key",
		"detects SSH clients that accept any host key",
		"ssh.InsecureIgnoreHostKey returns a HostKeyCallback that accepts every server key, so anyone on the network path can impersonate the server, read the session, and capture the credentials the client sends. Check host keys against a known_hosts file with golang.org/x/crypto/ssh/knownhosts, or pin the expected key with ssh.FixedHostKey. This rule reports every package-qualified reference to ssh.InsecureIgnoreHostKey, called or used as a value, as gosec does with G106.",
		[]NodeKind{NodeSelectorExpr},
		[]string{
			"Only package-qualified references to golang.org/x/crypto/ssh.InsecureIgnoreHostKey are reported; a dot import or a hand-written callback that accepts every key is not.",
			"Test files are not reported, because tests commonly connect to throwaway servers.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Check the host key against known_hosts",
			Incorrect: "config := &ssh.ClientConfig{HostKeyCallback: ssh.InsecureIgnoreHostKey()}",
			Correct: "callback, err := knownhosts.New(path)\nconfig := &ssh.ClientConfig{HostKeyCallback: callback}",
		},
	)
}

func (sshInsecureHostKeyRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	selector, ok := node.(*ast.SelectorExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"ssh-insecure-host-key requires a selector expression and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	function, _ := info.Uses[selector.Sel].(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != sshPackagePath ||
		function.Name() != "InsecureIgnoreHostKey" ||
		info.Selections[selector] != nil {
		return nil, nil
	}
	range_, err := ctx.Range(selector)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "ssh-insecure-host-key",
			Message: "the SSH client accepts any host key, so anyone on the network path can impersonate the server",
			Range: range_,
			Help: "check host keys with knownhosts.New or pin the key with ssh.FixedHostKey",
		},
	}, nil
}

type sshStatefulPublicKeyCallbackRule struct{}

// NewSSHStatefulPublicKeyCallbackRule constructs the rule for SSH server
// public key callbacks that record state outside the call.
func NewSSHStatefulPublicKeyCallbackRule() Rule {
	return sshStatefulPublicKeyCallbackRule{}
}

func (sshStatefulPublicKeyCallbackRule) Metadata() Metadata {
	return securityMetadata(
		"ssh-stateful-public-key-callback",
		"detects SSH server public key callbacks that record state outside the call",
		"An SSH server calls ServerConfig.PublicKeyCallback for every key a client offers, including keys the client only queries and never proves it holds, so the last key the callback saw need not be the key that authenticated. Code that records the key in a captured variable, a field, a map, or a package variable and later trusts it as the authenticated identity can be bypassed, which is CVE-2024-45337. Return what the connection needs in the Permissions value instead and read it from ssh.ServerConn.Permissions after the handshake, or act on the key in VerifiedPublicKeyCallback, which runs only after the client proves it holds the key. This rule reports a function literal assigned to PublicKeyCallback that assigns to, increments, or sends on a variable declared outside the literal, or to a field, element, or map entry reached through one, as gosec does with G408.",
		[]NodeKind{NodeCompositeLit, NodeAssignStmt},
		[]string{
			"Only a function literal written directly as the PublicKeyCallback of a golang.org/x/crypto/ssh.ServerConfig or ServerAuthCallbacks literal or field assignment, including the field promoted through an embedding struct, is checked; a named function, a method value, or a callback built elsewhere is not. gosec G408 matches any type named ServerConfig.",
			"State changed through a call, such as a method that stores the key, is not reported.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Return the key in Permissions",
			Incorrect: "config.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {\n\tlastKey = key\n\treturn &ssh.Permissions{}, nil\n}",
			Correct: "config.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {\n\treturn &ssh.Permissions{Extensions: map[string]string{\"key\": string(key.Marshal())}}, nil\n}",
		},
	)
}

func (sshStatefulPublicKeyCallbackRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || node == nil {
		return nil, fmt.Errorf(
			"ssh-stateful-public-key-callback requires a composite literal or assignment and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, value := range sshServerConfigCallbacks(info, node) {
		literal, ok := ast.Unparen(value).(*ast.FuncLit)
		if !ok {
			continue
		}
		write := firstOuterWrite(info, literal)
		if write == nil {
			continue
		}
		range_, err := ctx.Range(write)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "ssh-stateful-public-key-callback",
				Message: "the public key callback records state outside the call, but it also runs for keys the client never proves it holds",
				Range: range_,
				Help: "return what the connection needs in Permissions, or act on the key in VerifiedPublicKeyCallback",
			},
		)
	}
	return findings, nil
}

// sshServerConfigCallbacks returns the PublicKeyCallback values that node
// sets on a golang.org/x/crypto/ssh.ServerConfig.
func sshServerConfigCallbacks(info *types.Info, node ast.Node) []ast.Expr {
	var values []ast.Expr
	switch node := node.(type) {
	case *ast.CompositeLit:
		if !isSSHServerConfigType(info.TypeOf(node)) {
			return nil
		}
		// ssh.ServerAuthCallbacks has only exported fields, so its literal
		// may be positional; take the element in the field's position.
		// The keys of a struct literal are field names.
		literalType := info.TypeOf(node)
		if pointer, ok := types.Unalias(literalType).(*types.Pointer); ok {
			literalType = pointer.Elem()
		}
		structure := literalType.Underlying().(*types.Struct)
		for position, element := range node.Elts {
			if pair, keyed := element.(*ast.KeyValueExpr); keyed {
				if pair.Key.(*ast.Ident).Name == "PublicKeyCallback" {
					values = append(values, pair.Value)
				}
			} else if structure.Field(position).Name() == "PublicKeyCallback" {
				values = append(values, element)
			}
		}
	case *ast.AssignStmt:
		if node.Tok != token.ASSIGN || len(node.Lhs) != len(node.Rhs) {
			return nil
		}
		for index, target := range node.Lhs {
			selector, ok := ast.Unparen(target).(*ast.SelectorExpr)
			if !ok || selector.Sel.Name != "PublicKeyCallback" {
				continue
			}
			if isSSHPublicKeyCallbackField(info, selector) {
				values = append(values, node.Rhs[index])
			}
		}
	}
	return values
}

func isSSHServerConfigType(type_ types.Type) bool {
	return isNamedReceiver(type_, sshPackagePath, "ServerConfig") ||
		isNamedReceiver(type_, sshPackagePath, "ServerAuthCallbacks")
}

// isSSHPublicKeyCallbackField reports whether selector selects the
// PublicKeyCallback field of ssh.ServerConfig or ssh.ServerAuthCallbacks,
// directly or promoted through an embedded struct.
func isSSHPublicKeyCallbackField(info *types.Info, selector *ast.SelectorExpr) bool {
	selection := info.Selections[selector]
	if selection == nil ||
		selection.Kind() != types.FieldVal ||
		selector.Sel.Name != "PublicKeyCallback" {
		return false
	}
	field := selection.Obj()
	if field.Pkg() == nil || field.Pkg().Path() != sshPackagePath {
		return false
	}
	for _, owner := range []string{"ServerConfig", "ServerAuthCallbacks"} {
		// Older versions of the package have no ServerAuthCallbacks.
		if declared, _ := field.Pkg().Scope().Lookup(owner).(*types.TypeName);
			declared != nil {
			structure, _ := declared.Type().Underlying().(*types.Struct)
			for index := range structure.NumFields() {
				if structure.Field(index) == field {
					return true
				}
			}
		}
	}
	return false
}

// firstOuterWrite returns the first statement in literal's body, outside
// nested function literals, that writes to a variable declared outside the
// literal: an assignment or increment whose target is rooted at such a
// variable, or a send on one.
func firstOuterWrite(info *types.Info, literal *ast.FuncLit) ast.Node {
	outer := func(expression ast.Expr) bool {
		root := sharedWriteRoot(info, expression)
		if root == nil {
			return false
		}
		variable, _ := info.Uses[root].(*types.Var)
		return variable != nil &&
			(variable.Pos() < literal.Pos() || variable.Pos() >= literal.End())
	}
	var found ast.Node
	ast.Inspect(
		literal.Body,
		func(node ast.Node) bool {
			if found != nil {
				return false
			}
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.AssignStmt:
				if node.Tok == token.DEFINE {
					return true
				}
				for _, target := range node.Lhs {
					if outer(target) {
						found = node
						return false
					}
				}
			case *ast.RangeStmt:
				if node.Tok == token.ASSIGN &&
					(node.Key != nil && outer(node.Key) ||
						node.Value != nil && outer(node.Value)) {
					found = node
					return false
				}
			case *ast.IncDecStmt:
				if outer(node.X) {
					found = node
					return false
				}
			case *ast.SendStmt:
				if outer(node.Chan) {
					found = node
					return false
				}
			}
			return true
		},
	)
	return found
}

// sharedWriteRoot returns the variable identifier a write target is rooted at,
// following fields, elements, map entries, and dereferences, or nil. A
// qualified identifier such as auth.LastKey is rooted at the package
// variable itself.
func sharedWriteRoot(info *types.Info, expression ast.Expr) *ast.Ident {
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.Ident:
			if current.Name == "_" {
				return nil
			}
			return current
		case *ast.SelectorExpr:
			if qualifier, ok := ast.Unparen(current.X).(*ast.Ident); ok {
				if _, isPackage := info.Uses[qualifier].(*types.PkgName);
					isPackage {
					return current.Sel
				}
			}
			expression = current.X
		case *ast.IndexExpr:
			expression = current.X
		case *ast.StarExpr:
			expression = current.X
		default:
			return nil
		}
	}
}

type tlsVerifyPeerResumptionRule struct{}

// NewTLSVerifyPeerResumptionRule constructs the rule for tls.Config literals
// whose VerifyPeerCertificate check resumed sessions skip.
func NewTLSVerifyPeerResumptionRule() Rule {
	return tlsVerifyPeerResumptionRule{}
}

func (tlsVerifyPeerResumptionRule) Metadata() Metadata {
	return securityMetadata(
		"tls-verify-peer-resumption",
		"detects tls.Config literals whose VerifyPeerCertificate check resumed sessions skip",
		"crypto/tls does not call VerifyPeerCertificate on resumed connections, including connections resumed across Configs returned by Clone, so a peer whose certificate the callback rejects can reconnect with a session ticket from an earlier connection and skip the check. VerifyConnection runs on every connection, resumed or not. This rule reports a tls.Config literal that sets a non-nil VerifyPeerCertificate and either a non-nil ClientSessionCache or a ClientAuth that requests client certificates, without also setting a non-nil VerifyConnection or SessionTicketsDisabled to true, as gosec does with G123.",
		[]NodeKind{NodeCompositeLit},
		[]string{
			"Only a tls.Config composite literal is checked; fields assigned after the literal are not, so setting VerifyConnection or SessionTicketsDisabled later does not suppress the finding. gosec G123 follows field stores and GetConfigForClient through SSA.",
			"Only a literal that can resume a session in which the callback matters is reported: one with a non-nil ClientSessionCache, which a client needs to resume, or a ClientAuth other than the constant NoClientCert, without which a server never calls VerifyPeerCertificate. A non-constant value counts. gosec G123 does not make this distinction.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Check the peer in VerifyConnection",
			Incorrect: "config := &tls.Config{VerifyPeerCertificate: checkPeer}",
			Correct: "config := &tls.Config{VerifyConnection: checkConnection}",
		},
	)
}

func (tlsVerifyPeerResumptionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	literal, ok := node.(*ast.CompositeLit)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"tls-verify-peer-resumption requires a composite literal and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	if !isTLSConfigType(info.TypeOf(literal)) {
		return nil, nil
	}
	var verifyPeer ast.Node
	// A client resumes only with a ClientSessionCache, and a server calls
	// VerifyPeerCertificate only when it requests client certificates.
	resumes := false
	for _, element := range literal.Elts {
		// tls.Config has unexported fields, so its literals are always keyed
		// by field name.
		pair := element.(*ast.KeyValueExpr)
		switch pair.Key.(*ast.Ident).Name {
		case "VerifyPeerCertificate":
			if !isNilIdentifier(info, pair.Value) {
				verifyPeer = pair
			}
		case "VerifyConnection":
			if !isNilIdentifier(info, pair.Value) {
				return nil, nil
			}
		case "SessionTicketsDisabled":
			if isConstantTrue(info, pair.Value) {
				return nil, nil
			}
		case "ClientSessionCache":
			resumes = resumes || !isNilIdentifier(info, pair.Value)
		case "ClientAuth":
			mode := info.Types[pair.Value].Value
			resumes = resumes || mode == nil || constant.Sign(mode) != 0
		}
	}
	if verifyPeer == nil || !resumes {
		return nil, nil
	}
	range_, err := ctx.Range(verifyPeer)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "tls-verify-peer-resumption",
			Message: "VerifyPeerCertificate is skipped on resumed sessions, so a session ticket bypasses this check",
			Range: range_,
			Help: "check the peer in VerifyConnection, which runs on every connection, or set SessionTicketsDisabled",
		},
	}, nil
}
