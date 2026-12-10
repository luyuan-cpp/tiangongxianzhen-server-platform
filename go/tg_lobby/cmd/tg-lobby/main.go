package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/luyuan-cpp/tiangongxianzhen-server-platform/go/tg_lobby/internal/lobby"
)

const defaultDevSecret = "tg-dev-shared-secret-change-in-prod"

func main() {
	addr := envOr("TG_LOBBY_ADDR", ":19180")
	env := strings.ToLower(envOr("TG_ENV", "dev"))
	battleHTTP := envOr("TG_BATTLE_HTTP_URL", "http://127.0.0.1:19200")
	battleWS := envOr("TG_BATTLE_WS_URL", "ws://127.0.0.1:19200")
	publicSelf := envOr("TG_LOBBY_PUBLIC_URL", "http://127.0.0.1:19180")
	secret := envOr("TG_SHARED_SECRET", defaultDevSecret)
	stateFile := os.Getenv("TG_STATE_FILE")

	if env == "production" && (secret == defaultDevSecret || len(secret) < 24) {
		log.Fatalf("refusing to boot in production with default or weak TG_SHARED_SECRET (need >= 24 chars)")
	}

	svc, err := lobby.NewService(secret, battleHTTP, battleWS, publicSelf)
	if err != nil {
		log.Fatalf("fairplay/lobby boot failed: %v", err)
	}
	if env == "production" {
		svc.SetStrictReceiptMode(true)
	}
	if stateFile != "" {
		if err := svc.EnablePersistence(stateFile); err != nil {
			log.Fatalf("failed to load persistence state %s: %v", stateFile, err)
		}
		log.Printf("[tiangongxianzhen-tg-lobby] persistence enabled at %s", stateFile)
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           svc.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		log.Printf("[tiangongxianzhen-tg-lobby] shutting down gracefully...")
		shCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shCtx)
		if err := svc.SaveState(); err != nil {
			log.Printf("[tiangongxianzhen-tg-lobby] final state flush failed: %v", err)
		}
	}()

	log.Printf("[tiangongxianzhen-tg-lobby] listening on %s (env=%s, battle=%s, CORS+FairPlay 0-P2W+HMAC enforced)", addr, env, battleHTTP)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
