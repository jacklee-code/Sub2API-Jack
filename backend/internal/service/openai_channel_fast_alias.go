package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type openAIChannelSpeed struct {
	suffix string
	tier   string
	label  string
}

var openAIChannelSpeeds = [...]openAIChannelSpeed{
	{"-fast", OpenAIFastTierPriority, "Fast"},
	{"-ultrafast", OpenAIFastTierUltrafast, "Ultra Fast"},
}

func splitOpenAIChannelSpeed(model string) (string, openAIChannelSpeed) {
	for _, speed := range openAIChannelSpeeds {
		if base, ok := strings.CutSuffix(model, speed.suffix); ok {
			return base, speed
		}
	}
	return "", openAIChannelSpeed{}
}

func hasOpenAIChannelSpeedSuffix(model string) bool {
	base, _ := splitOpenAIChannelSpeed(strings.ToLower(model))
	return base != ""
}

// A speed alias requires an exact channel mapping and a price card for its tier.
func openAIChannelSpeedAliasTarget(lk *channelLookup, groupID int64, model string) (base, tier string) {
	base, tier = configuredOpenAIChannelSpeedPrice(lk, groupID, model)
	if base == "" || lk.cache.mappingByGroupModel[channelModelKey{groupID: groupID, platform: PlatformOpenAI, model: model}] != base {
		return "", ""
	}
	return base, tier
}

func configuredOpenAIChannelSpeedPrice(lk *channelLookup, groupID int64, model string) (base, tier string) {
	base, speed := splitOpenAIChannelSpeed(model)
	if base == "" || lk.platform != PlatformOpenAI {
		return "", ""
	}
	key := channelModelKey{groupID: groupID, platform: PlatformOpenAI, model: model}
	pricing := lk.cache.pricingByGroupModel[key]
	if pricing == nil || (pricing.BillingMode != "" && pricing.BillingMode != BillingModeToken) {
		return "", ""
	}
	multiplier := pricing.FastMultiplier
	if speed.tier == OpenAIFastTierUltrafast {
		multiplier = pricing.UltrafastMultiplier
	}
	if multiplier == nil || *multiplier <= 0 {
		return "", ""
	}
	return base, speed.tier
}

// A priced alias can itself be redirected. Keep its public slug in the
// catalog and check availability for the model that will actually run.
func openAIChannelCatalogSpeedTarget(lk *channelLookup, groupID int64, alias string) string {
	base, tier := configuredOpenAIChannelSpeedPrice(lk, groupID, alias)
	if base == "" {
		return ""
	}
	target := lk.cache.mappingByGroupModel[channelModelKey{groupID: groupID, platform: PlatformOpenAI, model: alias}]
	if target == base {
		return base
	}
	if redirected, targetTier := openAIChannelSpeedAliasTarget(lk, groupID, target); targetTier == tier {
		return redirected
	}
	return ""
}

// AppendOpenAIChannelFastModelIDs augments the standard /models list using
// the current channel and the already available base models for this group.
func (s *GatewayService) AppendOpenAIChannelFastModelIDs(ctx context.Context, groupID *int64, modelIDs []string) []string {
	if groupID == nil || s.channelService == nil || len(modelIDs) == 0 {
		return modelIDs
	}
	lk, err := s.channelService.lookupGroupChannel(ctx, *groupID)
	if err != nil || lk == nil || len(lk.channel.ModelMapping[PlatformOpenAI]) == 0 {
		return modelIDs
	}

	var aliases []string
	for _, base := range modelIDs {
		for _, speed := range openAIChannelSpeeds {
			alias := base + speed.suffix
			target := openAIChannelCatalogSpeedTarget(lk, *groupID, alias)
			if target != "" && slices.Contains(modelIDs, target) && !slices.Contains(modelIDs, alias) && !slices.Contains(aliases, alias) {
				aliases = append(aliases, alias)
			}
		}
	}
	if len(aliases) == 0 {
		return modelIDs
	}
	return append(slices.Clone(modelIDs), aliases...)
}

type channelOpenAIServiceTierKey struct{}

// WithOpenAIServiceTier carries an admin-selected tier across protocol conversion.
func (r ChannelMappingResult) WithOpenAIServiceTier(ctx context.Context) context.Context {
	if r.OpenAIServiceTier == "" {
		return ctx
	}
	return context.WithValue(ctx, channelOpenAIServiceTierKey{}, r.OpenAIServiceTier)
}

// ApplyOpenAIServiceTier materializes the requested alias before the normal
// account and Fast/Flex policy checks. Usage sees the final forwarded tier.
func (r ChannelMappingResult) ApplyOpenAIServiceTier(body []byte) ([]byte, error) {
	return applyOpenAIChannelServiceTier(body, r.OpenAIServiceTier)
}

func applyOpenAIChannelServiceTier(body []byte, tier string) ([]byte, error) {
	if tier == "" || gjson.GetBytes(body, "service_tier").String() == tier {
		return body, nil
	}
	return sjson.SetBytes(body, "service_tier", tier)
}

func (h *OpenAIWSIngressHooks) applyChannelServiceTier(turn int, body []byte) ([]byte, error) {
	if h == nil || h.RequestServiceTier == nil {
		return body, nil
	}
	return applyOpenAIChannelServiceTier(body, h.RequestServiceTier(turn))
}

func (s *OpenAIGatewayService) addOpenAIChannelFastAliases(ctx context.Context, group *Group, body []byte) ([]byte, bool, error) {
	if s.channelService == nil {
		return body, false, nil
	}
	lk, err := s.channelService.lookupGroupChannel(ctx, group.ID)
	if err != nil || lk == nil || len(lk.channel.ModelMapping[PlatformOpenAI]) == 0 {
		return body, false, err
	}

	// Inherit the live descriptor of the base model, including its reasoning
	// levels, tools and context window. An unavailable base has no alias here.
	entries := gjson.GetBytes(body, "models").Array()
	seen := make(map[string]bool, len(entries))
	visible := make(map[string]bool, len(entries))
	for _, entry := range entries {
		slug := entry.Get("slug").String()
		seen[slug] = true
		visible[slug] = entry.Get("visibility").String() == "list"
	}
	models := make([]json.RawMessage, 0, len(entries))
	for _, entry := range entries {
		models = append(models, json.RawMessage(entry.Raw))
		base := entry.Get("slug").String()
		if base == "" || entry.Get("visibility").String() != "list" {
			continue
		}
		for _, speed := range openAIChannelSpeeds {
			alias := base + speed.suffix
			target := openAIChannelCatalogSpeedTarget(lk, group.ID, alias)
			if target == "" || !visible[target] || seen[alias] || !group.ModelAllowlist.Allows(alias) {
				continue
			}
			var descriptor map[string]json.RawMessage
			if err := json.Unmarshal([]byte(entry.Raw), &descriptor); err != nil {
				return body, false, fmt.Errorf("decode OpenAI Fast base descriptor: %w", err)
			}
			name := entry.Get("display_name").String()
			if name == "" {
				name = base
			}
			descriptor["slug"], _ = json.Marshal(alias)
			descriptor["display_name"], _ = json.Marshal(name + " " + speed.label)
			descriptor["visibility"] = json.RawMessage(`"list"`)
			descriptor["supported_in_api"] = json.RawMessage("true")
			descriptor["is_default"] = json.RawMessage("false")
			descriptor["service_tiers"] = json.RawMessage("[]")
			descriptor["additional_speed_tiers"] = json.RawMessage("[]")
			descriptor["default_service_tier"] = json.RawMessage("null")
			added, err := json.Marshal(descriptor)
			if err != nil {
				return body, false, fmt.Errorf("encode OpenAI Fast descriptor: %w", err)
			}
			models = append(models, added)
			seen[alias] = true
		}
	}
	if len(models) == len(entries) {
		return body, false, nil
	}
	updated, err := sjson.SetBytes(body, "models", models)
	return updated, err == nil, err
}
