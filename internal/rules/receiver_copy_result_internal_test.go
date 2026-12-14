package rules

import "testing"

func TestReceiverCopyResultNeedsEffectFacts(t *testing.T) {
	t.Parallel()

	var missing *ControlFlowContext
	if missing.ReceiverCopyResult(nil, 0) ||
		(&ControlFlowContext{}).ReceiverCopyResult(nil, 0) {
		t.Fatal("receiver-copy result was reported without effect facts")
	}
}
