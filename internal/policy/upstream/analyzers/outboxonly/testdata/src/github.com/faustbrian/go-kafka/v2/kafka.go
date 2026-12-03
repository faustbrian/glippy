package kafka

import "context"

type Message struct{ Topic string }

type ProducerRecord = Message

type DeliveryResult struct{}

type Producer struct{}

func (*Producer) Publish(context.Context, Message) error { return nil }

func (*Producer) PublishAsync(context.Context, ProducerRecord) (<-chan DeliveryResult, error) {
	return nil, nil
}

func (*Producer) PublishBatch(context.Context, []ProducerRecord) ([]DeliveryResult, error) {
	return nil, nil
}

func (*Producer) PublishRecord(context.Context, ProducerRecord) DeliveryResult {
	return DeliveryResult{}
}

func (*Producer) Close() error { return nil }

func (producer *Producer) Forward(ctx context.Context, message Message) error {
	return producer.Publish(ctx, message)
}

type Transaction struct{}

func (Transaction) Publish(context.Context, Message) error { return nil }
