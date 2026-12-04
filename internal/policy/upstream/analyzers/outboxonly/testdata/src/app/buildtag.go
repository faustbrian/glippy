//go:build go1.1

package app

import (
	"context"

	"github.com/faustbrian/go-kafka/v2"
)

func BuildTaggedPublish(ctx context.Context, producer *kafka.Producer, message kafka.Message) error {
	return producer.Publish(ctx, message) // want `messaging/outbox-only: github.com/faustbrian/go-kafka/v2.Producer.Publish publishes directly`
}
