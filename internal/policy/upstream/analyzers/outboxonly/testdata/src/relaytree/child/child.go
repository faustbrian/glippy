package child

import (
	"context"

	rabbit "github.com/faustbrian/go-rabbitmq-queues"
)

func Relay(ctx context.Context, producer *rabbit.Producer, publication rabbit.Publication) error {
	_, err := producer.Publish(ctx, publication)
	return err
}
