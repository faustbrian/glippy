package dispatched

import (
	"context"
	"encoding/json"

	"github.com/faustbrian/go-idempotency/v3/idempotencyrpc"
	"github.com/faustbrian/go-jsonrpc"
)

type Server struct {
	protected   *jsonrpc.Registry
	unprotected *jsonrpc.Registry
	mapped      *jsonrpc.Registry
	configured  *jsonrpc.Registry
	middleware  *idempotencyrpc.Middleware
}

// Dispatcher middleware that routes through go-idempotency covers every
// registration on its registry.
func (server *Server) Build() (*jsonrpc.Dispatcher, *jsonrpc.Dispatcher) {
	return jsonrpc.NewDispatcher(server.protected, jsonrpc.WithMaxBatchItems(10), jsonrpc.WithMiddleware(server.idempotent)),
		jsonrpc.NewDispatcher(server.unprotected, jsonrpc.WithMiddleware(logging))
}

// Passing a registry with routing middleware to anything but NewDispatcher
// does not cover it.
func (server *Server) Configure() {
	configure(server.configured, jsonrpc.WithMiddleware(server.idempotent))
}

func configure(*jsonrpc.Registry, ...jsonrpc.DispatcherOption) {}

func (server *Server) RegisterConfigured(handler jsonrpc.Handler) error {
	return server.configured.Register("orders.configured", handler) // want `resilience/idempotent-mutation: JSON-RPC method "orders.configured" is registered without go-idempotency`
}

// Only WithMiddleware options cover a registry, even when another option
// calls into go-idempotency.
func (server *Server) BuildMapped() *jsonrpc.Dispatcher {
	return jsonrpc.NewDispatcher(server.mapped, jsonrpc.WithErrorMapper(server.mapError))
}

func (server *Server) mapError(err error) error {
	_, _ = server.middleware.Call(context.Background(), idempotencyrpc.Request{}, nil)
	return err
}

func (server *Server) RegisterMapped(handler jsonrpc.Handler) error {
	return server.mapped.Register("orders.mapped", handler) // want `resilience/idempotent-mutation: JSON-RPC method "orders.mapped" is registered without go-idempotency`
}

func (server *Server) idempotent(next jsonrpc.Handler) jsonrpc.Handler {
	return func(ctx context.Context, params json.RawMessage) (any, error) {
		return server.middleware.Call(ctx, idempotencyrpc.Request{Params: params}, nil)
	}
}

func logging(next jsonrpc.Handler) jsonrpc.Handler { return next }

func (server *Server) Register(handler jsonrpc.Handler) error {
	if err := server.protected.Register("orders.create", handler); err != nil {
		return err
	}
	return server.unprotected.Register("orders.delete", handler) // want `resilience/idempotent-mutation: JSON-RPC method "orders.delete" is registered without go-idempotency`
}

func RegisterLocal(handler jsonrpc.Handler) (*jsonrpc.Dispatcher, error) {
	registry := jsonrpc.NewRegistry()
	err := registry.Register("orders.local", handler) // want `resilience/idempotent-mutation: JSON-RPC method "orders.local" is registered without go-idempotency`
	return jsonrpc.NewDispatcher(registry), err
}

// An option held in a variable is not inspected and never covers the registry.
func OptionVariable(registry *jsonrpc.Registry, option jsonrpc.DispatcherOption) *jsonrpc.Dispatcher {
	return jsonrpc.NewDispatcher(registry, option)
}
