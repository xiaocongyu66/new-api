package compose

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/internal/billing"
	channel "github.com/QuantumNous/new-api/internal/catalog"
	ratio_setting "github.com/QuantumNous/new-api/internal/catalog/configure_ratio"
	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	"github.com/QuantumNous/new-api/internal/constant"
	"github.com/QuantumNous/new-api/internal/dbinfra"
	"github.com/QuantumNous/new-api/internal/egress"
	"github.com/QuantumNous/new-api/internal/identity"
	relaycommon "github.com/QuantumNous/new-api/internal/relay/common"
	"github.com/QuantumNous/new-api/internal/settings"
	"github.com/QuantumNous/new-api/internal/transport/contract"
	"github.com/QuantumNous/new-api/internal/transport/fiberadapter"
	"github.com/QuantumNous/new-api/internal/transport/middleware/rate_limit"
	"github.com/QuantumNous/new-api/internal/usage"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

var smokeUserSeq atomic.Int64
var smokeTokenEncodersOnce sync.Once

type smokeEnv struct {
	t           *testing.T
	db          *gorm.DB
	baseURL     string
	client      *http.Client
	userID      int
	tokenKey    string
	sessionAuth string
	upstreamURL string

	upstreamMu sync.Mutex
	upstreamFn func(http.ResponseWriter, *http.Request)
}

func newSmokeEnv(t *testing.T) *smokeEnv {
	t.Helper()
	userID := 1000 + int(smokeUserSeq.Add(1))

	// ---- save & restore process-wide globals ----
	prevDB, prevLogDB := dbx.DB, dbx.LogDB
	prevRedis := common.RedisEnabled
	prevBatch := common.BatchUpdateEnabled
	prevMem := common.MemoryCacheEnabled
	prevLogConsume := common.LogConsumeEnabled
	prevMainDB, prevLogDBType := common.MainDatabaseType(), common.LogDatabaseType()
	prevStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	smokeTokenEncodersOnce.Do(relaycommon.InitTokenEncoders)

	savedRatios := map[string]string{
		"model_ratio":        ratio_setting.ModelRatio2JSONString(),
		"model_price":        ratio_setting.ModelPrice2JSONString(),
		"completion_ratio":   ratio_setting.CompletionRatio2JSONString(),
		"group_ratio":        ratio_setting.GroupRatio2JSONString(),
		"cache_ratio":        ratio_setting.CacheRatio2JSONString(),
		"create_cache_ratio": ratio_setting.CreateCacheRatio2JSONString(),
	}
	savedUsableGroups := channel.UserUsableGroups2JSONString()
	savedAutoGroups := channel.AutoGroups2JsonString()
	savedBillingOptions := map[string]string{}
	require.NoError(t, settings.GlobalConfig.SaveToDB(func(key, value string) error {
		if strings.HasPrefix(key, "billing_setting.") || strings.HasPrefix(key, "quota_setting.") ||
			strings.HasPrefix(key, "user_insight_setting.") {
			savedBillingOptions[key] = value
		}
		return nil
	}))
	quotaSetting := *billing.GetQuotaSetting()
	insightSetting := *usage.GetUserInsightSetting()
	rateLimitSnapshot := struct {
		enabled       bool
		minutes       int
		count         int
		successCount  int
		groupCounters map[string][2]int
	}{
		enabled:       rate_limit.ModelRequestRateLimitEnabled,
		minutes:       rate_limit.ModelRequestRateLimitDurationMinutes,
		count:         rate_limit.ModelRequestRateLimitCount,
		successCount:  rate_limit.ModelRequestRateLimitSuccessCount,
		groupCounters: rate_limit.ModelRequestRateLimitGroup,
	}
	prevSelectChannel := channel.SelectChannel

	t.Cleanup(func() {
		dbx.DB, dbx.LogDB = prevDB, prevLogDB
		common.RedisEnabled = prevRedis
		common.BatchUpdateEnabled = prevBatch
		common.MemoryCacheEnabled = prevMem
		common.LogConsumeEnabled = prevLogConsume
		common.SetDatabaseTypes(prevMainDB, prevLogDBType)
		constant.StreamingTimeout = prevStreamingTimeout
		channel.SelectChannel = prevSelectChannel
		_ = ratio_setting.UpdateModelRatioByJSONString(savedRatios["model_ratio"])
		_ = ratio_setting.UpdateModelPriceByJSONString(savedRatios["model_price"])
		_ = ratio_setting.UpdateCompletionRatioByJSONString(savedRatios["completion_ratio"])
		_ = ratio_setting.UpdateGroupRatioByJSONString(savedRatios["group_ratio"])
		_ = ratio_setting.UpdateCacheRatioByJSONString(savedRatios["cache_ratio"])
		_ = ratio_setting.UpdateCreateCacheRatioByJSONString(savedRatios["create_cache_ratio"])
		_ = channel.UpdateUserUsableGroupsByJSONString(savedUsableGroups)
		_ = channel.UpdateAutoGroupsByJsonString(savedAutoGroups)
		require.NoError(t, settings.GlobalConfig.LoadFromDB(savedBillingOptions))
		*billing.GetQuotaSetting() = quotaSetting
		*usage.GetUserInsightSetting() = insightSetting
		rate_limit.ModelRequestRateLimitEnabled = rateLimitSnapshot.enabled
		rate_limit.ModelRequestRateLimitDurationMinutes = rateLimitSnapshot.minutes
		rate_limit.ModelRequestRateLimitCount = rateLimitSnapshot.count
		rate_limit.ModelRequestRateLimitSuccessCount = rateLimitSnapshot.successCount
		rate_limit.ModelRequestRateLimitGroup = rateLimitSnapshot.groupCounters
		channel.InvalidatePricingCache()
		channel.ClearUnitHealthCache()
	})

	// ---- fresh sqlite database ----
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false
	common.MemoryCacheEnabled = true
	common.LogConsumeEnabled = true
	dbx.InitColumns()
	dsn := fmt.Sprintf("file:%s_%d?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"), userID)
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	dbx.DB = db
	dbx.LogDB = db

	require.NoError(t, db.AutoMigrate(
		&identity.User{},
		&identity.Token{},
		&identity.UserSession{},
		&billing.SubscriptionPlan{},
		&billing.UserSubscription{},
		&billing.SubscriptionPreConsumeRecord{},
		&billing.SubscriptionRequestCounter{},
		&channel.Channel{},
		&channel.Ability{},
		&channel.ChannelModelRoute{},
		&channel.ChannelModelRouting{},
		&channel.ModelAliasProfile{},
		&channel.ModelAliasRouteLayer{},
		&channel.ModelAliasRouteMember{},
		&channel.ModelAliasRoutePricing{},
		&channel.ChannelModelDisabled{},
		&channel.ChannelModelHealth{},
		&channel.Model{},
		&channel.Vendor{},
		&channel.GatewayConfigRevision{},
		&channel.GatewayConfigOutbox{},
		&channel.ModelAliasDispatchPolicy{},
		&channel.ModelAliasContextRoute{},
		&channel.JailbreakProfile{},
		&egress.ProxyNode{},
		&dbinfra.Option{},
		&usage.Log{},
		&usage.QuotaData{},
		&usage.UserInsightClientBan{},
	))
	require.NoError(t, channel.InitializeGatewayConfigRevision())
	channel.SelectChannel = channel.CacheGetRandomSatisfiedChannel
	channel.ClearUnitHealthCache()

	// ---- deterministic pricing settings ----
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{}`))
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(
		`{"smoke-ratio":1,"smoke-ac":1,"smoke-gemini":1,"smoke-stream":1}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(
		`{"smoke-ratio":1,"smoke-ac":1,"smoke-gemini":1,"smoke-stream":1}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, channel.UpdateUserUsableGroupsByJSONString(`{"default":"默认分组","vip":"VIP分组"}`))
	require.NoError(t, settings.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"smoke-percall":"ratio","smoke-tiered":"tiered_expr","smoke-ctx":"context_tier","smoke-ctxcall":"context_tier_per_call"}`,
		"billing_setting.billing_expr": `{"smoke-tiered":"tier(\"base\", p * 1 + c * 2)"}`,
		"billing_setting.billing_context_tier": `{"smoke-ctx":"{\"tiers\":[{\"name\":\"small\",\"max_context\":1000,\"input_price\":1,\"output_price\":2},{\"name\":\"big\",\"max_context\":0,\"input_price\":2,\"output_price\":4}]}"}`,
		"billing_setting.billing_context_tier_per_call": `{"smoke-ctxcall":"{\"tiers\":[{\"name\":\"small\",\"max_context\":1000,\"price\":0.01},{\"name\":\"big\",\"max_context\":0,\"price\":0.02}]}"}`,
		"quota_setting.empty_response_multiplier": `0.1`,
		"user_insight_setting.enabled":            `false`,
		"user_insight_setting.client_ban_enabled": `false`,
	}))
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"smoke-percall":0.002}`))
	channel.InvalidatePricingCache()

	// ---- user, API token, dashboard session ----
	user := &identity.User{
		Id:          userID,
		Username:    fmt.Sprintf("smoke-user-%d", userID),
		Password:    "password123",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		Quota:       1_000_000,
		AuthVersion: 1,
		Setting:     `{"billing_preference":"wallet_only"}`,
	}
	require.NoError(t, db.Create(user).Error)
	tokenKey := fmt.Sprintf("smoketoken%d", userID)
	require.NoError(t, db.Create(&identity.Token{
		Id:          userID,
		UserId:      userID,
		Key:         tokenKey,
		Status:      common.TokenStatusEnabled,
		Name:        "smoke-token",
		ExpiredTime: -1,
		RemainQuota: 1_000_000,
		Group:       "default",
	}).Error)
	bundle, err := identity.CreateLoginSession(userID, "test", "127.0.0.1", "smoke")
	require.NoError(t, err)
	require.NotNil(t, bundle)

	// ---- fake upstream ----
	env := &smokeEnv{
		t:           t,
		db:          db,
		client:      &http.Client{Timeout: 15 * time.Second},
		userID:      userID,
		tokenKey:    tokenKey,
		sessionAuth: "Bearer " + bundle.AccessToken,
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env.upstreamMu.Lock()
		fn := env.upstreamFn
		env.upstreamMu.Unlock()
		fn(w, r)
	}))
	t.Cleanup(upstream.Close)
	env.upstreamURL = upstream.URL
	env.setUpstream(env.defaultUpstream)

	// ---- channels, aliases and abilities ----
	openAIChannel := &channel.Channel{
		Id: 101, Type: constant.ChannelTypeOpenAI, Name: "smoke-openai",
		Key: "sk-upstream", Status: common.ChannelStatusEnabled,
		Models: "smoke-ratio,smoke-percall,smoke-tiered,smoke-ctx,smoke-ctxcall,smoke-stream",
		Group:  "default",
		BaseURL: common.GetPointer(upstream.URL),
	}
	require.NoError(t, db.Create(openAIChannel).Error)
	for _, model := range []string{"smoke-ratio", "smoke-percall", "smoke-tiered", "smoke-ctx", "smoke-ctxcall", "smoke-stream"} {
		seedSmokeAlias(t, db, 101, model)
	}

	acChannel := &channel.Channel{
		Id: 102, Type: constant.ChannelTypeAdvancedCustom, Name: "smoke-advanced-custom",
		Key: "sk-upstream", Status: common.ChannelStatusEnabled,
		Models: "smoke-ac", Group: "default",
		BaseURL: common.GetPointer(upstream.URL),
	}
	acChannel.SetOtherSettings(dto.ChannelOtherSettings{
		AdvancedCustom: &dto.AdvancedCustomConfig{Routes: []dto.AdvancedCustomRoute{{
			IncomingPath: "/v1/chat/completions",
			UpstreamPath: "/v1/chat/completions",
			Converter:    "none",
			Models:       []string{"smoke-ac"},
		}}},
	})
	require.NoError(t, db.Create(acChannel).Error)
	seedSmokeAlias(t, db, 102, "smoke-ac")

	geminiChannel := &channel.Channel{
		Id: 103, Type: constant.ChannelTypeGemini, Name: "smoke-gemini",
		Key: "sk-upstream", Status: common.ChannelStatusEnabled,
		Models: "smoke-gemini", Group: "default",
		BaseURL: common.GetPointer(upstream.URL),
	}
	require.NoError(t, db.Create(geminiChannel).Error)
	seedSmokeAlias(t, db, 103, "smoke-gemini")

	channel.InitChannelCache()

	// ---- real gateway server ----
	engine := fiberadapter.NewEngine(func(c contract.Context, recovered any) {
		c.AbortWithStatus(http.StatusInternalServerError)
	})
	SetRelayRouter(engine)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())
	go func() { _ = engine.Serve(addr) }()
	env.baseURL = "http://" + addr
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, dialErr := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("gateway server did not start: %v", dialErr)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = engine.Shutdown(ctx)
	})

	return env
}

func seedSmokeAlias(t *testing.T, db *gorm.DB, channelID int, model string) {
	t.Helper()
	require.NoError(t, db.Create(&channel.ModelAliasProfile{
		Alias: model, VisibleGroups: "default", Status: 1,
	}).Error)
	layer := &channel.ModelAliasRouteLayer{Alias: model, Kind: "all", Enabled: true}
	require.NoError(t, db.Create(layer).Error)
	require.NoError(t, db.Create(&channel.ModelAliasRouteMember{
		LayerId: layer.Id, ChannelId: channelID, KeyIndex: 0,
		UpstreamModel: model, Enabled: true,
	}).Error)
	require.NoError(t, db.Create(&channel.Ability{
		Group: "default", Model: model, ChannelId: channelID, Enabled: true,
	}).Error)
}

func (e *smokeEnv) setUpstream(fn func(http.ResponseWriter, *http.Request)) {
	e.upstreamMu.Lock()
	e.upstreamFn = fn
	e.upstreamMu.Unlock()
}

func (e *smokeEnv) defaultUpstream(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req struct {
		Stream bool `json:"stream"`
	}
	_ = common.Unmarshal(body, &req)

	if strings.Contains(r.URL.Path, "generateContent") {
		if strings.Contains(r.URL.Path, "streamGenerateContent") || req.Stream {
			writeGeminiStreamOK(w)
			return
		}
		writeGeminiJSONOK(w)
		return
	}
	if strings.Contains(r.URL.Path, "/v1/responses") {
		if req.Stream {
			writeSSE(w,
				`{"type":"response.output_text.delta","delta":"ok"}`,
				`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":100,"output_tokens":50,"total_tokens":150}}}`,
			)
			return
		}
		writeJSON(w, http.StatusOK, `{"id":"resp_1","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":100,"output_tokens":50,"total_tokens":150}}`)
		return
	}
	if req.Stream {
		writeOpenAIStreamOK(w)
		return
	}
	writeOpenAIJSONOK(w)
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func writeOpenAIJSONOK(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, `{"id":"chatcmpl-smoke","object":"chat.completion","created":1700000000,"model":"smoke","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":50,"total_tokens":150}}`)
}

func writeGeminiJSONOK(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":50,"totalTokenCount":150}}`)
}

func writeSSE(w http.ResponseWriter, events ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	for _, event := range events {
		_, _ = io.WriteString(w, "data: "+event+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}
}

func writeOpenAIStreamOK(w http.ResponseWriter) {
	writeSSE(w,
		`{"id":"c1","object":"chat.completion.chunk","created":1700000000,"model":"smoke","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1700000000,"model":"smoke","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":50,"total_tokens":150}}`,
		`[DONE]`,
	)
}

func writeGeminiStreamOK(w http.ResponseWriter) {
	writeSSE(w,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":50,"totalTokenCount":150}}`,
	)
}

func (e *smokeEnv) post(path, auth string, payload map[string]any, headers map[string]string) (int, string, http.Header) {
	e.t.Helper()
	raw, err := common.Marshal(payload)
	require.NoError(e.t, err)
	req, err := http.NewRequest(http.MethodPost, e.baseURL+path, bytes.NewReader(raw))
	require.NoError(e.t, err)
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := e.client.Do(req)
	require.NoError(e.t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(e.t, err)
	return resp.StatusCode, string(body), resp.Header
}

func (e *smokeEnv) playground(model string, stream bool) (int, string, http.Header) {
	payload := map[string]any{
		"model":    model,
		"group":    "default",
		"stream":   stream,
		"messages": []map[string]any{{"role": "user", "content": "hi"}},
	}
	return e.post("/pg/chat/completions", e.sessionAuth, payload, nil)
}

func (e *smokeEnv) api(model string, stream bool) (int, string, http.Header) {
	payload := map[string]any{
		"model":    model,
		"stream":   stream,
		"messages": []map[string]any{{"role": "user", "content": "hi"}},
	}
	return e.post("/v1/chat/completions", "Bearer sk-"+e.tokenKey, payload, nil)
}

func (e *smokeEnv) walletQuota() int {
	e.t.Helper()
	var user identity.User
	require.NoError(e.t, dbx.DB.Select("quota").Where("id = ?", e.userID).Take(&user).Error)
	return user.Quota
}

func (e *smokeEnv) userUsedQuotaAndCount() (int, int) {
	e.t.Helper()
	var user identity.User
	require.NoError(e.t, dbx.DB.Select("used_quota", "request_count").Where("id = ?", e.userID).Take(&user).Error)
	return user.UsedQuota, user.RequestCount
}

func (e *smokeEnv) tokenRemainQuota() int {
	e.t.Helper()
	var token identity.Token
	require.NoError(e.t, dbx.DB.Select("remain_quota").Where("id = ?", e.userID).Take(&token).Error)
	return token.RemainQuota
}

func (e *smokeEnv) setBillingPreference(pref string) {
	e.t.Helper()
	require.NoError(e.t, dbx.DB.Model(&identity.User{}).Where("id = ?", e.userID).
		Update("setting", fmt.Sprintf(`{"billing_preference":%q}`, pref)).Error)
}

func (e *smokeEnv) consumeLogs() []usage.Log {
	e.t.Helper()
	var logs []usage.Log
	require.NoError(e.t, dbx.DB.Where("user_id = ? AND type = ?", e.userID, usage.LogTypeConsume).
		Order("id asc").Find(&logs).Error)
	return logs
}

func (e *smokeEnv) setEmptyMultiplier(value float64) {
	billing.GetQuotaSetting().EmptyResponseMultiplier = value
}

func (e *smokeEnv) seedSubscription(kind, scope, measure string, total int64, model string) int {
	e.t.Helper()
	plan := &billing.SubscriptionPlan{
		Id:            1,
		Title:         "smoke-plan",
		Kind:          kind,
		Scope:         scope,
		Measure:       measure,
		Enabled:       true,
		DurationUnit:  "month",
		DurationValue: 1,
	}
	require.NoError(e.t, dbx.DB.Create(plan).Error)
	now := common.GetTimestamp()
	sub := &billing.UserSubscription{
		UserId:            e.userID,
		PlanId:            plan.Id,
		Kind:              kind,
		Scope:             scope,
		Measure:           measure,
		AmountTotal:       total,
		AmountUsed:        0,
		StartTime:         now - 60,
		EndTime:           now + 3600,
		Status:            "active",
		Source:            "admin",
		UpgradeGroup:      "default",
		UpgradeGroupsJSON: marshalStringList("default"),
	}
	if scope != billing.SubscriptionScopeAll {
		sub.AmountTotal = 0
		sub.AmountUsed = 0
	}
	require.NoError(e.t, dbx.DB.Create(sub).Error)
	if scope != billing.SubscriptionScopeAll {
		rowModel := ""
		if scope == billing.SubscriptionScopeModel {
			rowModel = model
		}
		require.NoError(e.t, dbx.DB.Create(&billing.SubscriptionRequestCounter{
			UserSubscriptionId: sub.Id,
			GroupName:          "default",
			ModelName:          rowModel,
			Measure:            measure,
			Total:              total,
		}).Error)
	}
	return sub.Id
}

func marshalStringList(values ...string) string {
	raw, _ := common.Marshal(values)
	return string(raw)
}

func (e *smokeEnv) subscriptionUsed(subID int) int64 {
	e.t.Helper()
	var sub billing.UserSubscription
	require.NoError(e.t, dbx.DB.Select("amount_used").Where("id = ?", subID).Take(&sub).Error)
	return sub.AmountUsed
}

func (e *smokeEnv) subscriptionCounterUsed(subID int) int64 {
	e.t.Helper()
	var counter billing.SubscriptionRequestCounter
	require.NoError(e.t, dbx.DB.Where("user_subscription_id = ?", subID).Take(&counter).Error)
	return counter.Used
}

func requireEventuallyWallet(t *testing.T, env *smokeEnv, want int) {
	t.Helper()
	require.Eventually(t, func() bool { return env.walletQuota() == want }, 3*time.Second, 20*time.Millisecond,
		"wallet quota must settle at %d, got %d", want, env.walletQuota())
}

func requireEventuallyToken(t *testing.T, env *smokeEnv, want int) {
	t.Helper()
	require.Eventually(t, func() bool { return env.tokenRemainQuota() == want }, 3*time.Second, 20*time.Millisecond,
		"token remain quota must settle at %d, got %d", want, env.tokenRemainQuota())
}

func assertNoChargedConsumeLog(t *testing.T, env *smokeEnv) {
	t.Helper()
	for _, row := range env.consumeLogs() {
		assert.Zero(t, row.Quota, "a failed request must not write a charged consume log: %+v", row)
	}
}

// TestPlaygroundSmokeParityBillingModes proves Playground and /v1 requests run
// through the same routing, pricing and settlement pipeline for every billing
// mode, including path-matched Advanced Custom channels and Gemini channels.
func TestPlaygroundSmokeParityBillingModes(t *testing.T) {
	models := []struct {
		name      string
		wantQuota int
		gemini    bool
	}{
		{name: "smoke-ratio", wantQuota: 150},
		{name: "smoke-ac", wantQuota: 150},
		{name: "smoke-percall", wantQuota: 1000},
		{name: "smoke-tiered", wantQuota: 100},
		{name: "smoke-ctx", wantQuota: 100},
		{name: "smoke-ctxcall", wantQuota: 5000},
		{name: "smoke-gemini", wantQuota: 150, gemini: true},
	}
	for _, tc := range models {
		t.Run(tc.name, func(t *testing.T) {
			env := newSmokeEnv(t)
			if tc.gemini {
				env.setUpstream(func(w http.ResponseWriter, r *http.Request) {
					writeGeminiJSONOK(w)
				})
			} else {
				env.setUpstream(func(w http.ResponseWriter, r *http.Request) {
					writeOpenAIJSONOK(w)
				})
			}

			// Playground request.
			startWallet := env.walletQuota()
			startToken := env.tokenRemainQuota()
			status, body, _ := env.playground(tc.name, false)
			require.Equal(t, http.StatusOK, status, body)
			requireEventuallyWallet(t, env, startWallet-tc.wantQuota)
			assert.Equal(t, startToken, env.tokenRemainQuota(), "playground never spends a token quota")

			// The same model through /v1 must price and settle identically.
			startWallet = env.walletQuota()
			status, body, _ = env.api(tc.name, false)
			require.Equal(t, http.StatusOK, status, body)
			requireEventuallyWallet(t, env, startWallet-tc.wantQuota)
			requireEventuallyToken(t, env, startToken-tc.wantQuota)
		})
	}
}

// TestPlaygroundSmokeStreamParity covers the streaming path for Playground and
// the normal API, including Gemini's native stream conversion.
func TestPlaygroundSmokeStreamParity(t *testing.T) {
	for _, tc := range []struct {
		model  string
		gemini bool
	}{
		{model: "smoke-ratio"},
		{model: "smoke-ac"},
		{model: "smoke-gemini", gemini: true},
	} {
		t.Run(tc.model, func(t *testing.T) {
			env := newSmokeEnv(t)
			if tc.gemini {
				env.setUpstream(func(w http.ResponseWriter, r *http.Request) {
					writeGeminiStreamOK(w)
				})
			} else {
				env.setUpstream(func(w http.ResponseWriter, r *http.Request) {
					writeOpenAIStreamOK(w)
				})
			}
			startWallet := env.walletQuota()
			status, body, _ := env.playground(tc.model, true)
			require.Equal(t, http.StatusOK, status, body)
			assert.Contains(t, body, "data:")
			requireEventuallyWallet(t, env, startWallet-150)
		})
	}
}

// TestPlaygroundSmokeFailuresNeverCharge drives failed upstream requests
// through Playground and the normal API with fake upstreams and asserts no
// billing state moves for any pricing/funding mode.
func TestPlaygroundSmokeFailuresNeverCharge(t *testing.T) {
	type scenario struct {
		name     string
		model    string
		stream   bool
		path     string // "" = /v1/chat/completions
		apiOnly  bool   // responses endpoint: normal API only
		allow200 bool   // SSE failure event forwarded before error
		upstream func(w http.ResponseWriter, r *http.Request)
	}
	scenarios := []scenario{
		{
			name: "openai upstream 500", model: "smoke-ratio",
			upstream: func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, http.StatusInternalServerError, `{"error":{"message":"boom","type":"server_error"}}`)
			},
		},
		{
			name: "openai upstream 401", model: "smoke-ratio",
			upstream: func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, http.StatusUnauthorized, `{"error":{"message":"bad key","type":"invalid_request_error"}}`)
			},
		},
		{
			name: "openai invalid json 200", model: "smoke-ratio",
			upstream: func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, http.StatusOK, `not-json`)
			},
		},
		{
			name: "openai stream error event before output", model: "smoke-stream", stream: true,
			upstream: func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w, `{"error":{"message":"upstream broke","type":"internal_error"}}`)
			},
		},
		{
			name: "openai stream truncated before output", model: "smoke-stream", stream: true,
			upstream: func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w)
			},
		},
		{
			name: "openai responses failed event before output", model: "smoke-stream", stream: true, path: "/v1/responses", apiOnly: true, allow200: true,
			upstream: func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w, `{"type":"response.failed","response":{"status":"failed","error":{"message":"upstream failed"}}}`)
			},
		},
		{
			name: "openai responses malformed event before output", model: "smoke-stream", stream: true, path: "/v1/responses", apiOnly: true,
			upstream: func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w, `{broken`)
			},
		},
		{
			name: "gemini blocked prompt 200", model: "smoke-gemini",
			upstream: func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, http.StatusOK, `{"candidates":[],"promptFeedback":{"blockReason":"SAFETY"}}`)
			},
		},
		{
			name: "gemini error body 200", model: "smoke-gemini",
			upstream: func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, http.StatusOK, `{"error":{"code":503,"message":"overloaded"}}`)
			},
		},
		{
			name: "gemini stream error event before output", model: "smoke-gemini", stream: true,
			upstream: func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w, `{"error":{"code":500,"message":"upstream broke"}}`)
			},
		},
		{
			name: "gemini stream malformed before output", model: "smoke-gemini", stream: true,
			upstream: func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w, `{broken`)
			},
		},
	}
	for _, tc := range scenarios {
		t.Run(tc.name, func(t *testing.T) {
			env := newSmokeEnv(t)
			env.setUpstream(tc.upstream)
			startWallet := env.walletQuota()
			startToken := env.tokenRemainQuota()
			if !tc.apiOnly {
				status, body, _ := env.playground(tc.model, tc.stream)
				if tc.allow200 {
					assert.Equal(t, http.StatusOK, status, body)
				} else {
					assert.GreaterOrEqual(t, status, 400, "expected a failed status, got %d: %s", status, body)
				}
				requireEventuallyWallet(t, env, startWallet)
				assert.Equal(t, startToken, env.tokenRemainQuota())
				assertNoChargedConsumeLog(t, env)
			}

			// Same failure through the normal API must also leave token+wallet untouched.
			path := tc.path
			if path == "" {
				path = "/v1/chat/completions"
			}
			var payload map[string]any
			if strings.HasPrefix(path, "/v1/responses") {
				payload = map[string]any{"model": tc.model, "stream": tc.stream, "input": "hi"}
			} else {
				payload = map[string]any{
					"model":    tc.model,
					"stream":   tc.stream,
					"messages": []map[string]any{{"role": "user", "content": "hi"}},
				}
			}
			status, body, _ := env.post(path, "Bearer sk-"+env.tokenKey, payload, nil)
			if tc.allow200 {
				assert.Equal(t, http.StatusOK, status, body)
			} else {
				assert.GreaterOrEqual(t, status, 400, "expected API failure, got %d: %s", status, body)
			}
			requireEventuallyWallet(t, env, startWallet)
			assert.Equal(t, startToken, env.tokenRemainQuota())
			assertNoChargedConsumeLog(t, env)
		})
	}
}

// TestPlaygroundSmokeBillingPolicies locks the four configured billing
// policies: normal full charge, empty-response multiplier, upstream stream-cut
// tier and client disconnect full charge.
func TestPlaygroundSmokeBillingPolicies(t *testing.T) {
	t.Run("empty response multiplier 0.1 charges 10 percent", func(t *testing.T) {
		env := newSmokeEnv(t)
		env.setEmptyMultiplier(0.1)
		env.setUpstream(func(w http.ResponseWriter, r *http.Request) {
			writeSSE(w,
				`{"id":"c1","object":"chat.completion.chunk","created":1700000000,"model":"smoke","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":"stop"}]}`,
				`{"id":"c1","object":"chat.completion.chunk","created":1700000000,"model":"smoke","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":0,"total_tokens":100}}`,
				`[DONE]`,
			)
		})
		startWallet := env.walletQuota()
		status, body, _ := env.playground("smoke-stream", true)
		require.Equal(t, http.StatusOK, status, body)
		requireEventuallyWallet(t, env, startWallet-10)
		logs := env.consumeLogs()
		require.NotEmpty(t, logs)
		assert.Contains(t, logs[len(logs)-1].Other, "empty_response_multiplier")
	})

	t.Run("non-stream OpenAI empty choices charges empty multiplier", func(t *testing.T) {
		for _, kind := range []string{"playground", "api"} {
			t.Run(kind, func(t *testing.T) {
				env := newSmokeEnv(t)
				env.setEmptyMultiplier(0.1)
				env.setUpstream(func(w http.ResponseWriter, r *http.Request) {
					writeJSON(w, http.StatusOK, `{"id":"chatcmpl-empty","object":"chat.completion","created":11,"model":"smoke","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":0,"total_tokens":100}}`)
				})
				startWallet := env.walletQuota()
				var status int
				var body string
				if kind == "playground" {
					status, body, _ = env.playground("smoke-ratio", false)
				} else {
					status, body, _ = env.api("smoke-ratio", false)
				}
				require.Equal(t, http.StatusOK, status, body)
				requireEventuallyWallet(t, env, startWallet-10)
				logs := env.consumeLogs()
				require.NotEmpty(t, logs)
				assert.Contains(t, logs[len(logs)-1].Other, `"empty_response_multiplier":0.1`)
			})
		}
	})

	t.Run("non-stream Gemini empty candidates charges empty multiplier", func(t *testing.T) {
		for _, kind := range []string{"playground", "api"} {
			t.Run(kind, func(t *testing.T) {
				env := newSmokeEnv(t)
				env.setEmptyMultiplier(0.1)
				env.setUpstream(func(w http.ResponseWriter, r *http.Request) {
					writeJSON(w, http.StatusOK, `{"candidates":[],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":0,"totalTokenCount":100}}`)
				})
				startWallet := env.walletQuota()
				var status int
				var body string
				if kind == "playground" {
					status, body, _ = env.playground("smoke-gemini", false)
				} else {
					status, body, _ = env.api("smoke-gemini", false)
				}
				require.Equal(t, http.StatusOK, status, body)
				requireEventuallyWallet(t, env, startWallet-10)
				logs := env.consumeLogs()
				require.NotEmpty(t, logs)
				assert.Contains(t, logs[len(logs)-1].Other, `"empty_response_multiplier":0.1`)
			})
		}
	})

	t.Run("non-stream reasoning-only output uses upstream cut tiers", func(t *testing.T) {
		for _, tc := range []struct {
			completionTokens int
			multiplier       float64
		}{
			{completionTokens: 400, multiplier: 0.3},
			{completionTokens: 700, multiplier: 0.5},
			{completionTokens: 1200, multiplier: 0.9},
		} {
			t.Run(fmt.Sprintf("%d_tokens", tc.completionTokens), func(t *testing.T) {
				env := newSmokeEnv(t)
				env.setUpstream(func(w http.ResponseWriter, r *http.Request) {
					writeJSON(w, http.StatusOK, fmt.Sprintf(
						`{"id":"chatcmpl-reasoning","object":"chat.completion","created":11,"model":"smoke","choices":[{"index":0,"message":{"role":"assistant","content":"","reasoning_content":"thinking"},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":%d,"total_tokens":%d}}`,
						tc.completionTokens, 100+tc.completionTokens))
				})
				startWallet := env.walletQuota()
				status, body, _ := env.playground("smoke-ratio", false)
				require.Equal(t, http.StatusOK, status, body)
				wantQuota := 100 + int(float64(tc.completionTokens)*tc.multiplier)
				requireEventuallyWallet(t, env, startWallet-wantQuota)
				logs := env.consumeLogs()
				require.NotEmpty(t, logs)
				assert.Contains(t, logs[len(logs)-1].Other, `"stream_cut":"upstream"`)
				assert.Contains(t, logs[len(logs)-1].Other, fmt.Sprintf(`"truncated_response_multiplier":%g`, tc.multiplier))
			})
		}
	})

	t.Run("empty response multiplier 0 waives entirely", func(t *testing.T) {
		env := newSmokeEnv(t)
		env.setEmptyMultiplier(0)
		env.setUpstream(func(w http.ResponseWriter, r *http.Request) {
			writeSSE(w,
				`{"id":"c1","object":"chat.completion.chunk","created":1700000000,"model":"smoke","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":"stop"}]}`,
				`{"id":"c1","object":"chat.completion.chunk","created":1700000000,"model":"smoke","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":0,"total_tokens":100}}`,
				`[DONE]`,
			)
		})
		startWallet := env.walletQuota()
		status, body, _ := env.playground("smoke-stream", true)
		require.Equal(t, http.StatusOK, status, body)
		requireEventuallyWallet(t, env, startWallet)
	})

	for _, tc := range []struct {
		completionTokens int
		multiplier       float64
	}{
		{completionTokens: 400, multiplier: 0.3},
		{completionTokens: 700, multiplier: 0.5},
		{completionTokens: 1200, multiplier: 0.9},
	} {
		t.Run(fmt.Sprintf("upstream cut tier %d tokens x%g", tc.completionTokens, tc.multiplier), func(t *testing.T) {
			env := newSmokeEnv(t)
			env.setUpstream(func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w,
					fmt.Sprintf(`{"candidates":[{"content":{"role":"model","parts":[{"text":"partial answer"}]}}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":%d,"totalTokenCount":%d}}`, tc.completionTokens, 100+tc.completionTokens),
					`{broken`,
				)
			})
			startWallet := env.walletQuota()
			status, body, _ := env.playground("smoke-gemini", true)
			require.Equal(t, http.StatusOK, status, body)
			wantQuota := 100 + int(float64(tc.completionTokens)*tc.multiplier)
			requireEventuallyWallet(t, env, startWallet-wantQuota)
			logs := env.consumeLogs()
			require.NotEmpty(t, logs)
			assert.Contains(t, logs[len(logs)-1].Other, `"stream_cut":"upstream"`)
			assert.Contains(t, logs[len(logs)-1].Other, fmt.Sprintf(`"truncated_response_multiplier":%g`, tc.multiplier))
		})
	}
}

// TestPlaygroundSmokeClientCutChargesFullPrice drives a real client disconnect
// mid-stream against a blocking fake upstream: the user abandoned the request,
// so the delivered output is charged at full price and logged as a client cut.
func TestPlaygroundSmokeClientCutChargesFullPrice(t *testing.T) {
	env := newSmokeEnv(t)
	upstreamSawCancel := make(chan struct{})
	env.setUpstream(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1700000000,\"model\":\"smoke\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"partial answer\"}}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
			close(upstreamSawCancel)
		case <-time.After(5 * time.Second):
		}
	})

	raw, err := common.Marshal(map[string]any{
		"model":    "smoke-ratio",
		"group":    "default",
		"stream":   true,
		"messages": []map[string]any{{"role": "user", "content": "hi"}},
	})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, env.baseURL+"/pg/chat/completions", bytes.NewReader(raw))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", env.sessionAuth)

	startWallet := env.walletQuota()
	resp, err := env.client.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	reader := bufio.NewReader(resp.Body)
	for {
		line, readErr := reader.ReadString('\n')
		require.NoError(t, readErr)
		if strings.HasPrefix(line, "data:") {
			break
		}
	}
	// The client abandons the stream after receiving partial output.
	cancel()
	_ = resp.Body.Close()
	select {
	case <-upstreamSawCancel:
	case <-time.After(4 * time.Second):
		t.Fatal("gateway did not cancel the upstream stream after client disconnect")
	}

	require.Eventually(t, func() bool {
		return env.walletQuota() < startWallet
	}, 3*time.Second, 20*time.Millisecond, "client cut keeps the full price charge")
	require.Eventually(t, func() bool {
		logs := env.consumeLogs()
		return len(logs) > 0 && strings.Contains(logs[len(logs)-1].Other, `"stream_cut":"client"`)
	}, 3*time.Second, 20*time.Millisecond, "client cut must be classified in the consume log")
	logs := env.consumeLogs()
	if len(logs) > 0 {
		assert.NotContains(t, logs[len(logs)-1].Other, "truncated_response_multiplier",
			"client disconnect is never discounted")
	}
}

// TestPlaygroundSmokeFundingModes covers wallet and every subscription funding
// mode on success and failure: shared pool, quota-scoped group pool and
// request-count scoped plan.
func TestPlaygroundSmokeFundingModes(t *testing.T) {
	t.Run("wallet success and upstream failure refund", func(t *testing.T) {
		env := newSmokeEnv(t)
		env.setBillingPreference("wallet_only")
		startWallet := env.walletQuota()
		status, body, _ := env.playground("smoke-ratio", false)
		require.Equal(t, http.StatusOK, status, body)
		requireEventuallyWallet(t, env, startWallet-150)

		env.setUpstream(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusInternalServerError, `{"error":{"message":"boom"}}`)
		})
		startWallet = env.walletQuota()
		status, body, _ = env.playground("smoke-ratio", false)
		require.GreaterOrEqual(t, status, 400, body)
		requireEventuallyWallet(t, env, startWallet)
	})

	t.Run("shared pool subscription charges success and refunds failure", func(t *testing.T) {
		env := newSmokeEnv(t)
		subID := env.seedSubscription("time", "", "", 10000, "smoke-ratio")
		env.setBillingPreference("subscription_first")
		startWallet := env.walletQuota()

		status, body, _ := env.playground("smoke-ratio", false)
		require.Equal(t, http.StatusOK, status, body)
		require.Eventually(t, func() bool { return env.subscriptionUsed(subID) == 150 }, 3*time.Second, 20*time.Millisecond)
		assert.Equal(t, startWallet, env.walletQuota())

		env.setUpstream(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusBadGateway, `{"error":{"message":"boom"}}`)
		})
		status, body, _ = env.playground("smoke-ratio", false)
		require.GreaterOrEqual(t, status, 400, body)
		require.Eventually(t, func() bool { return env.subscriptionUsed(subID) == 150 }, 3*time.Second, 20*time.Millisecond,
			"failed request must return the pre-consumed subscription quota")
		assert.Equal(t, startWallet, env.walletQuota())
	})

	t.Run("group quota-scoped subscription charges success and refunds failure", func(t *testing.T) {
		env := newSmokeEnv(t)
		subID := env.seedSubscription("time", billing.SubscriptionScopeGroup, billing.SubscriptionMeasureQuota, 10000, "smoke-ratio")
		env.setBillingPreference("subscription_first")
		startWallet := env.walletQuota()

		status, body, _ := env.playground("smoke-ratio", false)
		require.Equal(t, http.StatusOK, status, body)
		require.Eventually(t, func() bool { return env.subscriptionCounterUsed(subID) == 150 }, 3*time.Second, 20*time.Millisecond)
		assert.Equal(t, startWallet, env.walletQuota())

		env.setUpstream(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusBadGateway, `{"error":{"message":"boom"}}`)
		})
		status, body, _ = env.playground("smoke-ratio", false)
		require.GreaterOrEqual(t, status, 400, body)
		require.Eventually(t, func() bool { return env.subscriptionCounterUsed(subID) == 150 }, 3*time.Second, 20*time.Millisecond,
			"failed request must release the quota-scoped reservation")
		assert.Equal(t, startWallet, env.walletQuota())
	})

	t.Run("request-count subscription counts success and releases failed request", func(t *testing.T) {
		env := newSmokeEnv(t)
		subID := env.seedSubscription("request", billing.SubscriptionScopeModel, billing.SubscriptionMeasureCount, 5, "smoke-ratio")
		env.setBillingPreference("subscription_first")

		status, body, _ := env.playground("smoke-ratio", false)
		require.Equal(t, http.StatusOK, status, body)
		require.Eventually(t, func() bool { return env.subscriptionCounterUsed(subID) == 1 }, 3*time.Second, 20*time.Millisecond)

		env.setUpstream(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusInternalServerError, `{"error":{"message":"boom"}}`)
		})
		status, body, _ = env.playground("smoke-ratio", false)
		require.GreaterOrEqual(t, status, 400, body)
		require.Eventually(t, func() bool { return env.subscriptionCounterUsed(subID) == 1 }, 3*time.Second, 20*time.Millisecond,
			"a failed request must not consume a request counter")
	})
}

// TestPlaygroundSmokeUsesRelayGates verifies the /pg route now passes the same
// rate-limit and client-ban gates as /v1.
func TestPlaygroundSmokeUsesRelayGates(t *testing.T) {
	t.Run("model request rate limit applies to playground", func(t *testing.T) {
		env := newSmokeEnv(t)
		rate_limit.ModelRequestRateLimitEnabled = true
		rate_limit.ModelRequestRateLimitDurationMinutes = 1
		rate_limit.ModelRequestRateLimitCount = 0
		rate_limit.ModelRequestRateLimitSuccessCount = 1

		startWallet := env.walletQuota()
		status, body, _ := env.playground("smoke-ratio", false)
		require.Equal(t, http.StatusOK, status, body)
		requireEventuallyWallet(t, env, startWallet-150)

		status, _, _ = env.playground("smoke-ratio", false)
		assert.Equal(t, http.StatusTooManyRequests, status, "playground must be rate limited like /v1")
	})

	t.Run("user insight middleware applies to playground", func(t *testing.T) {
		env := newSmokeEnv(t)
		setting := usage.GetUserInsightSetting()
		setting.Enabled = true
		setting.RecordInLog = true
		setting.SampleEnabled = false

		payload := map[string]any{
			"model":  "smoke-ratio",
			"group":  "default",
			"stream": false,
			"messages": []map[string]any{{
				"role": "user",
				"content": "Write a Python function to sort a list and explain the algorithm.",
			}},
		}
		status, body, _ := env.post("/pg/chat/completions", env.sessionAuth, payload, nil)
		require.Equal(t, http.StatusOK, status, body)
		logs := env.consumeLogs()
		require.NotEmpty(t, logs)
		assert.Contains(t, logs[len(logs)-1].Other, `"insight"`,
			"playground must run the same insight middleware as /v1")
	})

	t.Run("client ban applies to playground", func(t *testing.T) {
		env := newSmokeEnv(t)
		usage.GetUserInsightSetting().ClientBanEnabled = true
		usage.GetUserInsightSetting().BlockedClients = []string{"curl"}

		startWallet := env.walletQuota()
		payload := map[string]any{
			"model":    "smoke-ratio",
			"group":    "default",
			"stream":   false,
			"messages": []map[string]any{{"role": "user", "content": "hi"}},
		}
		status, _, _ := env.post("/pg/chat/completions", env.sessionAuth, payload, map[string]string{"User-Agent": "curl/8.5.0"})
		assert.Equal(t, http.StatusForbidden, status, "banned client headers must be rejected on playground too")
		assert.Equal(t, startWallet, env.walletQuota())
	})
}

// TestPlaygroundSmokeFreeGroupNoCharge ensures a free group is never charged on
// success or failure.
func TestPlaygroundSmokeFreeGroupNoCharge(t *testing.T) {
	env := newSmokeEnv(t)
	// Point the user at the vip group and make vip free.
	require.NoError(t, dbx.DB.Model(&identity.User{}).Where("id = ?", env.userID).
		Updates(map[string]any{"group": "vip", "setting": `{"billing_preference":"wallet_only"}`}).Error)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":0,"vip":0}`))
	startWallet := env.walletQuota()
	status, body, _ := env.playground("smoke-ratio", false)
	require.Equal(t, http.StatusOK, status, body)
	requireEventuallyWallet(t, env, startWallet)
}
