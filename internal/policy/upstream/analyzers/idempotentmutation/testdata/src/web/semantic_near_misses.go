package web

import "net/http"

// Safe methods, method-less patterns, unknown method spellings and dynamic
// patterns carry no mutating signal.
func ReadRoutes(mux *http.ServeMux, handler http.HandlerFunc, pattern string) {
	mux.HandleFunc("GET /orders", handler)
	mux.HandleFunc("HEAD /orders", handler)
	mux.HandleFunc("/orders", handler)
	mux.HandleFunc("post /orders", handler)
	mux.HandleFunc("POST", handler)
	mux.HandleFunc(pattern, handler)
	http.Handle("GET /health", handler)
}

func routePair(handler http.HandlerFunc) (string, http.HandlerFunc) {
	return "POST /pair", handler
}

// Registrations fed by one multi-value call are not inspected.
func PairRoutes(mux *http.ServeMux, handler http.HandlerFunc) {
	mux.HandleFunc(routePair(handler))
	http.HandleFunc(routePair(handler))
}
