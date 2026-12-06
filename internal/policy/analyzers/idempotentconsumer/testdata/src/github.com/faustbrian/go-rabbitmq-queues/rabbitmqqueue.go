package rabbitmqqueue

import "context"

type Delivery struct{}

type Settlement struct{}

type DeliveryHandler func(context.Context, Delivery) (Settlement, error)

type Consumer struct{}

func OpenConsumer(ctx context.Context, handler DeliveryHandler) (*Consumer, error) { return nil, nil }
