package perfsource

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	channelpkg "github.com/QuantumNous/new-api/internal/catalog"
	"github.com/QuantumNous/new-api/internal/common"
)

type sub2APIMonitorSource struct{}

func (sub2APIMonitorSource) Name() string { return "sub2api-monitor" }

// The V2 monitor reads upstream traffic aggregates. A group must be pinned:
// the panel account can see several routes with the same model names.
func (sub2APIMonitorSource) Fetch(ctx context.Context, channel *channelpkg.Channel) (map[string][]Point, error) {
	groupID := strings.TrimSpace(channel.GetOtherSettings().JKGroupID)
	if id, err := strconv.ParseInt(groupID, 10, 64); err != nil || id <= 0 {
		return nil, fmt.Errorf("sub2api monitor requires the channel's upstream group in jk_group_id")
	}
	aliases, err := aliasMap(channel.Id)
	if err != nil {
		return nil, err
	}
	declared := declaredModels(channel)
	upstreamModels := make(map[string][]string, len(declared)+len(aliases))
	mappedAliases := make(map[string]string, len(aliases))
	for upstream, alias := range aliases {
		if _, ok := declared[alias]; ok {
			// Redacted counters cannot weight multiple upstream models into one alias.
			if existing, mapped := mappedAliases[alias]; mapped && existing != upstream {
				return nil, fmt.Errorf("sub2api monitor public alias %q maps to multiple upstream models", alias)
			}
			upstreamModels[upstream] = []string{alias}
			mappedAliases[alias] = upstream
		}
	}
	for name := range declared {
		if _, mapped := mappedAliases[name]; !mapped {
			upstreamModels[name] = append(upstreamModels[name], name)
		}
	}
	token, err := resolveSub2APIToken(ctx, channel)
	if err != nil {
		return nil, err
	}
	models := make([]string, 0, len(upstreamModels))
	for model := range upstreamModels {
		models = append(models, model)
	}
	sort.Strings(models)
	out := make(map[string][]Point)
	refreshed := false
	for _, model := range models {
		query := url.Values{"range": {"24h"}, "group_id": {groupID}, "model": {model}}
		target := channelOrigin(channel) + "/api/v1/channel-monitor-v2/snapshot?" + query.Encode()
		body, err := getWithBearer(ctx, target, token)
		if err != nil && !refreshed && strings.Contains(err.Error(), "upstream status 401") {
			// A 403 can reflect monitor permission or IP policy; only renew after 401.
			refreshed = true
			invalidateSub2APIToken(channel)
			token, err = forceRefreshSub2APIToken(ctx, channel)
			if err != nil {
				return nil, fmt.Errorf("sub2api monitor auth refresh after unauthorized response failed: %w", err)
			}
			body, err = getWithBearer(ctx, target, token)
		}
		if err != nil {
			return nil, err
		}
		points, err := parseSub2APIMonitor(body)
		if err != nil {
			return nil, err
		}
		if len(points) > 0 {
			for _, alias := range upstreamModels[model] {
				out[alias] = points
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("sub2api monitor has no observed model data")
	}
	return out, nil
}

func parseSub2APIMonitor(body []byte) ([]Point, error) {
	type latency struct {
		Avg     *float64 `json:"avg_ms"`
		Samples int64    `json:"sample_count"`
	}
	var doc struct {
		Code *int `json:"code"`
		Data struct {
			Trend []struct {
				Start   time.Time `json:"bucket_start"`
				Metrics struct {
					Rate      *float64 `json:"success_rate"`
					ErrorRate *float64 `json:"error_rate"`
					Requests  int64    `json:"request_count"`
					Duration  latency  `json:"duration"`
					TTFT      latency  `json:"ttft"`
				} `json:"metrics"`
				Health struct {
					Overall string `json:"overall"`
				} `json:"health"`
			} `json:"trend"`
		} `json:"data"`
	}
	if err := common.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("unparseable sub2api monitor")
	}
	if doc.Code == nil || *doc.Code != 0 {
		return nil, fmt.Errorf("sub2api monitor did not return a successful envelope")
	}
	type aggregate struct {
		rate, requests, duration, durationN, ttft, ttftN float64
	}
	hours := make(map[int64]*aggregate)
	for _, bucket := range doc.Data.Trend {
		m := bucket.Metrics
		if bucket.Start.IsZero() || m.Rate == nil || math.IsNaN(*m.Rate) || *m.Rate < 0 || *m.Rate > 1 {
			continue
		}
		// User views redact counters. Unknown, unmeasured buckets must stay
		// empty, while an observed zero success rate remains a real failure.
		hasReportedFailures := m.ErrorRate != nil && !math.IsNaN(*m.ErrorRate) && !math.IsInf(*m.ErrorRate, 0) && *m.ErrorRate > 0 && *m.ErrorRate <= 1
		if m.Requests == 0 && !hasReportedFailures && (bucket.Health.Overall == "" || bucket.Health.Overall == "unknown") && m.Duration.Avg == nil && m.TTFT.Avg == nil {
			continue
		}
		ts := bucket.Start.Unix() / 3600 * 3600
		a := hours[ts]
		if a == nil {
			a = &aggregate{}
			hours[ts] = a
		}
		weight := float64(max(m.Requests, 1))
		a.rate += *m.Rate * weight
		a.requests += weight
		if m.Duration.Avg != nil && !math.IsNaN(*m.Duration.Avg) && !math.IsInf(*m.Duration.Avg, 0) && *m.Duration.Avg > 0 {
			n := float64(max(m.Duration.Samples, 1))
			a.duration += *m.Duration.Avg * n
			a.durationN += n
		}
		if m.TTFT.Avg != nil && !math.IsNaN(*m.TTFT.Avg) && !math.IsInf(*m.TTFT.Avg, 0) && *m.TTFT.Avg > 0 {
			n := float64(max(m.TTFT.Samples, 1))
			a.ttft += *m.TTFT.Avg * n
			a.ttftN += n
		}
	}
	points := make([]Point, 0, len(hours))
	for ts, a := range hours {
		point := Point{Ts: ts, Rate: a.rate / a.requests * 100}
		if a.durationN > 0 {
			point.LatencyMs = int64(a.duration / a.durationN)
		}
		if a.ttftN > 0 {
			point.TtftMs = int64(a.ttft / a.ttftN)
		}
		points = append(points, point)
	}
	sort.Slice(points, func(i, j int) bool { return points[i].Ts < points[j].Ts })
	return points, nil
}
