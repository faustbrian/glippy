package rpc

import "github.com/faustbrian/go-jsonrpc"

func registerTestDouble(registry *jsonrpc.Registry, handler jsonrpc.Handler) error {
	return registry.Register("orders.create", handler)
}
