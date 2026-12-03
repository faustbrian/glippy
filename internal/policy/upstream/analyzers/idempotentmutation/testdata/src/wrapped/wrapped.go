package wrapped

import (
	"net/http"

	"github.com/faustbrian/go-idempotency/v3/idempotencyhttp"
)

// Wrapping the whole mux covers every route registered on it.
func Server(middleware *idempotencyhttp.Middleware, handler http.HandlerFunc) (*http.Server, *http.ServeMux) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /orders", handler)
	other := http.NewServeMux()
	other.HandleFunc("POST /reports", handler) // want `resilience/idempotent-mutation: HTTP route "POST /reports" is registered without go-idempotency`
	return &http.Server{Handler: middleware.Handler(mux)}, other
}

// Passing the address of a mux value to the middleware covers that mux.
func ValueMux(middleware *idempotencyhttp.Middleware, handler http.HandlerFunc) http.Handler {
	var mux http.ServeMux
	mux.HandleFunc("POST /payments", handler)
	return middleware.Handler(&mux)
}
