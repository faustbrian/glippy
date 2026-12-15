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
