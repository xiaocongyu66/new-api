package ops

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/internal/billing"
	channel "github.com/QuantumNous/new-api/internal/catalog"
	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/upstreamfetch"
)

type sub2apiPrice struct {
	Mode          string                 `json:"billing_mode"`
	Input         *float64               `json:"input_price"`
	Output        *float64               `json:"output_price"`
	CacheRead     *float64               `json:"cache_read_price"`
	CacheWrite    *float64               `json:"cache_write_price"`
	CacheWrite1h  *float64               `json:"cache_write_1h_price"`
	CacheWrite12h *float64               `json:"cache_write_12h_price"`
	ImageInput    *float64               `json:"image_input_price"`
	ImageOutput   *float64               `json:"image_output_price"`
	Reasoning     map[string]float64     `json:"reasoning_effort_multipliers"`
	PerRequest    *float64               `json:"per_request_price"`
	Intervals     []sub2apiPriceInterval `json:"intervals"`
}

type sub2apiPriceInterval struct {
	Min                  int64              `json:"min_tokens"`
	Max                  *int64             `json:"max_tokens"`
	Input                *float64           `json:"input_price"`
	Output               *float64           `json:"output_price"`
	CacheRead            *float64           `json:"cache_read_price"`
	CacheWrite           *float64           `json:"cache_write_price"`
	CacheWrite1h         *float64           `json:"cache_write_1h_price"`
	CacheWrite12h        *float64           `json:"cache_write_12h_price"`
	ImageInput           *float64           `json:"image_input_price"`
	ImageOutput          *float64           `json:"image_output_price"`
	Reasoning            map[string]float64 `json:"reasoning_effort_multipliers"`
	PerRequest           *float64           `json:"per_request_price"`
	InputMultiplier      *float64           `json:"input_multiplier"`
	OutputMultiplier     *float64           `json:"output_multiplier"`
	CacheReadMultiplier  *float64           `json:"cache_read_multiplier"`
	CacheWriteMultiplier *float64           `json:"cache_write_multiplier"`
}

// Published groups are separate products, even when their model names match.
// Reuse the channel's upstream group selection instead of choosing the first
// or cheapest public price and presenting it as the channel's actual cost.
func fetchSub2APIPrices(ctx context.Context, base string, channelID, timeoutSeconds int) (map[string]any, error) {
	origin, err := channel.UpstreamAccountOrigin(base)
	if err != nil {
		return nil, err
	}
	body, err := upstreamfetch.Get(ctx, origin+"/api/v1/model-plaza", time.Duration(timeoutSeconds)*time.Second, maxRatioConfigBytes, nil)
	if err != nil {
		return nil, fmt.Errorf("sub2api model-plaza: %w", err)
	}
	groupID := ""
	if channelID > 0 {
		ch, err := channel.GetChannelById(channelID, false)
		if err != nil {
			return nil, fmt.Errorf("failed to read channel upstream group")
		}
		groupID = strings.TrimSpace(ch.GetOtherSettings().JKGroupID)
	}
	return convertSub2APIPrices(body, groupID)
}

func convertSub2APIPrices(body []byte, groupID string) (map[string]any, error) {
	type plazaGroup struct {
		ID       int64    `json:"id"`
		Name     string   `json:"name"`
		Rate     *float64 `json:"rate_multiplier"`
		UserRate *float64 `json:"user_rate_multiplier"`
		Peak     bool     `json:"peak_rate_enabled"`
		Models   []struct {
			Name             string        `json:"name"`
			Pricing          *sub2apiPrice `json:"pricing"`
			LongContextBasis string        `json:"long_context_basis"`
			TimePricing      any           `json:"time_pricing"`
		} `json:"models"`
	}
	var doc struct {
		Code *int `json:"code"`
		Data struct {
			Groups []plazaGroup `json:"groups"`
		} `json:"data"`
	}
	if err := common.Unmarshal(body, &doc); err != nil || doc.Code == nil || *doc.Code != 0 || len(doc.Data.Groups) == 0 {
		return nil, fmt.Errorf("sub2api model-plaza returned no successful price catalogue")
	}
	groupID = strings.TrimSpace(groupID)
	var selected *plazaGroup
	ids := make([]string, 0, len(doc.Data.Groups))
	for i := range doc.Data.Groups {
		group := &doc.Data.Groups[i]
		id := strconv.FormatInt(group.ID, 10)
		ids = append(ids, id)
		if group.ID > 0 && id == groupID {
			selected = group
		}
	}
	if selected == nil {
		return nil, fmt.Errorf("sub2api upstream group is unknown; set channel jk_group_id to its actual group (available IDs: %s)", strings.Join(ids, ", "))
	}
	if selected.Peak {
		return nil, fmt.Errorf("sub2api group has peak pricing; a single published price is not an exact cost")
	}
	rate := selected.Rate
	if selected.UserRate != nil {
		rate = selected.UserRate
	}
	if rate == nil || !isValidNonNegativeCost(*rate) {
		return nil, fmt.Errorf("sub2api group has no valid rate multiplier")
	}
	expressions := make(map[string]any)
	modes := make(map[string]any)
	groups := make(map[string]any)
	ratios := make(map[string]any)
	for _, model := range selected.Models {
		if model.Pricing == nil || strings.TrimSpace(model.Name) == "" || model.TimePricing != nil || model.LongContextBasis == "marginal" {
			continue
		}
		expr, err := sub2apiPriceExpression(*model.Pricing)
		if err != nil {
			continue
		}
		// Duplicate names in different platforms cannot share one exact quote.
		if existing, ok := expressions[model.Name]; ok && existing != expr {
			return nil, fmt.Errorf("sub2api model %q has conflicting platform prices", model.Name)
		}
		expressions[model.Name] = expr
		modes[model.Name] = billing.BillingModeTieredExpr
		groups[model.Name] = []string{selected.Name}
		ratios[model.Name] = map[string]any{selected.Name: *rate}
	}
	if len(expressions) == 0 {
		return nil, fmt.Errorf("sub2api group has no supported token or per-request prices")
	}
	return map[string]any{
		billing.BillingExprField: expressions,
		billing.BillingModeField: modes,
		"enable_groups":          groups,
		"model_group_ratio":      ratios,
	}, nil
}

// Dollar-per-token fields become dollar-per-million expression coefficients.
// Missing and invalid fields remain unpriced instead of becoming free.
func sub2apiPriceExpression(price sub2apiPrice) (string, error) {
	if price.Mode != "token" && price.Mode != "per_request" {
		return "", fmt.Errorf("unsupported sub2api billing mode")
	}
	if len(price.Reasoning) > 0 {
		return "", fmt.Errorf("unsupported sub2api reasoning effort multipliers")
	}
	if price.Mode == "token" && (price.ImageInput != nil || price.ImageOutput != nil || price.PerRequest != nil) {
		return "", fmt.Errorf("unsupported sub2api token price surcharges")
	}
	intervals := append([]sub2apiPriceInterval(nil), price.Intervals...)
	if len(intervals) == 0 {
		intervals = []sub2apiPriceInterval{{}}
	}
	sort.SliceStable(intervals, func(i, j int) bool { return intervals[i].Min < intervals[j].Min })
	parts := make([]string, 0, len(intervals))
	previous := int64(0)
	for i, interval := range intervals {
		if len(interval.Reasoning) > 0 {
			return "", fmt.Errorf("unsupported sub2api reasoning effort multipliers")
		}
		if price.Mode == "token" && (interval.ImageInput != nil || interval.ImageOutput != nil || interval.PerRequest != nil) {
			return "", fmt.Errorf("unsupported sub2api token price surcharges")
		}
		if interval.Min != previous || (interval.Max != nil && *interval.Max <= interval.Min) {
			return "", fmt.Errorf("unsupported sub2api price intervals")
		}
		if i < len(intervals)-1 && interval.Max == nil {
			return "", fmt.Errorf("open sub2api interval before final tier")
		}
		if interval.Max != nil {
			previous = *interval.Max
		}
		var expr string
		if price.Mode == "per_request" {
			value := interval.PerRequest
			if value == nil {
				value = price.PerRequest
			}
			if value == nil || !isValidNonNegativeCost(*value) {
				return "", fmt.Errorf("missing per-request price")
			}
			if !isValidNonNegativeCost(*value * 1_000_000) {
				return "", fmt.Errorf("invalid per-request price")
			}
			expr = fmt.Sprintf("fixed(%g)", *value)
		} else {
			cacheWrite, err := resolveSub2APIRate(interval.CacheWrite, interval.CacheWriteMultiplier, price.CacheWrite)
			if err != nil {
				return "", err
			}
			cacheWrite1hPrice := interval.CacheWrite1h
			if cacheWrite1hPrice == nil {
				cacheWrite1hPrice = interval.CacheWrite
			}
			cacheWrite1h, err := resolveSub2APIRate(cacheWrite1hPrice, interval.CacheWriteMultiplier, price.CacheWrite1h)
			if err != nil {
				return "", err
			}
			if cacheWrite1h != nil && (cacheWrite == nil || *cacheWrite1h != *cacheWrite) {
				return "", fmt.Errorf("sub2api 1-hour cache-write price differs from generic price")
			}
			var cacheWrite12h *float64
			if interval.CacheWrite12h != nil {
				cacheWrite12h, err = resolveSub2APIRate(interval.CacheWrite12h, nil, nil)
			} else if price.CacheWrite12h != nil {
				if interval.CacheWrite != nil {
					cacheWrite12h, err = resolveSub2APIRate(interval.CacheWrite, nil, nil)
				} else {
					cacheWrite12h, err = resolveSub2APIRate(nil, interval.CacheWriteMultiplier, price.CacheWrite12h)
				}
			}
			if err != nil {
				return "", err
			}
			if cacheWrite12h != nil && (cacheWrite == nil || *cacheWrite12h != *cacheWrite) {
				return "", fmt.Errorf("sub2api 12-hour cache-write price differs from generic price")
			}
			fields := []struct {
				variable                   string
				base, absolute, multiplier *float64
				required                   bool
			}{
				{"p", price.Input, interval.Input, interval.InputMultiplier, true},
				{"c", price.Output, interval.Output, interval.OutputMultiplier, true},
				{"cr", price.CacheRead, interval.CacheRead, interval.CacheReadMultiplier, false},
				{"cc", nil, cacheWrite, nil, false},
			}
			terms := make([]string, 0, len(fields))
			for _, field := range fields {
				value := field.absolute
				if value == nil {
					value = field.base
				}
				if value == nil {
					if field.required {
						return "", fmt.Errorf("missing token price")
					}
					continue
				}
				if !isValidNonNegativeCost(*value) {
					return "", fmt.Errorf("invalid token price")
				}
				coefficient := *value
				if field.absolute == nil && field.multiplier != nil {
					if !isValidNonNegativeCost(*field.multiplier) {
						return "", fmt.Errorf("invalid token price multiplier")
					}
					coefficient *= *field.multiplier
				}
				coefficient *= 1_000_000
				if !isValidNonNegativeCost(coefficient) {
					return "", fmt.Errorf("invalid token price")
				}
				terms = append(terms, fmt.Sprintf("%s * %g", field.variable, coefficient))
			}
			expr = strings.Join(terms, " + ")
		}
		term := fmt.Sprintf("tier(\"sub2api-%d\", %s)", i, expr)
		if interval.Max != nil {
			term = fmt.Sprintf("len <= %d ? %s : ", *interval.Max, term)
		} else if i != len(intervals)-1 {
			return "", fmt.Errorf("invalid sub2api tier")
		}
		parts = append(parts, term)
	}
	if intervals[len(intervals)-1].Max != nil {
		return "", fmt.Errorf("sub2api price has no final unbounded tier")
	}
	return strings.Join(parts, ""), nil
}

// resolveSub2APIRate matches the upstream editor's absolute-price-or-multiplied-base rule.
func resolveSub2APIRate(absolute, multiplier, base *float64) (*float64, error) {
	if absolute != nil {
		if !isValidNonNegativeCost(*absolute) {
			return nil, fmt.Errorf("invalid token price")
		}
		return absolute, nil
	}
	if base == nil {
		return nil, nil
	}
	if !isValidNonNegativeCost(*base) {
		return nil, fmt.Errorf("invalid token price")
	}
	factor := 1.0
	if multiplier != nil {
		if !isValidNonNegativeCost(*multiplier) {
			return nil, fmt.Errorf("invalid token price multiplier")
		}
		factor = *multiplier
	}
	resolved := *base * factor
	if !isValidNonNegativeCost(resolved) {
		return nil, fmt.Errorf("invalid token price")
	}
	return &resolved, nil
}
