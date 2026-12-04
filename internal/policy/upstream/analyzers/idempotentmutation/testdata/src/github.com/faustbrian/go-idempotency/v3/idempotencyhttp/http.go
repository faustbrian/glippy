package idempotencyhttp

import "net/http"

type Middleware struct{}

func (*Middleware) Handler(next http.Handler) http.Handler { return next }

const HeaderKey = "Idempotency-Key"

const MaxReplayHeaderBytes = 8192
