package child

import "github.com/faustbrian/go-jsonrpc"

func Register(registry *jsonrpc.Registry, handler jsonrpc.Handler) error {
	return registry.Register("tree.create", handler) // want `resilience/idempotent-mutation: JSON-RPC method "tree.create" is registered without go-idempotency`
}
