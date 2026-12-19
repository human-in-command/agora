package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// cleanupStack runs the registered cleanups in reverse order of registration.
type cleanupStack []func()

func (c *cleanupStack) add(fn func()) {
	*c = append(*c, fn)
}

func (c *cleanupStack) runAll() {
	for i := len(*c) - 1; i >= 0; i-- {
		(*c)[i]()
	}
}

// logStartup records the effective startup configuration.
func logStartup(logger *slog.Logger, cfg config, buildVersion, buildCommit string) {
	logger.Info("starting odea-server",
		slog.String("mode", string(cfg.Mode)),
		slog.String("profile", string(cfg.Profile)),
		slog.String("version", buildVersion),
		slog.String("commit", buildCommit),
		slog.String("timezone", domain.LocationOrUTC(cfg.Location).String()),
	)
}

// logInstanceModels loads the instance's own model files and logs the outcome.
func logInstanceModels(logger *slog.Logger, modelsDir string) {
	if modelsDir == "" {
		return
	}
	// A file that cannot be used must not keep the server from starting.
	tools, problems := domain.LoadInstanceModels(os.DirFS(modelsDir))
	logger.Info("instance model files loaded", slog.Any("tools", tools))
	for _, problem := range problems {
		logger.Warn("instance model file ignored", slog.String("error", problem.Error()))
	}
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
	logStartup(logger, cfg, buildVersion, buildCommit)
	logInstanceModels(logger, cfg.ModelsDir)

	runCtx, cancelFn := context.WithCancel(ctx)
	defer cancelFn()

	var cleanups cleanupStack
	defer cleanups.runAll()

	httpHandle, workerSvc, err := buildHandler(ctx, runCtx, cfg, clk, logger, &cleanups, buildInfo{version: buildVersion, commit: buildCommit})
	if err != nil {
		return err
	}

	var (
		wg    sync.WaitGroup
		errCh = make(chan error, 2)
	)

	if cfg.Mode == modeAPI || cfg.Mode == modeAll {
		if err := startHTTPServer(runCtx, cancelFn, cfg, logger, ln, httpHandle, &wg, errCh); err != nil {
			return err
		}
	}

	if cfg.Mode == modeWorker || cfg.Mode == modeAll {
		startWorkerLoop(runCtx, logger, workerSvc, &wg)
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

// startHTTPServer binds the listener, serves handler on it and arranges its
// graceful shutdown when runCtx ends.
func startHTTPServer(runCtx context.Context, cancelFn context.CancelFunc, cfg config, logger *slog.Logger, ln net.Listener, handler http.Handler, wg *sync.WaitGroup, errCh chan error) error {
	listener := ln
	if listener == nil {
		var err error
		listener, err = net.Listen("tcp", cfg.ListenAddr)
		if err != nil {
			return fmt.Errorf("listen on %s: %w", cfg.ListenAddr, err)
		}
	}

	srv := &http.Server{
		Handler:           handler,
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
	return nil
}

// startWorkerLoop runs the background worker until runCtx ends; without a
// worker service (no database) it only waits for the shutdown.
func startWorkerLoop(runCtx context.Context, logger *slog.Logger, workerSvc *app.WorkerService, wg *sync.WaitGroup) {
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
