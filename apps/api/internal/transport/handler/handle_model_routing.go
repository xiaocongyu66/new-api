package handler

import (
	"strconv"

	channelpkg "github.com/QuantumNous/new-api/internal/catalog"
	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/transport/contract"
)

// ModelRoutingView is one model under a channel with its effective scheduling
// values and whether it overrides the channel defaults.
type ModelRoutingView struct {
	Model            string `json:"model"`
	Priority         int64  `json:"priority"`
	Weight           int    `json:"weight"`
	PriorityOverride bool   `json:"priority_override"`
	WeightOverride   bool   `json:"weight_override"`
}

type modelRoutingResponse struct {
	ChannelId int                `json:"channel_id"`
	Priority  int64              `json:"priority"`
	Weight    int                `json:"weight"`
	Models    []ModelRoutingView `json:"models"`
}

type modelRoutingUpdateRequest struct {
	ChannelId int    `json:"channel_id"`
	Model     string `json:"model"`
	Priority  *int64 `json:"priority"`
	Weight    *int   `json:"weight"`
}

// GetModelRouting returns a channel's default priority/weight plus each of its
// models with the effective values (override or inherited).
func GetModelRouting(c contract.Context) {
	channelID, err := strconv.Atoi(c.Query("channel_id"))
	if err != nil || channelID <= 0 {
		common.ApiErrorMsg(c, "invalid channel id")
		return
	}
	ch, err := channelpkg.GetChannelById(channelID, true)
	if err != nil || ch == nil {
		common.ApiErrorMsg(c, "channel not found")
		return
	}
	rows, err := channelpkg.GetModelRoutingOverrides(channelID)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	overrideByModel := make(map[string]channelpkg.ChannelModelRouting, len(rows))
	for _, row := range rows {
		overrideByModel[row.Model] = row
	}

	defaultWeight := channelpkg.DefaultRouteStaticWeight
	if ch.Weight != nil {
		defaultWeight = *ch.Weight
	}
	resp := modelRoutingResponse{
		ChannelId: channelID,
		Priority:  ch.GetPriority(),
		Weight:    defaultWeight,
		Models:    make([]ModelRoutingView, 0),
	}
	for _, model := range ch.GetModels() {
		override := overrideByModel[model]
		p, w := channelpkg.EffectiveModelRouting(ch, &override, channelpkg.DefaultRouteStaticWeight)
		resp.Models = append(resp.Models, ModelRoutingView{
			Model:            model,
			Priority:         p,
			Weight:           w,
			PriorityOverride: override.Priority != nil,
			WeightOverride:   override.Weight != nil,
		})
	}
	common.ApiSuccess(c, resp)
}

// UpdateModelRouting saves one (channel, model) override and re-syncs the
// channel's route units so the new weight lands on every key of that model.
func UpdateModelRouting(c contract.Context) {
	var req modelRoutingUpdateRequest
	if err := c.BindJSON(&req); err != nil {
		common.ApiErrorMsg(c, "invalid request")
		return
	}
	if req.ChannelId <= 0 || req.Model == "" {
		common.ApiErrorMsg(c, "channel_id and model are required")
		return
	}
	if req.Priority == nil && req.Weight == nil {
		common.ApiErrorMsg(c, "priority or weight is required")
		return
	}
	if err := channelpkg.SetModelRoutingOverride(req.ChannelId, req.Model, req.Priority, req.Weight); err != nil {
		common.ApiError(c, err)
		return
	}
	// Write the effective weight through to the route units: the selector reads
	// static_weight, so an override must reach every key of this model.
	ch, err := channelpkg.GetChannelById(req.ChannelId, true)
	if err != nil || ch == nil {
		common.ApiErrorMsg(c, "channel not found")
		return
	}
	override := channelpkg.ChannelModelRouting{ChannelId: req.ChannelId, Model: req.Model, Priority: req.Priority, Weight: req.Weight}
	_, effectiveWeight := channelpkg.EffectiveModelRouting(ch, &override, channelpkg.DefaultRouteStaticWeight)
	if err := channelpkg.SyncModelRoutingWeights(req.ChannelId, req.Model, effectiveWeight); err != nil {
		common.ApiError(c, err)
		return
	}
	channelpkg.InitChannelCache()
	common.ApiSuccess(c, common.H{"success": true})
}

// DeleteModelRouting removes one override, restoring the channel defaults.
func DeleteModelRouting(c contract.Context) {
	channelID, err := strconv.Atoi(c.Query("channel_id"))
	if err != nil || channelID <= 0 {
		common.ApiErrorMsg(c, "invalid channel id")
		return
	}
	model := c.Query("model")
	if model == "" {
		common.ApiErrorMsg(c, "model is required")
		return
	}
	if err := channelpkg.DeleteModelRoutingOverride(channelID, model); err != nil {
		common.ApiError(c, err)
		return
	}
	ch, err := channelpkg.GetChannelById(channelID, true)
	if err != nil || ch == nil {
		common.ApiErrorMsg(c, "channel not found")
		return
	}
	_, inherited := channelpkg.EffectiveModelRouting(ch, nil, channelpkg.DefaultRouteStaticWeight)
	if err := channelpkg.SyncModelRoutingWeights(channelID, model, inherited); err != nil {
		common.ApiError(c, err)
		return
	}
	channelpkg.InitChannelCache()
	common.ApiSuccess(c, common.H{"success": true})
}
