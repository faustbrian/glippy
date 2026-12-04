package rpc

import (
	"context"
	"encoding/json"

	"github.com/faustbrian/go-jsonrpc"
	"github.com/faustbrian/go-jsonrpcx"
)

// System methods such as rpc.discover are not governed.
func RegisterDiscovery(registry *jsonrpc.Registry, handler jsonrpc.Handler) error {
	return registry.RegisterSystem("rpc.discover", handler)
}

// A lookalike module that is not go-jsonrpc is not a registration site.
func RegisterLookalike(registry *jsonrpcx.Registry) error {
	return registry.Register("orders.create", func() {})
}

// Reading the registry is not a registration.
func Lookup(registry *jsonrpc.Registry) (jsonrpc.Handler, bool) {
	return registry.Lookup("orders.create")
}

// A local Register method with the same shape is not go-jsonrpc.
type localRegistry struct{}

func (localRegistry) Register(string, jsonrpc.Handler) error { return nil }

func RegisterLocal(handler jsonrpc.Handler) error {
	return localRegistry{}.Register("orders.create", handler)
}

var _ = func(context.Context, json.RawMessage) (any, error) { return nil, nil }

// Registration through an application interface is not resolved to go-jsonrpc,
// whether reached through an alias, embedding, a generic constraint or a
// closure.
type registrar interface {
	Register(string, jsonrpc.Handler) error
}

type registrarAlias = registrar

type embeddedRegistrar struct {
	registrar
}

func RegisterThroughPort(port registrarAlias, handler jsonrpc.Handler) error {
	return port.Register("orders.create", handler)
}

func RegisterThroughEmbeddedPort(port embeddedRegistrar, handler jsonrpc.Handler) error {
	return port.Register("orders.create", handler)
}

func RegisterThroughGenericPort[T registrar](port T, handler jsonrpc.Handler) error {
	register := func() error { return port.Register("orders.create", handler) }
	return register()
}

// A generic registration plan is data until passed to go-jsonrpc.
type plan[T jsonrpc.Handler] struct {
	Method  string
	Handler T
}

// Anonymous interfaces and immediately invoked literals are not go-jsonrpc.
func RegisterThroughAnonymousPort(
	port interface {
		Register(string, jsonrpc.Handler) error
	},
	handler jsonrpc.Handler,
) error {
	return func() error { return port.Register("orders.create", handler) }()
}

func methodPair(handler jsonrpc.Handler) (string, jsonrpc.Handler) {
	return "orders.pair", handler
}

// A registration fed by one multi-value call names no handler expression and
// is not inspected.
func RegisterFromPair(registry *jsonrpc.Registry, handler jsonrpc.Handler) error {
	return registry.Register(methodPair(handler))
}
