package rpc

import (
	"context"
	"encoding/json"
	"errors"

	idempotency "github.com/faustbrian/go-idempotency/v3"
	"github.com/faustbrian/go-idempotency/v3/idempotencyrpc"
	"github.com/faustbrian/go-jsonrpc"
	"support"
)

const createOrderMethod = "orders.create"

func RegisterUnprotected(registry *jsonrpc.Registry) error {
	return registry.Register(createOrderMethod, func(context.Context, json.RawMessage) (any, error) { // want `resilience/idempotent-mutation: JSON-RPC method "orders.create" is registered without go-idempotency`
		return nil, nil
	})
}

func RegisterDynamicName(registry *jsonrpc.Registry, name string, handler jsonrpc.Handler) error {
	return registry.Register(name, handler) // want `resilience/idempotent-mutation: JSON-RPC method is registered without go-idempotency`
}

// A same-package factory whose body routes through go-idempotency is accepted.
func RegisterFactory(registry *jsonrpc.Registry, middleware *idempotencyrpc.Middleware) error {
	return registry.Register("orders.cancel", cancelHandler(middleware))
}

func cancelHandler(middleware *idempotencyrpc.Middleware) jsonrpc.Handler {
	return func(ctx context.Context, params json.RawMessage) (any, error) {
		return middleware.Call(ctx, idempotencyrpc.Request{Method: "orders.cancel", Params: params}, nil)
	}
}

type refundMethod struct{ service *idempotency.Service }

// A same-package method value whose body begins a go-idempotency operation is
// accepted.
func RegisterMethodValue(registry *jsonrpc.Registry, service *idempotency.Service) error {
	method := refundMethod{service: service}
	return registry.Register("orders.refund", method.handle)
}

func (method refundMethod) handle(_ context.Context, params json.RawMessage) (any, error) {
	key, err := idempotency.NewKey("rpc", "tenant", "orders.refund", "caller", string(params))
	if err != nil {
		return nil, err
	}
	return method.service.Begin(idempotency.BeginRequest{Key: key})
}

type voidMethod struct{}

// Building an idempotency key without beginning an operation is not routing.
func RegisterKeyOnly(registry *jsonrpc.Registry) error {
	return registry.Register("orders.void", voidMethod{}.handle) // want `resilience/idempotent-mutation: JSON-RPC method "orders.void" is registered without go-idempotency`
}

func (voidMethod) handle(_ context.Context, params json.RawMessage) (any, error) {
	return idempotency.NewKey("rpc", "tenant", "orders.void", "caller", string(params))
}

// Inspecting go-idempotency errors is not routing.
func RegisterErrorMapper(registry *jsonrpc.Registry, handler jsonrpc.Handler) error {
	return registry.Register("orders.retry", func(ctx context.Context, params json.RawMessage) (any, error) { // want `resilience/idempotent-mutation: JSON-RPC method "orders.retry" is registered without go-idempotency`
		result, err := handler(ctx, params)
		var conflict *idempotency.Error
		if errors.As(err, &conflict) {
			return nil, nil
		}
		return result, err
	})
}

// A trailing comment on the previous statement is not a marker.
func RegisterAfterTrailingMarker(registry *jsonrpc.Registry, handler jsonrpc.Handler) error {
	_ = handler                                          //analysis:idempotent trailing comments do not mark the next line
	return registry.Register("orders.trailing", handler) // want `resilience/idempotent-mutation: JSON-RPC method "orders.trailing" is registered without go-idempotency`
}

// A trailing comment that shares a group with an own-line marker does not hide
// that marker.
func RegisterAfterGroupedMarker(registry *jsonrpc.Registry, handler jsonrpc.Handler) error {
	_ = handler //analysis:idempotent trailing comment in the same group
	//analysis:idempotent read-only lookup
	return registry.Register("orders.grouped", handler)
}

// A local type that merely shares go-idempotency names is not routing.
type Middleware struct{}

func (Middleware) Handler(next jsonrpc.Handler) jsonrpc.Handler { return next }

func RegisterLocalMiddleware(registry *jsonrpc.Registry, handler jsonrpc.Handler) error {
	return registry.Register("orders.local", Middleware{}.Handler(handler)) // want `resilience/idempotent-mutation: JSON-RPC method "orders.local" is registered without go-idempotency`
}

// A function literal that references go-idempotency is accepted.
func RegisterLiteral(registry *jsonrpc.Registry, middleware *idempotencyrpc.Middleware) error {
	return registry.Register("orders.ship", func(ctx context.Context, params json.RawMessage) (any, error) {
		return middleware.Call(ctx, idempotencyrpc.Request{Params: params}, nil)
	})
}

func RegisterMarked(registry *jsonrpc.Registry, handler jsonrpc.Handler) error {
	//analysis:idempotent recalculation overwrites totals with the same values
	if err := registry.Register("orders.recalculate", handler); err != nil {
		return err
	}
	// Reindexing replaces the index with the same entries.
	//analysis:idempotent	reindexing is a full replacement
	return registry.Register("orders.reindex", handler)
}

func RegisterMarkerWithoutReason(registry *jsonrpc.Registry, handler jsonrpc.Handler) error {
	//analysis:idempotent
	return registry.Register("orders.touch", handler) // want `resilience/idempotent-mutation: JSON-RPC method "orders.touch" has an //analysis:idempotent marker without a reason`
}

func RegisterDetachedMarker(registry *jsonrpc.Registry, handler jsonrpc.Handler) error {
	//analysis:idempotent the blank line detaches this marker

	return registry.Register("orders.merge", handler) // want `resilience/idempotent-mutation: JSON-RPC method "orders.merge" is registered without go-idempotency`
}

func RegisterLookalikeMarker(registry *jsonrpc.Registry, handler jsonrpc.Handler) error {
	//analysis:idempotently not the marker
	return registry.Register("orders.split", handler) // want `resilience/idempotent-mutation: JSON-RPC method "orders.split" is registered without go-idempotency`
}

// Idempotency in another package is outside the one-hop inspection.
func RegisterCrossPackage(registry *jsonrpc.Registry, middleware *idempotencyrpc.Middleware) error {
	return registry.Register("orders.archive", support.Handler(middleware)) // want `resilience/idempotent-mutation: JSON-RPC method "orders.archive" is registered without go-idempotency`
}

// Only one hop is followed from the registration.
func RegisterTwoHops(registry *jsonrpc.Registry, middleware *idempotencyrpc.Middleware) error {
	return registry.Register("orders.restore", outerFactory(middleware)) // want `resilience/idempotent-mutation: JSON-RPC method "orders.restore" is registered without go-idempotency`
}

func outerFactory(middleware *idempotencyrpc.Middleware) jsonrpc.Handler {
	return cancelHandler(middleware)
}

type registryAlias = jsonrpc.Registry

func RegisterThroughAlias(registry *registryAlias, handler jsonrpc.Handler) error {
	return registry.Register("orders.update", handler) // want `resilience/idempotent-mutation: JSON-RPC method "orders.update" is registered without go-idempotency`
}

func registerGeneric[T jsonrpc.Handler](registry *jsonrpc.Registry, handler T) error {
	return registry.Register("orders.generic", jsonrpc.Handler(handler)) // want `resilience/idempotent-mutation: JSON-RPC method "orders.generic" is registered without go-idempotency`
}

var _ = registerGeneric[jsonrpc.Handler]
