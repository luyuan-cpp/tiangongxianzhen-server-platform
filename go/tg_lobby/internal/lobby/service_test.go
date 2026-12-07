package lobby

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/luyuan-cpp/tiangongxianzhen-server-platform/go/tg_lobby/internal/fairplay"
)

func TestFairPlayValidatorRejectsViolations(t *testing.T) {
	pol := fairplay.DefaultPolicy()
	cat := fairplay.DefaultCatalog()
	vols := fairplay.DefaultPassVolumes()
	if err := fairplay.Validate(pol, cat, vols); err != nil {
		t.Fatalf("default policy/catalog/volumes should pass: %v", err)
	}

	badCat := append([]fairplay.StoreItem(nil), cat...)
	badCat[0].CombatBonus = 5
	if err := fairplay.Validate(pol, badCat, vols); err == nil {
		t.Fatal("expected validator to reject non-zero combat_bonus SKU")
	}

	badVols := append([]fairplay.PassVolumeDef(nil), vols...)
	badVols[0].Expires = true
	if err := fairplay.Validate(pol, cat, badVols); err == nil {
		t.Fatal("expected validator to reject expiring pass volume")
	}

	badPol := pol
	badPol.StaminaGate = true
	if err := fairplay.Validate(badPol, cat, vols); err == nil {
		t.Fatal("expected validator to reject stamina_gate")
	}
}

func TestPlatformEndToEndLobbyFairStoreCloudSaveAndBridge(t *testing.T) {
	secret := "test-secret"
	var lastBattleCreate map[string]any
	battleMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/rooms" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&lastBattleCreate)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"room_id":"mock","ws_path":"/ws","combat_bonus":0}`))
	}))
	defer battleMock.Close()

	svc, err := NewService(secret, battleMock.URL, "ws://127.0.0.1:19200", "http://127.0.0.1:19180")
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	ts := httptest.NewServer(svc.Handler())
	defer ts.Close()

	// 1. CORS Preflight for WebGL / Minigames
	optReq, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/v1/auth/login", nil)
	optResp, err := http.DefaultClient.Do(optReq)
	if err != nil || optResp.StatusCode != http.StatusNoContent || optResp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("CORS preflight failed: %v status=%d", err, optResp.StatusCode)
	}

	// 2. Multi-channel Login (PC Steam + WeChat MiniGame)
	p1 := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{
		"channel": "steam", "platform_tier": "pc_console", "external_user_id": "steam_001", "nickname": "道友甲",
	})
	p2 := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{
		"channel": "wechat_mini", "platform_tier": "minigame_web", "external_user_id": "wx_002", "nickname": "道友乙",
	})

	// 3. Revisioned Cloud Save & 409 Conflict guard
	cs1 := postJSON[cloudSaveResp](t, ts.URL+"/api/v1/cloudsave/put", map[string]any{
		"player_id": p1.PlayerID, "expected_revision": 0, "payload_json": `{"blueprints":2}`,
	})
	if !cs1.OK || cs1.Revision != 1 {
		t.Fatalf("expected revision 1, got %+v", cs1)
	}
	rawStale, _ := json.Marshal(map[string]any{"player_id": p1.PlayerID, "expected_revision": 0, "payload_json": `{"stale":true}`})
	staleResp, _ := http.Post(ts.URL+"/api/v1/cloudsave/put", "application/json", bytes.NewReader(rawStale))
	if staleResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 conflict on stale cloudsave revision, got %d", staleResp.StatusCode)
	}

	// 4. Buy flagship full-map skin set, host-shared DLC, room theme, 4-pack, and minigame ad-free card
	_ = postJSON[map[string]any](t, ts.URL+"/api/v1/store/purchase", map[string]any{
		"player_id": p1.PlayerID, "sku_id": "map_skin_spring_wealth_set",
	})
	_ = postJSON[map[string]any](t, ts.URL+"/api/v1/store/purchase", map[string]any{
		"player_id": p1.PlayerID, "sku_id": "dlc_spring_jade_realm",
	})
	_ = postJSON[map[string]any](t, ts.URL+"/api/v1/store/purchase", map[string]any{
		"player_id": p1.PlayerID, "sku_id": "theme_spring_wealth_hall",
	})
	_ = postJSON[map[string]any](t, ts.URL+"/api/v1/store/purchase", map[string]any{
		"player_id": p1.PlayerID, "sku_id": "pack_pc_coop_4pack",
	})
	_ = postJSON[map[string]any](t, ts.URL+"/api/v1/store/purchase", map[string]any{
		"player_id": p2.PlayerID, "sku_id": "ad_free_forever_card",
	})
	adRes := postJSON[struct {
		OK                  bool   `json:"ok"`
		AdSkippedViaCard    bool   `json:"ad_skipped_via_card"`
		GrantedTrialMapSkin string `json:"granted_trial_map_skin"`
		CombatBonus         int    `json:"combat_bonus"`
	}](t, ts.URL+"/api/v1/ads/rewarded", map[string]any{
		"player_id": p2.PlayerID, "placement_id": "trial_map_skin_1match",
	})
	if !adRes.OK || !adRes.AdSkippedViaCard || adRes.GrantedTrialMapSkin != "map_skin_spring_wealth_set" || adRes.CombatBonus != 0 {
		t.Fatalf("expected ad-free card skip + trial map skin with 0 combat bonus, got %+v", adRes)
	}

	// 5. Party create, join, shared full-map skin, shared host DLC, start battle & reconnect ticket
	party := postJSON[partyResp](t, ts.URL+"/api/v1/party/create", map[string]any{
		"player_id": p1.PlayerID, "mode": "standard", "map_id": "jade_spring_realm", "affixes": []string{"rich_veins"},
	})
	joined := postJSON[partyResp](t, ts.URL+"/api/v1/party/join", map[string]any{
		"player_id": p2.PlayerID, "room_code": party.RoomCode,
	})
	if joined.SharedThemeID != "theme_spring_wealth_hall" || joined.SharedMapSkinID != "map_skin_spring_wealth_set" || joined.SharedThemeCombatBonus != 0 {
		t.Fatalf("expected shared spring theme & map skin with 0 combat bonus, got %+v", joined)
	}
	if len(joined.SharedDlcIDs) != 1 || joined.SharedDlcIDs[0] != "dlc_spring_jade_realm" {
		t.Fatalf("expected host-shared DLC access for whole party, got %+v", joined.SharedDlcIDs)
	}

	started := postJSON[partyResp](t, ts.URL+"/api/v1/party/start", map[string]any{
		"player_id": p1.PlayerID, "room_code": party.RoomCode, "map_id": "jade_spring_realm",
	})
	if !started.OK || started.JoinTicket == "" || lastBattleCreate["shared_map_skin_id"] != "map_skin_spring_wealth_set" || lastBattleCreate["map_id"] != "jade_spring_realm" {
		t.Fatalf("expected battle room with shared map skin and DLC map_id, got started=%+v battleReq=%+v", started, lastBattleCreate)
	}

	// 6. Multi-volume permanent non-expiring Pass shelf: settle XP in Vol 1, claim Tier 1, switch to Vol 2 (no reset!)
	settleBody, _ := json.Marshal(map[string]any{
		"room_id": started.RoomID, "room_code": party.RoomCode, "victory": true,
		"waves_cleared": 5, "shared_theme_id": "theme_spring_wealth_hall", "shared_map_skin_id": "map_skin_spring_wealth_set", "combat_bonus": 0,
		"players": []map[string]any{
			{"player_id": p1.PlayerID, "built_count": 4, "kills_assist": 12, "pass_xp_earned": 120, "spirit_jade": 80},
		},
	})
	sReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/match/settle", bytes.NewReader(settleBody))
	sReq.Header.Set("Content-Type", "application/json")
	sReq.Header.Set("X-TG-Signature", svc.signBodyHex(settleBody))
	sResp, err := http.DefaultClient.Do(sReq)
	if err != nil || sResp.StatusCode != http.StatusOK {
		t.Fatalf("settlement callback failed: %v status=%d", err, sResp.StatusCode)
	}

	claim := postJSON[struct {
		OK      bool `json:"ok"`
		Expires bool `json:"expires"`
	}](t, ts.URL+"/api/v1/pass/claim", map[string]any{
		"player_id": p1.PlayerID, "volume_id": "vol1_spring_fortune", "tier": 1,
	})
	if !claim.OK || claim.Expires {
		t.Fatalf("expected permanent vol1 pass claim ok with expires=false, got %+v", claim)
	}

	act := postJSON[struct {
		OK                 bool   `json:"ok"`
		ActivePassVolumeID string `json:"active_pass_volume_id"`
		Expires            bool   `json:"expires"`
	}](t, ts.URL+"/api/v1/pass/activate", map[string]any{
		"player_id": p1.PlayerID, "volume_id": "vol2_qingcheng_artisan",
	})
	if !act.OK || act.ActivePassVolumeID != "vol2_qingcheng_artisan" || act.Expires {
		t.Fatalf("expected pass volume switch to vol2_qingcheng_artisan, got %+v", act)
	}

	volsResp, err := http.Get(ts.URL + "/api/v1/pass/volumes?player_id=" + p1.PlayerID)
	if err != nil || volsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/pass/volumes failed: %v", err)
	}
	var volsData struct {
		OK               bool             `json:"ok"`
		AnyVolumeExpires bool             `json:"any_volume_expires"`
		Volumes          []passVolumeView `json:"volumes"`
	}
	_ = json.NewDecoder(volsResp.Body).Decode(&volsData)
	volsResp.Body.Close()
	if !volsData.OK || volsData.AnyVolumeExpires || len(volsData.Volumes) < 2 || volsData.Volumes[0].CurrentXP != 120 {
		t.Fatalf("expected 2 permanent volumes with preserved Vol1 XP=120, got %+v", volsData)
	}
}

func postJSON[T any](t *testing.T, url string, payload any) T {
	t.Helper()
	b, _ := json.Marshal(payload)
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatalf("POST %s failed: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		t.Fatalf("POST %s returned %d", url, resp.StatusCode)
	}
	var out T
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s failed: %v", url, err)
	}
	return out
}
