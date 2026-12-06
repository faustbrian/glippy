package kafka

import "context"

type ConsumedMessage struct{}

type Handler interface {
	Handle(context.Context, ConsumedMessage) error
}

type HandlerFunc func(context.Context, ConsumedMessage) error

func (handler HandlerFunc) Handle(ctx context.Context, message ConsumedMessage) error {
	return handler(ctx, message)
}

type Consumer struct{}

func (*Consumer) Run(context.Context, Handler) error { return nil }

func (*Consumer) RunAll(context.Context, ...Handler) error { return nil }
