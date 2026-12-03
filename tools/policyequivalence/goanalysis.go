package main

import (
	"fmt"

	shared "github.com/faustbrian/go-analysis/analysis"
	"github.com/faustbrian/go-analysis/policy"
)

// Target is the build target a Glippy configuration analyzes, matching the
// GOOS, GOARCH, and CGO_ENABLED environment the go-analysis run uses.
type Target struct {
	GOOS string
	GOARCH string
	CGOEnabled bool
}

// parseGoAnalysisPolicy validates a policy exactly as go-analysis v1.4.0 does.
func parseGoAnalysisPolicy(path string, contents []byte) (*shared.Config, error) {
	config, err := shared.ParseConfigBytes(path, contents, goAnalysisRuleIDs())
	if err != nil {
		return nil, fmt.Errorf("parse go-analysis policy: %w", err)
	}
	return config, nil
}

// goAnalysisRuleIDs lists every rule in the go-analysis v1.4.0 registry.
func goAnalysisRuleIDs() []string {
	registry, err := policy.Builtin()
	if err != nil {
		panic(fmt.Sprintf("build go-analysis registry: %v", err))
	}
	return registry.IDs()
}
