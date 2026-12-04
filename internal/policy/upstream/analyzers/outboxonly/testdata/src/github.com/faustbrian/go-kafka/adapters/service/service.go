package kafkaservice

import "context"

type Producer[R any] struct{}

func (*Producer[R]) Publish(context.Context, R) error { return nil }
