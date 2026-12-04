package client

import "legacy.example/errors/wrap"

func Call() error { return wrap.Wrap(nil) }
