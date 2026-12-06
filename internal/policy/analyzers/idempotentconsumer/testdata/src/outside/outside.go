package outside

import (
	"context"

	"github.com/faustbrian/go-queue/v2/core"
	"github.com/faustbrian/go-queue/v2/valkeystream"
)

func run(context.Context, core.TaskMessage) error { return nil }

var _ = valkeystream.WithRunFunc(run)
