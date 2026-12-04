package app

import (
	"context"

	"github.com/faustbrian/go-kafka/v2"
	rabbit "github.com/faustbrian/go-rabbitmq-queues"
	amqp "github.com/rabbitmq/amqp091-go"
	legacy "github.com/streadway/amqp"
	"github.com/twmb/franz-go/pkg/kgo"
)

func PublishKafka(ctx context.Context, producer *kafka.Producer, message kafka.Message) error {
	if err := producer.Publish(ctx, message); err != nil { // want `messaging/outbox-only: github.com/faustbrian/go-kafka/v2.Producer.Publish publishes directly`
		return err
	}
	_, _ = producer.PublishAsync(ctx, message) // want `messaging/outbox-only: github.com/faustbrian/go-kafka/v2.Producer.PublishAsync publishes directly`
	_, _ = producer.PublishBatch(ctx, nil)     // want `messaging/outbox-only: github.com/faustbrian/go-kafka/v2.Producer.PublishBatch publishes directly`
	_ = producer.PublishRecord(ctx, message)   // want `messaging/outbox-only: github.com/faustbrian/go-kafka/v2.Producer.PublishRecord publishes directly`
	return producer.Close()
}

func PublishInTransaction(ctx context.Context, transaction kafka.Transaction, message kafka.Message) error {
	return transaction.Publish(ctx, message) // want `messaging/outbox-only: github.com/faustbrian/go-kafka/v2.Transaction.Publish publishes directly`
}

func PublishRabbit(ctx context.Context, producer *rabbit.Producer, publication rabbit.Publication) error {
	_, err := producer.Publish(ctx, publication) // want `messaging/outbox-only: github.com/faustbrian/go-rabbitmq-queues.Producer.Publish publishes directly`
	if err != nil {
		return err
	}
	_, _ = producer.PublishAsync(ctx, publication) // want `messaging/outbox-only: github.com/faustbrian/go-rabbitmq-queues.Producer.PublishAsync publishes directly`
	_, _ = producer.PublishBatch(ctx, nil)         // want `messaging/outbox-only: github.com/faustbrian/go-rabbitmq-queues.Producer.PublishBatch publishes directly`
	return producer.Shutdown(ctx)
}

func PublishAMQP(ctx context.Context, channel *amqp.Channel, old *legacy.Channel) error {
	_ = channel.Publish("exchange", "key", false, false, amqp.Publishing{})                       // want `messaging/outbox-only: github.com/rabbitmq/amqp091-go.Channel.Publish publishes directly`
	_ = channel.PublishWithContext(ctx, "exchange", "key", false, false, amqp.Publishing{})       // want `messaging/outbox-only: github.com/rabbitmq/amqp091-go.Channel.PublishWithContext publishes directly`
	_, _ = channel.PublishWithDeferredConfirm("exchange", "key", false, false, amqp.Publishing{}) // want `messaging/outbox-only: github.com/rabbitmq/amqp091-go.Channel.PublishWithDeferredConfirm publishes directly`
	_, _ = channel.PublishWithDeferredConfirmWithContext(                                         // want `messaging/outbox-only: github.com/rabbitmq/amqp091-go.Channel.PublishWithDeferredConfirmWithContext publishes directly`
		ctx, "exchange", "key", false, false, amqp.Publishing{},
	)
	_ = old.Publish("exchange", "key", false, false, legacy.Publishing{}) // want `messaging/outbox-only: github.com/streadway/amqp.Channel.Publish publishes directly`
	return channel.QueueDeclare("queue")
}

func PublishFranz(ctx context.Context, client *kgo.Client, record *kgo.Record) {
	client.Produce(ctx, record, nil)    // want `messaging/outbox-only: github.com/twmb/franz-go/pkg/kgo.Client.Produce publishes directly`
	_ = client.ProduceSync(ctx, record) // want `messaging/outbox-only: github.com/twmb/franz-go/pkg/kgo.Client.ProduceSync publishes directly`
	client.TryProduce(ctx, record, nil) // want `messaging/outbox-only: github.com/twmb/franz-go/pkg/kgo.Client.TryProduce publishes directly`
	client.PollFetches(ctx)
}

// Method values and method expressions still bind the direct publisher.
func PublishLater(producer *kafka.Producer) func(context.Context, kafka.Message) error {
	_ = (*kafka.Producer).Publish // want `messaging/outbox-only: github.com/faustbrian/go-kafka/v2.Producer.Publish publishes directly`
	return producer.Publish       // want `messaging/outbox-only: github.com/faustbrian/go-kafka/v2.Producer.Publish publishes directly`
}

type embeddedProducer struct {
	*kafka.Producer
}

func PublishEmbedded(ctx context.Context, producer embeddedProducer, message kafka.Message) error {
	return producer.Publish(ctx, message) // want `messaging/outbox-only: github.com/faustbrian/go-kafka/v2.Producer.Publish publishes directly`
}

type aliasProducer = kafka.Producer

func PublishAlias(ctx context.Context, producer *aliasProducer, message kafka.Message) error {
	return producer.Publish(ctx, message) // want `messaging/outbox-only: github.com/faustbrian/go-kafka/v2.Producer.Publish publishes directly`
}

func PublishGeneric[T interface{ *kafka.Producer }](ctx context.Context, producer T, message kafka.Message) error {
	return (*kafka.Producer)(producer).Publish(ctx, message) // want `messaging/outbox-only: github.com/faustbrian/go-kafka/v2.Producer.Publish publishes directly`
}
