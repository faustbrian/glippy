package valkeystream

import (
	"context"

	"github.com/faustbrian/go-queue/v2/core"
)

type Option func()

func WithRunFunc(run func(context.Context, core.TaskMessage) error) Option { return nil }
