package routes

import (
	"net/http"

	"github.com/faustbrian/go-jsonrpc"
	router "github.com/faustbrian/go-router/v2"
)

// A go-router route that mounts the JSON-RPC dispatcher is not a handler.
func Mount(builder *router.Builder, dispatcher *jsonrpc.Dispatcher) error {
	return builder.Register(router.Route{Methods: []string{http.MethodPost}, Path: "/rpc", Handler: jsonrpc.NewHTTPHandler(dispatcher)})
}

// Only the Handler field mounts: a dispatcher handler that only reaches a
// route's middleware, or a dispatcher passed to another handler's
// constructor, leaves the route a mutation.
func MountNearMisses(builder *router.Builder, dispatcher *jsonrpc.Dispatcher, handler http.Handler) error {
	rpcHandler := jsonrpc.NewHTTPHandler(dispatcher)
	if err := builder.Register(router.Route{Methods: []string{http.MethodPost}, Path: "/orders", Handler: handler, Middleware: []router.NamedMiddleware{{Name: "rpc", Middleware: divert(rpcHandler)}}}); err != nil { // want `resilience/idempotent-mutation: HTTP route "POST /orders" is registered without go-idempotency`
		return err
	}
	return builder.Register(router.Route{Methods: []string{http.MethodPost}, Path: "/webhooks", Handler: newWebhookHandler(dispatcher)}) // want `resilience/idempotent-mutation: HTTP route "POST /webhooks" is registered without go-idempotency`
}

func divert(target *jsonrpc.HTTPHandler) router.Middleware {
	return func(http.Handler) http.Handler { return target }
}

type webhookHandler struct{ dispatcher *jsonrpc.Dispatcher }

func newWebhookHandler(dispatcher *jsonrpc.Dispatcher) *webhookHandler {
	return &webhookHandler{dispatcher: dispatcher}
}

func (*webhookHandler) ServeHTTP(http.ResponseWriter, *http.Request) {}
