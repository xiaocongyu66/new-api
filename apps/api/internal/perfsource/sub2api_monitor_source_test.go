package perfsource

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	channelpkg "github.com/QuantumNous/new-api/internal/catalog"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sub2apiMonitorFixture = `{"code":0,"data":{"trend":[
 {"bucket_start":"2026-12-10T09:00:00Z","metrics":{"request_count":3,"success_rate":1,"duration":{"avg_ms":4000,"sample_count":3},"ttft":{"avg_ms":800,"sample_count":3}}},
 {"bucket_start":"2026-12-10T09:30:00Z","metrics":{"request_count":1,"success_rate":0,"duration":{},"ttft":{}}},
 {"bucket_start":"2026-12-10T10:00:00Z","metrics":{"request_count":0,"success_rate":0,"duration":{},"ttft":{}},"health":{"overall":"unknown"}},
 {"bucket_start":"2026-12-10T11:00:00Z","metrics":{"request_count":0,"success_rate":0.5,"duration":{"avg_ms":5000},"ttft":{"avg_ms":1000}},"health":{"overall":"warning"}},
 {"bucket_start":"2026-12-10T12:00:00Z","metrics":{"request_count":0,"success_rate":0,"error_rate":1,"duration":{},"ttft":{}},"health":{"overall":"unknown"}}
]}}`

func TestSub2APIMonitorReadsOnlyThePinnedGroupAndMappedModel(t *testing.T) {
	withPerfDB(t)
	allowLoopback(t)
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/api/v1/channel-monitor-v2/snapshot", r.URL.Path)
		assert.Equal(t, "7", r.URL.Query().Get("group_id"))
		assert.Equal(t, "model", r.URL.Query().Get("model"))
		assert.Equal(t, "Bearer panel-token", r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(sub2apiMonitorFixture))
	}))
	defer srv.Close()
	channel := &channelpkg.Channel{Id: 1, Models: "model", BaseURL: &srv.URL}
	settings := channel.GetOtherSettings()
	settings.JKGroupID = "7"
	settings.Sub2APIAccessToken = "panel-token"
	channel.SetOtherSettings(settings)
	models, err := (sub2APIMonitorSource{}).Fetch(t.Context(), channel)
	require.NoError(t, err)
	assert.Equal(t, 1, requests)
	points := models["model"]
	require.Len(t, points, 3)
	assert.Equal(t, 75.0, points[0].Rate)
	assert.Equal(t, int64(4000), points[0].LatencyMs)
	assert.Equal(t, int64(800), points[0].TtftMs)
	assert.Equal(t, 50.0, points[1].Rate, "redacted counters must not hide observed rates")
	assert.Equal(t, int64(5000), points[1].LatencyMs)
	assert.Equal(t, 0.0, points[2].Rate, "an exposed all-failed error rate proves the redacted bucket had traffic")
}

func TestSub2APIMonitorPreservesOverlappingAliasAndUpstreamNames(t *testing.T) {
	withPerfDB(t)
	allowLoopback(t)
	require.NoError(t, dbx.DB.Create(&[]channelpkg.ChannelModelRoute{
		{PublicModelAlias: "B", ChannelId: 1, KeyIndex: 0, UpstreamModel: "A", Enabled: true},
		{PublicModelAlias: "C", ChannelId: 1, KeyIndex: 0, UpstreamModel: "B", Enabled: true},
	}).Error)
	var requested []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		model := r.URL.Query().Get("model")
		requested = append(requested, model)
		rate, ok := map[string]float64{"A": 0.25, "B": 0.5}[model]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprintf(w, `{"code":0,"data":{"trend":[{"bucket_start":"2026-12-10T09:00:00Z","metrics":{"request_count":1,"success_rate":%g,"duration":{},"ttft":{}}}]}}`, rate)
	}))
	defer srv.Close()
	channel := &channelpkg.Channel{Id: 1, Models: "B,C", BaseURL: &srv.URL}
	settings := channel.GetOtherSettings()
	settings.JKGroupID = "7"
	settings.Sub2APIAccessToken = "panel-token"
	channel.SetOtherSettings(settings)

	models, err := (sub2APIMonitorSource{}).Fetch(t.Context(), channel)
	require.NoError(t, err)
	assert.Equal(t, []string{"A", "B"}, requested)
	require.Len(t, models["B"], 1)
	assert.Equal(t, 25.0, models["B"][0].Rate)
	require.Len(t, models["C"], 1)
	assert.Equal(t, 50.0, models["C"][0].Rate, "upstream B must remain mapped to alias C when route A targets alias B")
}

func TestSub2APIMonitorRequiresAGroupAndRejectsInvalidEnvelopes(t *testing.T) {
	_, err := (sub2APIMonitorSource{}).Fetch(t.Context(), &channelpkg.Channel{})
	require.ErrorContains(t, err, "upstream group")
	for _, body := range []string{`<html>SPA</html>`, `{"code":401}`, `{}`} {
		_, err := parseSub2APIMonitor([]byte(body))
		require.Error(t, err)
	}
}

func TestSub2APIMonitorRejectsMultipleUpstreamModelsForOneAliasBeforeFetching(t *testing.T) {
	withPerfDB(t)
	allowLoopback(t)
	require.NoError(t, dbx.DB.Create(&[]channelpkg.ChannelModelRoute{
		{PublicModelAlias: "public", ChannelId: 1, KeyIndex: 0, UpstreamModel: "A", Enabled: true},
		{PublicModelAlias: "public", ChannelId: 1, KeyIndex: 1, UpstreamModel: "B", Enabled: true},
	}).Error)
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(sub2apiMonitorFixture))
	}))
	defer srv.Close()
	channel := &channelpkg.Channel{Id: 1, Models: "public", BaseURL: &srv.URL}
	settings := channel.GetOtherSettings()
	settings.JKGroupID = "7"
	settings.Sub2APIAccessToken = "panel-token"
	channel.SetOtherSettings(settings)

	models, err := (sub2APIMonitorSource{}).Fetch(t.Context(), channel)
	require.ErrorContains(t, err, `public alias "public" maps to multiple upstream models`)
	assert.Nil(t, models)
	assert.Zero(t, requests, "ambiguous aliases must be rejected before requesting upstream metadata")
}

func TestSub2APIMonitorRenewsUnknownExpiryTokenOnlyOnceAfterUnauthorized(t *testing.T) {
	for _, tc := range []struct {
		name          string
		initialStatus int
		renewedStatus int
		monitorCalls  int32
		refreshCalls  int32
		wantError     string
	}{
		{"expired token recovers", http.StatusUnauthorized, http.StatusOK, 2, 1, ""},
		{"repeated unauthorized stops", http.StatusUnauthorized, http.StatusUnauthorized, 2, 1, "401"},
		{"forbidden is not refreshed", http.StatusForbidden, http.StatusOK, 1, 0, "403"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allowLoopback(t)
			var monitorCalls, refreshCalls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/channel-monitor-v2/snapshot":
					monitorCalls.Add(1)
					status := tc.initialStatus
					if r.Header.Get("Authorization") == "Bearer at-new" {
						status = tc.renewedStatus
					}
					if status != http.StatusOK {
						w.WriteHeader(status)
						return
					}
					_, _ = w.Write([]byte(sub2apiMonitorFixture))
				case "/api/v1/auth/refresh":
					refreshCalls.Add(1)
					_, _ = w.Write([]byte(`{"code":0,"data":{"access_token":"at-new","refresh_token":"rt-new","expires_in":3600}}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			channel := &channelpkg.Channel{Id: 1, Models: "model", BaseURL: &srv.URL}
			settings := channel.GetOtherSettings()
			settings.JKGroupID = "7"
			settings.Sub2APIAccessToken = "at-old"
			settings.Sub2APIRefreshToken = "rt-old"
			settings.Sub2APITokenExpiresAt = 0
			channel.SetOtherSettings(settings)
			withSub2APIAuthDB(t, channel)
			require.NoError(t, dbx.DB.AutoMigrate(&channelpkg.ChannelModelRoute{}))

			models, err := (sub2APIMonitorSource{}).Fetch(t.Context(), channel)
			if tc.wantError == "" {
				require.NoError(t, err)
				assert.Len(t, models["model"], 3)
			} else {
				require.ErrorContains(t, err, tc.wantError)
			}
			assert.Equal(t, tc.monitorCalls, monitorCalls.Load())
			assert.Equal(t, tc.refreshCalls, refreshCalls.Load())
		})
	}
}
