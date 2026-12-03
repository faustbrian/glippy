package jsonrpcx

type Registry struct{}

func (*Registry) Register(string, func()) error { return nil }
