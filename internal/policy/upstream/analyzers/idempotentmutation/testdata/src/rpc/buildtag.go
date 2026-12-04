//go:build go1.1

package rpc

import "github.com/faustbrian/go-jsonrpc"

func BuildTaggedRegister(registry *jsonrpc.Registry, handler jsonrpc.Handler) error {
	return registry.Register("orders.tagged", handler) // want `resilience/idempotent-mutation: JSON-RPC method "orders.tagged" is registered without go-idempotency`
}
