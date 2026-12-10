package perfsource

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	channelpkg "github.com/QuantumNous/new-api/internal/catalog"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewAPIGroupedSeriesPreservesLatencyAndZeroSuccess(t *testing.T) {
	points, err := parseModelSeries([]byte(`{"success":true,"data":{"groups":[{"group":"stable","series":[
	 {"ts":1796893200,"success_rate":0,"avg_latency_ms":4000,"avg_ttft_ms":800},
	 {"ts":1796896800,"avg_latency_ms":1},
	 {"ts":1796900400,"success_rate":101}
	] }]}}`))
	require.NoError(t, err)
	require.Len(t, points, 1)
	assert.Zero(t, points[0].Rate)
	assert.Equal(t, int64(4000), points[0].LatencyMs)
	assert.Equal(t, int64(800), points[0].TtftMs)
	_, err = parseModelSeries([]byte(`{"success":true,"data":{"groups":[{"group":"a"},{"group":"b"}]}}`))
	require.ErrorContains(t, err, "multiple groups")
}

func TestNewAPIWindowSummaryDoesNotInventAnObservationHour(t *testing.T) {
	withPerfDB(t)
	allowLoopback(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		if r.URL.Path == "/api/perf-metrics/summary" {
			_, _ = w.Write([]byte(`{"success":true,"data":{"models":[{"model_name":"model","success_rate":100}]}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	_, err := (newAPISource{}).Fetch(t.Context(), &channelpkg.Channel{Id: 1, Models: "model", BaseURL: &srv.URL})
	require.ErrorContains(t, err, "no model matching")
}

func TestNewAPIGroupedSeriesDoesNotUseAnotherGroupsAggregate(t *testing.T) {
	body := []byte(`{"success":true,"data":{"series":[{"ts":1796893200,"success_rate":99}],"groups":[
	 {"group":"budget","series":[{"ts":1796893200,"success_rate":100,"avg_latency_ms":500}]},
	 {"group":"stable","series":[{"ts":1796893200,"success_rate":25,"avg_latency_ms":7000,"avg_ttft_ms":1200}]}
	]}}`)
	_, err := parseModelSeries(body)
	require.ErrorIs(t, err, errNewAPIGroupAmbiguous)
	points, err := parseModelSeriesForGroup(body, "stable")
	require.NoError(t, err)
	require.Len(t, points, 1)
	assert.Equal(t, 25.0, points[0].Rate)
	assert.Equal(t, int64(7000), points[0].LatencyMs)
	_, err = parseModelSeriesForGroup(body, "missing")
	require.Error(t, err)
}

func TestNewAPIRejectsMultipleUpstreamModelsForOneAliasBeforeFetchingSeries(t *testing.T) {
	for _, second := range []string{"B", "public"} {
		t.Run(second, func(t *testing.T) {
			withPerfDB(t)
			allowLoopback(t)
			routes := []channelpkg.ChannelModelRoute{{PublicModelAlias: "public", ChannelId: 1, KeyIndex: 0, UpstreamModel: "A", Enabled: true}}
			if second == "B" {
				routes = append(routes, channelpkg.ChannelModelRoute{PublicModelAlias: "public", ChannelId: 1, KeyIndex: 1, UpstreamModel: "B", Enabled: true})
			}
			require.NoError(t, dbx.DB.Create(&routes).Error)
			requests := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				assert.Equal(t, "/api/perf-metrics/summary", r.URL.Path)
				_, _ = fmt.Fprintf(w, `{"success":true,"data":{"models":[{"model_name":"A"},{"model_name":%q}]}}`, second)
			}))
			defer srv.Close()
			models, err := (newAPISource{}).Fetch(t.Context(), &channelpkg.Channel{Id: 1, Models: "public", BaseURL: &srv.URL})
			require.ErrorContains(t, err, `public alias "public" maps to multiple upstream models`)
			assert.Nil(t, models)
			assert.Equal(t, 1, requests, "only the model summary may be fetched before rejecting the alias collision")
		})
	}
}
