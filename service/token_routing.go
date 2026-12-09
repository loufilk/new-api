package service

import (
	"cmp"
	"context"
	"math"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
	"github.com/gin-gonic/gin"
)

const tokenRoutingAttemptsKey = "token_routing_attempts"

type tokenRoutingAttempts struct {
	groups   map[string]bool
	channels map[int]bool
}

func tokenRoutingState(c *gin.Context) *tokenRoutingAttempts {
	if value, ok := c.Get(tokenRoutingAttemptsKey); ok {
		return value.(*tokenRoutingAttempts)
	}
	state := &tokenRoutingAttempts{groups: map[string]bool{}, channels: map[int]bool{}}
	c.Set(tokenRoutingAttemptsKey, state)
	return state
}

func tokenRoutingEnabled(c *gin.Context) bool {
	return common.GetContextKeyBool(c, constant.ContextKeyTokenSmartRouting) || common.GetContextKeyBool(c, constant.ContextKeyTokenNoRetryWithinGroup)
}

func tokenRoutingGroups(c *gin.Context, tokenGroup string) []string {
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	if common.GetContextKeyBool(c, constant.ContextKeyTokenSmartRouting) || tokenGroup == "auto" {
		return GetRequestAutoGroups(c, userGroup)
	}
	if tokenGroup == "" {
		tokenGroup = userGroup
	}
	if model.IsExclusiveGroup(tokenGroup) {
		if c.Request == nil || ValidateTokenGroupForUser(c.Request.Context(), c.GetInt("id"), userGroup, tokenGroup) != nil {
			return nil
		}
	} else if tokenGroup == "" || !IsUserSelectableGroup(userGroup, tokenGroup) {
		return nil
	}
	return []string{tokenGroup}
}

// RelayRetryBudget preserves the per-group legacy budget. Auto selection resets
// that counter between groups, so even a zero per-group budget needs one outer
// retry slot to advance. Explicit one-attempt-per-group routing instead uses
// the finite authorized group list as its entire budget.
func RelayRetryBudget(c *gin.Context) int {
	if !common.GetContextKeyBool(c, constant.ContextKeyTokenNoRetryWithinGroup) {
		if !tokenRoutingEnabled(c) && common.RetryTimes == 0 &&
			common.GetContextKeyString(c, constant.ContextKeyTokenGroup) == "auto" &&
			common.GetContextKeyBool(c, constant.ContextKeyTokenCrossGroupRetry) &&
			len(tokenRoutingGroups(c, "auto")) > 1 {
			if _, pinned, _ := GetChannelConstraints(c).ResolvedPin(); !pinned {
				return 1
			}
		}
		return common.RetryTimes
	}
	return max(0, len(tokenRoutingGroups(c, common.GetContextKeyString(c, constant.ContextKeyTokenGroup)))-1)
}

// TokenRoutingRetryAvailable is only an additional restriction. It never makes
// an unsafe, canceled, already-streaming, pinned or unknown-delivery error safe.
func TokenRoutingRetryAvailable(c *gin.Context) bool {
	legacyCrossGroupRetry := !tokenRoutingEnabled(c) &&
		common.GetContextKeyString(c, constant.ContextKeyTokenGroup) == "auto" &&
		common.GetContextKeyBool(c, constant.ContextKeyTokenCrossGroupRetry)
	if !tokenRoutingEnabled(c) && !legacyCrossGroupRetry {
		return true
	}
	// A selected alternative is not permission to replay after downstream output
	// or a canceled client. This also protects task and websocket entry points.
	if c.Request != nil && c.Request.Context().Err() != nil || c.Writer != nil && c.Writer.Written() {
		return false
	}
	// A pinned continuation can only retry the same channel. A different
	// channel in the pool is neither needed nor permission for a replay.
	if pin, ok, _ := GetChannelConstraints(c).ResolvedPin(); ok {
		if pin.RetryMode == dto.PinRetrySingleAttempt {
			return false
		}
		return !common.GetContextKeyBool(c, constant.ContextKeyTokenNoRetryWithinGroup)
	}
	groups := tokenRoutingGroups(c, common.GetContextKeyString(c, constant.ContextKeyTokenGroup))
	if legacyCrossGroupRetry {
		index, _ := common.GetContextKeyType[int](c, constant.ContextKeyAutoGroupIndex)
		if index < 0 || index >= len(groups) {
			return false
		}
		groups = groups[index:]
	}
	state := tokenRoutingState(c)
	if common.GetContextKeyBool(c, constant.ContextKeyTokenNoRetryWithinGroup) {
		groups = slices.DeleteFunc(slices.Clone(groups), func(g string) bool { return state.groups[g] })
	}
	if len(groups) == 0 || c.Request == nil {
		return false
	}
	// Only count groups that can actually serve this model and protocol. An
	// unrelated authorized group must not replace the last upstream error with
	// a synthetic model-not-found on a futile extra selection.
	guard, err := model.BeginRequestGroupConfigRead(c)
	if err != nil {
		return false
	}
	defer guard.Close()
	candidates, err := model.GetTokenRoutingCandidates(c.Request.Context(), groups, common.GetContextKeyString(c, constant.ContextKeyOriginalModel), GetChannelConstraints(c).Filters)
	if err != nil || guard.Finish() != nil {
		return false
	}
	return slices.ContainsFunc(candidates, func(r model.RoutingCandidate) bool { return !state.channels[r.Channel.Id] })
}

func markTokenRoutingAttempt(c *gin.Context, channelID int) {
	if !tokenRoutingEnabled(c) {
		return
	}
	state := tokenRoutingState(c)
	group := common.GetContextKeyString(c, constant.ContextKeyAutoGroup)
	if group == "" {
		group = common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	}
	state.groups[group] = true
	state.channels[channelID] = true
}

type scoredTokenRoute struct {
	candidate             model.RoutingCandidate
	success, price, speed float64
	score                 int
}

func selectTokenRoutingChannel(param *RetryParam) (*model.Channel, string, error) {
	c := param.Ctx
	groups := tokenRoutingGroups(c, param.TokenGroup)
	state := tokenRoutingState(c)
	noRetry := common.GetContextKeyBool(c, constant.ContextKeyTokenNoRetryWithinGroup)
	if noRetry {
		groups = slices.DeleteFunc(slices.Clone(groups), func(g string) bool { return state.groups[g] })
	}
	candidates, err := model.GetTokenRoutingCandidates(c.Request.Context(), groups, param.ModelName, GetChannelConstraints(c).Filters)
	if err != nil {
		return nil, "", err
	}
	candidates = slices.DeleteFunc(candidates, func(r model.RoutingCandidate) bool { return state.channels[r.Channel.Id] })
	// Preserve administrator priority tiers within each group. A lower-priority
	// channel becomes eligible only after the higher tier has been attempted.
	priorities := map[string]int64{}
	for _, r := range candidates {
		if p, ok := priorities[r.Group]; !ok || r.Channel.GetPriority() > p {
			priorities[r.Group] = r.Channel.GetPriority()
		}
	}
	candidates = slices.DeleteFunc(candidates, func(r model.RoutingCandidate) bool { return r.Channel.GetPriority() != priorities[r.Group] })
	if len(candidates) == 0 {
		return nil, "", nil
	}
	smart := common.GetContextKeyBool(c, constant.ContextKeyTokenSmartRouting)
	selected := model.RoutingCandidate{}
	if !smart {
		// Manual mode preserves the user's exact order; no sorting by price/health.
		for _, group := range groups {
			choices := make([]model.RoutingCandidate, 0)
			for _, r := range candidates {
				if r.Group == group {
					choices = append(choices, r)
				}
			}
			if len(choices) == 0 {
				continue
			}
			selected = weightedTokenRoute(choices)
			break
		}
	} else {
		metrics := []model.TokenRoutingMetric(nil)
		if perf_metrics_setting.GetSetting().Enabled {
			// Telemetry is advisory, never an authorization source. Missing history
			// uses neutral priors; a metrics-store outage cannot grant another group.
			metricCtx, cancel := context.WithTimeout(c.Request.Context(), 100*time.Millisecond)
			metrics, _ = model.GetTokenRoutingMetrics(metricCtx, param.ModelName, groups)
			cancel()
		}
		selected, err = rankTokenRoutes(c, candidates, metrics)
		if err != nil {
			return nil, "", err
		}
	}
	if selected.Channel != nil {
		common.SetContextKey(c, constant.ContextKeyAutoGroup, selected.Group)
	}
	return selected.Channel, selected.Group, nil
}

func weightedTokenRoute(routes []model.RoutingCandidate) model.RoutingCandidate {
	// Use a floating draw to avoid overflow in administrator-provided weights.
	total := float64(0)
	for _, r := range routes {
		total += float64(max(r.Channel.GetWeight(), 0)) + 1
	}
	draw := float64(common.GetRandomInt(1_000_000)) / 1_000_000 * total
	for _, r := range routes {
		draw -= float64(max(r.Channel.GetWeight(), 0)) + 1
		if draw < 0 {
			return r
		}
	}
	return routes[len(routes)-1]
}

func rankTokenRoutes(c *gin.Context, candidates []model.RoutingCandidate, metrics []model.TokenRoutingMetric) (model.RoutingCandidate, error) {
	type routeID struct {
		channel int
		group   string
	}
	stats := make(map[routeID]*model.TokenRoutingMetric, len(metrics))
	for i := range metrics {
		m := &metrics[i]
		stats[routeID{m.ChannelID, m.Group}] = m
	}
	routes := make([]scoredTokenRoute, 0, len(candidates))
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	policy, err := model.GetRequestUserGroupPricing(c, c.GetInt("id"), userGroup)
	if err != nil {
		return model.RoutingCandidate{}, err
	}
	prices := make(map[string]float64)
	var missing model.TokenRoutingMetric
	for _, r := range candidates {
		m := stats[routeID{r.Channel.Id, r.Group}]
		if m == nil {
			m = &missing
		}
		success := (float64(max(0, m.SuccessCount)) + 1) / (float64(max(0, m.RequestCount)) + 2)
		speed := math.Inf(1)
		if m.SuccessCount > 0 && m.TotalLatencyMs > 0 {
			speed = float64(m.TotalLatencyMs) / float64(m.SuccessCount)
		}
		price, known := prices[r.Group]
		if !known {
			price = policy.ResolveGroupRatio(userGroup, r.Group).GroupRatio
			prices[r.Group] = price
		}
		if price < 0 || math.IsNaN(price) || math.IsInf(price, 0) {
			continue
		}
		routes = append(routes, scoredTokenRoute{candidate: r, success: success, price: price, speed: speed})
	}
	if len(routes) == 0 {
		return model.RoutingCandidate{}, nil
	}
	return selectScoredTokenRoute(routes, common.GetContextKeyString(c, constant.ContextKeyTokenRoutingStrategy)), nil
}

// Auto compares the counts of strictly better peers on three independent axes.
// Integer tenths preserve exact 50/30/20 ties regardless of input order.
func addTokenRouteRank(routes []scoredTokenRoute, weight int, value func(scoredTokenRoute) float64) {
	slices.SortFunc(routes, func(a, b scoredTokenRoute) int { return cmp.Compare(value(a), value(b)) })
	rank := 0
	for i := range routes {
		if i > 0 && value(routes[i]) != value(routes[i-1]) {
			rank = i
		}
		routes[i].score += weight * rank
	}
}

func selectScoredTokenRoute(routes []scoredTokenRoute, strategy string) model.RoutingCandidate {
	switch strategy {
	case "success_rate", "price", "speed":
	default:
		addTokenRouteRank(routes, 5, func(r scoredTokenRoute) float64 { return -r.success })
		addTokenRouteRank(routes, 3, func(r scoredTokenRoute) float64 { return r.price })
		addTokenRouteRank(routes, 2, func(r scoredTokenRoute) float64 { return r.speed })
	}
	compare := func(a, b scoredTokenRoute) int {
		var primary int
		switch strategy {
		case "success_rate":
			primary = cmp.Compare(b.success, a.success)
		case "price":
			primary = cmp.Compare(a.price, b.price)
		case "speed":
			primary = cmp.Compare(a.speed, b.speed)
		default:
			primary = cmp.Compare(a.score, b.score)
		}
		return cmp.Or(primary, cmp.Compare(b.success, a.success), cmp.Compare(a.price, b.price), cmp.Compare(a.speed, b.speed), cmp.Compare(a.candidate.Group, b.candidate.Group))
	}
	best := slices.MinFunc(routes, compare)
	ties := []model.RoutingCandidate{}
	for _, r := range routes {
		if compare(r, best) == 0 {
			ties = append(ties, r.candidate)
		}
	}
	// Retain the original order of the weighted draw within the winning group.
	slices.SortFunc(ties, func(a, b model.RoutingCandidate) int { return cmp.Compare(a.Channel.Id, b.Channel.Id) })
	return weightedTokenRoute(ties)
}

func recordTokenRoutingOutcome(c *gin.Context, info *relaycommon.RelayInfo, apiErr *types.NewAPIError) {
	if c == nil || c.Request == nil || model.DB == nil || !perf_metrics_setting.GetSetting().Enabled {
		return
	}
	state := RequestPolicy(c)
	if state.RoutingOutcomeRecorded || state.AttemptChannelID <= 0 {
		return
	}
	state.RoutingOutcomeRecorded = true
	outcome := perfmetrics.ClassifyRelayOutcome(c.Request.Context(), info, apiErr)
	if outcome == perfmetrics.OutcomeIgnored {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 100*time.Millisecond)
	defer cancel()
	// A failed observation must never change request delivery or financial state.
	_ = model.RecordTokenRoutingMetric(ctx, state.AttemptChannelID, common.GetContextKeyString(c, constant.ContextKeyOriginalModel), state.SelectedGroup, outcome == perfmetrics.OutcomeSuccess, time.Since(state.AttemptStartedAt))
}
