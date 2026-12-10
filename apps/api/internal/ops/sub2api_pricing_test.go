package ops

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/internal/billing"
	"github.com/QuantumNous/new-api/internal/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sub2apiPricesFixture = `{"code":0,"data":{"groups":[
 {"id":3,"name":"budget","rate_multiplier":0.1,"models":[{"name":"model","pricing":{"billing_mode":"token","input_price":0.000002,"output_price":0.000008}}]},
 {"id":7,"name":"stable","rate_multiplier":0.5,"models":[
  {"name":"model","pricing":{"billing_mode":"token","input_price":0.000003,"output_price":0.000015,"cache_read_price":0.0000003,"intervals":[
   {"min_tokens":0,"max_tokens":10000,"input_price":0.000003,"output_price":0.000015},
   {"min_tokens":10000,"max_tokens":null,"input_price":0.000006,"output_price":0.00003}]}},
  {"name":"call","pricing":{"billing_mode":"per_request","per_request_price":0.04}},
  {"name":"reasoning-call","pricing":{"billing_mode":"per_request","per_request_price":0.04,"reasoning_effort_multipliers":{"high":2}}},
  {"name":"reasoning-call-tier","pricing":{"billing_mode":"per_request","per_request_price":0.04,"intervals":[{"min_tokens":0,"max_tokens":null,"reasoning_effort_multipliers":{"high":2}}]}},
  {"name":"missing","pricing":{"billing_mode":"token","input_price":null,"output_price":0.000008}},
  {"name":"image","pricing":{"billing_mode":"image","image_output_price":0.08}},
  {"name":"timed","pricing":{"billing_mode":"token","input_price":0.000003,"output_price":0.000015},"time_pricing":{"timezone":"UTC","periods":[]}}
 ]}
]}}`

func TestSub2APIPricesKeepSelectedGroupRatesAndContextTiers(t *testing.T) {
	converted, err := convertSub2APIPrices([]byte(sub2apiPricesFixture), "7")
	require.NoError(t, err)
	expressions := valueMap(converted[billing.BillingExprField])
	modes := valueMap(converted[billing.BillingModeField])
	encoded, err := common.Marshal(map[string]any{
		billing.BillingExprField: expressions["model"], billing.BillingModeField: modes["model"],
		"enable_groups":     valueMap(converted["enable_groups"])["model"],
		"model_group_ratio": valueMap(converted["model_group_ratio"])["model"],
	})
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, common.Unmarshal(encoded, &fields))
	expr, ok := modelExpr(fields)
	require.True(t, ok)
	rate, groups, ambiguous := upstreamGroupMultiplier(fields, nil)
	assert.Equal(t, 0.5, rate)
	assert.Equal(t, []string{"stable"}, groups)
	assert.False(t, ambiguous)
	baseCost := evalUsd(expr, 10000)
	longCost := evalUsd(expr, 10001)
	require.NotNil(t, baseCost)
	require.NotNil(t, longCost)
	assert.InDelta(t, (10000*3+2500*15)/1e6*0.5, *baseCost*rate, 1e-12)
	assert.InDelta(t, (10001*6+2500*30)/1e6*0.5, *longCost*rate, 1e-12)
	assert.Contains(t, expr, "cr * 0.3")
	callCost := evalUsd(expressions["call"].(string), 1000)
	require.NotNil(t, callCost)
	assert.InDelta(t, 0.04, *callCost, 1e-12)
	assert.NotContains(t, expressions, "missing")
	assert.NotContains(t, expressions, "image")
	assert.NotContains(t, expressions, "timed")
	assert.NotContains(t, expressions, "reasoning-call", "per-request reasoning multipliers cannot become a fixed base price")
	assert.NotContains(t, expressions, "reasoning-call-tier")
}

func TestSub2APIPricesDoNotGuessAGroupOrAcceptFailedCatalogues(t *testing.T) {
	for _, group := range []string{"", "999"} {
		_, err := convertSub2APIPrices([]byte(sub2apiPricesFixture), group)
		require.ErrorContains(t, err, "upstream group is unknown")
	}
	for _, body := range []string{`<html>SPA</html>`, `{"code":401}`, `{"data":{"groups":[]}}`} {
		_, err := convertSub2APIPrices([]byte(body), "7")
		require.Error(t, err)
	}
}

func TestSub2APIPricesRequireAGroupEvenWhenOnlyOnePublicGroupIsVisible(t *testing.T) {
	body := []byte(`{"code":0,"data":{"groups":[{"id":3,"name":"public","rate_multiplier":0.1,"models":[{"name":"model","pricing":{"billing_mode":"token","input_price":0.000002,"output_price":0.000008}}]}]}}`)
	_, err := convertSub2APIPrices(body, "")
	require.ErrorContains(t, err, "upstream group is unknown")
	_, err = convertSub2APIPrices(body, "3")
	require.NoError(t, err)
}

func TestSub2APIPricesKeepEqualCacheWriteTTLsAndRejectDistinctRates(t *testing.T) {
	body := []byte(`{"code":0,"data":{"groups":[{"id":7,"name":"stable","rate_multiplier":1,"models":[
 {"name":"cache-5m","pricing":{"billing_mode":"token","input_price":0.000003,"output_price":0.000015,"cache_write_price":0.00000375}},
 {"name":"cache-base","pricing":{"billing_mode":"token","input_price":0.000003,"output_price":0.000015,"cache_write_price":0.00000375,"cache_write_1h_price":0.00000375,"cache_write_12h_price":0.00000375}},
 {"name":"cache-tier","pricing":{"billing_mode":"token","input_price":0.000003,"output_price":0.000015,"cache_write_price":0.00000375,"cache_write_1h_price":0.00000375,"cache_write_12h_price":0.00000375,"intervals":[
  {"min_tokens":0,"max_tokens":10000,"cache_write_multiplier":2},
  {"min_tokens":10000,"max_tokens":20000,"cache_write_price":0.000009,"cache_write_multiplier":3},
  {"min_tokens":20000,"max_tokens":null,"cache_write_price":0.000011,"cache_write_1h_price":0.000011,"cache_write_12h_price":0.000011,"cache_write_multiplier":4}]}},
 {"name":"cache-1h-base","pricing":{"billing_mode":"token","input_price":0.000003,"output_price":0.000015,"cache_write_price":0.00000375,"cache_write_1h_price":0.000006}},
 {"name":"cache-1h-tier","pricing":{"billing_mode":"token","input_price":0.000003,"output_price":0.000015,"cache_write_price":0.00000375,"intervals":[{"min_tokens":0,"max_tokens":null,"cache_write_1h_price":0.000006}]}},
 {"name":"cache-12h-base","pricing":{"billing_mode":"token","input_price":0.000003,"output_price":0.000015,"cache_write_price":0.00000375,"cache_write_12h_price":0}},
 {"name":"cache-12h-tier","pricing":{"billing_mode":"token","input_price":0.000003,"output_price":0.000015,"cache_write_price":0.00000375,"intervals":[{"min_tokens":0,"max_tokens":null,"cache_write_12h_price":0.000018}]}}
]}]}}`)
	converted, err := convertSub2APIPrices(body, "7")
	require.NoError(t, err)
	expressions := valueMap(converted[billing.BillingExprField])
	for _, model := range []string{"cache-1h-base", "cache-1h-tier", "cache-12h-base", "cache-12h-tier"} {
		assert.NotContains(t, expressions, model, "distinct TTL rates cannot be quoted from aggregate cache-write samples")
	}
	for _, tc := range []struct {
		name, model string
		contextLen  float64
		writeRate   float64
	}{
		{"five-minute prices", "cache-5m", 10000, 3.75},
		{"equal base prices", "cache-base", 10000, 3.75},
		{"tier multiplier", "cache-tier", 10000, 7.5},
		{"generic tier absolute applies to both TTLs", "cache-tier", 10001, 9},
		{"equal TTL tier absolutes", "cache-tier", 20001, 11},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expr, ok := expressions[tc.model].(string)
			require.True(t, ok)
			cost := evalUsdWithTokens(expr, 1000, 200, int(tc.contextLen), 0, 300, true)
			require.NotNil(t, cost)
			assert.InDelta(t, (1000*3+200*15+300*tc.writeRate)/1e6, *cost, 1e-12)
		})
	}
}

func TestSub2APIPriceRejectsMalformedOrIncompleteSchedules(t *testing.T) {
	for _, body := range []string{
		`{"billing_mode":"token","input_price":-1,"output_price":0.00001}`,
		`{"billing_mode":"token","input_price":-1,"output_price":0.00001,"intervals":[{"input_multiplier":-1}]}`,
		`{"billing_mode":"token","input_price":0.00001,"output_price":0.00001,"intervals":[{"input_multiplier":-1}]}`,
		`{"billing_mode":"token","input_price":1e300,"output_price":0.00001,"intervals":[{"input_multiplier":1e300}]}`,
		`{"billing_mode":"per_request","per_request_price":1e308}`,
		`{"billing_mode":"token","input_price":null,"output_price":0.00001}`,
		`{"billing_mode":"token","input_price":0.00001,"output_price":0.00001,"intervals":[{"min_tokens":0,"max_tokens":10000}]}`,
		`{"billing_mode":"token","input_price":0.00001,"output_price":0.00001,"intervals":[{"min_tokens":500,"max_tokens":null}]}`,
	} {
		var price sub2apiPrice
		require.NoError(t, common.Unmarshal([]byte(body), &price))
		_, err := sub2apiPriceExpression(price)
		require.Error(t, err)
	}
}

func TestSub2APIPricesDoNotFlattenTokenSurcharges(t *testing.T) {
	for _, surcharge := range []string{
		`"image_input_price":0`,
		`"image_output_price":0.08`,
		`"reasoning_effort_multipliers":{"high":2}`,
		`"per_request_price":0.04`,
		`"intervals":[{"min_tokens":0,"max_tokens":null,"image_input_price":0}]`,
		`"intervals":[{"min_tokens":0,"max_tokens":null,"image_output_price":0.08}]`,
		`"intervals":[{"min_tokens":0,"max_tokens":null,"reasoning_effort_multipliers":{"high":2}}]`,
		`"intervals":[{"min_tokens":0,"max_tokens":null,"per_request_price":0.04}]`,
	} {
		body := fmt.Sprintf(`{"code":0,"data":{"groups":[{"id":7,"name":"stable","rate_multiplier":1,"models":[
 {"name":"token","pricing":{"billing_mode":"token","input_price":0.000003,"output_price":0.000015,%s}},
 {"name":"call","pricing":{"billing_mode":"per_request","per_request_price":0.04}}
]}]}}`, surcharge)
		converted, err := convertSub2APIPrices([]byte(body), "7")
		require.NoError(t, err)
		expressions := valueMap(converted[billing.BillingExprField])
		assert.NotContains(t, expressions, "token", surcharge)
		assert.Contains(t, expressions, "call")
	}
}

func TestSub2APIPriceRejectsNonFiniteValuesAndMultipliers(t *testing.T) {
	for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		t.Run(strconv.FormatFloat(value, 'g', -1, 64), func(t *testing.T) {
			input, output := 0.000002, 0.000008
			for _, price := range []sub2apiPrice{
				{Mode: "token", Input: &value, Output: &output},
				{Mode: "token", Input: &input, Output: &output, Intervals: []sub2apiPriceInterval{{InputMultiplier: &value}}},
				{Mode: "per_request", PerRequest: &value},
			} {
				_, err := sub2apiPriceExpression(price)
				require.Error(t, err)
			}
		})
	}
	for _, value := range []string{"-1", "1e309", `"NaN"`, `"Infinity"`} {
		body := strings.Replace(sub2apiPricesFixture, `"rate_multiplier":0.5`, `"rate_multiplier":`+value, 1)
		_, err := convertSub2APIPrices([]byte(body), "7")
		require.Error(t, err)
	}
}
