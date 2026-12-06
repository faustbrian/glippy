package consumer

import (
	"context"

	"github.com/faustbrian/go-idempotency/v3"
	"github.com/faustbrian/go-kafka/v2"
	"github.com/faustbrian/go-queue/v2/core"
	"github.com/faustbrian/go-queue/v2/valkeystream"
	rabbitmqqueue "github.com/faustbrian/go-rabbitmq-queues"
)

type worker struct {
	processor *idempotency.Processor
}

func (w *worker) dispatch(ctx context.Context, task core.TaskMessage) error {
	return nil
}

func (w *worker) guarded(ctx context.Context, task core.TaskMessage) error {
	return w.processor.Handle(
		ctx,
		"key",
		func(context.Context) error {
			return nil
		},
	)
}

func (w *worker) keyOnly(ctx context.Context, task core.TaskMessage) error {
	_ = idempotency.HeaderName
	_ = idempotency.Key()
	_ = idempotency.Store{}.Get()
	return nil
}

func handle(
	ctx context.Context,
	delivery rabbitmqqueue.Delivery,
) (rabbitmqqueue.Settlement, error) {
	return rabbitmqqueue.Settlement{}, nil
}

type runner interface {
	Run(context.Context, rabbitmqqueue.DeliveryHandler) error
}

func options(w *worker, run func(context.Context, core.TaskMessage) error) []valkeystream.Option {
	return []valkeystream.Option{
		valkeystream.WithRunFunc(w.dispatch), // want `resilience/idempotent-consumer: go-queue run function is registered without go-idempotency`
		valkeystream.WithRunFunc(w.guarded),
		valkeystream.WithRunFunc(w.keyOnly), // want `go-queue run function is registered without go-idempotency`
		valkeystream.WithRunFunc(run),
		valkeystream.WithRunFunc(nil),
		valkeystream.WithRunFunc(
			func(ctx context.Context, task core.TaskMessage) error {
				return w.processor.Handle(
					ctx,
					"key",
					func(context.Context) error {
						return nil
					},
				)
			},
		),
		//analysis:idempotent imports replace rows by natural key
		valkeystream.WithRunFunc(w.dispatch),
		//analysis:idempotent
		valkeystream.WithRunFunc(w.dispatch), // want `go-queue run function has an //analysis:idempotent marker without a reason`
		valkeystream.WithRunFunc(w.dispatch), //analysis:idempotent trailing comments do not count // want `go-queue run function is registered without go-idempotency`
	}
}

func wrap(
	run func(context.Context, core.TaskMessage) error,
) (func(context.Context, core.TaskMessage) error, error) {
	return run, nil
}

func wrapped(w *worker) valkeystream.Option {
	handler, _ := wrap(w.dispatch)
	return valkeystream.WithRunFunc(handler) // want `go-queue run function is registered without go-idempotency`
}

var packageHandler = (&worker{}).guarded

func packageLevel() valkeystream.Option {
	return valkeystream.WithRunFunc(packageHandler) // want `go-queue run function is registered without go-idempotency`
}

func wrappedGuard(w *worker) valkeystream.Option {
	handler, _ := wrap(w.guarded)
	_ = valkeystream.WithRunFunc(handler)
	var declared = w.guarded
	_ = valkeystream.WithRunFunc(declared)
	reassigned := w.guarded
	reassigned = w.dispatch
	_ = valkeystream.WithRunFunc(reassigned) // want `go-queue run function is registered without go-idempotency`
	var unset func(context.Context, core.TaskMessage) error
	_ = valkeystream.WithRunFunc(unset) // want `go-queue run function is registered without go-idempotency`
	return valkeystream.WithRunFunc(
		func() func(context.Context, core.TaskMessage) error {
			f, _ := wrap(w.guarded)
			return f
		}(),
	)
}

func takes(
	func(context.Context, error) error,
	func(context.Context, string) error,
	func(context.Context, kafka.ConsumedMessage) error,
) {
}

func wire(ctx context.Context, r runner, consumer *kafka.Consumer, w *worker) {
	_, _ = rabbitmqqueue.OpenConsumer(ctx, handle) // want `go-rabbitmq-queues DeliveryHandler is registered without go-idempotency`
	_ = r.Run(ctx, handle) // want `go-rabbitmq-queues DeliveryHandler is registered without go-idempotency`
	_ = consumer.Run(
		ctx,
		kafka.HandlerFunc( // want `go-kafka Handler is registered without go-idempotency`
			func(context.Context, kafka.ConsumedMessage) error {
				return nil
			},
		),
	)
	_ = consumer.RunAll(ctx, nil, kafka.HandlerFunc(nil)) // want `go-kafka Handler is registered without go-idempotency`
	handlers := []kafka.Handler{}
	_ = consumer.RunAll(ctx, handlers...)
	_ = w.dispatch(ctx, nil)
	takes(nil, nil, nil)
}
