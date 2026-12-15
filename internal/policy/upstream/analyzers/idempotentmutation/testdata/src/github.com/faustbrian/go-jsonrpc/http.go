package jsonrpc

import "net/http"

type HTTPHandler struct{}

func NewHTTPHandler(*Dispatcher) *HTTPHandler { return &HTTPHandler{} }

func (*HTTPHandler) ServeHTTP(http.ResponseWriter, *http.Request) {}
