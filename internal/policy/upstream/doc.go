// Package upstream holds go-analysis v1.4.0 analyzers ported into Glippy for
// the policy rule group (ADR 0023). The tree mirrors the upstream module
// layout: analysis holds the shared rule metadata types and analyzers holds
// one package per analyzer.
//
// Every file is an upstream file whose import paths moved from
// github.com/faustbrian/go-analysis/ to this package and which Glippy's
// formatter then laid out. PROVENANCE records, for each file, the SHA-256 of
// its upstream token stream (Go files; only line breaks and trailing commas
// in broken lists are ignored) or bytes (fixtures), and
// TestUpstreamProvenance fails when a local file no longer matches it, so any
// change to ported behavior is a deliberate, reviewed edit of the manifest.
// A file that deliberately diverges from upstream records its own digest, and
// its package documentation states the divergence; nodefaulthttp is one.
// The port checks the upstream directory against the recorded go.sum hash.
//
// Port more packages from a go-analysis v1.4.0 module directory with:
//
//	GLIPPY_POLICY_UPSTREAM=$(go env GOMODCACHE)/github.com/faustbrian/go-analysis@v1.4.0 \
//	GLIPPY_POLICY_PORT=analyzers/noinit,analyzers/nounsafe \
//	    go test ./internal/policy/upstream -run TestPortFromUpstream
package upstream
