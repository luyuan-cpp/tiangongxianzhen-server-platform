package lobby

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/luyuan-cpp/tiangongxianzhen-server-platform/go/tg_lobby/internal/xuanming"
)

func TestXuanmingRolloverPoolAndClockRollbackGuard(t *testing.T) {
	w0 := xuanming.FirstMonday05Utc8Ms + 100*xuanming.WeekMs
	p := xuanming.AdvanceRolloverPool(xuanming.RolloverPoolState{}, w0)
	if p.PoolCap != xuanming.RolloverWeeklyGrant {
		t.Fatalf("new player must start with 1-week cap %d, got %d", xuanming.RolloverWeeklyGrant, p.PoolCap)
	}
	p.Used = 100

	// Clock rollback must NOT reset or double-grant
	rb := xuanming.AdvanceRolloverPool(p, w0-xuanming.WeekMs)
	if rb.PoolCap != p.PoolCap || rb.Used != 100 {
		t.Fatalf("clock rollback mutated rollover pool: %+v", rb)
	}

	// Returning after 3 weeks carries unused 300 + 3*400 = 1500 (<= 1600 max)
	ret := xuanming.AdvanceRolloverPool(p, w0+3*xuanming.WeekMs)
	if ret.PoolCap != 1500 || ret.Used != 0 {
		t.Fatalf("expected 1500 rollover cap after 3 weeks away, got %+v", ret)
	}

	// Returning after 10 weeks clamps at 4-week ceiling (1600)
	clamped := xuanming.AdvanceRolloverPool(p, w0+10*xuanming.WeekMs)
	if clamped.PoolCap != xuanming.RolloverMaxPoolCap {
		t.Fatalf("expected cap clamp at %d, got %d", xuanming.RolloverMaxPoolCap, clamped.PoolCap)
	}
}

func TestXuanmingBackfillMatchmakingLoadoutsSeriesBundleAndRetroHonor(t *testing.T) {
	secret := "test-secret"
	battleMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"room_id":"m1","ws_path":"/ws","combat_bonus":0}`))
	}))
	defer battleMock.Close()

	svc, err := NewService(secret, battleMock.URL, "ws://127.0.0.1:19200", "http://127.0.0.1:19180")
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	ts := httptest.NewServer(svc.Handler())
	defer ts.Close()

	// Create 6 players: duo party (p1+p2) + 3 solo players (p3, p4, p5) -> exact 5P Wuxing squad + 6th overflow check
	p1 := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{"channel": "steam", "external_user_id": "xm_1", "nickname": "甲"})
	p2 := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{"channel": "steam", "external_user_id": "xm_2", "nickname": "乙"})
	p3 := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{"channel": "wechat_mini", "external_user_id": "xm_3", "nickname": "丙"})
	p4 := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{"channel": "wechat_mini", "external_user_id": "xm_4", "nickname": "丁"})
	p5 := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{"channel": "taptap", "external_user_id": "xm_5", "nickname": "戊"})
	p6 := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{"channel": "poki", "external_user_id": "xm_6", "nickname": "己"})

	// 1. Free 7-slot loadout save & equip + verify Wuxing 5 free skills & 5 free seals
	if len(xuanming.FreeCommanderSkills()) != 5 || len(xuanming.FreeArraySeals()) != 5 {
		t.Fatalf("expected Wuxing 5 free skills and 5 free seals")
	}
	_ = postJSON[map[string]any](t, ts.URL+"/api/v1/loadout/save", map[string]any{
		"player_id": p1.PlayerID,
		"preset": map[string]any{
			"slot": 5, "name": "离火青莲五行套",
			"skill_1_id": "skill_lihuo_fenzhen", "skill_2_id": "skill_qinglian_runsheng",
			"seal_id": "seal_lihuo_zhuo", "blueprint_id": "regen_bastion",
		},
	})

	// 1b. Party accepts up to 5 members and rejects 6th with 409
	fullParty := postJSON[partyResp](t, ts.URL+"/api/v1/party/create", map[string]any{"player_id": p1.PlayerID})
	for _, pid := range []string{p2.PlayerID, p3.PlayerID, p4.PlayerID, p5.PlayerID} {
		_ = postJSON[partyResp](t, ts.URL+"/api/v1/party/join", map[string]any{"player_id": pid, "room_code": fullParty.RoomCode})
	}
	raw6, _ := json.Marshal(map[string]any{"player_id": p6.PlayerID, "room_code": fullParty.RoomCode})
	resp6, _ := http.Post(ts.URL+"/api/v1/party/join", "application/json", bytes.NewReader(raw6))
	_ = resp6.Body.Close()
	if resp6.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 conflict when 6th player joins 5-player party, got %d", resp6.StatusCode)
	}

	// 2. Atomic unsplittable duo backfill into 5-player Wuxing match with 3 solos
	party := postJSON[partyResp](t, ts.URL+"/api/v1/party/create", map[string]any{"player_id": p1.PlayerID})
	_ = postJSON[partyResp](t, ts.URL+"/api/v1/party/join", map[string]any{"player_id": p2.PlayerID, "room_code": party.RoomCode})

	qDuo := postJSON[struct {
		OK     bool             `json:"ok"`
		Ticket matchTicketState `json:"ticket"`
	}](t, ts.URL+"/api/v1/match/enqueue", map[string]any{"player_id": p1.PlayerID, "room_code": party.RoomCode, "target_team_size": 5})
	if qDuo.Ticket.State != "queued" {
		t.Fatalf("expected duo queued waiting for 3 more, got %+v", qDuo.Ticket)
	}

	_ = postJSON[map[string]any](t, ts.URL+"/api/v1/match/enqueue", map[string]any{"player_id": p3.PlayerID, "target_team_size": 5})
	_ = postJSON[map[string]any](t, ts.URL+"/api/v1/match/enqueue", map[string]any{"player_id": p4.PlayerID, "target_team_size": 5})
	qFinal := postJSON[struct {
		OK     bool             `json:"ok"`
		Ticket matchTicketState `json:"ticket"`
	}](t, ts.URL+"/api/v1/match/enqueue", map[string]any{"player_id": p5.PlayerID, "target_team_size": 5})
	if qFinal.Ticket.State != "matched" || qFinal.Ticket.JoinTicket == "" {
		t.Fatalf("expected exact 5-player Wuxing match on p5 join, got %+v", qFinal.Ticket)
	}

	// Verify p1 & p2 (duo) ended up in the EXACT same matched room as p4 (never split!)
	r1, _ := http.Get(ts.URL + "/api/v1/match/status?player_id=" + p1.PlayerID)
	var st1 struct{ Ticket matchTicketState }
	_ = json.NewDecoder(r1.Body).Decode(&st1)
	r1.Body.Close()
	r2, _ := http.Get(ts.URL + "/api/v1/match/status?player_id=" + p2.PlayerID)
	var st2 struct{ Ticket matchTicketState }
	_ = json.NewDecoder(r2.Body).Decode(&st2)
	r2.Body.Close()
	if st1.Ticket.RoomID != qFinal.Ticket.RoomID || st2.Ticket.RoomID != qFinal.Ticket.RoomID {
		t.Fatalf("duo party split or unmatched! p1=%s p2=%s p4=%s", st1.Ticket.RoomID, st2.Ticket.RoomID, qFinal.Ticket.RoomID)
	}

	// 3. Steam-style 8.5x Complete-the-Set series bundle (buy 1 item first, quote deducts it!)
	_ = postJSON[map[string]any](t, ts.URL+"/api/v1/store/purchase", map[string]any{"player_id": p1.PlayerID, "sku_id": "emote_spring_wealth_pack"})
	qResp, _ := http.Get(ts.URL + "/api/v1/store/series_bundle?player_id=" + p1.PlayerID + "&series_id=spring_wealth_series")
	var quote seriesBundleQuote
	_ = json.NewDecoder(qResp.Body).Decode(&quote)
	qResp.Body.Close()
	if len(quote.MissingSkus) != 4 || quote.DiscountPriceCents >= quote.OriginalPriceCents || quote.CombatBonus != 0 {
		t.Fatalf("unexpected series quote after owning 1/5 items: %+v", quote)
	}
	bought := postJSON[struct {
		OK          bool     `json:"ok"`
		GrantedSkus []string `json:"granted_skus"`
		CombatBonus int      `json:"combat_bonus"`
	}](t, ts.URL+"/api/v1/store/buy_series_bundle", map[string]any{
		"player_id": p1.PlayerID, "series_id": "spring_wealth_series", "expected_price_cents": quote.DiscountPriceCents,
	})
	if !bought.OK || len(bought.GrantedSkus) != 4 || bought.CombatBonus != 0 {
		t.Fatalf("series bundle purchase failed: %+v", bought)
	}

	// 4. Firework anti-chore weekly cap (300 jade max / week)
	totalGranted := 0
	for i := 0; i < 8; i++ {
		fw := postJSON[struct {
			GrantedJade int `json:"granted_jade"`
		}](t, ts.URL+"/api/v1/social/firework_claim", map[string]any{"player_id": p3.PlayerID})
		totalGranted += fw.GrantedJade
	}
	if totalGranted != xuanming.FireworkWeeklyJadeCap {
		t.Fatalf("expected firework weekly cap %d, got %d", xuanming.FireworkWeeklyJadeCap, totalGranted)
	}

	// 5. Season 12-point overflow -> free retro honor unlock
	svc.mu.Lock()
	rec1 := svc.players[p1.PlayerID]
	rec1.RetroTargetSeasonID = 3
	for i := 0; i < 12; i++ {
		svc.applySeasonSettlementLocked(rec1, true, xuanming.SeasonAnchorMs+xuanming.DayMs)
	}
	unlockedS1 := rec1.UnlockedHonors[1]
	unlockedS3 := rec1.UnlockedHonors[3]
	svc.mu.Unlock()
	if !unlockedS1 || !unlockedS3 {
		t.Fatalf("expected both active S1 and retro target S3 permanently unlocked for free, got S1=%v S3=%v", unlockedS1, unlockedS3)
	}
}
