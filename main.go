package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/chuanapi"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/extension"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modules/canvaslink"
	"github.com/QuantumNous/new-api/modules/imagegen"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/lifecycle"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/router"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	_ "github.com/QuantumNous/new-api/setting/performance_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"

	_ "net/http/pprof"
)

func main() {
	if err := loadStartupDotenv(".env"); err != nil {
		common.FatalLog(err)
	}
	mode, err := model.IM21MigrationMode()
	if err != nil {
		common.FatalLog(err)
	}
	if len(os.Args) > 1 && os.Args[1] == "funded-lane" && (len(os.Args) != 2 || mode != model.IM21Serve) {
		common.FatalLog(errors.New("funded-lane takes one stdin command and requires managed serve mode"))
	}
	if mode == model.IM21Migrate {
		if err := validateIM21MigratorArgs(os.Args[1:]); err != nil {
			common.FatalLog(err)
		}
	}
	if len(os.Args) > 1 && os.Args[1] == "plugin" {
		os.Exit(jsplugin.RunCLI(os.Args[2:], os.Stdout, os.Stderr))
	}
	if err := runApplication(mode); err != nil {
		common.FatalLog(common.MaskSensitiveLogInfo(err.Error()))
	}
}

// Managed containers use only their explicit launch environment. A mounted
// development .env must neither amend the audited DB pair nor enter managed mode.
func loadStartupDotenv(path string) error {
	keys := []string{common.IM21RolloutModeEnv, "CORE_IM21_MIGRATION_MODE", "CORE_IM21_RELEASE_ID"}
	for _, key := range keys {
		if _, explicit := os.LookupEnv(key); explicit {
			return nil
		}
	}
	_ = godotenv.Load(path) // preserve existing optional .env behavior outside managed rollout
	for _, key := range keys {
		if _, set := os.LookupEnv(key); set {
			return fmt.Errorf("%s must be supplied by the launch environment, not .env", key)
		}
	}
	return nil
}

// A job exiting 0 for "--version", "--help" or a plugin CLI invocation must
// never be mistaken for a successful migration by an orchestrator.
func validateIM21MigratorArgs(args []string) error {
	for len(args) > 0 {
		name, value, equals := strings.Cut(args[0], "=")
		if name != "--log-dir" && name != "-log-dir" {
			return errors.New("managed migrator accepts only --log-dir")
		}
		args = args[1:]
		if !equals {
			if len(args) == 0 || strings.HasPrefix(args[0], "-") {
				return errors.New("managed migrator requires a log directory argument")
			}
			value = args[0]
			args = args[1:]
		}
		if value == "" {
			return errors.New("managed migrator requires a non-empty log directory")
		}
	}
	return nil
}

func runApplication(mode string) error {
	if err := common.ConfigureSpeedBillingFromEnv(); err != nil {
		return err
	}
	if common.SpeedBillingEnabled() && len(os.Args) > 1 && os.Args[1] == "funded-lane" {
		return errors.New("funded-lane maintenance requires BILLING_MODE=strict and its original compatible runtime configuration")
	}
	if !common.SpeedBillingEnabled() && os.Getenv("BILLING_FUNDED_LANE_CONFIG_JSON") != "" && mode != model.IM21Serve {
		return errors.New("funded lane serving requires the managed serve schema gate")
	}
	if common.BillingHotSwitchEnabled() {
		if os.Getenv("BILLING_FUNDED_LANE_CONFIG_JSON") != "" || os.Getenv("BILLING_ACCOUNT_ADMISSION_CONFIG_JSON") != "" {
			return errors.New("billing hot switching requires the original funded lane and account admission runtimes to finish their qualified handover first")
		}
		if !common.IM21RolloutActive() {
			return errors.New("billing hot switching requires CORE_IM21_ROLLOUT_MODE=active")
		}
	}
	startTime := time.Now()
	kitutil.SetLogging(common.SysLog, func(message string) {
		logger.LogError(nil, message)
	})
	kitutil.SetSystemErrorLogging(common.SysError)

	safeToCloseResources := true
	var workerOwner *standaloneWorkerOwner
	defer func() {
		if !safeToCloseResources {
			return
		}
		workerOwner.close()
		middleware.CloseAPIRateLimitRedis()
		if common.RDB != nil {
			if err := common.RDB.Close(); err != nil {
				common.SysError("failed to close Redis: " + err.Error())
			}
		}
		if err := model.CloseDB(); err != nil {
			common.SysError("failed to close database: " + err.Error())
		}
	}()

	// 加载环境变量
	common.InitEnv()

	// This policy describes a serving process, not a migration or CLI job.
	// Reject unsupported profiles before extension registration, database/Redis
	// initialization, or bind. Keep existing migration and NODE_TYPE semantics.
	role := os.Getenv(processRoleEnv)
	adminReadIngress, err := parseAdminReadIngress(os.Getenv(adminReadIngressEnv), adminReadIngressLaunch{
		role: role, nodeType: os.Getenv("NODE_TYPE"), managedServe: mode == model.IM21Serve,
		bindAddress: os.Getenv("HTTP_BIND_ADDRESS"), fallbackHost: os.Getenv("HOST"),
		hasDesktopProof: os.Getenv("NEW_API_ELECTRON_STARTUP_PROOF") != "",
	})
	if err != nil {
		return err
	}
	var processPolicy servingProcessPolicy
	if mode != model.IM21Migrate {
		processPolicy, err = parseServingProcessLaunch(role, os.Getenv(processProfileEnv), common.IsMasterNode, mode == model.IM21Serve, os.Getenv("NEW_API_ELECTRON_STARTUP_PROOF") != "")
		if err != nil {
			return err
		}
	} else if os.Getenv(processProfileEnv) != "" || role != "" && role != "combined" {
		return errors.New("managed migrator requires the combined profile; standalone roles are serving processes")
	}
	if processPolicy.standalone() {
		// This selects legacy scheduling branches only. It neither changes
		// database authority nor proves that a previous writer stopped.
		common.IsMasterNode = processPolicy.masterWorkers()
		if err := jsplugin.DefaultRegistry.RejectUntrackedScheduledHooks(); err != nil {
			return err
		}
	}

	logger.SetupLogger()

	if !common.IM21RolloutActive() && model.UserGroupPricingEnabled() {
		return errors.New("USER_GROUP_PRICING_ENABLED must be disabled during locked rollout")
	}
	app, err := newServingApplicationRuntime()
	if err != nil {
		return fmt.Errorf("failed to install process writer drains: %w", err)
	}
	started := false
	// Startup plugin synchronization can admit asynchronous hook/refresh work
	// before the HTTP listener exists. Join it on every startup error before
	// the earlier shared-resource closer runs.
	defer func() {
		if !started && !app.drainStartupWorkers() {
			safeToCloseResources = false
		}
	}()
	app.pluginRefresh = lifecycle.NewGroup()
	if err := service.BindProviderPluginRuntime(app.workers, app.pluginRefresh); err != nil {
		return err
	}
	if err := registerStartupExtensions(app.workers); err != nil {
		return err
	}
	if processPolicy.standalone() {
		if err := extension.Default().ValidateStandaloneManifest([]string{imagegen.ExtensionName, chuanapi.ExtensionName, canvaslink.ExtensionName}); err != nil {
			return err
		}
	}
	var workerOwnerFailures <-chan error
	if mode != "" && !common.SpeedBillingEnabled() {
		var databaseErr error
		if raw := os.Getenv("BILLING_FUNDED_LANE_CONFIG_JSON"); raw != "" {
			cfg, parseErr := service.ServiceFundedLaneRuntimeManifest(raw)
			if parseErr != nil {
				return parseErr
			}
			databaseErr = model.InitIM21DatabasesWithFundedLanes(mode, cfg)
		} else {
			databaseErr = model.InitIM21Databases(mode)
		}
		if databaseErr != nil {
			return databaseErr
		}
		if mode == model.IM21Migrate {
			common.SysLog("im21 main and log schema migration completed")
			return nil
		}
	}
	if common.SpeedBillingEnabled() {
		if mode == model.IM21Migrate && !common.IsMasterNode {
			return errors.New("speed schema migrator requires NODE_TYPE=master")
		}
		migrate := mode != model.IM21Serve && common.IsMasterNode
		if err := model.InitSpeedDatabases(migrate); err != nil {
			return err
		}
		if migrate {
			// Fresh split deployments need the same built-in policies as the
			// combined bootstrap. Runtime roles only load these prepared rows.
			if err := authz.Init(model.DB); err != nil {
				return fmt.Errorf("initialize speed authorization policies: %w", err)
			}
			model.BumpSyncTopic(model.SyncTopicAuthz)
		}
		if mode == model.IM21Migrate {
			common.SysLog("speed main and log schema migration completed")
			return nil
		}
	}
	if processPolicy.standalone() && processPolicy.role == string(extension.ProcessWorker) && !common.SpeedBillingEnabled() {
		ownerCtx, finish := context.WithTimeout(context.Background(), 5*time.Second)
		workerOwner, err = acquireStandaloneWorkerOwner(ownerCtx, model.DB)
		finish()
		if err != nil {
			return err
		}
		workerOwnerFailures = workerOwner.failures
		workerOwner.monitor(app)
	}
	err = initServingResourcesForProcess(mode == model.IM21Serve || common.SpeedBillingEnabled(), processPolicy.standalone())
	if err != nil {
		return fmt.Errorf("failed to initialize resources: %w", err)
	}
	if common.BillingHotSwitchEnabled() {
		if err := model.CheckSpeedBillingSchema(context.Background(), model.DB); err != nil {
			return err
		}
	}
	// Probe the serving role, never the migrator. A missing optional read
	// capability must not block financial writers or enter their transactions.
	model.ConfigureWalletQuotaProjection(context.Background())
	// Both engines keep their original recovery owners. Changing an account's
	// target mode never stops an event consumer or starts runtime resources.
	app.speedBillingStop, err = model.StartSpeedBilling(context.Background(), processPolicy.sharedWorkers())
	if err != nil {
		return err
	}
	if common.SpeedBillingRuntimeEnabled() {
		app.speedLogStop, err = model.StartSpeedLogWriter(context.Background())
		if err != nil {
			return err
		}
	}
	if !common.SpeedBillingEnabled() {
		if err := service.ConfigureBillingAccountAdmissionRuntime(os.Getenv("BILLING_ACCOUNT_ADMISSION_CONFIG_JSON")); err != nil {
			return fmt.Errorf("failed to configure account admission: %w", err)
		}
		configureCtx, configureDone := context.WithTimeout(context.Background(), 15*time.Second)
		app.fundedLaneStop, err = service.ConfigureFundedLaneRuntime(configureCtx, os.Getenv("BILLING_FUNDED_LANE_CONFIG_JSON"))
		configureDone()
		if err != nil {
			return fmt.Errorf("failed to configure funded lanes: %w", err)
		}
		if len(os.Args) > 1 && os.Args[1] == "funded-lane" {
			return service.RunFundedLaneMaintenance(context.Background(), os.Stdin, os.Stdout)
		}
		app.billingBatchStop, err = service.ConfigureBillingSettlementBatcher(os.Getenv("BILLING_SETTLEMENT_BATCH_CONFIG_JSON"))
		if err != nil {
			return err
		}
		// Opt-in shadow writes must not first discover a missing/incompatible table
		// inside a customer's financial settlement. Readiness never migrates.
		if err := model.CheckBillingProjectionProducerReady(context.Background(), model.DB); err != nil {
			return err
		}
	}
	modeCtx, modeDone := context.WithTimeout(context.Background(), 15*time.Second)
	err = model.ConfigureBillingModeGate(modeCtx, common.BillingHotSwitchEnabled())
	if err == nil && common.BillingHotSwitchEnabled() {
		err = model.ReloadBillingModeControl(modeCtx)
	}
	modeDone()
	if err != nil {
		return fmt.Errorf("initialize billing mode handover: %w", err)
	}
	model.SetBillingModeRuntimeCapabilities(processPolicy.role,
		processPolicy.capabilities&capabilityGatewayIngress != 0, processPolicy.billingSettlementWorker())
	if common.BillingHotSwitchEnabled() {
		model.SetBillingModeRuntimeReady(true, "")
		defer model.SetBillingModeRuntimeReady(false, "process_stopped")
	}

	common.SysLog(common.LogText("New API %s started", common.Version))
	common.SysLog(processPolicy.description())
	if os.Getenv("GIN_MODE") != "debug" {
		gin.SetMode(gin.ReleaseMode)
	}
	if common.DebugEnabled {
		common.SysLog(common.LogText("running in debug mode"))
	}

	kitutil.Debug.Store(common.DebugEnabled)

	if common.RedisEnabled {
		// for compatibility with old versions
		common.MemoryCacheEnabled = true
	}
	if common.MemoryCacheEnabled {
		common.SysLog(common.LogText("memory cache enabled"))
		common.SysLog(common.LogText("sync frequency: %d seconds", common.SyncFrequency))

		if err := model.RefreshChannelCache(context.Background()); err != nil {
			return fmt.Errorf("initial channel cache load failed: %w", err)
		}
	}

	// Warm pricing after channel cache initialization so Advanced Custom
	// endpoint inference can read cached route settings on first request.
	model.GetPricing()

	var balanceInterval time.Duration
	if value := os.Getenv("CHANNEL_UPDATE_FREQUENCY"); value != "" {
		frequency, err := strconv.Atoi(value)
		if err != nil || frequency <= 0 || frequency > 525600 {
			return errors.New("CHANNEL_UPDATE_FREQUENCY must be positive minutes, at most one year")
		}
		balanceInterval = time.Duration(frequency) * time.Minute
	}

	// The first plugin sync finishes before the server accepts requests, so no
	// request runs without the uploaded plugins.
	if err := controller.SyncTaskPluginsOnceContext(context.Background()); err != nil {
		if processPolicy.standalone() {
			return fmt.Errorf("standalone startup plugin synchronization failed: %w", err)
		}
		service.SyncTopicLoadFailed(model.SyncTopicPlugins, err)
		common.SysError("startup plugin load failed: " + common.MaskSensitiveLogInfo(err.Error()))
	}

	// Every node reloads a topic within seconds of a write to it on any node.
	// The periodic reloads below stay for writes that do not bump a topic.
	service.RegisterSyncTopic(model.SyncTopicOptions, model.LoadOptionsFromDatabaseContext)
	if common.MemoryCacheEnabled || common.IsMasterNode {
		service.RegisterSyncTopic(model.SyncTopicChannels, func(ctx context.Context) error {
			if common.MemoryCacheEnabled {
				if err := model.RefreshChannelCache(ctx); err != nil {
					return err
				}
			}
			return service.ScanScheduledPlugins(ctx)
		})
	}
	service.RegisterSyncTopic(model.SyncTopicAuthz, func(context.Context) error { return authz.ReloadPolicy() })
	service.RegisterSyncTopic(model.SyncTopicPlugins, controller.SyncTaskPluginsOnceContext)
	service.RegisterSyncTopic(model.SyncTopicOAuthProviders, func(context.Context) error { return oauth.LoadCustomProviders() })
	service.RegisterSyncTopic(model.SyncTopicModels, func(context.Context) error {
		model.RefreshPricing()
		return nil
	})
	if !common.RedisEnabled {
		// With Redis every node shares the plan cache.
		service.RegisterSyncTopic(model.SyncTopicSubscriptionPlans, func(context.Context) error { return model.PurgeSubscriptionPlanCache() })
	}

	// Wire task polling adaptor factory (breaks service -> relay import cycle).
	// Must run before the system task runner starts: the async_task_poll handler
	// calls service.RunTaskPollingOnce, which needs this factory set.
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor {
		a := relay.GetTaskAdaptor(platform)
		if a == nil {
			return nil
		}
		return a
	}
	service.ReportTaskFunc = requestplugin.ReportTask

	// Register the periodic channel test, balance update, upstream model update,
	// and async task polling (Midjourney / Suno / video) jobs as scheduled system tasks
	// (DB-lease dedup across masters + run history), then start the runner that
	// schedules and executes them. Master-only execution and the UpdateTask
	// switch are enforced inside the runner and each handler's Enabled().
	if processPolicy.standalone() {
		err = extension.Default().ApplyLifecycleForProcess(extension.PhaseBeforeBackgroundWorkers, extension.ProcessRole(processPolicy.role))
	} else {
		err = extension.Default().ApplyLifecycle(extension.PhaseBeforeBackgroundWorkers)
	}
	if err != nil {
		return fmt.Errorf("failed to apply extension startup lifecycle: %w", err)
	}
	if !processPolicy.standalone() || processPolicy.masterWorkers() {
		controller.RegisterScheduledSystemTasks()
	}

	if os.Getenv("BATCH_UPDATE_ENABLED") == "true" {
		common.BatchUpdateEnabled = true
		common.SysLog(common.LogText("batch update enabled with interval %ss", strconv.Itoa(common.BatchUpdateInterval)))
	}

	// Initialize HTTP server
	server := gin.New()
	if err := middleware.ConfigureTrustedProxies(server); err != nil {
		return fmt.Errorf("failed to configure trusted proxies: %w", err)
	}
	server.Use(middleware.PanicRecover())
	// This will cause SSE not to work!!!
	//server.Use(gzip.Gzip(gzip.DefaultCompression))
	server.Use(middleware.RequestId())
	server.Use(middleware.Version())
	server.Use(middleware.I18n())
	middleware.SetUpLogger(server)
	InjectUmamiAnalytics()
	InjectGoogleAnalytics()

	// 设置路由
	assets := router.WebAssets{
		BuildFS:   buildFS,
		IndexPage: indexPage,
		Disabled:  frontendAssetsDisabled,
	}
	if processPolicy.standalone() {
		err = router.SetProcessRouter(server, assets, extension.ProcessRole(processPolicy.role))
	} else {
		err = router.SetRouter(server, assets)
	}
	if err != nil {
		return fmt.Errorf("failed to initialize routes: %w", err)
	}
	var port = os.Getenv("PORT")
	if port == "" {
		port = strconv.Itoa(*common.Port)
	}

	listenAddress := httpListenAddress(port)
	httpIngress := desktopStartupHandler(server, httpBindHost(), os.Getenv("NEW_API_ELECTRON_STARTUP_PROOF"))
	if adminReadIngress {
		httpIngress, err = newAdminReadIngress(server)
		if err != nil {
			return err
		}
		listenAddress = net.JoinHostPort(adminReadIngressBindHost, port)
		common.SysLog("isolated admin aggregate ingress enabled; combined worker ownership unchanged")
	}
	srv := &http.Server{
		Addr:                         listenAddress,
		Handler:                      app.gate.Wrap(httpIngress),
		ConnContext:                  common.ConnContext,
		DisableGeneralOptionsHandler: adminReadIngress,
		ReadHeaderTimeout:            15 * time.Second,
		IdleTimeout:                  120 * time.Second,
		MaxHeaderBytes:               1 << 20,
	}

	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return fmt.Errorf("failed to bind HTTP server: %w", err)
	}
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(quit)
	safeToCloseResources = false
	app.StartProcess(processPolicy, balanceInterval, os.Getenv("ENABLE_PPROF") == "true")
	started = true
	if err := common.StartPyroScope(); err != nil {
		common.SysError("start pyroscope error: " + common.MaskSensitiveLogInfo(err.Error()))
	}
	serveErrors := make(chan error, 1)
	go func() { serveErrors <- srv.Serve(listener) }()
	common.LogStartupSuccess(startTime, httpBindHost(), port)

	var runErr error
	select {
	case sig := <-quit:
		common.SysLog(fmt.Sprintf("received signal: %v, shutting down...", sig))
	case err := <-serveErrors:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			runErr = fmt.Errorf("HTTP server stopped: %w", err)
			common.SysError(runErr.Error())
		}
	case err := <-app.workers.Failures():
		runErr = err
		common.SysError(err.Error())
	case err := <-app.pluginRefresh.Failures():
		runErr = err
		common.SysError(err.Error())
	case err := <-workerOwnerFailures:
		runErr = err
		common.SysError(err.Error())
	}
	safeToCloseResources = app.Shutdown(srv)
	common.WaitForDiskCacheRemover()
	if !safeToCloseResources {
		return errors.New("runtime shutdown or finalization did not complete")
	}

	// A worker may fail after SIGTERM selected the shutdown path. Shutdown
	// proved the group joined, so this read cannot block and preserves that
	// late failure instead of returning a successful process exit.
	if runErr == nil {
		runErr = app.workers.Wait(context.Background())
	}
	common.SysLog("server exited")
	return runErr
}

// Preserve the existing wildcard default, but allow an explicit loopback bind
// for local tools and isolated acceptance without exposing a fresh setup page.
func httpListenAddress(port string) string {
	return net.JoinHostPort(httpBindHost(), port)
}

func httpBindHost() string {
	if host := os.Getenv("HTTP_BIND_ADDRESS"); host != "" {
		return host
	}
	return os.Getenv("HOST")
}

func InjectUmamiAnalytics() {
	analyticsInjectBuilder := &strings.Builder{}
	if os.Getenv("UMAMI_WEBSITE_ID") != "" {
		umamiSiteID := os.Getenv("UMAMI_WEBSITE_ID")
		umamiScriptURL := os.Getenv("UMAMI_SCRIPT_URL")
		if umamiScriptURL == "" {
			umamiScriptURL = "https://analytics.umami.is/script.js"
		}
		analyticsInjectBuilder.WriteString("<script defer src=\"")
		analyticsInjectBuilder.WriteString(umamiScriptURL)
		analyticsInjectBuilder.WriteString("\" data-website-id=\"")
		analyticsInjectBuilder.WriteString(umamiSiteID)
		analyticsInjectBuilder.WriteString("\"></script>")
	}
	analyticsInjectBuilder.WriteString("<!--Umami QuantumNous-->\n")
	analyticsInject := []byte(analyticsInjectBuilder.String())
	placeholder := []byte("<!--umami-->\n")
	indexPage = bytes.ReplaceAll(indexPage, placeholder, analyticsInject)
}

func InjectGoogleAnalytics() {
	analyticsInjectBuilder := &strings.Builder{}
	if os.Getenv("GOOGLE_ANALYTICS_ID") != "" {
		gaID := os.Getenv("GOOGLE_ANALYTICS_ID")
		// Google Analytics 4 (gtag.js)
		analyticsInjectBuilder.WriteString("<script async src=\"https://www.googletagmanager.com/gtag/js?id=")
		analyticsInjectBuilder.WriteString(gaID)
		analyticsInjectBuilder.WriteString("\"></script>")
		analyticsInjectBuilder.WriteString("<script>")
		analyticsInjectBuilder.WriteString("window.dataLayer = window.dataLayer || [];")
		analyticsInjectBuilder.WriteString("function gtag(){dataLayer.push(arguments);}")
		analyticsInjectBuilder.WriteString("gtag('js', new Date());")
		analyticsInjectBuilder.WriteString("gtag('config', '")
		analyticsInjectBuilder.WriteString(gaID)
		analyticsInjectBuilder.WriteString("');")
		analyticsInjectBuilder.WriteString("</script>")
	}
	analyticsInjectBuilder.WriteString("<!--Google Analytics QuantumNous-->\n")
	analyticsInject := []byte(analyticsInjectBuilder.String())
	placeholder := []byte("<!--Google Analytics-->\n")
	indexPage = bytes.ReplaceAll(indexPage, placeholder, analyticsInject)
}

func registerStartupExtensions(workers *lifecycle.Group) error {
	// Compose the extension registry before any migration runs: model.InitDB
	// reads extension.Default() to append extension models to the core
	// AutoMigrate call and to run extension data steps. Registration is
	// build-time and explicit, so a wiring failure here must abort startup
	// rather than silently start with an unmigrated extension schema.
	registry := extension.NewRegistry()
	if err := imagegen.Register(registry, workers); err != nil {
		return err
	}
	if err := chuanapi.Register(registry); err != nil {
		return err
	}
	if err := canvaslink.Register(registry); err != nil {
		return err
	}
	if err := extension.SetDefault(registry); err != nil {
		return err
	}

	return nil
}

func initServingResources(managed bool) error {
	return initServingResourcesForProcess(managed, false)
}

func initServingResourcesForProcess(managed, standalone bool) error {
	var err error
	// Initialize model settings
	ratio_setting.InitRatioSettings()

	service.InitHttpClient()

	if err := chuanapi.RegisterRuntimeServices(); err != nil {
		common.FatalLog("failed to register chuanapi runtime services: " + err.Error())
		return err
	}
	// Runtime funding implementations are composed explicitly and frozen before
	// any request can create a BillingSession.
	fundingFactories := moneyport.NewFactoryRegistry()
	if err := service.RegisterHostFundingFactories(fundingFactories); err != nil {
		common.FatalLog("failed to register host funding factories: " + err.Error())
		return err
	}
	if err := chuanapi.RegisterFundingFactories(fundingFactories); err != nil {
		common.FatalLog("failed to register chuanapi funding factories: " + err.Error())
		return err
	}
	if err := service.ConfigureFundingFactoryRegistry(fundingFactories); err != nil {
		common.FatalLog("failed to configure funding factory registry: " + err.Error())
		return err
	}

	// Initialize SQL Database
	if !managed {
		if err := model.InitDB(); err != nil {
			return err
		}
	}
	if !common.IM21RolloutActive() {
		if err := model.CheckIM21LockedState(model.DB); err != nil {
			return err
		}
	}
	if !common.SpeedBillingEnabled() {
		if err := model.CheckBillingAccountAdmissionStartup(context.Background(), model.DB, os.Getenv("BILLING_ACCOUNT_ADMISSION_CONFIG_JSON")); err != nil {
			return err
		}
	}
	// Before the loads below: a write made while they run is reloaded later.
	service.ReadStartupSyncRevisions()
	if standalone || managed && common.SpeedBillingEnabled() {
		err = authz.InitFromDatabase(model.DB)
	} else {
		err = authz.Init(model.DB)
	}
	if err != nil {
		common.FatalLog(common.LogText("failed to initialize authorization: %s", err.Error()))
		return err
	}
	if common.IsMasterNode && !standalone && !common.SpeedBillingEnabled() {
		// The master rewrote the built-in role policies.
		model.BumpSyncTopic(model.SyncTopicAuthz)
	}
	if common.PasswordLoginEncryptionEnabled {
		if err = model.InitPasswordEncryption(); err != nil {
			common.FatalLog(common.LogText("failed to initialize password encryption: %s", err.Error()))
			return err
		}
	}

	if standalone {
		// Initial setup belongs to the explicit control API. Runtime startup
		// only reads this state; it does not backfill setup rows on a worker.
		constant.Setup = model.GetSetup() != nil
	} else {
		model.CheckSetup()
	}

	// The managed migrator already completed these option conversions.
	if common.IsMasterNode && !managed {
		if err := model.MigrateRetiredFrontendOptions(); err != nil {
			common.SysError(common.LogText("failed to migrate retired frontend options: %s", err.Error()))
		}
		// ChuanAPI still uses legacy sensitive-word options and per-group
		// exemptions. Do not convert them into the upstream global filter.
	}
	if standalone || os.Getenv("BILLING_ACCOUNT_ADMISSION_CONFIG_JSON") != "" {
		// A selected runtime must not admit paid work from defaults or a partial
		// option load. The strict loader returns fixed, non-sensitive errors;
		// startup aborts before background producers and the HTTP listener.
		if err := model.InitOptionMapStrict(); err != nil {
			return err
		}
	} else {
		model.InitOptionMap()
	}

	// 清理旧的磁盘缓存文件
	common.CleanupOldCacheFiles()

	// Initialize SQL Database
	if !managed {
		if err := model.InitLogDB(); err != nil {
			return err
		}
	}

	// Initialize Redis
	err = common.InitRedisClient()
	if err != nil {
		return err
	}
	if err = middleware.InitAPIRateLimitRedis(); err != nil {
		return err
	}

	// Initialize i18n
	err = i18n.Init()
	if err != nil {
		common.SysError(common.LogText("failed to initialize i18n: %s", err.Error()))
		// Don't return error, i18n is not critical
	} else {
		common.SysLog(common.LogText("i18n initialized with languages: %s", strings.Join(i18n.SupportedLanguages(), ", ")))
	}
	// Register user language loader for lazy loading
	i18n.SetUserLangLoader(model.GetUserLanguage)

	// Load custom OAuth providers from database
	err = oauth.LoadCustomProviders()
	if err != nil {
		common.SysError(common.LogText("failed to load custom OAuth providers: %s", err.Error()))
		// Don't return error, custom OAuth is not critical
		// The node sync loads them again on its first tick.
		service.SyncTopicLoadFailed(model.SyncTopicOAuthProviders, err)
	}

	return nil
}

func startExtensionRuntimeWorkers(workers *lifecycle.Group) { chuanapi.StartRuntimeWorkers(workers) }
