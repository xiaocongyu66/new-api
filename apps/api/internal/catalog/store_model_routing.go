package channel

import (
	"errors"

	"github.com/QuantumNous/new-api/internal/common/dbx"
	"gorm.io/gorm/clause"
)

// ChannelModelRouting is a per-(channel, model) scheduling override.
//
// Both fields are nullable: NULL means "inherit the channel default"
// (channels.priority / channels.weight). Only an explicit value overrides it.
// The model key is the channel's configured model name, not a public alias:
// one channel row can serve several aliases through model_mapping, and the
// override belongs to the configured model, shared by all of them.
type ChannelModelRouting struct {
	ChannelId int    `json:"channel_id" gorm:"primaryKey;autoIncrement:false"`
	Model     string `json:"model" gorm:"primaryKey;autoIncrement:false;type:varchar(255)"`
	Priority  *int64 `json:"priority"`
	Weight    *int   `json:"weight"`
}

// GetModelRoutingOverrides returns every override row for one channel.
func GetModelRoutingOverrides(channelID int) ([]ChannelModelRouting, error) {
	var rows []ChannelModelRouting
	if err := dbx.DB.Where("channel_id = ?", channelID).Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// SetModelRoutingOverride inserts or updates one (channel, model) override.
// A nil field clears that field back to "inherit channel default".
func SetModelRoutingOverride(channelID int, model string, priority *int64, weight *int) error {
	if channelID <= 0 || model == "" {
		return errors.New("channel_id and model are required")
	}
	row := ChannelModelRouting{ChannelId: channelID, Model: model, Priority: priority, Weight: weight}
	return dbx.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "channel_id"}, {Name: "model"}},
		DoUpdates: clause.AssignmentColumns([]string{"priority", "weight"}),
	}).Create(&row).Error
}

// DeleteModelRoutingOverride removes one override, restoring channel defaults.
func DeleteModelRoutingOverride(channelID int, model string) error {
	return dbx.DB.Where("channel_id = ? AND model = ?", channelID, model).
		Delete(&ChannelModelRouting{}).Error
}

// EffectiveModelRouting resolves one model's (priority, weight) from the
// channel default and an optional override. nil means "use channel default".
func EffectiveModelRouting(channel *Channel, override *ChannelModelRouting, defaultWeight int) (int64, int) {
	priority := int64(0)
	if channel != nil {
		priority = channel.GetPriority()
	}
	weight := defaultWeight
	if channel != nil && channel.Weight != nil {
		weight = *channel.Weight
	}
	if override != nil {
		if override.Priority != nil {
			priority = *override.Priority
		}
		if override.Weight != nil {
			weight = *override.Weight
		}
	}
	return priority, weight
}

// SyncModelRoutingWeights writes a model's effective weight onto all of its
// route units for a channel. Called after an override is saved so the selector
// (which reads static_weight) sees the new value immediately.
func SyncModelRoutingWeights(channelID int, model string, weight int) error {
	return dbx.DB.Model(&ChannelModelRoute{}).
		Where("channel_id = ? AND public_model_alias = ?", channelID, model).
		Update("static_weight", weight).Error
}
