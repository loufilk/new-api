//go:build enterprise_lane_lab

package router

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type laneMatchedEvent struct {
	Sequence        int    `json:"sequence"`
	RequestID       string `json:"request_id"`
	Status          int    `json:"status"`
	Error           string `json:"error,omitempty"`
	ScheduleUS      int64  `json:"schedule_delay_us"`
	FirstContentUS  int64  `json:"first_content_us"`
	CompleteUS      int64  `json:"complete_us"`
	UpstreamFirstUS int64  `json:"upstream_first_us"`
	UpstreamCalls   int    `json:"upstream_calls"`
	Content         bool   `json:"content"`
	Done            bool   `json:"done"`
	Lane            string `json:"lane"`
	OwnerState      string `json:"owner_state"`
	Actual          int    `json:"actual"`
	LogCount        int    `json:"log_count"`
}

// TestEnterpriseLaneMatchedHTTPPostgres is opt-in, destructive only to an empty
// loopback enterprise_lane_* fixture. Each process runs ONE manifest/rate;
// same-binary 16/32 comparisons must retain all other runner settings. This is
// the tagged single-Key laboratory path, not ordinary or sitewide admission.
func TestEnterpriseLaneMatchedHTTPPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_ENTERPRISE_LANE_MATCHED_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires empty isolated enterprise_lane_* PostgreSQL fixture")
	}
	number := func(key string, fallback, low, high int) int {
		t.Helper()
		raw := os.Getenv(key)
		if raw == "" {
			return fallback
		}
		n, err := strconv.Atoi(raw)
		require.NoError(t, err)
		require.GreaterOrEqual(t, n, low)
		require.LessOrEqual(t, n, high)
		return n
	}
	lanes := number("LANE_QA_COUNT", 16, 1, 32)
	rpm := number("LANE_QA_RPM", 500, 1, 10000)
	seconds := number("LANE_QA_SECONDS", 15, 1, 1800)
	global := number("LANE_QA_GLOBAL", 48, 1, 96)
	perLane := number("LANE_QA_PER_LANE", 4, 1, 8)
	poolLimit := number("LANE_QA_POOL", 120, 2, 120)
	mockMS := number("LANE_QA_MOCK_MS", 20, 0, 10000)
	require.Greater(t, poolLimit, global)
	require.LessOrEqual(t, global, lanes*perLane)
	count := rpm * seconds / 60
	require.Positive(t, count)
	out := os.Getenv("LANE_QA_OUTPUT")
	require.NotEmpty(t, out, "must preserve raw per-request evidence")
	expectedPG := os.Getenv("LANE_QA_PG_VERSION")
	require.Contains(t, []string{"180006", "190000"}, expectedPG)
	const initial = 800000000
	const funded = 600000000
	require.Zero(t, funded%lanes)
	for key, value := range map[string]string{
		"SQL_DSN": dsn, "LOG_SQL_DSN": "", "REDIS_CONN_STRING": "", "HTTP_BIND_ADDRESS": "127.0.0.1", "TRUSTED_PROXIES": "none",
		"SQL_MAX_OPEN_CONNS": strconv.Itoa(poolLimit), "SQL_MAX_IDLE_CONNS": "24",
		"ENTERPRISE_LANE_LAB_ENABLED": "true", "ENTERPRISE_LANE_LAB_STOP": "false", "ENTERPRISE_LANE_LAB_TOKEN_ID": "701",
		"ENTERPRISE_LANE_LAB_COUNT": strconv.Itoa(lanes), "ENTERPRISE_LANE_LAB_PAID_PER_LANE": strconv.Itoa(funded / lanes),
		"ENTERPRISE_LANE_LAB_TOKEN_PER_LANE": strconv.Itoa(funded / lanes), "ENTERPRISE_LANE_LAB_CHANNEL_ID": "702", "ENTERPRISE_LANE_LAB_MODEL": "gpt-4o",
		"ENTERPRISE_LANE_LAB_ADMISSION_GLOBAL": strconv.Itoa(global), "ENTERPRISE_LANE_LAB_ADMISSION_PER_LANE": strconv.Itoa(perLane),
		"ENTERPRISE_LANE_LAB_ADMISSION_WAIT_MS": "35", "ENTERPRISE_LANE_LAB_ADMISSION_QUEUE_GLOBAL": "32", "ENTERPRISE_LANE_LAB_ADMISSION_QUEUE_PER_LANE": "2",
		"WALLET_LOCK_TIMING_SAMPLE_PERMILLE": "0", "ENTERPRISE_LANE_LAB_TIMING_SAMPLE_PERMILLE": "0",
	} {
		t.Setenv(key, value)
	}
	// This validator enforces literal loopback, safe DB name and no split log DSN.
	require.NoError(t, middleware.PrepareEnterpriseLaneGateway(false))
	bootstrap, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	bootstrapSQL, err := bootstrap.DB()
	require.NoError(t, err)
	defer bootstrapSQL.Close()
	var version string
	require.NoError(t, bootstrap.Raw("SHOW server_version_num").Scan(&version).Error)
	require.Equal(t, expectedPG, version)
	for _, settingName := range []string{"fsync", "synchronous_commit", "full_page_writes"} {
		var value string
		require.NoError(t, bootstrap.Raw("SHOW "+settingName).Scan(&value).Error)
		require.Equal(t, "on", value, "durability must not be relaxed: %s", settingName)
	}
	tables, err := bootstrap.Migrator().GetTables()
	require.NoError(t, err)
	require.Empty(t, tables, "runner refuses nonempty database")
	require.NoError(t, bootstrap.AutoMigrate(&model.Option{}))
	common.IsMasterNode = false
	common.RedisEnabled = false
	common.MemoryCacheEnabled = false
	common.BatchUpdateEnabled = false
	common.CriticalRateLimitEnable = false
	common.LogConsumeEnabled = true
	common.DataExportEnabled = false
	setting.ModelRequestRateLimitEnabled = false
	require.NoError(t, i18n.Init())
	require.NoError(t, model.InitDB())
	require.NoError(t, model.InitLogDB())
	defer func() { require.NoError(t, model.CloseDB()) }()
	db := model.DB
	db.Logger = logger.Discard
	fixtures := []any{&model.User{}, &model.Token{}, &model.Channel{}, &model.Ability{}, &model.Option{}, &model.Model{}, &model.Vendor{}, &model.Log{},
		&model.SubscriptionPlan{}, &model.UserCallInterception{}, &model.UserCallInterceptionHit{}, &model.UserCallInterceptionAudit{},
		&model.BalanceLedger{}, &model.BalanceLedgerOperation{}, &model.BillingFinalization{}}
	require.NoError(t, db.AutoMigrate(append(fixtures, model.BonusSourceModels()...)...))
	model.InitOptionMap()
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString("{}"))
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-4o":1}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"gpt-4o":1}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	service.InitHttpClient()
	type upstreamEvidence struct {
		Calls   int
		FirstUS int64
	}
	var mu sync.Mutex
	upstreamRows := map[int]upstreamEvidence{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		raw, err := io.ReadAll(io.LimitReader(r.Body, 8193))
		if err != nil {
			http.Error(w, "bad fixture body", 400)
			return
		}
		sequence, err := strconv.Atoi(strings.TrimPrefix(gjson.GetBytes(raw, "messages.0.content").String(), "fixture-"))
		if err != nil || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "" {
			t.Logf("mock fixture rejected path=%q sequence=%q err=%v body=%s", r.URL.Path, gjson.GetBytes(raw, "messages.0.content").String(), err, raw)
			http.Error(w, "bad isolated fixture", 400)
			return
		}
		mu.Lock()
		row := upstreamRows[sequence]
		row.Calls++
		upstreamRows[sequence] = row
		mu.Unlock()
		time.Sleep(time.Duration(mockMS) * time.Millisecond)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"fixture-%d\"},\"finish_reason\":null}]}\n\n", sequence)
		w.(http.Flusher).Flush()
		mu.Lock()
		row = upstreamRows[sequence]
		row.FirstUS = time.Since(start).Microseconds()
		upstreamRows[sequence] = row
		mu.Unlock()
		_, _ = io.WriteString(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o\",\"choices\":[],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":1,\"total_tokens\":3}}\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()
	user := model.User{Id: 700, Username: "lane-matched", AffCode: "lane-matched", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", Quota: initial, QuotaPaid: initial}
	token := model.Token{Id: 701, UserId: 700, Key: "syntheticmatchedfinitekey", Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: initial, Group: "default"}
	channel := model.Channel{Id: 702, Name: "lane-matched", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Key: "inert-fixture", Group: "default", Models: "gpt-4o", BaseURL: &upstream.URL}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, db.Create(&token).Error)
	require.NoError(t, db.Create(&channel).Error)
	require.NoError(t, channel.AddAbilities(db))
	stop, err := middleware.ConfigureEnterpriseLaneGateway(t.Context())
	require.NoError(t, err)
	require.False(t, stop)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.Equal(t, poolLimit, sqlDB.Stats().MaxOpenConnections)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(middleware.RequestId())
	SetRelayRouter(engine)
	gateway := httptest.NewServer(engine)
	defer gateway.Close()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.MaxIdleConns = 256
	transport.MaxIdleConnsPerHost = 256
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	defer transport.CloseIdleConnections()
	workerCtx, cancelWorker := context.WithCancel(t.Context())
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); model.RunEnterpriseLaneUsageProjection(workerCtx, t.Context()) }()
	var active, high atomic.Int64
	events := make([]laneMatchedEvent, count)
	var wg sync.WaitGroup
	before := sqlDB.Stats()
	started := time.Now()
	for i := range count {
		due := started.Add(time.Duration(int64(i) * int64(time.Minute) / int64(rpm)))
		if delay := time.Until(due); delay > 0 {
			time.Sleep(delay)
		}
		scheduled := time.Since(due).Microseconds()
		wg.Add(1)
		go func(seq int, scheduleUS int64) {
			defer wg.Done()
			a := active.Add(1)
			defer active.Add(-1)
			for old := high.Load(); a > old; old = high.Load() {
				if high.CompareAndSwap(old, a) {
					break
				}
			}
			event := laneMatchedEvent{Sequence: seq, ScheduleUS: scheduleUS}
			defer func() { events[seq] = event }()
			body := fmt.Sprintf(`{"model":"gpt-4o","messages":[{"role":"user","content":"fixture-%d"}],"max_tokens":6,"stream":true,"stream_options":{"include_usage":true}}`, seq)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, gateway.URL+"/v1/chat/completions", strings.NewReader(body))
			if err != nil {
				event.Error = err.Error()
				return
			}
			req.Header.Set("Authorization", "Bearer sk-"+token.Key)
			req.Header.Set("Content-Type", "application/json")
			begin := time.Now()
			resp, err := client.Do(req)
			if err != nil {
				event.Error = err.Error()
				event.CompleteUS = time.Since(begin).Microseconds()
				return
			}
			defer resp.Body.Close()
			event.Status = resp.StatusCode
			event.RequestID = resp.Header.Get(common.RequestIdKey)
			if resp.StatusCode != http.StatusOK {
				body, readErr := io.ReadAll(io.LimitReader(resp.Body, 65537))
				event.Error = fmt.Sprintf("HTTP %d: %s (read=%v)", resp.StatusCode, body, readErr)
				event.CompleteUS = time.Since(begin).Microseconds()
				return
			}
			scanner := bufio.NewScanner(io.LimitReader(resp.Body, 65537))
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if data, ok := strings.CutPrefix(line, "data: "); ok {
					if data == "[DONE]" {
						event.Done = true
					}
					if gjson.Get(data, "choices.0.delta.content").String() == fmt.Sprintf("fixture-%d", seq) && !event.Content {
						event.Content = true
						event.FirstContentUS = time.Since(begin).Microseconds()
					}
				}
			}
			if err := scanner.Err(); err != nil {
				event.Error = err.Error()
			}
			event.CompleteUS = time.Since(begin).Microseconds()
		}(i, scheduled)
	}
	wg.Wait()
	// Preserve first-attempt client and upstream evidence before any assertion
	// in projection or drain can abort the test. Never repair/replay requests.
	mu.Lock()
	for i := range events {
		events[i].UpstreamCalls = upstreamRows[events[i].Sequence].Calls
		events[i].UpstreamFirstUS = upstreamRows[events[i].Sequence].FirstUS
	}
	mu.Unlock()
	rawEvidence, rawErr := common.Marshal(events)
	require.NoError(t, rawErr)
	require.NoError(t, os.WriteFile(out+".raw.json", rawEvidence, 0600))
	elapsed := time.Since(started)
	cancelWorker()
	<-workerDone
	require.NoError(t, model.DrainEnterpriseLaneUsageProjection(t.Context(), db))
	after := sqlDB.Stats()
	var owners []model.EnterpriseLaneRequest
	require.NoError(t, db.Find(&owners).Error)
	var logs []model.Log
	require.NoError(t, db.Where("type = ?", model.LogTypeConsume).Find(&logs).Error)
	ownerByID := map[string]model.EnterpriseLaneRequest{}
	for _, owner := range owners {
		require.NotContains(t, ownerByID, owner.RequestID)
		ownerByID[owner.RequestID] = owner
	}
	logByID := map[string][]model.Log{}
	for _, log := range logs {
		logByID[log.RequestId] = append(logByID[log.RequestId], log)
	}
	counts := map[string]int{}
	var first, extra, complete, schedule []int64
	success, failed, late, dispatched := 0, 0, 0, 0
	var mismatches []string
	seenIDs := map[string]bool{}
	for i := range events {
		event := &events[i]
		mu.Lock()
		up := upstreamRows[event.Sequence]
		mu.Unlock()
		event.UpstreamCalls = up.Calls
		event.UpstreamFirstUS = up.FirstUS
		dispatched += up.Calls
		if event.ScheduleUS > 250000 {
			late++
		}
		schedule = append(schedule, event.ScheduleUS)
		owner, owned := ownerByID[event.RequestID]
		event.Lane = owner.LaneID
		event.OwnerState = owner.State
		event.Actual = owner.Actual
		event.LogCount = len(logByID[event.RequestID])
		if seenIDs[event.RequestID] || event.RequestID == "" {
			mismatches = append(mismatches, fmt.Sprintf("sequence %d duplicate/missing gateway ID", i))
		}
		seenIDs[event.RequestID] = true
		ok := event.Status == 200 && event.Content && event.Done && event.Error == ""
		if ok {
			success++
			first = append(first, event.FirstContentUS)
			extra = append(extra, event.FirstContentUS-up.FirstUS)
			complete = append(complete, event.CompleteUS)
			counts[event.Lane]++
			if !owned || owner.State != model.EnterpriseLaneSettled || owner.Actual != 3 || owner.UsageProjectionPending || up.Calls != 1 || event.LogCount != 1 || logByID[event.RequestID][0].Quota != 3 {
				mismatches = append(mismatches, fmt.Sprintf("sequence %d success/accounting mismatch", i))
			}
		} else {
			failed++
			if owned || up.Calls != 0 || event.LogCount != 0 {
				mismatches = append(mismatches, fmt.Sprintf("sequence %d failure retained owner/exposure (not assumed refunded)", i))
			}
		}
	}
	if len(owners) != success || len(logs) != success {
		mismatches = append(mismatches, "unmatched owner/log rows")
	}
	var balances []model.EnterpriseLane
	require.NoError(t, db.Order("lane_id").Find(&balances).Error)
	require.Len(t, balances, lanes)
	for _, lane := range balances {
		if lane.Held != 0 || lane.OpenRequests != 0 || lane.Spent != counts[lane.LaneID]*3 || lane.PaidAvailable+lane.Spent != funded/lanes || lane.TokenAvailable+lane.Spent != funded/lanes {
			mismatches = append(mismatches, "lane conservation: "+lane.LaneID)
		}
	}
	beforeDrain, err := common.Marshal(map[string]any{"events": events, "accounting_mismatches": mismatches, "lanes": balances})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(out+".before-drain.json", beforeDrain, 0600))
	// Explicitly stop and return only already reconciled, idle synthetic funds.
	for _, lane := range balances {
		_, err = model.StopEnterpriseLane(t.Context(), db, lane.EnterpriseLaneIdentity)
		require.NoError(t, err)
		_, err = model.DrainEnterpriseLane(t.Context(), db, lane.EnterpriseLaneIdentity)
		require.NoError(t, err)
	}
	require.NoError(t, db.First(&user, 700).Error)
	require.NoError(t, db.First(&token, 701).Error)
	if user.QuotaPaid != initial-success*3 || user.Quota != initial-success*3 || token.RemainQuota != initial-success*3 || token.UsedQuota != success*3 || user.UsedQuota != success*3 || user.RequestCount != success {
		mismatches = append(mismatches, "post-drain original balances/counters")
	}
	quantiles := func(values []int64) map[string]int64 {
		slices.Sort(values)
		out := map[string]int64{}
		for label, p := range map[string]float64{"p50": .5, "p95": .95, "p99": .99} {
			if len(values) > 0 {
				out[label] = values[max(0, int(math.Ceil(float64(len(values))*p))-1)]
			}
		}
		return out
	}
	summary := map[string]any{"scope": "tagged laboratory single account/key; not production/sitewide", "pg_version": version, "redis": "disabled identically in both legs", "go_version": runtime.Version(), "gomaxprocs": runtime.GOMAXPROCS(0), "lanes": lanes, "admission_global": global, "admission_per_lane": perLane, "pool": poolLimit, "mock_ms": mockMS, "rpm": rpm, "offered_seconds": seconds, "elapsed_seconds": elapsed.Seconds(), "offered": count, "sent": len(events), "upstream_calls": dispatched, "success": success, "failed": failed, "pacing_over_250ms": late, "driver_drop": 0, "peak_client_active": high.Load(), "completed_rps": float64(success) / elapsed.Seconds(), "first_content_us": quantiles(first), "extra_first_content_us": quantiles(extra), "complete_us": quantiles(complete), "schedule_us": quantiles(schedule), "pool_wait_count": after.WaitCount - before.WaitCount, "pool_wait_us": (after.WaitDuration - before.WaitDuration).Microseconds(), "lane_counts": counts, "accounting_mismatches": mismatches, "admission": middleware.EnterpriseLaneAdmissionWaitSnapshot(), "events": events}
	encoded, err := common.Marshal(summary)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(out, encoded, 0600))
	delete(summary, "events")
	encoded, err = common.Marshal(summary)
	require.NoError(t, err)
	t.Log("LANE_MATCHED " + string(encoded))
	require.Empty(t, mismatches, "raw evidence retained: %s", out)
	require.Zero(t, failed, "raw evidence retained: %s", out)
	require.Zero(t, late, "driver cannot claim achieved offered load")
}
