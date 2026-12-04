package rabbitmqqueue

import "context"

type Publication struct{ Exchange string }

type PublishResult struct{}

type PublishOutcome struct{}

type Producer struct{}

func (*Producer) Publish(context.Context, Publication) (PublishResult, error) {
	return PublishResult{}, nil
}

func (*Producer) PublishAsync(context.Context, Publication) (<-chan PublishOutcome, error) {
	return nil, nil
}

func (*Producer) PublishBatch(context.Context, []Publication) ([]PublishOutcome, error) {
	return nil, nil
}

func (*Producer) Shutdown(context.Context) error { return nil }
