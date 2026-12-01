//go:build integration

package routes

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	_ "github.com/Wei-Shaw/sub2api/ent/runtime"
	"github.com/Wei-Shaw/sub2api/ent/usagelog"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type modelPoolChannelRepo struct {
	service.ChannelRepository
	channel service.Channel
}

func (r modelPoolChannelRepo) ListAll(context.Context) ([]service.Channel, error) {
	return []service.Channel{r.channel}, nil
}

func (r modelPoolChannelRepo) GetGroupPlatforms(context.Context, []int64) (map[int64]string, error) {
	return map[int64]string{r.channel.GroupIDs[0]: service.PlatformComposite}, nil
}

func TestCompositeModelPoolSingleKeyRoutingAndBilling(t *testing.T) {
	ctx := context.Background()
	gin.SetMode(gin.TestMode)
	db, client := modelPoolIntegrationDB(t)
	redisFixture := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: redisFixture.Addr()})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })

	const publicModel = "glm-5.3-flash"
	const qiniuModel = "z-ai/" + publicModel
	const startingBalance = 5.0
	group := client.Group.Create().SetName("Model pool acceptance").SetPlatform(service.PlatformComposite).
		SetRateMultiplier(1).SetModelAllowlist(domain.GroupModelAllowlist{Enabled: true, Models: []string{publicModel}}).SaveX(ctx)
	otherGroup := client.Group.Create().SetName("Other group").SetPlatform(service.PlatformComposite).SaveX(ctx)
	user := client.User.Create().SetEmail("model-pool-acceptance@example.invalid").SetPasswordHash("api-key-fixture").
		SetBalance(startingBalance).SaveX(ctx)

	newAccount := func(name, platform, upstreamModel string, priority int, group *dbent.Group) *dbent.Account {
		mapping := map[string]any{}
		if upstreamModel != "" {
			mapping[publicModel] = upstreamModel
		}
		return client.Account.Create().SetName(name).SetPlatform(platform).SetType(service.AccountTypeAPIKey).
			SetPriority(priority).SetConcurrency(3).AddGroups(group).
			SetCredentials(map[string]any{
				"api_key":       name + "-fixture",
				"base_url":      "https://" + name + ".example.invalid/v1",
				"api_protocol":  service.APIProtocolChatCompletions,
				"model_mapping": mapping,
			}).
			SetExtra(map[string]any{openai_compat.ExtraKeyResponsesSupported: false}).SaveX(ctx)
	}
	qiniu := newAccount("qiniu", service.PlatformOpenAI, qiniuModel, 20, group)
	openCode := newAccount("opencode", service.PlatformOpenCodeGo, publicModel, 21, group)
	newAccount("unmapped", service.PlatformOpenAI, "", 0, group)
	newAccount("other", service.PlatformOpenCodeGo, publicModel, 0, otherGroup)
	newAccount("unpriced", service.PlatformZhipu, publicModel, 0, group)

	routeRepo := repository.NewCompositeModelRouteRepository(client)
	route := &service.CompositeModelRoute{
		GroupID: group.ID, PublicModel: publicModel, MatchType: service.CompositeRouteMatchExact,
		TargetPlatform: service.PlatformOpenCodeGo, UpstreamModel: publicModel, ModelPool: true,
		Endpoint: service.CompositeRouteEndpointAny, Priority: 100, Enabled: true,
	}
	require.NoError(t, routeRepo.Create(ctx, route))
	route.ModelPool = false
	require.NoError(t, routeRepo.Update(ctx, route, nil))
	require.True(t, route.ModelPool, "legacy admin updates preserve the pool mode")
	require.NoError(t, routeRepo.Delete(ctx, route.ID))

	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Gateway.MaxBodySize = 2 << 20
	cfg.Gateway.Scheduling.LoadBatchEnabled = true
	cfg.Default.APIKeyPrefix = "sk-test-"
	cfg.Gateway.OpenAIWS.LBTopK = 3
	userRepo := repository.NewUserRepository(client, db)
	subRepo := repository.NewUserSubscriptionRepository(client)
	groupRepo := repository.NewGroupRepository(client, db)
	accountRepo := repository.NewAccountRepository(client, db, nil)
	keyRepo := repository.NewAPIKeyRepository(client, db)
	usageRepo := repository.NewUsageLogRepository(client, db)
	quotaRepo := repository.NewUserPlatformQuotaServiceAdapter(repository.NewUserPlatformQuotaRepository(client))
	platformLimit := 1.0
	require.NoError(t, quotaRepo.BulkInsertInitial(ctx, []service.UserPlatformQuotaRecord{
		{UserID: user.ID, Platform: qiniu.Platform, DailyLimitUSD: &platformLimit},
		{UserID: user.ID, Platform: openCode.Platform, DailyLimitUSD: &platformLimit},
	}))
	billingCache := service.NewBillingCacheService(repository.NewBillingCache(rdb), userRepo, subRepo, keyRepo, nil, nil, cfg, quotaRepo)
	t.Cleanup(billingCache.Stop)
	keySvc := service.NewAPIKeyService(keyRepo, userRepo, groupRepo, subRepo, nil, nil, cfg)
	key, err := keySvc.GenerateKey()
	require.NoError(t, err)
	apiKey := client.APIKey.Create().SetName("One acceptance key").SetKey(key).SetUser(user).SetGroup(group).
		SetQuota(1).SaveX(ctx)

	concurrency := service.NewConcurrencyService(repository.NewConcurrencyCache(rdb, 5, 5))
	upstream := &modelPoolUpstream{
		t:      t,
		models: map[int64]string{qiniu.ID: qiniuModel, openCode.ID: publicModel},
	}
	rateLimit := service.NewRateLimitService(accountRepo, usageRepo, cfg, nil, nil)
	billing := service.NewBillingService(cfg, nil)
	inputPrice, outputPrice := 0.000002, 0.000006
	channels := service.NewChannelService(modelPoolChannelRepo{channel: service.Channel{
		ID: 7, Name: "Restricted plan pricing", Status: service.StatusActive, GroupIDs: []int64{group.ID},
		RestrictModels: true, BillingModelSource: service.BillingModelSourceRequested,
		ModelPricing: []service.ChannelModelPricing{
			{Platform: service.PlatformOpenAI, Models: []string{publicModel}, InputPrice: &inputPrice, OutputPrice: &outputPrice},
			{Platform: service.PlatformOpenCodeGo, Models: []string{publicModel}, InputPrice: &inputPrice, OutputPrice: &outputPrice},
		},
	}}, groupRepo, nil, nil, nil)
	sticky := repository.NewGatewayCache(rdb)
	gateway := service.NewOpenAIGatewayService(accountRepo, usageRepo, repository.NewUsageBillingRepository(client, db),
		userRepo, subRepo, nil, sticky, cfg, nil, concurrency, billing, rateLimit,
		billingCache, upstream, service.NewDeferredService(accountRepo, nil, time.Second), nil, nil,
		service.NewModelPricingResolver(channels, billing), channels, nil, nil, quotaRepo)
	t.Cleanup(gateway.CloseOpenAIWSPool)
	compositeResolver := service.NewCompositeRouteResolver(routeRepo)
	nativeGateway := service.NewGatewayService(accountRepo, groupRepo, nil, nil, nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, channels, nil, compositeResolver, nil, nil)
	decision, err := compositeResolver.Resolve(ctx, group.ID, publicModel, service.CompositeRouteEndpointChatCompletions)
	require.NoError(t, err)
	require.True(t, decision.ModelPool, "eligible group accounts form the pool without a model route")
	singleAccount, err := compositeResolver.Resolve(ctx, otherGroup.ID, publicModel, service.CompositeRouteEndpointChatCompletions)
	require.NoError(t, err)
	require.True(t, singleAccount.ModelPool, "a group can serve a model with just one mapped account")
	handlerSet := &handler.Handlers{
		Gateway:       handler.NewGatewayHandler(nativeGateway, gateway, nil, nil, nil, concurrency, billingCache, nil, keySvc, nil, nil, nil, nil, cfg, nil),
		OpenAIGateway: handler.NewOpenAIGatewayHandler(gateway, concurrency, billingCache, keySvc, nil, nil, nil, nil, cfg),
	}
	router := gin.New()
	subscriptions := service.NewSubscriptionService(groupRepo, subRepo, billingCache, client, cfg)
	t.Cleanup(subscriptions.Stop)
	RegisterGatewayRoutes(router, handlerSet, middleware.NewAPIKeyAuthMiddleware(keySvc, subscriptions, cfg),
		keySvc, subscriptions, nil, nil, compositeResolver, cfg)
	list := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	list.Header.Set("Authorization", "Bearer "+key)
	models := httptest.NewRecorder()
	router.ServeHTTP(models, list)
	require.Equal(t, http.StatusOK, models.Code, models.Body.String())
	require.Equal(t, 1, len(gjson.Get(models.Body.String(), `data.#(id=="glm-5.3-flash")#`).Array()))

	var walletCost, subscriptionCost float64
	var subscriptionID int64
	platformCosts := map[string]float64{}
	run := func(name string, stream bool, limitedAccountID int64, expectedAttempts ...int64) int64 {
		t.Helper()
		upstream.attempts = nil
		upstream.limitedAccountID = limitedAccountID
		upstream.requestName = name
		request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
			strings.NewReader(fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"acceptance"}],"stream":%t}`, publicModel, stream)))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+key)
		request.Header.Set("X-Session-Id", name)
		if limitedAccountID != 0 {
			// Pin the first attempt as a real returning conversation would.
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = request
			hash := gateway.GenerateSessionHash(c, nil)
			require.NotEmpty(t, hash)
			require.NoError(t, gateway.BindStickySession(ctx, &group.ID, hash, limitedAccountID))
		}
		rec := httptest.NewRecorder()
		started := time.Now()
		router.ServeHTTP(rec, request)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		if stream {
			require.Contains(t, rec.Body.String(), fmt.Sprintf(`"model":%q`, publicModel))
			require.NotContains(t, rec.Body.String(), qiniuModel)
			require.Contains(t, rec.Body.String(), "data: [DONE]")
		} else {
			require.Equal(t, publicModel, gjson.Get(rec.Body.String(), "model").String())
		}
		if len(expectedAttempts) > 0 {
			require.Equal(t, expectedAttempts, upstream.attempts)
		} else {
			require.Len(t, upstream.attempts, 1)
		}
		requestID := "client:" + rec.Header().Get("X-Client-Request-ID")
		var logs []*dbent.UsageLog
		require.Eventually(t, func() bool {
			logs = client.UsageLog.Query().Where(usagelog.APIKeyIDEQ(apiKey.ID), usagelog.RequestIDEQ(requestID)).AllX(ctx)
			return len(logs) > 0
		}, 3*time.Second, 20*time.Millisecond)
		require.Len(t, logs, 1)
		log := logs[0]
		winner := upstream.attempts[len(upstream.attempts)-1]
		require.Equal(t, winner, log.AccountID)
		require.Equal(t, publicModel, log.Model)
		require.Equal(t, 17, log.InputTokens)
		require.Equal(t, 3, log.OutputTokens)
		require.Equal(t, int64(7), *log.ChannelID)
		require.InDelta(t, 17*inputPrice+3*outputPrice, log.ActualCost, 1e-8)
		var entries int
		require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM usage_billing_dedup WHERE api_key_id = $1 AND request_id = $2", apiKey.ID, requestID).Scan(&entries))
		require.Equal(t, 1, entries)
		if subscriptionID == 0 {
			require.Equal(t, service.BillingTypeBalance, log.BillingType)
			walletCost += log.ActualCost
			platform := openCode.Platform
			if winner == qiniu.ID {
				platform = qiniu.Platform
			}
			platformCosts[platform] += log.ActualCost
			quota, err := quotaRepo.GetByUserPlatform(ctx, user.ID, platform)
			require.NoError(t, err)
			require.InDelta(t, platformCosts[platform], quota.DailyUsageUSD, 1e-8)
		} else {
			require.Equal(t, service.BillingTypeSubscription, log.BillingType)
			require.NotNil(t, log.SubscriptionID)
			require.Equal(t, subscriptionID, *log.SubscriptionID)
			subscriptionCost += log.ActualCost
			sub := client.UserSubscription.GetX(ctx, subscriptionID)
			require.InDelta(t, subscriptionCost, sub.DailyUsageUsd, 1e-8)
			require.InDelta(t, subscriptionCost, sub.WeeklyUsageUsd, 1e-8)
			require.InDelta(t, subscriptionCost, sub.MonthlyUsageUsd, 1e-8)
		}
		require.InDelta(t, startingBalance-walletCost, client.User.GetX(ctx, user.ID).Balance, 1e-8)
		require.InDelta(t, walletCost+subscriptionCost, client.APIKey.GetX(ctx, apiKey.ID).QuotaUsed, 1e-8)
		t.Logf("%s attempts=%v winner=%d cost=%.8f duration=%s", name, upstream.attempts, winner, log.ActualCost, time.Since(started).Round(time.Millisecond))
		return winner
	}

	const healthyRequests = 16
	distribution := map[int64]int{}
	for i := range healthyRequests {
		winner := run(fmt.Sprintf("healthy-%02d", i), false, 0)
		distribution[winner]++
	}
	require.Positive(t, distribution[qiniu.ID])
	require.Positive(t, distribution[openCode.ID])
	t.Logf("healthy distribution qiniu=%d opencode=%d", distribution[qiniu.ID], distribution[openCode.ID])

	run("qiniu-to-opencode", true, qiniu.ID, qiniu.ID, openCode.ID)
	require.True(t, client.Account.GetX(ctx, qiniu.ID).RateLimitResetAt.After(time.Now()))
	run("qiniu-cooling", false, 0, openCode.ID)
	client.Account.UpdateOneID(qiniu.ID).ClearRateLimitedAt().ClearRateLimitResetAt().SaveX(ctx)
	run("opencode-to-qiniu", true, openCode.ID, openCode.ID, qiniu.ID)
	require.True(t, client.Account.GetX(ctx, openCode.ID).RateLimitResetAt.After(time.Now()))
	run("opencode-cooling", false, 0, qiniu.ID)
	// Exercise a subscription group with the same key, and verify that
	// upstream failover charges the subscription without touching the wallet.
	client.Account.UpdateOneID(openCode.ID).ClearRateLimitedAt().ClearRateLimitResetAt().SaveX(ctx)
	client.Group.UpdateOneID(group.ID).SetSubscriptionType(service.SubscriptionTypeSubscription).SetDailyLimitUsd(1).SaveX(ctx)
	now := time.Now()
	subscriptionID = client.UserSubscription.Create().SetUserID(user.ID).SetGroupID(group.ID).
		SetStartsAt(now.Add(-time.Hour)).SetExpiresAt(now.Add(time.Hour)).
		SetDailyWindowStart(now).SetWeeklyWindowStart(now).SetMonthlyWindowStart(now).SaveX(ctx).ID
	keySvc.InvalidateAuthCacheByKey(ctx, key)
	run("subscription-qiniu-to-opencode", false, qiniu.ID, qiniu.ID, openCode.ID)
	client.Account.UpdateOneID(qiniu.ID).ClearRateLimitedAt().ClearRateLimitResetAt().SaveX(ctx)
	run("subscription-opencode-to-qiniu", false, openCode.ID, openCode.ID, qiniu.ID)

	client.Account.UpdateOneID(qiniu.ID).SetRateLimitResetAt(time.Now().Add(time.Minute)).SaveX(ctx)
	upstream.attempts = nil
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"both cooling"}]}`, publicModel)))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, request)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	require.Empty(t, upstream.attempts)
	require.InDelta(t, walletCost+subscriptionCost, client.APIKey.GetX(ctx, apiKey.ID).QuotaUsed, 1e-8)

	added := newAccount("new-supplier", service.PlatformOpenAI, qiniuModel, 20, group)
	upstream.models[added.ID] = qiniuModel
	run("new-supplier-in-existing-group", false, 0, added.ID)

	wantRows := healthyRequests + 7
	require.Equal(t, wantRows, client.UsageLog.Query().Where(usagelog.APIKeyIDEQ(apiKey.ID)).CountX(ctx))
	t.Logf("one key, %d usage rows, wallet %.8f USD, subscription %.8f USD", wantRows, walletCost, subscriptionCost)
}

type modelPoolUpstream struct {
	t                *testing.T
	models           map[int64]string
	attempts         []int64
	limitedAccountID int64
	requestName      string
}

func (u *modelPoolUpstream) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	require.NoError(u.t, err)
	model, ok := u.models[accountID]
	require.True(u.t, ok, "unexpected account %d", accountID)
	require.Equal(u.t, "/v1/chat/completions", req.URL.Path)
	require.Equal(u.t, model, gjson.GetBytes(body, "model").String())
	u.attempts = append(u.attempts, accountID)
	header := http.Header{"Content-Type": {"application/json"}, "X-Request-Id": {u.requestName}}
	if accountID == u.limitedAccountID {
		header.Set("Retry-After", "60")
		return &http.Response{StatusCode: http.StatusTooManyRequests, Header: header, Body: io.NopCloser(strings.NewReader(
			`{"error":{"type":"rate_limit_error","message":"rate limit resets in 1m"}}`))}, nil
	}
	if gjson.GetBytes(body, "stream").Bool() {
		header.Set("Content-Type", "text/event-stream")
		reportedModel := model + "-provider-revision"
		payload := fmt.Sprintf("data: "+`{"id":"%s","object":"chat.completion.chunk","model":"%s","choices":[{"index":0,"delta":{"content":"OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":17,"completion_tokens":3,"total_tokens":20}}`+"\n\ndata: [DONE]\n\n", u.requestName, reportedModel)
		return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(strings.NewReader(payload))}, nil
	}
	payload := fmt.Sprintf(`{"id":"%s","object":"chat.completion","model":"%s","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":17,"completion_tokens":3,"total_tokens":20}}`, u.requestName, model)
	return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(strings.NewReader(payload))}, nil
}

func (u *modelPoolUpstream) DoWithTLS(req *http.Request, proxy string, accountID int64, limit int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, accountID, limit)
}

// Use a temporary schema in the supplied test PostgreSQL so the suite can
// exercise real repositories without changing application tables or users.
func modelPoolIntegrationDB(t *testing.T) (*sql.DB, *dbent.Client) {
	t.Helper()
	dsn := os.Getenv("SUB2API_MODEL_POOL_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("SUB2API_MODEL_POOL_TEST_POSTGRES_DSN is required")
	}
	ctx := context.Background()
	root, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, root.Close()) })
	schema := fmt.Sprintf("model_pool_test_%d", time.Now().UnixNano())
	_, err = root.ExecContext(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := root.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE")
		require.NoError(t, err)
	})
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	db, err := sql.Open("postgres", parsed.String())
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	require.NoError(t, client.Schema.Create(ctx))
	// The usage repository also writes columns maintained outside the Ent schema.
	_, err = db.ExecContext(ctx, `
		ALTER TABLE composite_model_routes DROP COLUMN model_pool;
		ALTER TABLE usage_logs ADD COLUMN account_stats_cost NUMERIC(20,10);
		CREATE UNIQUE INDEX idx_usage_logs_request_id_api_key_unique ON usage_logs (request_id, api_key_id);
	`)
	require.NoError(t, err)
	for _, migration := range []string{
		"036_scheduler_outbox.sql",
		"046_add_usage_log_reasoning_effort.sql",
		"060_add_usage_log_openai_ws_mode.sql",
		"061_add_usage_log_request_type.sql",
		"070_add_usage_log_service_tier.sql",
		"071_add_usage_billing_dedup.sql",
		"073_add_usage_billing_dedup_archive.sql",
		"074_add_usage_log_endpoints.sql",
		"089_usage_log_image_output_tokens.sql",
		"152_scheduler_outbox_dedup_key.sql",
		"153_scheduler_outbox_pending_dedup_key_index_notx.sql",
		"179_usage_log_image_input_tokens.sql",
		"187_add_usage_log_session_id.sql",
		"231_add_usage_log_native_compaction_v2.sql",
		"231_add_usage_log_requested_reasoning_effort.sql",
		"232_add_usage_log_upstream_request_id.sql",
		"253_composite_route_model_pool.sql",
	} {
		sqlBytes, err := migrations.FS.ReadFile(migration)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, string(sqlBytes))
		require.NoError(t, err)
	}
	return db, client
}
