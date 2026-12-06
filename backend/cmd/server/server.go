package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/iliaatmazhitov/nexus/internal/health"
)

// serveHTTP владеет listener. Пул закрывается вызывающим run после остановки HTTP.
func serveHTTP(ctx context.Context, server *http.Server, listener net.Listener, h *health.Health, logger *slog.Logger, drain, timeout time.Duration) error {
	defer listener.Close()
	defer h.SetReady(false)
	defer server.Close()
	if err := ctx.Err(); err != nil {
		return err
	}

	serveCtx, stop := context.WithCancel(ctx)
	defer stop()
	g, gctx := errgroup.WithContext(serveCtx)

	h.SetReady(true)
	logger.Info("server started", "addr", listener.Addr().String())

	g.Go(func() error {
		defer stop()
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve: %w", err)
		}
		return nil
	})

	g.Go(func() error {
		<-gctx.Done()
		h.SetReady(false)
		if ctx.Err() == nil {
			// Serve уже завершился: ждать drain больше не нужно.
			return nil
		}

		logger.Info("not ready, draining", "drain", drain)
		time.Sleep(drain)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		logger.Info("shutting down")
		if err := server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
		return nil
	})

	if err := g.Wait(); err != nil {
		return err
	}
	logger.Info("stopped")
	return nil
}
