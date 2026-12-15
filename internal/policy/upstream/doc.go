// Package upstream holds go-analysis v1.4.0 analyzers ported into Glippy for
// the policy rule group (ADR 0023). The tree mirrors the upstream module
// layout: analysis holds the shared rule metadata types and analyzers holds
// one package per analyzer.
//
// Every file is an upstream file whose import paths moved from
// github.com/faustbrian/go-analysis/ to this package and which Glippy's
// formatter then laid out, except for recorded divergences. PROVENANCE
// records, for each file, the SHA-256 of its token stream (Go files; only
// line breaks and trailing commas in broken lists are ignored) or bytes
// (fixtures), and TestUpstreamProvenance fails when a local file no longer
// matches it, so any change to ported behavior is a deliberate, reviewed
// edit of the manifest. A digest is upstream's unless the file diverges: a
// diverged analyzer records its own digest and states the divergence in its
// package documentation, and a fixture that exercises the divergence is
// Glippy's own. nodefaulthttp diverges, with its fixture checked.go,
// httpclienttimeout, with its fixtures elements.go and generics.go,
// idempotentmutation, whose idempotentmutation_internal_test.go and fixture
// rpc/rpc.go change and whose fixtures rpc/read_only.go, web/dispatcher.go,
// routes/dispatcher.go and the go-jsonrpc stub http.go are new, and
// transactionrollback, whose transactionrollback_test.go,
// transactionrollback_internal_test.go and fixture txapi.go change and whose
// fixture closures.go is new, so porting any of them from upstream again would
// undo its divergence.
// The port checks the upstream directory against the recorded go.sum hash.
//
// Port more packages from a go-analysis v1.4.0 module directory with:
//
//	GLIPPY_POLICY_UPSTREAM=$(go env GOMODCACHE)/github.com/faustbrian/go-analysis@v1.4.0 \
//	GLIPPY_POLICY_PORT=analyzers/noinit,analyzers/nounsafe \
//	    go test ./internal/policy/upstream -run TestPortFromUpstream
package upstream
