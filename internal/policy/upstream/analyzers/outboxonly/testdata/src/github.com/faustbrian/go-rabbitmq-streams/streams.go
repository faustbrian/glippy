package rabbitmqstreams

import "context"

type Message struct{ Body []byte }

type DeliveryResult struct{}

type PublishOutcome struct{}

type Producer struct{}

func (*Producer) Publish(context.Context, Message) (DeliveryResult, error) {
	return DeliveryResult{}, nil
}

func (*Producer) PublishAsync(context.Context, Message) (<-chan PublishOutcome, error) {
	return nil, nil
}

func (*Producer) PublishBatch(context.Context, []Message) ([]DeliveryResult, error) {
	return nil, nil
}

func (*Producer) Close(context.Context) error { return nil }

func (producer *Producer) Forward(ctx context.Context, message Message) error {
	_, err := producer.Publish(ctx, message)
	return err
}
