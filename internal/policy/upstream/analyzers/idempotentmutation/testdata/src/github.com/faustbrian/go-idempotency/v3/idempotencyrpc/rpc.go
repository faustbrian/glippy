package idempotencyrpc

import (
	"context"
	"encoding/json"
)

type Request struct {
	Method string
	Params json.RawMessage
}

type Response struct{ Result json.RawMessage }

type Handler func(context.Context, Request) Response

type CallResult struct{ Response Response }

type Middleware struct{}

func (*Middleware) Call(context.Context, Request, Handler) (CallResult, error) {
	return CallResult{}, nil
}
