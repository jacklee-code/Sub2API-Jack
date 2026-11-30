//go:build unit

package service

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIChannelFastAliasRoutingAndPricing(t *testing.T) {
	ctx := context.Background()
	groupID := int64(1)
	channel := Channel{
		ID: 11, Status: StatusActive, GroupIDs: []int64{groupID},
		BillingModelSource: BillingModelSourceUpstream,
		ModelMapping: map[string]map[string]string{PlatformOpenAI: {
			"gpt-6.2-sol-fast":   "gpt-6.2-sol",
			"gpt-6.2-astra-fast": "gpt-6.2-astra",
			"gpt-6-luna-fast":    "gpt-6-luna",
			"gpt-6.1-sol-fa*":    "gpt-6.1-sol",
		}},
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformOpenAI, Models: []string{"gpt-6.2-sol-fast"}, FastMultiplier: pricingMultiplier(3)},
			{Platform: PlatformOpenAI, Models: []string{"gpt-6.2-astra-fast"}, FastMultiplier: pricingMultiplier(3.5)},
			{Platform: PlatformOpenAI, Models: []string{"gpt-6.1-sol-fast"}, FastMultiplier: pricingMultiplier(9)},
		},
	}
	channels := newTestChannelService(makeStandardRepo(channel, map[int64]string{groupID: PlatformOpenAI}))
	billing := &BillingService{fallbackPrices: make(map[string]*ModelPricing)}
	billing.initFallbackPricing()
	resolver := NewModelPricingResolver(channels, billing)
	tokens := UsageTokens{InputTokens: 1000, OutputTokens: 1000, CacheReadTokens: 100}

	for _, example := range []struct {
		base string
		rate float64
	}{
		{base: "gpt-6.2-sol", rate: 3},
		{base: "gpt-6.2-astra", rate: 3.5},
	} {
		alias := example.base + "-fast"
		mapping := channels.ResolveChannelMapping(ctx, groupID, alias)
		require.Equal(t, example.base, mapping.MappedModel)
		require.Equal(t, OpenAIFastTierPriority, mapping.OpenAIServiceTier)
		require.Equal(t, BillingModelSourceRequested, mapping.ToUsageFields(alias, example.base).BillingModelSource)
		request, err := mapping.ApplyOpenAIServiceTier([]byte(`{"service_tier":"default"}`))
		require.NoError(t, err)
		require.Equal(t, OpenAIFastTierPriority, gjson.GetBytes(request, "service_tier").String())

		standard := resolver.Resolve(ctx, PricingInput{Model: example.base, GroupID: &groupID})
		fast := resolver.Resolve(ctx, PricingInput{Model: alias, GroupID: &groupID})
		require.Equal(t, PricingSourceChannel, fast.Source)
		normalCost := billing.computeTokenBreakdown(standard.BasePricing, tokens, 1, "", false)
		nativeFastCost := billing.computeTokenBreakdown(standard.BasePricing, tokens, 1, OpenAIFastTierPriority, false)
		aliasFastCost := billing.computeTokenBreakdown(fast.BasePricing, tokens, 1, OpenAIFastTierPriority, false)
		aliasStandardCost := billing.computeTokenBreakdown(fast.BasePricing, tokens, 1, "", false)
		require.Positive(t, normalCost.TotalCost)
		require.InDelta(t, normalCost.TotalCost*2, nativeFastCost.TotalCost, 1e-12)
		require.InDelta(t, normalCost.TotalCost*example.rate, aliasFastCost.TotalCost, 1e-12)
		require.InDelta(t, normalCost.TotalCost, aliasStandardCost.TotalCost, 1e-12)
	}
	for _, model := range []string{"gpt-6.2-sol", "gpt-6.2-sol-ultrafast", "gpt-6-luna-fast", "gpt-6.1-sol-fast"} {
		require.Empty(t, channels.ResolveChannelMapping(ctx, groupID, model).OpenAIServiceTier, model)
	}
	require.Empty(t, channels.ResolveChannelMapping(ctx, groupID+1, "gpt-6.2-sol-fast").OpenAIServiceTier)

	standardList := &GatewayService{channelService: channels}
	visibleModels := []string{"gpt-6.2-sol", "gpt-6.1-sol", "gpt-6-luna"}
	require.Equal(t, []string{"gpt-6.2-sol", "gpt-6.1-sol", "gpt-6-luna", "gpt-6.2-sol-fast"},
		standardList.AppendOpenAIChannelFastModelIDs(ctx, &groupID, visibleModels))
	otherGroupID := groupID + 1
	require.Equal(t, visibleModels, standardList.AppendOpenAIChannelFastModelIDs(ctx, &otherGroupID, visibleModels))
	alreadyListed := []string{"gpt-6.2-sol", "gpt-6.2-sol-fast"}
	require.Equal(t, alreadyListed, standardList.AppendOpenAIChannelFastModelIDs(ctx, &groupID, alreadyListed))
	require.Nil(t, standardList.AppendOpenAIChannelFastModelIDs(ctx, &groupID, nil))

	group := &Group{ID: groupID, Platform: PlatformOpenAI, ModelAllowlist: GroupModelAllowlist{
		Enabled: true, Models: []string{"gpt-6.2-sol", "gpt-6.2-sol-fast", "gpt-6.2-astra"},
	}}
	gateway := &OpenAIGatewayService{channelService: channels}
	manifest, err := BuildCodexModelsManifest([]string{"gpt-6.2-sol", "gpt-6.2-astra"})
	require.NoError(t, err)
	manifest, changed, err := gateway.addOpenAIChannelFastAliases(ctx, group, manifest)
	require.NoError(t, err)
	require.True(t, changed)
	base := gjson.GetBytes(manifest, `models.#(slug=="gpt-6.2-sol")`)
	alias := gjson.GetBytes(manifest, `models.#(slug=="gpt-6.2-sol-fast")`)
	require.Equal(t, base.Get("display_name").String()+" Fast", alias.Get("display_name").String())
	require.Equal(t, base.Get("supported_reasoning_levels").Raw, alias.Get("supported_reasoning_levels").Raw)
	require.Equal(t, base.Get("context_window").Int(), alias.Get("context_window").Int())
	require.False(t, gjson.GetBytes(manifest, `models.#(slug=="gpt-6.2-astra-fast")`).Exists())
}

func TestOpenAIChannelConfiguredSpeedForNewUpstreamModel(t *testing.T) {
	for _, speed := range openAIChannelSpeeds {
		t.Run(speed.label, func(t *testing.T) { testNewUpstreamSpeed(t, speed) })
	}
}

func testNewUpstreamSpeed(t *testing.T, speed openAIChannelSpeed) {
	const base = "gpt-6.5-astra"
	alias := base + speed.suffix
	ctx := context.Background()
	id := int64(1)
	routes := map[string]string{}
	channel := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{id}, BillingModelSource: BillingModelSourceSpeedMapping,
		ModelMapping: map[string]map[string]string{PlatformOpenAI: routes},
	}
	repo := makeStandardRepo(channel, map[int64]string{id: PlatformOpenAI})
	repo.listAllFn = func(context.Context) ([]Channel, error) { return []Channel{channel}, nil }
	cs := newTestChannelService(repo)
	list := &GatewayService{channelService: cs}
	gateway := &OpenAIGatewayService{channelService: cs}
	group := &Group{ID: id, Platform: PlatformOpenAI}
	models := []string{base}
	manifest, err := BuildCodexModelsManifest(models)
	require.NoError(t, err)
	check := func(enabled bool) {
		t.Helper()
		m := cs.ResolveChannelMapping(ctx, id, alias)
		require.Equal(t, enabled, m.OpenAIServiceTier == speed.tier)
		ids := list.AppendOpenAIChannelFastModelIDs(ctx, &id, models)
		want := []string{base}
		if enabled {
			want = append(want, alias)
		}
		require.Equal(t, want, ids)
		body, _, err := gateway.addOpenAIChannelFastAliases(ctx, group, manifest)
		require.NoError(t, err)
		require.Equal(t, enabled, gjson.GetBytes(body, `models.#(slug=="`+alias+`")`).Exists())
	}
	check(false)
	routes[alias] = base
	cs.InvalidateCache()
	check(false)
	card := ChannelModelPricing{Platform: PlatformOpenAI, Models: []string{alias}}
	if speed.tier == OpenAIFastTierUltrafast {
		card.UltrafastMultiplier = pricingMultiplier(3)
	} else {
		card.FastMultiplier = pricingMultiplier(3)
	}
	channel.ModelPricing = append(channel.ModelPricing, card)
	routes["gpt-6.1-terra"] = alias
	cs.InvalidateCache()
	check(true)
	require.Equal(t, []string{"gpt-6.1-terra"}, list.AppendOpenAIChannelFastModelIDs(ctx, &id, []string{"gpt-6.1-terra"}))
	m := cs.ResolveChannelMapping(ctx, id, "gpt-6.1-terra")
	require.Equal(t, base, m.MappedModel)
	require.Equal(t, alias, m.FastTargetAlias)
	body, err := m.ApplyOpenAIServiceTier([]byte(`{"reasoning":{"effort":"high"}}`))
	require.NoError(t, err)
	require.Equal(t, speed.tier, gjson.GetBytes(body, "service_tier").String())
	billing := &BillingService{pricingService: &PricingService{pricingData: map[string]*LiteLLMModelPricing{base: {InputCostPerToken: 2e-6, OutputCostPerToken: 10e-6}}}}
	prices := NewModelPricingResolver(cs, billing).Resolve(ctx, PricingInput{Model: alias, GroupID: &id})
	require.NotNil(t, prices.BasePricing)
	cost := billing.computeTokenBreakdown(prices.BasePricing, UsageTokens{InputTokens: 1000, OutputTokens: 500}, 1, m.OpenAIServiceTier, false)
	require.InDelta(t, 3*(1000*2e-6+500*10e-6), cost.ActualCost, 1e-12)
	delete(routes, alias)
	cs.InvalidateCache()
	check(false)
}

func TestOpenAIChannelUltraFastDiscoveryRequiresTierPricing(t *testing.T) {
	ctx := context.Background()
	groupID := int64(1)
	bases := []string{"gpt-6.2-astra", "gpt-6.1-sol", "gpt-6.1-terra", "gpt-6-sol", "gpt-6-astra"}
	routes := map[string]string{"gpt-6.2-astra-fast": "gpt-6.2-astra"}
	channel := Channel{ID: 11, Status: StatusActive, GroupIDs: []int64{groupID},
		ModelMapping: map[string]map[string]string{PlatformOpenAI: routes},
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformOpenAI, Models: []string{"gpt-6.2-astra-fast"}, FastMultiplier: pricingMultiplier(3)},
			{Platform: PlatformOpenAI, Models: []string{"gpt-6.2-astra-ultrafast", "gpt-6.1-terra-ultrafast", "gpt-6-astra-ultrafast"}, UltrafastMultiplier: pricingMultiplier(5)},
			{Platform: PlatformOpenAI, Models: []string{"gpt-6.1-sol-ultrafast"}, FastMultiplier: pricingMultiplier(3)},
		},
	}
	channels := newTestChannelService(makeStandardRepo(channel, map[int64]string{groupID: PlatformOpenAI}))
	standard := &GatewayService{channelService: channels}
	gateway := &OpenAIGatewayService{channelService: channels}
	group := &Group{ID: groupID, Platform: PlatformOpenAI}
	body, err := BuildCodexModelsManifest(bases)
	require.NoError(t, err)
	checkCatalogs := func(want ...string) {
		t.Helper()
		ids := standard.AppendOpenAIChannelFastModelIDs(ctx, &groupID, bases)
		require.ElementsMatch(t, append(append([]string{}, bases...), want...), ids)
		catalog, _, err := gateway.addOpenAIChannelFastAliases(ctx, group, body)
		require.NoError(t, err)
		var slugs []string
		for _, entry := range gjson.GetBytes(catalog, "models").Array() {
			slugs = append(slugs, entry.Get("slug").String())
		}
		require.ElementsMatch(t, ids, slugs)
	}
	checkCatalogs("gpt-6.2-astra-fast")
	for _, base := range bases[:4] {
		routes[base+"-ultrafast"] = base
	}
	channels.InvalidateCache()
	checkCatalogs("gpt-6.2-astra-fast", "gpt-6.2-astra-ultrafast", "gpt-6.1-terra-ultrafast")
	for _, base := range []string{bases[1], bases[3], bases[4]} {
		require.Empty(t, channels.ResolveChannelMapping(ctx, groupID, base+"-ultrafast").OpenAIServiceTier)
	}
}

func TestChannelUltraFastSolUsesChannelOptInForEitherPlan(t *testing.T) {
	const base = "gpt-6.2-sol"
	const alias = base + "-ultrafast"
	ctx := context.Background()
	pro := Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{"plan_type": "pro"}}
	lite := Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{"plan_type": "prolite"}}
	repo := codexModelsVisibilityAccountRepo{byGroup: map[int64][]Account{1: {pro}, 2: {lite}}}
	channels := newTestChannelService(makeStandardRepo(Channel{
		ID: 3, GroupIDs: []int64{1, 2}, Status: StatusActive,
		ModelMapping: map[string]map[string]string{PlatformOpenAI: {alias: base, "gpt-6.1-terra": alias}},
		ModelPricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{alias}, UltrafastMultiplier: pricingMultiplier(4)}},
	}, map[int64]string{1: PlatformOpenAI, 2: PlatformOpenAI}))
	gateway := &OpenAIGatewayService{accountRepo: repo, channelService: channels}
	list := &GatewayService{accountRepo: repo, channelService: channels}
	manifest, err := BuildCodexModelsManifest([]string{base})
	require.NoError(t, err)
	for _, id := range []int64{1, 2} {

		items := list.AppendOpenAIChannelFastModelIDs(ctx, &id, []string{base})
		require.Contains(t, items, alias)
		body, _, err := gateway.addOpenAIChannelFastAliases(ctx, &Group{ID: id, Platform: PlatformOpenAI}, manifest)
		require.NoError(t, err)
		require.True(t, gjson.GetBytes(body, `models.#(slug=="gpt-6.2-sol-ultrafast")`).Exists())
		for _, model := range []string{alias, "gpt-6.1-terra"} {
			m, restricted := gateway.ResolveChannelMappingAndRestrict(ctx, &id, model)
			require.False(t, restricted)
			require.Equal(t, OpenAIFastTierUltrafast, m.OpenAIServiceTier)
		}
	}
}

func TestOpenAIChannelFastAliasWebSocketTurnTier(t *testing.T) {
	hooks := &OpenAIWSIngressHooks{RequestServiceTier: func(turn int) string {
		if turn == 2 {
			return OpenAIFastTierPriority
		}
		return ""
	}}
	request := []byte(`{"type":"response.create","model":"gpt-6.2-sol"}`)
	for turn, expected := range []string{"", OpenAIFastTierPriority, ""} {
		body, err := hooks.applyChannelServiceTier(turn+1, request)
		require.NoError(t, err)
		require.Equal(t, expected, gjson.GetBytes(body, "service_tier").String())
	}
}

func TestOpenAIChannelFastTargetSettlementAndRemoval(t *testing.T) {
	t.Run("Fast", func(t *testing.T) { testChannelSpeedSettlement(t, "-fast", OpenAIFastTierPriority, 3) })
	t.Run("Ultra Fast", func(t *testing.T) { testChannelSpeedSettlement(t, "-ultrafast", OpenAIFastTierUltrafast, 4.5) })
}

func testChannelSpeedSettlement(t *testing.T, suffix, tierValue string, rate float64) {
	const base = "gpt-6.2-astra"
	alias := base + suffix
	const terra = "gpt-6.1-terra"
	const sol = "gpt-6.2-sol"
	solAlias := sol + suffix
	ctx := context.Background()
	groupID := int64(1)
	routes := map[string]string{alias: base, solAlias: sol}
	channel := Channel{
		ID: 11, Status: StatusActive, GroupIDs: []int64{groupID}, BillingModelSource: BillingModelSourceSpeedMapping,
		ModelMapping: map[string]map[string]string{PlatformOpenAI: routes},
		ModelPricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{alias}, FastMultiplier: pricingMultiplier(3), UltrafastMultiplier: pricingMultiplier(4.5)},
			{Platform: PlatformOpenAI, Models: []string{solAlias}, FastMultiplier: pricingMultiplier(2.5), UltrafastMultiplier: pricingMultiplier(3.5)}},
	}
	repo := makeStandardRepo(channel, map[int64]string{groupID: PlatformOpenAI})
	repo.listAllFn = func(context.Context) ([]Channel, error) { return []Channel{channel}, nil }
	channels := newTestChannelService(repo)
	logs := &openAIRecordUsageLogRepoStub{inserted: true}
	userRepo := &openAIRecordUsageUserRepoStub{}
	svc := newOpenAIRecordUsageServiceForTest(logs, userRepo, &openAIRecordUsageSubRepoStub{}, nil)
	svc.channelService = channels
	svc.resolver = NewModelPricingResolver(channels, svc.billingService)
	deps := inflightEstimateDeps{billing: svc.billingService, resolver: svc.resolver, resolveMapping: channels.ResolveChannelMapping}
	key := &APIKey{ID: 8, User: &User{ID: 2}, GroupID: &groupID, Group: &Group{ID: groupID, RateMultiplier: 1, Platform: PlatformOpenAI}}
	type charges struct{ settled, reserved float64 }
	usage := OpenAIUsage{InputTokens: 1000, OutputTokens: 500}
	charge := func(model, upstream, tier string) charges {
		t.Helper()
		m := channels.ResolveChannelMapping(ctx, groupID, model)
		require.Equal(t, upstream, m.MappedModel)
		require.Equal(t, tier, m.OpenAIServiceTier)
		body, err := m.ApplyOpenAIServiceTier([]byte(`{"reasoning":{"effort":"high"}}`))
		require.NoError(t, err)
		require.Equal(t, "high", gjson.GetBytes(body, "reasoning.effort").String())
		result := &OpenAIForwardResult{Model: upstream, UpstreamModel: upstream, Usage: usage}
		if sent := gjson.GetBytes(body, "service_tier").String(); sent != "" {
			result.ServiceTier = &sent
		}
		err = svc.RecordUsage(ctx, &OpenAIRecordUsageInput{APIKey: key, User: key.User, Account: &Account{ID: 3, Platform: PlatformOpenAI},
			Result: result, ChannelUsageFields: m.ToUsageFields(model, upstream)})
		require.NoError(t, err)
		require.Equal(t, model, logs.lastLog.RequestedModel)
		require.Positive(t, logs.lastLog.ActualCost)
		require.InDelta(t, logs.lastLog.ActualCost, userRepo.lastAmount, 1e-12)
		estimate, ok := deps.estimate(ctx, key, InflightEstimateRequest{Model: model, BodyBytes: usage.InputTokens * inflightInputBytesPerTokenEstimate, MaxTokens: usage.OutputTokens})
		require.True(t, ok)
		return charges{logs.lastLog.ActualCost, estimate}
	}
	astraNormal := charge(base, base, "")
	terraNormal := charge(terra, terra, "")
	direct := charge(alias, base, tierValue)
	require.InDelta(t, rate*astraNormal.settled, direct.settled, 1e-12)
	require.InDelta(t, rate*astraNormal.reserved, direct.reserved, 1e-12)
	require.NotEqual(t, astraNormal.settled, terraNormal.settled)
	for _, model := range []string{base, terra} {
		routes[model] = alias
	}
	channels.InvalidateCache()
	require.Equal(t, direct, charge(base, base, tierValue))
	require.Equal(t, direct, charge(terra, base, tierValue))
	require.Empty(t, channels.ResolveChannelMapping(ctx, groupID+1, terra).OpenAIServiceTier)
	delete(routes, terra)
	delete(routes, base)
	channels.InvalidateCache()
	require.Equal(t, terraNormal, charge(terra, terra, ""))
	require.Equal(t, astraNormal, charge(base, base, ""))
	require.Equal(t, direct, charge(alias, base, tierValue))
	solDirect := charge(solAlias, sol, tierValue)
	require.Greater(t, direct.settled, solDirect.settled)
	routes[alias] = solAlias
	channels.InvalidateCache()
	require.Equal(t, direct, charge(alias, sol, tierValue))
	list := &GatewayService{channelService: channels}
	require.Contains(t, list.AppendOpenAIChannelFastModelIDs(ctx, &groupID, []string{base, sol}), alias)
	require.NotContains(t, list.AppendOpenAIChannelFastModelIDs(ctx, &groupID, []string{base}), alias)
	manifest, err := BuildCodexModelsManifest([]string{base, sol})
	require.NoError(t, err)
	body, _, err := svc.addOpenAIChannelFastAliases(ctx, key.Group, manifest)
	require.NoError(t, err)
	require.True(t, gjson.GetBytes(body, "models.#(slug==\""+alias+"\")").Exists())

	routes[alias] = base
	channels.InvalidateCache()
	require.Equal(t, direct, charge(alias, base, tierValue))
	routes[solAlias] = alias
	channels.InvalidateCache()
	require.Equal(t, direct, charge(solAlias, base, tierValue))
	routes[solAlias] = sol
	channels.InvalidateCache()
	require.Equal(t, solDirect, charge(solAlias, sol, tierValue))

	// Custom cards can cross: the more expensive request depends on its
	// input/output mix. Each direction must use one whole bill.
	channel.ModelPricing[0].InputPrice = pricingMultiplier(10e-6)
	channel.ModelPricing[0].OutputPrice = pricingMultiplier(1e-6)
	channel.ModelPricing[1].InputPrice = pricingMultiplier(1e-6)
	channel.ModelPricing[1].OutputPrice = pricingMultiplier(30e-6)
	for _, tokens := range []OpenAIUsage{{InputTokens: 1000, OutputTokens: 1}, {InputTokens: 1, OutputTokens: 1000}} {
		usage = tokens
		routes[alias], routes[solAlias] = base, sol
		channels.InvalidateCache()
		astraCost, solCost := charge(alias, base, tierValue), charge(solAlias, sol, tierValue)
		require.Equal(t, tokens.InputTokens > tokens.OutputTokens, astraCost.settled > solCost.settled)
		want := charges{math.Max(astraCost.settled, solCost.settled), math.Max(astraCost.reserved, solCost.reserved)}
		routes[alias] = solAlias
		channels.InvalidateCache()
		require.Equal(t, want, charge(alias, sol, tierValue))
		routes[alias], routes[solAlias] = base, alias
		channels.InvalidateCache()
		require.Equal(t, want, charge(solAlias, base, tierValue))
	}

	// The original requested-model mode uses the source card even if the
	// destination is more expensive. An ordinary source still pays its own
	// effective service-tier rate when forwarding through a speed alias.
	channel.BillingModelSource = BillingModelSourceRequested
	routes[alias], routes[solAlias] = base, sol
	channel.ModelPricing = append(channel.ModelPricing, ChannelModelPricing{
		Platform: PlatformOpenAI, Models: []string{base}, FastMultiplier: pricingMultiplier(5), UltrafastMultiplier: pricingMultiplier(5)})
	channels.InvalidateCache()
	requestedBase := charge(base, base, "")
	requestedSol := charge(solAlias, sol, tierValue)
	routes[solAlias] = alias
	routes[base] = alias
	channels.InvalidateCache()
	require.Equal(t, requestedSol, charge(solAlias, base, tierValue))
	routes[solAlias], routes[base] = sol, solAlias
	channels.InvalidateCache()
	requestedPlain := charge(base, sol, tierValue)
	require.InDelta(t, 5*requestedBase.settled, requestedPlain.settled, 1e-12)
	require.InDelta(t, 5*requestedBase.reserved, requestedPlain.reserved, 1e-12)
	routes[base] = sol
	for _, policy := range []string{BillingModelSourceRequested, BillingModelSourceSpeedMapping} {
		channel.BillingModelSource = policy
		channels.InvalidateCache()
		require.Equal(t, requestedBase, charge(base, sol, ""))
	}

}
