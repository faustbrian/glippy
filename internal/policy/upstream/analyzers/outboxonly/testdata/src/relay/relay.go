package relay

import (
	"context"

	"github.com/faustbrian/go-kafka/v2"
)

func Relay(ctx context.Context, producer *kafka.Producer, message kafka.Message) error {
	return producer.Publish(ctx, message)
}
