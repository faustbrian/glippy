package app

import (
	"context"

	"github.com/faustbrian/go-kafka/v2"
)

// Tests may publish fixtures to exercise consumers.
func publishFixture(ctx context.Context, producer *kafka.Producer, message kafka.Message) error {
	return producer.Publish(ctx, message)
}
