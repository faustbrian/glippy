package web

import . "net/http"

func DotRoutes(handler HandlerFunc) {
	HandleFunc("POST /dot", handler) // want `resilience/idempotent-mutation: HTTP route "POST /dot" is registered without go-idempotency`
}
