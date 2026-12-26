package config

import (
	"math"
	"strings"
	"time"
)

// Default Hindsight recall limits and memory type.
const (
	DefaultHindsightTimeoutSeconds        = 5
	DefaultHindsightMaxTokens             = 512
	DefaultHindsightMentalModelsMaxTokens = 3000
	defaultHindsightRecallType            = "observation"
	DefaultHindsightBudget                = "low"
)

// HindsightConfig configures live recall against a Hindsight memory server.
type HindsightConfig struct {
	URL                   string   `yaml:"url,omitempty"                      json:"url,omitempty"`
	LiveRecall            bool     `yaml:"live_recall,omitempty"              json:"live_recall,omitempty"`
	ThoughtsEnabled       bool     `yaml:"thoughts_enabled,omitempty"         json:"thoughts_enabled,omitempty"`
	MentalModelsEnabled   bool     `yaml:"mental_models_enabled,omitempty"    json:"mental_models_enabled,omitempty"`
	MentalModelsMaxTokens int      `yaml:"mental_models_max_tokens,omitempty" json:"mental_models_max_tokens,omitempty"`
	DefaultMentalModels   []string `yaml:"default_mental_models,omitempty"    json:"default_mental_models,omitempty"`
	BankID                string   `yaml:"bank_id,omitempty"                  json:"bank_id,omitempty"`
	EngineeringBankID     string   `yaml:"engineering_bank_id,omitempty"      json:"engineering_bank_id,omitempty"`
	EngineeringChannelIDs []string `yaml:"engineering_channel_ids,omitempty"  json:"engineering_channel_ids,omitempty"`
	RecallTypes           []string `yaml:"recall_types,omitempty"             json:"recall_types,omitempty"`
	MaxTokens             int      `yaml:"max_tokens,omitempty"               json:"max_tokens,omitempty"`
	MinScore              float64  `yaml:"min_score,omitempty"                json:"min_score,omitempty"`
	TimeoutSeconds        int      `yaml:"timeout_seconds,omitempty"          json:"timeout_seconds,omitempty"`
	Budget                string   `yaml:"budget,omitempty"                   json:"budget,omitempty"`
}

// GetBudget returns the Hindsight recall budget (low, mid, high), defaulting to DefaultHindsightBudget.
func (h HindsightConfig) GetBudget() string {
	switch b := strings.ToLower(strings.TrimSpace(h.Budget)); b {
	case "low", "mid", "high":
		return b
	}
	return DefaultHindsightBudget
}

// GetTimeout returns the configured Hindsight recall timeout, defaulting to DefaultHindsightTimeoutSeconds.
func (h HindsightConfig) GetTimeout() time.Duration {
	if h.TimeoutSeconds <= 0 {
		return DefaultHindsightTimeoutSeconds * time.Second
	}
	return time.Duration(h.TimeoutSeconds) * time.Second
}

// GetRecallTypes returns the normalized Hindsight recall memory types, defaulting to ["observation"].
func (h HindsightConfig) GetRecallTypes() []string {
	out := normalizeRelationshipExcludeEntities(h.RecallTypes)
	if len(out) == 0 {
		return []string{defaultHindsightRecallType}
	}
	for i, v := range out {
		out[i] = strings.ToLower(v)
	}
	return out
}

// GetMaxTokens returns the configured Hindsight recall token budget, defaulting to DefaultHindsightMaxTokens.
func (h HindsightConfig) GetMaxTokens() int {
	if h.MaxTokens <= 0 {
		return DefaultHindsightMaxTokens
	}
	return h.MaxTokens
}

// GetMentalModelsMaxTokens returns the configured Hindsight mental models token budget,
// defaulting to DefaultHindsightMentalModelsMaxTokens.
func (h HindsightConfig) GetMentalModelsMaxTokens() int {
	if h.MentalModelsMaxTokens <= 0 {
		return DefaultHindsightMentalModelsMaxTokens
	}
	return h.MentalModelsMaxTokens
}

// ResolveMentalModels returns the ordered, deduplicated mental model IDs for policy.
// A non-nil policy.MentalModels overrides DefaultMentalModels, allowing an explicit empty
// slice to disable mental models for that channel.
func (h HindsightConfig) ResolveMentalModels(policy ChannelPolicy) []string {
	if policy.MentalModels != nil {
		return normalizeRelationshipExcludeEntities(*policy.MentalModels)
	}
	return normalizeRelationshipExcludeEntities(h.DefaultMentalModels)
}

// IsEngineeringChannel reports whether parentChannelID or threadID matches EngineeringChannelIDs.
func (h HindsightConfig) IsEngineeringChannel(parentChannelID, threadID string) bool {
	parent, thread := strings.TrimSpace(parentChannelID), strings.TrimSpace(threadID)
	for _, id := range h.EngineeringChannelIDs {
		trimmed := strings.TrimSpace(id)
		if trimmed != "" && ((parent != "" && trimmed == parent) || (thread != "" && trimmed == thread)) {
			return true
		}
	}
	return false
}

// ResolveBankID returns EngineeringBankID when either parentChannelID or threadID matches
// EngineeringChannelIDs (and EngineeringBankID is non-empty); otherwise BankID.
func (h HindsightConfig) ResolveBankID(parentChannelID, threadID string) string {
	if engBank := strings.TrimSpace(h.EngineeringBankID); engBank != "" && h.IsEngineeringChannel(parentChannelID, threadID) {
		return engBank
	}
	return strings.TrimSpace(h.BankID)
}

func normalizeHindsightConfig(raw HindsightConfig) HindsightConfig {
	timeout, minScore := raw.TimeoutSeconds, raw.MinScore
	if timeout <= 0 {
		timeout = DefaultHindsightTimeoutSeconds
	}
	if minScore < 0 || math.IsNaN(minScore) {
		minScore = 0
	}
	return HindsightConfig{
		URL:                   strings.TrimRight(strings.TrimSpace(raw.URL), "/"),
		LiveRecall:            raw.LiveRecall,
		ThoughtsEnabled:       raw.ThoughtsEnabled,
		MentalModelsEnabled:   raw.MentalModelsEnabled,
		MentalModelsMaxTokens: raw.GetMentalModelsMaxTokens(),
		DefaultMentalModels:   normalizeRelationshipExcludeEntities(raw.DefaultMentalModels),
		BankID:                strings.TrimSpace(raw.BankID),
		EngineeringBankID:     strings.TrimSpace(raw.EngineeringBankID),
		EngineeringChannelIDs: normalizeRelationshipExcludeEntities(raw.EngineeringChannelIDs),
		RecallTypes:           raw.GetRecallTypes(),
		MaxTokens:             raw.GetMaxTokens(),
		MinScore:              minScore,
		TimeoutSeconds:        timeout,
		Budget:                raw.GetBudget(),
	}
}
