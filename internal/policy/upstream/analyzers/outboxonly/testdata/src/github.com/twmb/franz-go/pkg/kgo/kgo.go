package kgo

import "context"

type Record struct{ Topic string }

type ProduceResults []Record

type Client struct{}

func (*Client) Produce(context.Context, *Record, func(*Record, error)) {}

func (*Client) ProduceSync(context.Context, ...*Record) ProduceResults { return nil }

func (*Client) TryProduce(context.Context, *Record, func(*Record, error)) {}

func (*Client) PollFetches(context.Context) {}
