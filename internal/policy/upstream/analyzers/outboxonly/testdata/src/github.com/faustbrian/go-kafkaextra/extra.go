package kafkaextra

import "context"

type Producer struct{}

func (*Producer) Publish(context.Context, string) error { return nil }
