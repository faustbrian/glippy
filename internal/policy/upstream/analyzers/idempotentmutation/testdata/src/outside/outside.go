package outside

import (
	"net/http"

	"github.com/faustbrian/go-jsonrpc"
)

// Ungoverned packages are not inspected.
func Register(registry *jsonrpc.Registry, handler jsonrpc.Handler, mux *http.ServeMux) error {
	mux.HandleFunc("POST /orders", nil)
	return registry.Register("orders.create", handler)
}
