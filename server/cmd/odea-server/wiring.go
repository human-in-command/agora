package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/adapters/s3"
	"agora/server/internal/adapters/valkey"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// buildInfo is the version and commit the server reports.
type buildInfo struct {
	version string
	commit  string
}

// buildHandler wires the HTTP handler and, when a database is configured,
// the worker service. Without a database it only serves the health routes.
func buildHandler(ctx, runCtx context.Context, cfg config, clk ports.Clock, logger *slog.Logger, cleanups *cleanupStack, build buildInfo) (http.Handler, *app.WorkerService, error) {
	if cfg.DatabaseURL == "" {
		return httpapi.NewRouter(httpapi.Dependencies{
			Version:       build.version,
			Commit:        build.commit,
			Clock:         clk,
			Logger:        logger,
			ShutdownCtx:   runCtx,
			PasskeyRPID:   cfg.PasskeyRPID,
			PasskeyOrigin: cfg.PublicURL,
			PublicURL:     cfg.PublicURL,
			StaticDir:     cfg.StaticDir,
			BinariesDir:   cfg.BinariesDir,
		}), nil, nil
	}
	return buildDatabaseHandler(ctx, runCtx, cfg, clk, logger, cleanups, build)
}

// connectDatabase opens the PostgreSQL pool and applies the migrations when
// requested.
func connectDatabase(ctx context.Context, cfg config, logger *slog.Logger, cleanups *cleanupStack) (*pgxpool.Pool, error) {
	pool, err := postgres.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("connect database: %w", err)
	}
	cleanups.add(pool.Close)

	if cfg.AutoMigrate {
		if err := postgres.Migrate(ctx, pool); err != nil {
			return nil, fmt.Errorf("auto-migrate database: %w", err)
		}
		logger.Info("database migrations verified")
	}
	return pool, nil
}

// openEventBackends builds the event bus and the ephemeral store of the
// deployment profile: Valkey for the cluster profile, PostgreSQL otherwise.
func openEventBackends(ctx context.Context, cfg config, pool *pgxpool.Pool, clk ports.Clock, cleanups *cleanupStack) (ports.EventBus, ports.EphemeralStore, error) {
	switch cfg.Profile {
	case profileCluster:
		if cfg.ValkeyAddr == "" {
			return nil, nil, fmt.Errorf("cluster profile requires ODEA_VALKEY_ADDR")
		}
		vkClient, err := valkey.NewClient(ctx, valkey.Config{
			Addresses: strings.Split(cfg.ValkeyAddr, ","),
		})
		if err != nil {
			return nil, nil, fmt.Errorf("connect valkey: %w", err)
		}
		cleanups.add(vkClient.Close)
		return valkey.NewEventBus(vkClient), valkey.NewEphemeralStore(vkClient), nil
	default:
		pgBus := postgres.NewEventBus(pool)
		cleanups.add(func() { _ = pgBus.Close() })
		return pgBus, postgres.NewEphemeralStore(pool, clk), nil
	}
}

// openObjectStore builds the attachment store: S3 when an endpoint is set,
// in memory otherwise.
func openObjectStore(ctx context.Context, cfg config, logger *slog.Logger, cleanups *cleanupStack) (ports.ObjectStore, error) {
	if cfg.S3Endpoint == "" {
		logger.Warn("ODEA_S3_ENDPOINT not set; using in-memory attachment store")
		return s3.NewMemoryObjectStore(), nil
	}
	s3Store, err := s3.NewObjectStore(s3.Config{
		Endpoint:  cfg.S3Endpoint,
		AccessKey: cfg.S3AccessKey,
		SecretKey: cfg.S3SecretKey,
		Bucket:    cfg.S3Bucket,
		Region:    cfg.S3Region,
		UseSSL:    cfg.S3UseSSL,
	})
	if err != nil {
		return nil, fmt.Errorf("init s3 object store: %w", err)
	}
	if err := s3Store.EnsureBucket(ctx); err != nil {
		return nil, fmt.Errorf("ensure s3 bucket: %w", err)
	}
	cleanups.add(s3Store.CloseIdleConnections)
	return s3Store, nil
}

// loadSecretKeys parses the configured secret key, or generates an ephemeral
// one when none is set.
func loadSecretKeys(cfg config, logger *slog.Logger) (domain.SecretKeyRing, error) {
	if cfg.SecretKeyHex != "" {
		secretKeys, err := domain.NewSecretKeyRingFromHex(cfg.SecretKeyID, cfg.SecretKeyHex)
		if err != nil {
			return domain.SecretKeyRing{}, fmt.Errorf("parse ODEA_SECRET_KEY: %w", err)
		}
		return secretKeys, nil
	}
	logger.Warn("ODEA_SECRET_KEY not set; using ephemeral in-memory AEAD key")
	secretKeys, err := domain.NewEphemeralSecretKeyRing(cfg.SecretKeyID)
	if err != nil {
		return domain.SecretKeyRing{}, fmt.Errorf("generate ephemeral secret key: %w", err)
	}
	return secretKeys, nil
}

// repositories groups the PostgreSQL repositories the services share.
type repositories struct {
	txMgr         *postgres.TxManager
	auth          *postgres.AuthRepo
	machine       *postgres.MachineRepo
	session       *postgres.SessionRepo
	gateway       *postgres.GatewayRepo
	messaging     *postgres.MessagingRepo
	content       *postgres.ContentRepo
	orchestration *postgres.OrchestrationRepo
	projects      *postgres.ProjectsRepo
	ui            *postgres.UIRepo
	worker        *postgres.WorkerRepo
	incident      *postgres.IncidentRepo
	conduct       *postgres.ConductRepo
}

func newRepositories(pool *pgxpool.Pool) repositories {
	return repositories{
		txMgr:         postgres.NewTxManager(pool),
		auth:          postgres.NewAuthRepo(pool),
		machine:       postgres.NewMachineRepo(pool),
		session:       postgres.NewSessionRepo(pool),
		gateway:       postgres.NewGatewayRepo(pool),
		messaging:     postgres.NewMessagingRepo(pool),
		content:       postgres.NewContentRepo(pool),
		orchestration: postgres.NewOrchestrationRepo(pool),
		projects:      postgres.NewProjectsRepo(pool),
		ui:            postgres.NewUIRepo(pool),
		worker:        postgres.NewWorkerRepo(pool),
		incident:      postgres.NewIncidentRepo(pool),
		conduct:       postgres.NewConductRepo(pool),
	}
}

// services groups the application services the HTTP layer and the worker use.
type services struct {
	auth          *app.AuthService
	enrollment    *app.EnrollmentService
	machines      *app.MachineService
	sessions      *app.SessionService
	messaging     *app.MessagingService
	content       *app.ContentService
	orchestration *app.OrchestrationService
	projects      *app.ProjectsService
	ui            *app.UIService
}

// stores groups the infrastructure the services are built on.
type stores struct {
	eventBus   ports.EventBus
	ephemeral  ports.EphemeralStore
	objStore   ports.ObjectStore
	secretKeys domain.SecretKeyRing
}

func newServices(cfg config, logger *slog.Logger, clk ports.Clock, repos repositories, st stores) services {
	authSvc := app.NewAuthService(repos.txMgr, repos.auth, repos.machine, repos.session, repos.gateway, clk)
	enrollSvc := app.NewEnrollmentService(repos.txMgr, repos.auth, repos.machine, clk)
	machineSvc := app.NewMachineService(repos.machine)
	sessionSvc := app.NewSessionService(repos.txMgr, repos.session, st.ephemeral, clk, ServerVersion)
	messagingSvc := app.NewMessagingService(repos.txMgr, repos.messaging, repos.auth, st.eventBus, clk)
	messagingSvc.SetConductRepository(repos.conduct)
	messagingSvc.SetLogger(logger)
	messagingSvc.SetLocation(cfg.Location)
	sessionSvc.SetLocation(cfg.Location)
	contentSvc := app.NewContentService(repos.txMgr, repos.content, st.objStore, clk, st.secretKeys)
	contentSvc.SetEventBus(st.eventBus)
	messagingSvc.SetContentService(contentSvc)
	contentSvc.SetThreadReadChecker(messagingSvc.CanReadThread)
	orchestrationSvc := app.NewOrchestrationService(repos.txMgr, repos.orchestration, repos.machine, repos.session, messagingSvc, st.eventBus, clk)
	messagingSvc.SetHibernatedHandoffWaker(orchestrationSvc)
	orchestrationSvc.SetContentService(contentSvc)
	wireEphemeralStores(st.ephemeral, authSvc, messagingSvc, orchestrationSvc)
	orchestrationSvc.SetSecretKeys(st.secretKeys)
	orchestrationSvc.SetConductRepository(repos.conduct)
	orchestrationSvc.SetLogger(logger)
	sessionSvc.SetSpawnAttacher(orchestrationSvc)
	return services{
		auth:          authSvc,
		enrollment:    enrollSvc,
		machines:      machineSvc,
		sessions:      sessionSvc,
		messaging:     messagingSvc,
		content:       contentSvc,
		orchestration: orchestrationSvc,
		projects:      app.NewProjectsService(repos.txMgr, repos.projects, clk),
		ui:            app.NewUIService(repos.ui, clk, ServerVersion),
	}
}

// newWorkerConfig applies the configured overrides to the default worker
// configuration.
func newWorkerConfig(cfg config) app.WorkerConfig {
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
	return workerCfg
}

// workerParts groups the worker service with what the router also needs.
type workerParts struct {
	svc       *app.WorkerService
	metrics   *httpapi.Metrics
	incidents *app.IncidentService
}

func newWorker(cfg config, clk ports.Clock, logger *slog.Logger, pool *pgxpool.Pool, repos repositories, svcs services, st stores) workerParts {
	workerCfg := newWorkerConfig(cfg)
	workerSvc := app.NewWorkerService(repos.txMgr, repos.worker, st.eventBus, st.ephemeral, clk, logger, workerCfg)
	workerSvc.SetWarmHibernateOrchestrator(svcs.orchestration)
	workerSvc.SetExpiredHandoffRescuer(svcs.orchestration)

	metrics := httpapi.NewMetrics(func() httpapi.DBPoolStats {
		ps := pool.Stat()
		return httpapi.DBPoolStats{
			AcquiredConns: ps.AcquiredConns(),
			IdleConns:     ps.IdleConns(),
			TotalConns:    ps.TotalConns(),
		}
	})

	incidentSvc := app.NewIncidentService(repos.incident, clk, logger, metrics)
	svcs.orchestration.SetIncidentService(incidentSvc)
	stuckDetector := app.NewStuckSessionDetector(
		repos.worker,
		repos.incident,
		st.ephemeral,
		clk,
		logger,
		metrics,
		app.StuckSessionConfig{
			Threshold: workerCfg.StuckSessionThreshold,
		},
	)
	workerSvc.SetStuckDetector(stuckDetector)
	return workerParts{svc: workerSvc, metrics: metrics, incidents: incidentSvc}
}

// buildDatabaseHandler wires every dependency on the configured database and
// returns the full API handler with the worker service.
func buildDatabaseHandler(ctx, runCtx context.Context, cfg config, clk ports.Clock, logger *slog.Logger, cleanups *cleanupStack, build buildInfo) (http.Handler, *app.WorkerService, error) {
	pool, err := connectDatabase(ctx, cfg, logger, cleanups)
	if err != nil {
		return nil, nil, err
	}
	eventBus, ephemeral, err := openEventBackends(ctx, cfg, pool, clk, cleanups)
	if err != nil {
		return nil, nil, err
	}
	repos := newRepositories(pool)
	objStore, err := openObjectStore(ctx, cfg, logger, cleanups)
	if err != nil {
		return nil, nil, err
	}
	secretKeys, err := loadSecretKeys(cfg, logger)
	if err != nil {
		return nil, nil, err
	}

	st := stores{eventBus: eventBus, ephemeral: ephemeral, objStore: objStore, secretKeys: secretKeys}
	svcs := newServices(cfg, logger, clk, repos, st)
	worker := newWorker(cfg, clk, logger, pool, repos, svcs, st)

	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:          build.version,
		Commit:           build.commit,
		Clock:            clk,
		Location:         cfg.Location,
		Logger:           logger,
		Metrics:          worker.metrics,
		ShutdownCtx:      runCtx,
		ReadyCheck:       func(checkCtx context.Context) error { return pool.Ping(checkCtx) },
		DB:               pool,
		Auth:             svcs.auth,
		Enrollment:       svcs.enrollment,
		Machines:         svcs.machines,
		Sessions:         svcs.sessions,
		Messaging:        svcs.messaging,
		Content:          svcs.content,
		Orchestration:    svcs.orchestration,
		Projects:         svcs.projects,
		UI:               svcs.ui,
		Incidents:        worker.incidents,
		Conduct:          repos.conduct,
		CommandUsage:     postgres.NewCommandUsageRepo(pool),
		PublicAgentNames: repos.messaging,
		TeamContexts:     repos.ui,
		EventBus:         eventBus,
		Ephemeral:        ephemeral,
		PasskeyRPID:      cfg.PasskeyRPID,
		PasskeyOrigin:    cfg.PublicURL,
		PublicURL:        cfg.PublicURL,
		StaticDir:        cfg.StaticDir,
		BinariesDir:      cfg.BinariesDir,
	})
	return handler, worker.svc, nil
}
