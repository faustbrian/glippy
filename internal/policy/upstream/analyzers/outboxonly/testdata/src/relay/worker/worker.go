package worker

import (
	"context"

	"github.com/faustbrian/go-kafka/v2"
)

// The exact relay entry does not cover child packages.
func Relay(ctx context.Context, producer *kafka.Producer, message kafka.Message) error {
	return producer.Publish(ctx, message) // want `messaging/outbox-only: github.com/faustbrian/go-kafka/v2.Producer.Publish publishes directly to a broker outside a configured outbox relay package`
}
