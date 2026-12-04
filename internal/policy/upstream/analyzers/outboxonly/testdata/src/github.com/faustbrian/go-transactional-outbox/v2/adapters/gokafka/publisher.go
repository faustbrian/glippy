package gokafka

import (
	"context"

	"github.com/faustbrian/go-kafka/v2"
)

type Publisher struct{ producer *kafka.Producer }

func (publisher Publisher) Publish(ctx context.Context, message kafka.Message) error {
	return publisher.producer.Publish(ctx, message)
}
