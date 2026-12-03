package web

import (
	"net/http"

	"github.com/faustbrian/go-idempotency/v3/idempotencyhttp"
)

func Routes(mux *http.ServeMux, handler http.HandlerFunc, middleware *idempotencyhttp.Middleware, pattern string) {
	mux.HandleFunc("POST /orders", handler)              // want `resilience/idempotent-mutation: HTTP route "POST /orders" is registered without go-idempotency`
	mux.Handle("PUT /orders/{id}", handler)              // want `resilience/idempotent-mutation: HTTP route "PUT /orders/{id}" is registered without go-idempotency`
	mux.Handle("PATCH example.com/orders/{id}", handler) // want `resilience/idempotent-mutation: HTTP route "PATCH example.com/orders/{id}" is registered without go-idempotency`
	http.HandleFunc("DELETE /orders/{id}", handler)      // want `resilience/idempotent-mutation: HTTP route "DELETE /orders/{id}" is registered without go-idempotency`
	mux.Handle("POST /payments", middleware.Handler(handler))
	mux.Handle("POST /refunds", &refundHandler{middleware: middleware})
	mux.Handle("POST /captures", &captureHandler{}) // want `resilience/idempotent-mutation: HTTP route "POST /captures" is registered without go-idempotency`
	//analysis:idempotent PUT replaces the whole resource by client-chosen identifier
	mux.Handle("PUT /documents/{id}", handler)
}

type refundHandler struct{ middleware *idempotencyhttp.Middleware }

func (handler *refundHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	handler.middleware.Handler(http.NotFoundHandler()).ServeHTTP(writer, request)
}

type captureHandler struct{}

func (*captureHandler) ServeHTTP(http.ResponseWriter, *http.Request) {}
