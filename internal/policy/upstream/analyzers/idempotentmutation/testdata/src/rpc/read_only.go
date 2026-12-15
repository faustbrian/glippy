package rpc

import (
	"context"
	"encoding/json"

	"github.com/faustbrian/go-jsonrpc"
)

const (
	listOrdersMethod  = "list_orders"
	getOrCreateMethod = "get_or_create_cart"
)

func readHandler(context.Context, json.RawMessage) (any, error) { return nil, nil }

// A constant method name whose operation starts with a read verb declares a
// read, in snake case, camel case or after a namespace.
func RegisterReads(registry *jsonrpc.Registry) error {
	if err := registry.Register(listOrdersMethod, readHandler); err != nil {
		return err
	}
	if err := registry.Register("orders.get", readHandler); err != nil {
		return err
	}
	if err := registry.Register("orders/searchByCustomer", readHandler); err != nil {
		return err
	}
	return registry.Register("query-shipment-status", readHandler)
}

// A read verb that is not the operation's first word, a namespace that reads
// while the operation writes, a second operation joined with "or" or "and",
// and a verb that only starts with a read verb are mutations.
func RegisterReadNearMisses(registry *jsonrpc.Registry) error {
	if err := registry.Register("orders.create_list", readHandler); err != nil { // want `resilience/idempotent-mutation: JSON-RPC method "orders.create_list" is registered without go-idempotency`
		return err
	}
	if err := registry.Register("list.delete", readHandler); err != nil { // want `resilience/idempotent-mutation: JSON-RPC method "list.delete" is registered without go-idempotency`
		return err
	}
	if err := registry.Register(getOrCreateMethod, readHandler); err != nil { // want `resilience/idempotent-mutation: JSON-RPC method "get_or_create_cart" is registered without go-idempotency`
		return err
	}
	if err := registry.Register("fetchAndLockJob", readHandler); err != nil { // want `resilience/idempotent-mutation: JSON-RPC method "fetchAndLockJob" is registered without go-idempotency`
		return err
	}
	return registry.Register("settle_listing", readHandler) // want `resilience/idempotent-mutation: JSON-RPC method "settle_listing" is registered without go-idempotency`
}
