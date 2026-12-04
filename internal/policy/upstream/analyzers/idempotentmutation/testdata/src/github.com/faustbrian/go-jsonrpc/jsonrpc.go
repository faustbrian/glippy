package jsonrpc

import (
	"context"
	"encoding/json"
)

type Handler func(context.Context, json.RawMessage) (any, error)

type Middleware func(Handler) Handler

type Registry struct{}

func NewRegistry() *Registry { return &Registry{} }

func (*Registry) Register(string, Handler) error { return nil }

func (*Registry) RegisterSystem(string, Handler) error { return nil }

func (*Registry) Lookup(string) (Handler, bool) { return nil, false }

type Dispatcher struct{}

type DispatcherOption func(*Dispatcher)

func NewDispatcher(*Registry, ...DispatcherOption) *Dispatcher { return &Dispatcher{} }

func WithMiddleware(...Middleware) DispatcherOption { return nil }

func WithMaxBatchItems(int) DispatcherOption { return nil }

func WithErrorMapper(func(error) error) DispatcherOption { return nil }
