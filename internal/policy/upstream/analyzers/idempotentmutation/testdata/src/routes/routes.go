package routes

import (
	"net/http"

	"github.com/faustbrian/go-idempotency/v3/idempotencyhttp"
	router "github.com/faustbrian/go-router/v2"
)

func Routes(builder *router.Builder, handler http.Handler, middleware *idempotencyhttp.Middleware, methods []string) error {
	if err := builder.Register(router.Route{Methods: []string{http.MethodGet, http.MethodPost}, Path: "/orders", Handler: handler}); err != nil { // want `resilience/idempotent-mutation: HTTP route "POST /orders" is registered without go-idempotency`
		return err
	}
	if err := builder.Register(router.Route{Methods: []string{"DELETE"}, Handler: handler}); err != nil { // want `resilience/idempotent-mutation: HTTP route "DELETE" is registered without go-idempotency`
		return err
	}
	// Route-level middleware that routes through go-idempotency is accepted.
	if err := builder.Register(router.Route{
		Methods:    []string{http.MethodPut},
		Path:       "/orders/{id}",
		Handler:    handler,
		Middleware: []router.NamedMiddleware{{Name: "idempotency", Middleware: middleware.Handler}},
	}); err != nil {
		return err
	}
	if err := builder.Register(router.Route{Methods: []string{http.MethodPatch}, Path: "/wrapped", Handler: middleware.Handler(handler)}); err != nil {
		return err
	}
	// Reads, non-literal routes and dynamic methods carry no mutating signal.
	if err := builder.Register(router.Route{Methods: []string{http.MethodGet}, Path: "/orders", Handler: handler}); err != nil {
		return err
	}
	if err := builder.Register(router.Route{Methods: methods, Path: "/dynamic", Handler: handler}); err != nil {
		return err
	}
	route := router.Route{Methods: []string{http.MethodPost}, Handler: handler}
	return builder.Register(route)
}

// A builder assigned from router.New with routing middleware covers every
// registration on it.
func Covered(handler http.Handler, middleware *idempotencyhttp.Middleware) error {
	builder := router.New(router.WithNotFound(handler), router.WithMiddleware(router.NamedMiddleware{Name: "idempotency", Middleware: middleware.Handler}))
	if err := builder.Register(router.Route{Methods: []string{http.MethodPost}, Path: "/covered", Handler: handler}); err != nil {
		return err
	}
	var plain = router.New(router.WithNotFound(handler))
	return plain.Register(router.Route{Methods: []string{http.MethodPost}, Path: "/plain", Handler: handler}) // want `resilience/idempotent-mutation: HTTP route "POST /plain" is registered without go-idempotency`
}

// A constant from the idempotency middleware package is not routing.
func ConstantOnly(builder *router.Builder) error {
	return builder.Register(router.Route{ // want `resilience/idempotent-mutation: HTTP route "POST /constant" is registered without go-idempotency`
		Methods: []string{http.MethodPost},
		Path:    "/constant",
		Handler: http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			writer.Header().Set(idempotencyhttp.HeaderKey, "")
		}),
	})
}

type server struct {
	builder *router.Builder
}

// A builder field assigned with routing middleware is covered; positional
// Route literals and option variables are understood.
func (current *server) Fields(handler http.Handler, middleware *idempotencyhttp.Middleware, option router.Option, method string) error {
	current.builder = router.New(option, router.WithMiddleware(router.NamedMiddleware{Name: "idempotency", Middleware: middleware.Handler}))
	if err := current.builder.Register(router.Route{"create", []string{http.MethodPost}, "/fields", handler, nil}); err != nil {
		return err
	}
	other, extra := router.New(option), 1
	// Builders later in a multi-value assignment are still recognized.
	label, covered := "first", router.New(router.WithMiddleware(router.NamedMiddleware{Name: "idempotency", Middleware: middleware.Handler}))
	plain, alsoCovered := http.StatusText(http.StatusOK), router.New(router.WithMiddleware(router.NamedMiddleware{Name: "idempotency", Middleware: middleware.Handler}))
	_, _ = label, plain
	if err := covered.Register(router.Route{"later", []string{http.MethodPost}, "/later", handler, nil}); err != nil {
		return err
	}
	if err := alsoCovered.Register(router.Route{"after", []string{http.MethodPost}, "/after", handler, nil}); err != nil {
		return err
	}
	_ = extra
	if err := other.Register(router.Route{"dynamic", []string{method}, "/dynamic", handler, nil}); err != nil {
		return err
	}
	return other.Register(router.Route{"create", []string{method, http.MethodPost}, "/positional", handler, nil}) // want `resilience/idempotent-mutation: HTTP route "POST /positional" is registered without go-idempotency`
}

func makeRoute(handler http.Handler) router.Route {
	return router.Route{Methods: []string{http.MethodPost}, Path: "/made", Handler: handler}
}

// A route produced by a call is not a Route literal and is not inspected.
func FromCall(builder *router.Builder, handler http.Handler) error {
	return builder.Register(makeRoute(handler))
}
