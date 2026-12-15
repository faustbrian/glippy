package web

import (
	"net/http"

	"github.com/faustbrian/go-jsonrpc"
)

type preflight struct{ next http.Handler }

func (handler *preflight) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	handler.next.ServeHTTP(writer, request)
}

// A mount of the JSON-RPC dispatcher only routes to registered methods, which
// are checked where they are registered, even behind wrapping middleware.
func Mounts(mux *http.ServeMux, dispatcher *jsonrpc.Dispatcher, authenticate func(http.Handler) http.Handler, handler http.Handler) {
	rpcHandler := jsonrpc.NewHTTPHandler(dispatcher)
	mux.Handle("POST /rpc", authenticate(rpcHandler))
	mux.Handle("POST /v2/rpc", authenticate(&preflight{next: rpcHandler}))
	mux.Handle("POST /v3/rpc", jsonrpc.NewHTTPHandler(dispatcher))
	// A handler that only shares the route shape is still a mutation.
	mux.Handle("POST /v4/rpc", authenticate(&preflight{next: handler})) // want `resilience/idempotent-mutation: HTTP route "POST /v4/rpc" is registered without go-idempotency`
	// A function literal that also serves the dispatcher is judged as a handler.
	mux.HandleFunc("POST /v5/rpc", func(writer http.ResponseWriter, request *http.Request) { // want `resilience/idempotent-mutation: HTTP route "POST /v5/rpc" is registered without go-idempotency`
		rpcHandler.ServeHTTP(writer, request)
	})
	// A Dispatcher is not an http.Handler: a handler built from one is a
	// handler of its own, not a mount.
	mux.Handle("POST /webhooks", newWebhookHandler(store{}, dispatcher)) // want `resilience/idempotent-mutation: HTTP route "POST /webhooks" is registered without go-idempotency`
}

type store struct{}

type webhookHandler struct {
	store      store
	dispatcher *jsonrpc.Dispatcher
}

func newWebhookHandler(store store, dispatcher *jsonrpc.Dispatcher) *webhookHandler {
	return &webhookHandler{store: store, dispatcher: dispatcher}
}

func (*webhookHandler) ServeHTTP(http.ResponseWriter, *http.Request) {}
