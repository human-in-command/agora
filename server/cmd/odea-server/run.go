package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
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
