package amqp091

import "context"

type Publishing struct{ Body []byte }

type DeferredConfirmation struct{}

type Channel struct{}

func (*Channel) Publish(string, string, bool, bool, Publishing) error { return nil }

func (*Channel) PublishWithContext(context.Context, string, string, bool, bool, Publishing) error {
	return nil
}

func (*Channel) PublishWithDeferredConfirm(
	string, string, bool, bool, Publishing,
) (*DeferredConfirmation, error) {
	return nil, nil
}

func (*Channel) PublishWithDeferredConfirmWithContext(
	context.Context, string, string, bool, bool, Publishing,
) (*DeferredConfirmation, error) {
	return nil, nil
}

func (*Channel) QueueDeclare(string) error { return nil }

type Connection struct{}

func (*Connection) Close() error { return nil }
