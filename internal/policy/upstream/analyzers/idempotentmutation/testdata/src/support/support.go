package support

import (
	"context"
	"encoding/json"

	"github.com/faustbrian/go-idempotency/v3/idempotencyrpc"
	"github.com/faustbrian/go-jsonrpc"
)

// Handler routes through go-idempotency in another package, which the one-hop
// same-package inspection does not follow.
func Handler(middleware *idempotencyrpc.Middleware) jsonrpc.Handler {
	return func(ctx context.Context, params json.RawMessage) (any, error) {
		return middleware.Call(ctx, idempotencyrpc.Request{Params: params}, nil)
	}
}
