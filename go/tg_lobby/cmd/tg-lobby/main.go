package main

import (
	"log"
	"net/http"
	"os"

	"github.com/luyuan-java/tiangongxianzhen-server-platform/go/tg_lobby/internal/lobby"
)

func main() {
	addr := envOr("TG_LOBBY_ADDR", ":19180")
	battleHTTP := envOr("TG_BATTLE_HTTP_URL", "http://127.0.0.1:19200")
	battleWS := envOr("TG_BATTLE_WS_URL", "ws://127.0.0.1:19200")
	publicSelf := envOr("TG_LOBBY_PUBLIC_URL", "http://127.0.0.1:19180")
	secret := envOr("TG_SHARED_SECRET", "tg-dev-shared-secret-change-in-prod")

	svc, err := lobby.NewService(secret, battleHTTP, battleWS, publicSelf)
	if err != nil {
		log.Fatalf("fairplay/lobby boot failed: %v", err)
	}
	log.Printf("[tiangongxianzhen-tg-lobby] listening on %s (battle=%s, CORS+FairPlay 0-P2W enforced)", addr, battleHTTP)
	if err := http.ListenAndServe(addr, svc.Handler()); err != nil {
		log.Fatal(err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
