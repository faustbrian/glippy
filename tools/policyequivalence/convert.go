package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	shared "github.com/faustbrian/go-analysis/analysis"
	"github.com/pelletier/go-toml/v2"
)

// ConvertPolicy turns one go-analysis v1 YAML policy into the equivalent
// .glippy.toml (ADR 0023). Each selected rule is listed in lint.rules:
// advisory becomes warn, blocking becomes error with its promotion record,
// and disabled becomes off. ruleIDs selects the rules Glippy has ported so
// far; nil selects every go-analysis rule. Policies that use go-analysis
// features Glippy does not port are rejected instead of silently
// approximated.
func ConvertPolicy(path string, contents []byte, target Target, ruleIDs []string) ([]byte, error) {
	config, err := parseGoAnalysisPolicy(path, contents)
	if err != nil {
		return nil, err
	}
	if ruleIDs == nil {
		ruleIDs = goAnalysisRuleIDs()
	}
	if len(config.Exceptions) != 0 {
		return nil, errors.New(
			"go-analysis exceptions are not ported; use suppressions or path overrides",
		)
	}
	if config.Generated.Exclude || len(config.Generated.Paths) != 0 {
		return nil, errors.New(
			"go-analysis generated exclusions are not ported; use path overrides",
		)
	}

	configuredRules := make([]string, 0, len(config.Rules))
	for ruleID := range config.Rules {
		configuredRules = append(configuredRules, ruleID)
	}
	sort.Strings(configuredRules)
	for _, ruleID := range configuredRules {
		if config.Rules[ruleID].Severity != "" {
			return nil, fmt.Errorf("rule %q severity overrides are not ported", ruleID)
		}
	}

	ruleSeverities := make(map[string]any, len(ruleIDs))
	promotions := make(map[string]any)
	for _, ruleID := range ruleIDs {
		rulePolicy := config.Rules[ruleID]
		switch rulePolicy.Status {
		case "", shared.StatusAdvisory:
			ruleSeverities[ruleID] = "warn"
		case shared.StatusBlocking:
			ruleSeverities[ruleID] = "error"
			promotions[ruleID] = map[string]any{
				"version": rulePolicy.Promotion.Version,
				"evidence": rulePolicy.Promotion.Evidence,
			}
		case shared.StatusDisabled:
			ruleSeverities[ruleID] = "off"
		}
	}

	lintPolicy, err := kebabPolicy(config)
	if err != nil {
		return nil, err
	}
	if len(promotions) != 0 {
		lintPolicy["promotions"] = promotions
	}
	document := map[string]any{
		"version": 1,
		"analysis": map[string]any{
			"goos": target.GOOS,
			"goarch": target.GOARCH,
			"cgo-enabled": target.CGOEnabled,
		},
		"lint": map[string]any{
			"presets": []string{},
			"fail-on": "error",
			"rules": ruleSeverities,
			"policy": lintPolicy,
		},
	}
	var encoded bytes.Buffer
	encoder := toml.NewEncoder(&encoded)
	encoder.SetIndentTables(false)
	if err := encoder.Encode(document); err != nil {
		return nil, fmt.Errorf("encode glippy configuration: %w", err)
	}
	return encoded.Bytes(), nil
}

// kebabPolicy re-encodes the go-analysis policy fields through their JSON
// names and spells every key in kebab-case. Rule status, exceptions, and the
// generated policy are handled by the caller.
func kebabPolicy(config *shared.Config) (map[string]any, error) {
	policyOnly := *config
	policyOnly.Rules = nil
	policyOnly.Exceptions = nil
	policyOnly.Generated = shared.GeneratedPolicy{}
	encoded, err := json.Marshal(policyOnly)
	if err != nil {
		return nil, fmt.Errorf("encode go-analysis policy: %w", err)
	}
	var decoded map[string]any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		return nil, fmt.Errorf("decode go-analysis policy: %w", err)
	}
	for _, documentOnly := range
		[]string{"version", "root", "rules", "exceptions", "generated"} {
		delete(decoded, documentOnly)
	}
	converted, ok := kebabKeys(decoded).(map[string]any)
	if !ok {
		return nil, errors.New("go-analysis policy is not an object")
	}
	return converted, nil
}

func kebabKeys(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		result := make(map[string]any, len(typed))
		for _, key := range keys {
			result[strings.ReplaceAll(key, "_", "-")] = kebabKeys(typed[key])
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for index, item := range typed {
			result[index] = kebabKeys(item)
		}
		return result
	case json.Number:
		integer, err := typed.Int64()
		if err != nil {
			panic(fmt.Sprintf("go-analysis policy number %q is not an integer", typed))
		}
		return integer
	default:
		return value
	}
}
