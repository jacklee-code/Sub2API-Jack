package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestJackPersistentWebSocketTurns(t *testing.T) {
	const src = "gpt-6.3-astra"
	const dst = "gpt-6.2-sol"
	for _, mode := range []string{service.OpenAIWSIngressModePassthrough, service.OpenAIWSIngressModeDedicated} {
		for _, firstPersistent := range []bool{true, false} {
			name := mode + "/enter"
			first, second := "max", "disabled"
			models := []string{dst, src}
			efforts := []string{"high", "disabled"}
			if firstPersistent {
				name = mode + "/exit"
				first, second = second, first
				models[0], models[1] = models[1], models[0]
				efforts[0], efforts[1] = efforts[1], efforts[0]
			}
			t.Run(name, func(t *testing.T) {
				group := wsAllowlistGroup(false)
				group.MaxReasoningEffort = "high"
				group.Platform = service.PlatformOpenAI
				got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
					firstPayload:  `{"type":"response.create","model":"gpt-6.3-astra","reasoning":{"effort":"` + first + `"}}`,
					secondPayload: `{"type":"response.create","reasoning":{"effort":"` + second + `"}}`,
					group:         group, ingressMode: mode,
					channelMapping: map[string]string{src: dst}, accountModelMapping: map[string]any{src: dst, dst: dst},
				})
				require.Len(t, got.upstreamPayloads, 2)
				for i, payload := range got.upstreamPayloads {
					require.Equal(t, models[i], gjson.GetBytes(payload, "model").String())
					require.Equal(t, efforts[i], gjson.GetBytes(payload, "reasoning.effort").String())
				}
			})
		}
	}
}

func TestJackPersistentCompositeReturnsToNormalRoute(t *testing.T) {
	const src = "gpt-6.3-astra"
	const dst = "gpt-6.2-sol"
	group := compositeWSGroup(src)
	resolver := service.NewCompositeRouteResolver(&compositeWSRouteRepo{routes: []service.CompositeModelRoute{{PublicModel: src, MatchType: service.CompositeRouteMatchExact, TargetPlatform: service.PlatformOpenAI, Endpoint: service.CompositeRouteEndpointResponses, UpstreamModel: dst, Enabled: true}}})
	got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
		firstPayload:  `{"type":"response.create","model":"gpt-6.3-astra","reasoning":{"effort":"disabled"}}`,
		secondPayload: `{"type":"response.create","reasoning":{"effort":"high"}}`,
		group:         group, compositeResolver: resolver,
	})
	require.Len(t, got.upstreamPayloads, 2)
	require.Equal(t, src, gjson.GetBytes(got.upstreamPayloads[0], "model").String())
	require.Equal(t, dst, gjson.GetBytes(got.upstreamPayloads[1], "model").String())
}
