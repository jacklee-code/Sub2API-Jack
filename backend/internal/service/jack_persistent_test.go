//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestJackPersistentTurn(t *testing.T) {
	for _, tc := range []struct {
		body   string
		active bool
	}{
		{`{"model":"gpt-future","reasoning":{"effort":"disabled"}}`, true},
		{`{"reasoning":{"experimental":{"persistent":{"deadline":"24h"}}}}`, true},
		{`{"input":[{"type":"configuration_update","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}}}]}`, true},
		{`{"reasoning":{"effort":"low"},"input":[{"type":"configuration_update","reasoning":{"effort":"disabled"}}]}`, true},
		{`{"reasoning":{"effort":"disabled"},"input":[{"type":"configuration_update","reasoning":{"effort":"high"}}]}`, false},
		{`{"input":[{"type":"configuration_update","reasoning":{"effort":"disabled"}},{"type":"configuration_update","reasoning":{"effort":"max"}}]}`, false},
		{`{"input":"persistent disabled","reasoning":{"effort":"max"}}`, false},
		{`{"input":[{"role":"user","reasoning":{"effort":"disabled"}}]}`, false},
	} {
		require.Equal(t, tc.active, JackPersistentTurn([]byte(tc.body)), tc.body)
	}
}

func TestJackPersistentRoutingIsolation(t *testing.T) {
	const original, target = "gpt-6.3-astra", "gpt-6.2-sol"
	gid := int64(10)
	ch := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{gid}, ModelMapping: map[string]map[string]string{PlatformOpenAI: {original: target}}}
	svc := newTestChannelService(makeStandardRepo(ch, map[int64]string{gid: PlatformOpenAI}))
	resolver := NewCompositeRouteResolver(&compositeRouteRepoStub{routes: []CompositeModelRoute{{ID: 1, GroupID: gid, Enabled: true, PublicModel: original, MatchType: CompositeRouteMatchExact, Endpoint: CompositeRouteEndpointAny, TargetPlatform: PlatformOpenAI, UpstreamModel: target}}})
	acct := &Account{Platform: PlatformOpenAI, Credentials: map[string]any{"model_mapping": map[string]any{original: target}}}
	ctx := context.Background()
	for _, active := range []bool{false, true, false} {
		ctx = WithJackPersistentTurn(ctx, active)
		want := target
		if active {
			want = original
		}
		m, _ := svc.ResolveChannelMappingAndRestrict(ctx, &gid, original)
		require.Equal(t, want, m.MappedModel)
		require.Equal(t, int64(1), m.ChannelID)
		require.Equal(t, want, svc.ResolveChannelMapping(ctx, gid, original).MappedModel)
		d, err := resolver.Resolve(ctx, gid, original, CompositeRouteEndpointResponses)
		require.NoError(t, err)
		require.Equal(t, want, d.UpstreamModel)
		require.Equal(t, want, jackPersistentAccount(ctx, acct).GetMappedModel(original))
		require.Equal(t, target, acct.GetMappedModel(original))
	}
}
