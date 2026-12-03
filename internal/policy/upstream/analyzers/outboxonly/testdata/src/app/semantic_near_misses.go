package app

import (
	"context"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/faustbrian/go-kafka/v2"
	"github.com/faustbrian/go-kafkaextra"
	"github.com/faustbrian/go-transactional-outbox/v2/adapters/gokafka"
)

// Publication behind an application port is not resolved to a concrete client.
type publisher interface {
	Publish(context.Context, kafka.Message) error
}

func PublishThroughPort(ctx context.Context, port publisher, message kafka.Message) error {
	return port.Publish(ctx, message)
}

// Local types that merely share the broker vocabulary are not broker clients.
type Producer struct{}

func (Producer) Publish(context.Context, kafka.Message) error { return nil }

func PublishLocal(ctx context.Context, message kafka.Message) error {
	return Producer{}.Publish(ctx, message)
}

// A module-prefix lookalike is outside the governed inventory.
func PublishLookalike(ctx context.Context, extra *kafkaextra.Producer) error {
	return extra.Publish(ctx, "topic")
}

// Handing the message to the outbox relay adapter is the approved route.
func PublishThroughOutboxAdapter(ctx context.Context, adapter gokafka.Publisher, message kafka.Message) error {
	return adapter.Publish(ctx, message)
}

// Non-publishing producer lifecycle methods and universe methods are accepted.
func CloseProducer(producer *kafka.Producer) error {
	if err := producer.Close(); err != nil {
		_ = err.Error()
		return err
	}
	return nil
}

// Ports reached through aliases, embedding, generics or closures remain
// unresolved application interfaces.
type publisherAlias = publisher

type embeddedPort struct {
	publisher
}

type portBox[T publisher] struct {
	Port T
}

func PublishThroughEmbeddedPort(ctx context.Context, port embeddedPort, message kafka.Message) error {
	return port.Publish(ctx, message)
}

func PublishThroughGenericPort[T publisher](ctx context.Context, box portBox[T], message kafka.Message) error {
	return box.Port.Publish(ctx, message)
}

func DeferredPort(port publisherAlias) func(context.Context, kafka.Message) error {
	return func(ctx context.Context, message kafka.Message) error {
		return port.Publish(ctx, message)
	}
}

// Other client types and anonymous interfaces are not publishers.
func CloseConnection(connection *amqp.Connection, anonymous interface{ Publish() error }) error {
	if err := anonymous.Publish(); err != nil {
		return err
	}
	return connection.Close()
}
