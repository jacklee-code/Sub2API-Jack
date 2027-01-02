package service

import (
	"bytes"
	"context"
	"strings"

	"github.com/tidwall/gjson"
)

// Persistent is a turn mode. Never infer it from a model version or from
// prompt text. Configuration updates supersede the cached top-level effort.
func JackPersistentTurn(body []byte) bool {
	if !bytes.Contains(body, []byte("disabled")) && !bytes.Contains(body, []byte("persistent")) && !JSONMayEscapePlainASCII(body) {
		return false
	}
	doc := parseRawJSONView(body)
	mode := func(item gjson.Result) (bool, bool) {
		if item.Get("reasoning.experimental.persistent").IsObject() {
			return true, true
		}
		for _, path := range []string{"reasoning.effort", "reasoning_effort"} {
			effort := strings.ToLower(strings.TrimSpace(item.Get(path).Str))
			if effort == "disabled" || effort == "persistent" {
				return true, true
			}
			if normalizeReasoningEffortMappingSource(effort) != "" {
				return false, true
			}
		}
		return false, false
	}
	persistent, _ := mode(doc)
	if bytes.Contains(body, []byte(responsesConfigurationUpdate)) || JSONMayEscapePlainASCII(body) {
		input := doc.Get("input")
		if input.IsArray() {
			input.ForEach(func(_, item gjson.Result) bool {
				if item.Get("type").Str == responsesConfigurationUpdate {
					if active, known := mode(item); known {
						persistent = active
					}
				}
				return true
			})
		}
	}
	return persistent
}

type jackPersistentKey struct{}

func WithJackPersistentTurn(ctx context.Context, active bool) context.Context {
	if JackPersistentContext(ctx) == active {
		return ctx
	}
	return context.WithValue(ctx, jackPersistentKey{}, active)
}

func JackPersistentContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	active, _ := ctx.Value(jackPersistentKey{}).(bool)
	return active
}

// Pin only the forwarding copy. Eligibility still uses the original allowlist.
func jackPersistentAccount(ctx context.Context, a *Account) *Account {
	if a == nil || !JackPersistentContext(ctx) {
		return a
	}
	copy := *a
	copy.jackPersistent = true
	return &copy
}

func jackChannelMapping(ctx context.Context, model string, m ChannelMappingResult) ChannelMappingResult {
	if !JackPersistentContext(ctx) {
		return m
	}
	return ChannelMappingResult{MappedModel: model, ChannelID: m.ChannelID, BillingModelSource: BillingModelSourceRequested}
}

func jackTurnCeilingHooks(h *OpenAIWSIngressHooks, persistent bool) *OpenAIWSIngressHooks {
	if persistent {
		return nil
	}
	return h
}
