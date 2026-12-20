package billing

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/internal/common/dbx"
	relaycommon "github.com/QuantumNous/new-api/internal/relay/common"
	"github.com/QuantumNous/new-api/internal/transport/fiberadapter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A quota-scoped subscription reserves its pool on the entitlement row. When a
// retry re-prices the request upward, ReserveExtra adds the difference to the
// same row; a failed request must release that top-up too, not only the
// original pre-consume recorded by RefundSubscriptionPreConsume.
func TestQuotaScopedSubscriptionRefundReleasesExtraReserved(t *testing.T) {
	setupIdentityTestDB(t)
	seedUser(t, 9351, 0)
	plan := seedSubscriptionKindPlan(t, 9351, SubscriptionKindTime, []string{"vip"}, nil, 0)
	require.NoError(t, dbx.DB.Model(&SubscriptionPlan{}).Where("id = ?", plan.Id).
		Updates(map[string]interface{}{
			"scope":   SubscriptionScopeGroup,
			"measure": SubscriptionMeasureQuota,
		}).Error)
	plan.Scope = SubscriptionScopeGroup
	plan.Measure = SubscriptionMeasureQuota
	sub := activeSubscriptionForKindTest(t, 9351, plan)
	stampSubscriptionAxes(t, sub.Id, SubscriptionScopeGroup, SubscriptionMeasureQuota)
	require.NoError(t, dbx.DB.Create(&SubscriptionRequestCounter{
		UserSubscriptionId: sub.Id,
		GroupName:          "vip",
		ModelName:          "",
		Measure:            SubscriptionMeasureQuota,
		Total:              100,
	}).Error)
	var counter SubscriptionRequestCounter
	require.NoError(t, dbx.DB.Where("user_subscription_id = ?", sub.Id).First(&counter).Error)

	ctx, _ := fiberadapter.NewSyntheticContext(nil)
	relayInfo := &relaycommon.RelayInfo{
		UserId:          9351,
		IsPlayground:    true,
		UsingGroup:      "vip",
		OriginModelName: "gpt-test",
	}
	funding := &SubscriptionFunding{
		requestId:  "quota-refund-extra",
		userId:     9351,
		usingGroup: "vip",
		modelName:  "gpt-test",
		amount:     40,
	}
	session := &BillingSession{relayInfo: relayInfo, funding: funding}
	require.Nil(t, session.preConsume(ctx, 40))
	relayInfo.Billing = session
	assert.Equal(t, int64(40), reloadSubscriptionCounter(t, counter.Id).Used)

	require.NoError(t, session.Reserve(70))
	assert.Equal(t, int64(70), reloadSubscriptionCounter(t, counter.Id).Used)
	assert.Equal(t, 70, session.GetPreConsumedQuota())

	session.Refund(ctx)
	require.Eventually(t, func() bool {
		return reloadSubscriptionCounter(t, counter.Id).Used == 0
	}, 3*time.Second, 20*time.Millisecond,
		"refund must release both the initial reservation and the pricing top-up")
}
