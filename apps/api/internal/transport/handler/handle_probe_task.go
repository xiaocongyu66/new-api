package handler

import (
	"context"
	"fmt"
	"time"

	channelpkg "github.com/QuantumNous/new-api/internal/catalog"
	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/ops"
	"github.com/QuantumNous/new-api/internal/perfsource"
)

type probeTaskPayload struct {
	ChannelIds []int `json:"channel_ids,omitempty"`
}

type probeTaskResult struct {
	Tested    int `json:"tested"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
}

type probeHandler struct{}

func (probeHandler) Type() string { return ops.SystemTaskTypeChannelProbe }

func (probeHandler) Enabled() bool {
	return ops.GetProbeSetting().AutoProbeEnabled
}

func (probeHandler) Interval() time.Duration {
	interval := ops.GetProbeSetting().ProbeIntervalMinutes
	if interval <= 0 {
		interval = 30
	}
	return time.Duration(interval) * time.Minute
}

func (probeHandler) NewPayload() any { return &probeTaskPayload{} }

func (probeHandler) Run(ctx context.Context, task *ops.SystemTask, runnerID string) {
	payload := probeTaskPayload{}
	if err := task.DecodePayload(&payload); err != nil {
		finishSystemTaskHandler(task, runnerID, ops.SystemTaskStatusFailed, nil, err)
		return
	}
	result, err := runProbeTask(ctx, payload.ChannelIds, task, runnerID)
	if err != nil {
		finishSystemTaskHandler(task, runnerID, ops.SystemTaskStatusFailed, nil, err)
		return
	}
	finishSystemTaskHandler(task, runnerID, ops.SystemTaskStatusSucceeded, result, nil)
}

// runProbeTask collects existing upstream statistics, with local traffic logs
// as the final fallback. It never sends inference requests. Every snapshot
// keeps its source hour, even when the same history is fetched again.
func runProbeTask(ctx context.Context, channelIds []int, task *ops.SystemTask, runnerID string) (*probeTaskResult, error) {
	allChannels, err := channelpkg.GetAllChannels(0, 0, true, false)
	if err != nil {
		return nil, err
	}
	channels := make([]*channelpkg.Channel, 0, len(allChannels))
	for _, ch := range allChannels {
		if ch.Status != common.ChannelStatusEnabled {
			continue
		}
		channels = append(channels, ch)
	}
	if len(channelIds) > 0 {
		wanted := make(map[int]struct{}, len(channelIds))
		for _, id := range channelIds {
			wanted[id] = struct{}{}
		}
		filtered := make([]*channelpkg.Channel, 0, len(channels))
		for _, ch := range channels {
			if _, ok := wanted[ch.Id]; ok {
				filtered = append(filtered, ch)
			}
		}
		channels = filtered
	}

	report := ops.NewSystemTaskProgressReporter(task, runnerID)
	total := len(channels)
	result := &probeTaskResult{}
	now := common.GetTimestamp()

	tested := 0
	snapshots := make([]ops.ModelAvailabilitySnapshot, 0, len(channels)*8)
	for index, channel := range channels {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		report(index, total)

		// 取数优先级：newapi → sub2api → jk 监控页 → 本地真实请求。
		// 每一级的实现都在 internal/perfsource/<upstream>_source.go 里，
		// 这里只负责「拿到就用、拿不到继续往下」。
		snap, perfErr := perfsource.Collect(ctx, channel)
		if perfErr != nil {
			common.SysLog(fmt.Sprintf("channel %d has no perf source: %v", channel.Id, perfErr))
			continue
		}
		for alias, points := range snap.Models {
			for _, point := range points {
				bucketTs := point.Ts
				if bucketTs <= 0 {
					continue
				}
				var ttft *int64
				if point.TtftMs > 0 {
					v := point.TtftMs
					ttft = &v
				}
				snapshots = append(snapshots, ops.ModelAvailabilitySnapshot{
					Model:     alias,
					ChannelId: channel.Id,
					BucketTs:  bucketTs,
					Rate:      point.Rate,
					LatencyMs: point.LatencyMs,
					TtftMs:    ttft,
					Source:    snap.Source,
					CreatedAt: now,
				})
				tested++
				if point.Rate >= 50 {
					result.Succeeded++
				} else {
					result.Failed++
				}
			}
		}
	}
	if ctx == nil || ctx.Err() == nil {
		report(total, total)
	}
	result.Tested = tested

	// 快照按 (model, channel, hour) upsert：重复探活刷新同一小时，不产生重复行。
	ops.PersistModelAvailability(snapshots)
	ops.EvaluateAndNotifyProbeThresholds(ctx)
	return result, nil
}
