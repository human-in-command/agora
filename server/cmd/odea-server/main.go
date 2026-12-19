// Command odea-server is the composition root for the Odea Go server.
// It parses startup configuration, initializes structured JSON logging,
// connects PostgreSQL (and Valkey in cluster profile), runs optional
// migrations, exposes the HTTP /api/v3/ API and/or background worker loop,
// and shuts down gracefully on SIGINT or SIGTERM.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // zone data for hosts and images that ship none

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/adapters/s3"
	"agora/server/internal/adapters/valkey"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// ServerVersion is overridden at build time via -ldflags "-X main.ServerVersion=...".
var ServerVersion = "dev"

// ServerCommit is overridden at build time via -ldflags "-X main.ServerCommit=...".
var ServerCommit = ""

func resolveBuildVersion(override string) string {
	if v := strings.TrimSpace(override); v != "" {
		return v
	}
	return "dev"
}

func resolveBuildCommit(override string) string {
	if c := strings.TrimSpace(override); c != "" {
		return c
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi != nil {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" {
				rev := strings.TrimSpace(s.Value)
				if rev != "" {
					if len(rev) > 12 {
						return rev[:12]
					}
					return rev
				}
			}
		}
	}
	return "dev"
}

type runMode string

const (
	modeAPI    runMode = "api"
	modeWorker runMode = "worker"
	modeAll    runMode = "all"
)

type deployProfile string

const (
	profileSolo    deployProfile = "solo"
	profileCluster deployProfile = "cluster"
)

type config struct {
	Mode                  runMode
	Profile               deployProfile
	ListenAddr            string
	DatabaseURL           string
	ValkeyAddr            string
	S3Endpoint            string
	S3AccessKey           string
	S3SecretKey           string
	S3Bucket              string
	S3Region              string
	S3UseSSL              bool
	SecretKeyHex          string
	SecretKeyID           string
	PasskeyRPID           string
	PublicURL             string
	StaticDir             string
	BinariesDir           string
	ModelsDir             string
	AutoMigrate           bool
	ShutdownTimeout       time.Duration
	WorkerFastInterval    time.Duration
	SessionExpireAfter    time.Duration
	StuckSessionThreshold time.Duration
	// Location is the instance time zone (ODEA_TIMEZONE, default UTC).
	Location *time.Location
}

type healthPayload struct {
	Status     string `json:"status"`
	ServerTime string `json:"server_time"`
	Version    string `json:"version"`
	Commit     string `json:"commit"`
	DeepCheck  bool   `json:"deep_check"`
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	cfg, err := parseConfig(os.Args[1:], os.Getenv)
	if err != nil {
		logger.Error("invalid server configuration", slog.String("error", err.Error()))
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, cfg, ports.RealClock{}, logger, nil); err != nil {
		logger.Error("odea-server exited with error", slog.String("error", err.Error()))
		os.Exit(1)
	}
}

func parseConfig(args []string, getenv func(string) string) (config, error) {
	defaultMode := getenv("ODEA_MODE")
	if defaultMode == "" {
		defaultMode = string(modeAll)
	}
	defaultProfile := getenv("ODEA_PROFILE")
	if defaultProfile == "" {
		defaultProfile = string(profileSolo)
	}
	defaultListen := getenv("ODEA_LISTEN_ADDR")
	if defaultListen == "" {
		defaultListen = getenv("ODEA_LISTEN")
	}
	if defaultListen == "" {
		defaultListen = "127.0.0.1:8080"
	}
	defaultDB := getenv("ODEA_DATABASE_URL")
	defaultValkey := getenv("ODEA_VALKEY_ADDR")
	defaultS3Endpoint := getenv("ODEA_S3_ENDPOINT")
	defaultS3AccessKey := getenv("ODEA_S3_ACCESS_KEY")
	defaultS3SecretKey := getenv("ODEA_S3_SECRET_KEY")
	defaultS3Bucket := getenv("ODEA_S3_BUCKET")
	if defaultS3Bucket == "" {
		defaultS3Bucket = "agora-attachments"
	}
	defaultS3Region := getenv("ODEA_S3_REGION")
	defaultS3UseSSL := parseBoolEnv(getenv("ODEA_S3_USE_SSL"))
	defaultSecretKeyHex := getenv("ODEA_SECRET_KEY")
	defaultSecretKeyID := getenv("ODEA_SECRET_KEY_ID")
	if defaultSecretKeyID == "" {
		defaultSecretKeyID = "v1"
	}
	defaultPasskeyRPID := getenv("ODEA_PASSKEY_RP_ID")
	defaultPublicURL := getenv("ODEA_PUBLIC_URL")
	defaultStaticDir := getenv("ODEA_STATIC_DIR")
	defaultBinariesDir := getenv("ODEA_BINARIES_DIR")
	defaultModelsDir := getenv("ODEA_MODELS_DIR")
	defaultMigrate := parseBoolEnv(getenv("ODEA_AUTO_MIGRATE"))

	defaultShutdown := 10 * time.Second
	if raw := getenv("ODEA_SHUTDOWN_TIMEOUT"); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil {
			return config{}, fmt.Errorf("parse ODEA_SHUTDOWN_TIMEOUT: %w", err)
		}
		defaultShutdown = parsed
	}

	var defaultWorkerFastInterval time.Duration
	if raw := getenv("ODEA_WORKER_FAST_INTERVAL"); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil {
			return config{}, fmt.Errorf("parse ODEA_WORKER_FAST_INTERVAL: %w", err)
		}
		defaultWorkerFastInterval = parsed
	}

	var defaultSessionExpiry time.Duration
	if raw := getenv("ODEA_SESSION_EXPIRY"); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil {
			return config{}, fmt.Errorf("parse ODEA_SESSION_EXPIRY: %w", err)
		}
		defaultSessionExpiry = parsed
	}

	var defaultStuckThreshold time.Duration
	if raw := getenv("ODEA_STUCK_SESSION_THRESHOLD"); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil {
			return config{}, fmt.Errorf("parse ODEA_STUCK_SESSION_THRESHOLD: %w", err)
		}
		defaultStuckThreshold = parsed
	}

	defaultTimezone := getenv("ODEA_TIMEZONE")

	fs := flag.NewFlagSet("odea-server", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	modeFlag := fs.String("mode", defaultMode, "server execution mode: api, worker, or all")
	profileFlag := fs.String("profile", defaultProfile, "deployment profile: solo or cluster")
	listenFlag := fs.String("listen", defaultListen, "HTTP listen address")
	dbFlag := fs.String("database-url", defaultDB, "PostgreSQL connection URL")
	valkeyFlag := fs.String("valkey-addr", defaultValkey, "Valkey address (cluster profile)")
	passkeyRPIDFlag := fs.String("passkey-rp-id", defaultPasskeyRPID, "optional WebAuthn passkey relying party ID")
	publicURLFlag := fs.String("public-url", defaultPublicURL, "optional public base URL (guest entry links and WebAuthn passkey origin)")
	staticDirFlag := fs.String("static-dir", defaultStaticDir, "optional directory of web UI static files")
	binariesDirFlag := fs.String("binaries-dir", defaultBinariesDir, "optional directory of published connector binaries and manifests")
	modelsDirFlag := fs.String("models-dir", defaultModelsDir, "optional directory of the instance's own model files (docs/reference/models.md)")
	migrateFlag := fs.Bool("auto-migrate", defaultMigrate, "apply SQL migrations on startup")
	shutdownFlag := fs.Duration("shutdown-timeout", defaultShutdown, "graceful shutdown timeout")
	workerFastFlag := fs.Duration("worker-fast-interval", defaultWorkerFastInterval, "optional fast worker loop interval override")
	sessionExpiryFlag := fs.Duration("session-expiry", defaultSessionExpiry, "optional idle session expiry duration override (default 720h)")
	stuckThresholdFlag := fs.Duration("stuck-session-threshold", defaultStuckThreshold, "optional stuck-session detection threshold override (default 30m)")

	timezoneFlag := fs.String("timezone", defaultTimezone, "IANA time zone of the instance, such as America/Montreal (default UTC)")

	if err := fs.Parse(args); err != nil {
		return config{}, err
	}

	mode := runMode(*modeFlag)
	switch mode {
	case modeAPI, modeWorker, modeAll:
	default:
		return config{}, fmt.Errorf("unsupported mode %q: expected api, worker, or all", *modeFlag)
	}

	profile := deployProfile(*profileFlag)
	switch profile {
	case profileSolo, profileCluster:
	default:
		return config{}, fmt.Errorf("unsupported profile %q: expected solo or cluster", *profileFlag)
	}

	if *shutdownFlag <= 0 {
		return config{}, fmt.Errorf("shutdown-timeout must be positive, got %s", *shutdownFlag)
	}
	if *workerFastFlag < 0 {
		return config{}, fmt.Errorf("worker-fast-interval must not be negative, got %s", *workerFastFlag)
	}
	if *sessionExpiryFlag < 0 {
		return config{}, fmt.Errorf("session-expiry must not be negative, got %s", *sessionExpiryFlag)
	}
	if *stuckThresholdFlag < 0 {
		return config{}, fmt.Errorf("stuck-session-threshold must not be negative, got %s", *stuckThresholdFlag)
	}

	location, err := loadLocation(*timezoneFlag)
	if err != nil {
		return config{}, err
	}

	return config{
		Mode:                  mode,
		Profile:               profile,
		ListenAddr:            *listenFlag,
		DatabaseURL:           strings.TrimSpace(*dbFlag),
		ValkeyAddr:            strings.TrimSpace(*valkeyFlag),
		S3Endpoint:            strings.TrimSpace(defaultS3Endpoint),
		S3AccessKey:           strings.TrimSpace(defaultS3AccessKey),
		S3SecretKey:           strings.TrimSpace(defaultS3SecretKey),
		S3Bucket:              strings.TrimSpace(defaultS3Bucket),
		S3Region:              strings.TrimSpace(defaultS3Region),
		S3UseSSL:              defaultS3UseSSL,
		SecretKeyHex:          strings.TrimSpace(defaultSecretKeyHex),
		SecretKeyID:           strings.TrimSpace(defaultSecretKeyID),
		PasskeyRPID:           strings.TrimSpace(*passkeyRPIDFlag),
		PublicURL:             strings.TrimRight(strings.TrimSpace(*publicURLFlag), "/"),
		StaticDir:             strings.TrimSpace(*staticDirFlag),
		BinariesDir:           strings.TrimSpace(*binariesDirFlag),
		ModelsDir:             strings.TrimSpace(*modelsDirFlag),
		AutoMigrate:           *migrateFlag,
		ShutdownTimeout:       *shutdownFlag,
		WorkerFastInterval:    *workerFastFlag,
		SessionExpireAfter:    *sessionExpiryFlag,
		StuckSessionThreshold: *stuckThresholdFlag,
		Location:              location,
	}, nil
}

// loadLocation resolves the instance time zone. An unknown name stops the
// startup: a silent fallback would fire wake-ups at the wrong hour.
func loadLocation(raw string) (*time.Location, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return time.UTC, nil
	}
	// time.LoadLocation takes "Local" for the host's zone, which is not an IANA name.
	if strings.EqualFold(name, "local") {
		return nil, fmt.Errorf("unknown ODEA_TIMEZONE %q: expected an IANA name such as Europe/London", name)
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("unknown ODEA_TIMEZONE %q: expected an IANA name such as Europe/London: %w", name, err)
	}
	return loc, nil
}

func parseBoolEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// newHandler builds a minimal health-only router when no database is wired
// (used by lightweight unit tests).
func newHandler(clk ports.Clock) http.Handler {
	return httpapi.NewRouter(httpapi.Dependencies{
		Version: resolveBuildVersion(ServerVersion),
		Commit:  resolveBuildCommit(ServerCommit),
		Clock:   clk,
	})
}

// run starts the configured server components and blocks until ctx is cancelled
// or a component fails. If ln is non-nil, it is used instead of binding
// cfg.ListenAddr (useful for tests).
func run(ctx context.Context, cfg config, clk ports.Clock, logger *slog.Logger, ln net.Listener) error {
	if cfg.Profile == "" {
		cfg.Profile = profileSolo
	}
	buildVersion := resolveBuildVersion(ServerVersion)
	buildCommit := resolveBuildCommit(ServerCommit)
	logger.Info("starting odea-server",
		slog.String("mode", string(cfg.Mode)),
		slog.String("profile", string(cfg.Profile)),
		slog.String("version", buildVersion),
		slog.String("commit", buildCommit),
		slog.String("timezone", domain.LocationOrUTC(cfg.Location).String()),
	)

	if cfg.ModelsDir != "" {
		// A file that cannot be used must not keep the server from starting.
		tools, problems := domain.LoadInstanceModels(os.DirFS(cfg.ModelsDir))
		logger.Info("instance model files loaded", slog.Any("tools", tools))
		for _, problem := range problems {
			logger.Warn("instance model file ignored", slog.String("error", problem.Error()))
		}
	}

	runCtx, cancelFn := context.WithCancel(ctx)
	defer cancelFn()

	var (
		pool       *pgxpool.Pool
		eventBus   ports.EventBus
		ephemeral  ports.EphemeralStore
		workerSvc  *app.WorkerService
		cleanups   []func()
		httpHandle http.Handler
	)
	defer func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}()

	if cfg.DatabaseURL != "" {
		var err error
		pool, err = postgres.NewPool(ctx, cfg.DatabaseURL)
		if err != nil {
			return fmt.Errorf("connect database: %w", err)
		}
		cleanups = append(cleanups, pool.Close)

		if cfg.AutoMigrate {
			if err := postgres.Migrate(ctx, pool); err != nil {
				return fmt.Errorf("auto-migrate database: %w", err)
			}
			logger.Info("database migrations verified")
		}

		switch cfg.Profile {
		case profileCluster:
			if cfg.ValkeyAddr == "" {
				return fmt.Errorf("cluster profile requires ODEA_VALKEY_ADDR")
			}
			vkClient, err := valkey.NewClient(ctx, valkey.Config{
				Addresses: strings.Split(cfg.ValkeyAddr, ","),
			})
			if err != nil {
				return fmt.Errorf("connect valkey: %w", err)
			}
			cleanups = append(cleanups, vkClient.Close)
			eventBus = valkey.NewEventBus(vkClient)
			ephemeral = valkey.NewEphemeralStore(vkClient)
		default:
			pgBus := postgres.NewEventBus(pool)
			cleanups = append(cleanups, func() { _ = pgBus.Close() })
			eventBus = pgBus
			ephemeral = postgres.NewEphemeralStore(pool, clk)
		}
		txMgr := postgres.NewTxManager(pool)
		authRepo := postgres.NewAuthRepo(pool)
		machineRepo := postgres.NewMachineRepo(pool)
		sessionRepo := postgres.NewSessionRepo(pool)
		gatewayRepo := postgres.NewGatewayRepo(pool)
		messagingRepo := postgres.NewMessagingRepo(pool)
		contentRepo := postgres.NewContentRepo(pool)
		orchestrationRepo := postgres.NewOrchestrationRepo(pool)
		projectsRepo := postgres.NewProjectsRepo(pool)
		uiRepo := postgres.NewUIRepo(pool)
		workerRepo := postgres.NewWorkerRepo(pool)
		incidentRepo := postgres.NewIncidentRepo(pool)
		conductRepo := postgres.NewConductRepo(pool)

		var objStore ports.ObjectStore
		if cfg.S3Endpoint != "" {
			s3Store, err := s3.NewObjectStore(s3.Config{
				Endpoint:  cfg.S3Endpoint,
				AccessKey: cfg.S3AccessKey,
				SecretKey: cfg.S3SecretKey,
				Bucket:    cfg.S3Bucket,
				Region:    cfg.S3Region,
				UseSSL:    cfg.S3UseSSL,
			})
			if err != nil {
				return fmt.Errorf("init s3 object store: %w", err)
			}
			if err := s3Store.EnsureBucket(ctx); err != nil {
				return fmt.Errorf("ensure s3 bucket: %w", err)
			}
			cleanups = append(cleanups, s3Store.CloseIdleConnections)
			objStore = s3Store
		} else {
			logger.Warn("ODEA_S3_ENDPOINT not set; using in-memory attachment store")
			objStore = s3.NewMemoryObjectStore()
		}

		var secretKeys domain.SecretKeyRing
		if cfg.SecretKeyHex != "" {
			secretKeys, err = domain.NewSecretKeyRingFromHex(cfg.SecretKeyID, cfg.SecretKeyHex)
			if err != nil {
				return fmt.Errorf("parse ODEA_SECRET_KEY: %w", err)
			}
		} else {
			logger.Warn("ODEA_SECRET_KEY not set; using ephemeral in-memory AEAD key")
			secretKeys, err = domain.NewEphemeralSecretKeyRing(cfg.SecretKeyID)
			if err != nil {
				return fmt.Errorf("generate ephemeral secret key: %w", err)
			}
		}

		authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
		enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk)
		machineSvc := app.NewMachineService(machineRepo)
		sessionSvc := app.NewSessionService(txMgr, sessionRepo, ephemeral, clk, ServerVersion)
		messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, eventBus, clk)
		messagingSvc.SetConductRepository(conductRepo)
		messagingSvc.SetLogger(logger)
		messagingSvc.SetLocation(cfg.Location)
		sessionSvc.SetLocation(cfg.Location)
		contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
		contentSvc.SetEventBus(eventBus)
		messagingSvc.SetContentService(contentSvc)
		contentSvc.SetThreadReadChecker(messagingSvc.CanReadThread)
		orchestrationSvc := app.NewOrchestrationService(txMgr, orchestrationRepo, machineRepo, sessionRepo, messagingSvc, eventBus, clk)
		messagingSvc.SetHibernatedHandoffWaker(orchestrationSvc)
		orchestrationSvc.SetContentService(contentSvc)
		wireEphemeralStores(ephemeral, authSvc, messagingSvc, orchestrationSvc)
		orchestrationSvc.SetSecretKeys(secretKeys)
		orchestrationSvc.SetConductRepository(conductRepo)
		orchestrationSvc.SetLogger(logger)
		sessionSvc.SetSpawnAttacher(orchestrationSvc)
		projectsSvc := app.NewProjectsService(txMgr, projectsRepo, clk)
		uiSvc := app.NewUIService(uiRepo, clk, ServerVersion)
		workerCfg := app.DefaultWorkerConfig()
		workerCfg.Location = cfg.Location
		if cfg.WorkerFastInterval > 0 {
			workerCfg.FastInterval = cfg.WorkerFastInterval
			if cfg.WorkerFastInterval < 10*time.Second {
				workerCfg.StaggerLoops = false
			}
		}
		if cfg.SessionExpireAfter > 0 {
			workerCfg.SessionExpireAfter = cfg.SessionExpireAfter
		}
		if cfg.StuckSessionThreshold > 0 {
			workerCfg.StuckSessionThreshold = cfg.StuckSessionThreshold
		}
		workerSvc = app.NewWorkerService(txMgr, workerRepo, eventBus, ephemeral, clk, logger, workerCfg)
		workerSvc.SetWarmHibernateOrchestrator(orchestrationSvc)
		workerSvc.SetExpiredHandoffRescuer(orchestrationSvc)

		metrics := httpapi.NewMetrics(func() httpapi.DBPoolStats {
			st := pool.Stat()
			return httpapi.DBPoolStats{
				AcquiredConns: st.AcquiredConns(),
				IdleConns:     st.IdleConns(),
				TotalConns:    st.TotalConns(),
			}
		})

		incidentSvc := app.NewIncidentService(incidentRepo, clk, logger, metrics)
		orchestrationSvc.SetIncidentService(incidentSvc)
		stuckDetector := app.NewStuckSessionDetector(
			workerRepo,
			incidentRepo,
			ephemeral,
			clk,
			logger,
			metrics,
			app.StuckSessionConfig{
				Threshold: workerCfg.StuckSessionThreshold,
			},
		)
		workerSvc.SetStuckDetector(stuckDetector)

		httpHandle = httpapi.NewRouter(httpapi.Dependencies{
			Version:          buildVersion,
			Commit:           buildCommit,
			Clock:            clk,
			Location:         cfg.Location,
			Logger:           logger,
			Metrics:          metrics,
			ShutdownCtx:      runCtx,
			ReadyCheck:       func(checkCtx context.Context) error { return pool.Ping(checkCtx) },
			DB:               pool,
			Auth:             authSvc,
			Enrollment:       enrollSvc,
			Machines:         machineSvc,
			Sessions:         sessionSvc,
			Messaging:        messagingSvc,
			Content:          contentSvc,
			Orchestration:    orchestrationSvc,
			Projects:         projectsSvc,
			UI:               uiSvc,
			Incidents:        incidentSvc,
			Conduct:          conductRepo,
			CommandUsage:     postgres.NewCommandUsageRepo(pool),
			PublicAgentNames: messagingRepo,
			TeamContexts:     uiRepo,
			EventBus:         eventBus,
			Ephemeral:        ephemeral,
			PasskeyRPID:      cfg.PasskeyRPID,
			PasskeyOrigin:    cfg.PublicURL,
			PublicURL:        cfg.PublicURL,
			StaticDir:        cfg.StaticDir,
			BinariesDir:      cfg.BinariesDir,
		})
	} else {
		httpHandle = httpapi.NewRouter(httpapi.Dependencies{
			Version:       buildVersion,
			Commit:        buildCommit,
			Clock:         clk,
			Logger:        logger,
			ShutdownCtx:   runCtx,
			PasskeyRPID:   cfg.PasskeyRPID,
			PasskeyOrigin: cfg.PublicURL,
			PublicURL:     cfg.PublicURL,
			StaticDir:     cfg.StaticDir,
			BinariesDir:   cfg.BinariesDir,
		})
	}

	var (
		wg    sync.WaitGroup
		errCh = make(chan error, 2)
	)

	if cfg.Mode == modeAPI || cfg.Mode == modeAll {
		listener := ln
		if listener == nil {
			var err error
			listener, err = net.Listen("tcp", cfg.ListenAddr)
			if err != nil {
				return fmt.Errorf("listen on %s: %w", cfg.ListenAddr, err)
			}
		}

		srv := &http.Server{
			Handler:           httpHandle,
			BaseContext:       func(net.Listener) context.Context { return runCtx },
			ReadHeaderTimeout: 5 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       60 * time.Second,
		}

		logger.Info("http server listening", slog.String("addr", listener.Addr().String()))

		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("http serve: %w", err)
				cancelFn()
			}
		}()

		wg.Add(1)
		go func() {
			defer wg.Done()
			<-runCtx.Done()
			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
			defer shutdownCancel()
			if err := srv.Shutdown(shutdownCtx); err != nil {
				errCh <- fmt.Errorf("http shutdown: %w", err)
			}
		}()
	}

	if cfg.Mode == modeWorker || cfg.Mode == modeAll {
		wg.Add(1)
		go func() {
			defer wg.Done()
			logger.Info("worker loop started")
			if workerSvc != nil {
				workerSvc.Run(runCtx)
			} else {
				<-runCtx.Done()
			}
			logger.Info("worker loop stopped")
		}()
	}

	<-runCtx.Done()
	wg.Wait()
	close(errCh)

	var firstErr error
	for err := range errCh {
		if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return firstErr
	}

	logger.Info("odea-server stopped cleanly")
	return nil
}
