package app

import (
	"context"

	kafkaadapter "github.com/faustbrian/go-kafka/adapters/service"
	"github.com/faustbrian/go-kafka/v2/kafkaservice"
	streams "github.com/faustbrian/go-rabbitmq-streams"
)

func PublishKafkaService(ctx context.Context, producer *kafkaservice.Producer[string], adapter *kafkaadapter.Producer[string]) error {
	if err := producer.Publish(ctx, "event"); err != nil { // want `messaging/outbox-only: github.com/faustbrian/go-kafka/v2/kafkaservice.Producer.Publish publishes directly`
		return err
	}
	if err := producer.Readiness(); err != nil {
		return err
	}
	return adapter.Publish(ctx, "event") // want `messaging/outbox-only: github.com/faustbrian/go-kafka/adapters/service.Producer.Publish publishes directly`
}

func PublishStreams(ctx context.Context, producer *streams.Producer, message streams.Message) error {
	if _, err := producer.Publish(ctx, message); err != nil { // want `messaging/outbox-only: github.com/faustbrian/go-rabbitmq-streams.Producer.Publish publishes directly`
		return err
	}
	if _, err := producer.PublishAsync(ctx, message); err != nil { // want `messaging/outbox-only: github.com/faustbrian/go-rabbitmq-streams.Producer.PublishAsync publishes directly`
		return err
	}
	if _, err := producer.PublishBatch(ctx, nil); err != nil { // want `messaging/outbox-only: github.com/faustbrian/go-rabbitmq-streams.Producer.PublishBatch publishes directly`
		return err
	}
	return producer.Close(ctx)
}
