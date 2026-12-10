package lobby

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestPaymentStrictReceiptVerificationAndWebhookAutoRevoke(t *testing.T) {
	secret := "prod-pay-secret-0123456789abcdef"
	stateFile := filepath.Join(t.TempDir(), "tg_pay_state.json")

	svc, err := NewService(secret, "http://127.0.0.1:19200", "ws://127.0.0.1:19200", "http://127.0.0.1:19180")
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	svc.SetStrictReceiptMode(true)
	if err := svc.EnablePersistence(stateFile); err != nil {
		t.Fatalf("EnablePersistence: %v", err)
	}
	ts := httptest.NewServer(svc.Handler())

	buyer := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{
		"channel": "steam", "platform_tier": "pc_console", "external_user_id": "pay_u1", "nickname": "支付测试甲",
	})
	friend := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{
		"channel": "taptap", "platform_tier": "all", "external_user_id": "pay_u2", "nickname": "支付测试乙",
	})

	// 1. Unsigned receipt MUST be rejected with 401 in strict production mode
	rawUnsigned, _ := json.Marshal(map[string]any{
		"player_id": buyer.PlayerID, "sku_id": "light_card_30d", "receipt_id": "rcpt_unsigned_1",
	})
	uResp, _ := http.Post(ts.URL+"/api/v1/store/purchase", "application/json", bytes.NewReader(rawUnsigned))
	_ = uResp.Body.Close()
	if uResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unsigned receipt in strict mode, got %d", uResp.StatusCode)
	}

	// 2. Signed self-purchase (light_card_30d) & signed friend gift (sigil_taiji_fortune) succeed
	sigSelf := svc.SignReceipt("steam", buyer.PlayerID, "light_card_30d", 1800, "rcpt_steam_lc1")
	lcBuy := postJSON[struct {
		OK              bool `json:"ok"`
		LightCardActive bool `json:"light_card_active"`
	}](t, ts.URL+"/api/v1/store/purchase", map[string]any{
		"player_id": buyer.PlayerID, "sku_id": "light_card_30d", "channel": "steam",
		"receipt_id": "rcpt_steam_lc1", "receipt_sig": sigSelf,
	})
	if !lcBuy.OK || !lcBuy.LightCardActive {
		t.Fatalf("signed light card purchase failed: %+v", lcBuy)
	}

	sigGift := svc.SignReceipt("steam", buyer.PlayerID, "sigil_taiji_fortune", 600, "rcpt_steam_gift1")
	giftBuy := postJSON[struct {
		OK     bool   `json:"ok"`
		GiftID string `json:"gift_id"`
	}](t, ts.URL+"/api/v1/store/purchase", map[string]any{
		"player_id": buyer.PlayerID, "sku_id": "sigil_taiji_fortune", "channel": "steam",
		"receipt_id": "rcpt_steam_gift1", "receipt_sig": sigGift, "gift_to_player_id": friend.PlayerID,
	})
	if !giftBuy.OK || giftBuy.GiftID == "" {
		t.Fatalf("signed gift purchase failed: %+v", giftBuy)
	}

	// 3. Restart server & send HMAC-signed chargeback webhooks for BOTH self-purchase and gift
	ts.Close()
	svc2, _ := NewService(secret, "http://127.0.0.1:19200", "ws://127.0.0.1:19200", "http://127.0.0.1:19180")
	svc2.SetStrictReceiptMode(true)
	if err := svc2.EnablePersistence(stateFile); err != nil {
		t.Fatalf("EnablePersistence 2: %v", err)
	}
	ts2 := httptest.NewServer(svc2.Handler())
	defer ts2.Close()

	// Unsigned webhook rejected with 401
	whBody1, _ := json.Marshal(map[string]any{"event_type": "chargeback", "channel": "steam", "receipt_id": "rcpt_steam_gift1"})
	uWh, _ := http.Post(ts2.URL+"/api/v1/payment/webhook", "application/json", bytes.NewReader(whBody1))
	_ = uWh.Body.Close()
	if uWh.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unsigned payment webhook, got %d", uWh.StatusCode)
	}

	sendWebhook := func(payload map[string]any) {
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest(http.MethodPost, ts2.URL+"/api/v1/payment/webhook", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-TG-Signature", svc2.signBodyHex(b))
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("signed webhook failed: err=%v status=%d", err, resp.StatusCode)
		}
		_ = resp.Body.Close()
	}

	sendWebhook(map[string]any{"event_type": "chargeback", "channel": "steam", "receipt_id": "rcpt_steam_gift1", "reason": "fraud"})
	sendWebhook(map[string]any{"event_type": "refund", "channel": "steam", "receipt_id": "rcpt_steam_lc1", "reason": "user_refund"})

	// Verify recipient lost gifted sigil AND buyer lost refunded light card!
	friendAfter := postJSON[loginResp](t, ts2.URL+"/api/v1/auth/login", map[string]any{
		"channel": "taptap", "platform_tier": "all", "external_user_id": "pay_u2", "nickname": "支付测试乙",
	})
	if friendAfter.EquippedCoreSigilID != "" {
		t.Fatalf("expected chargeback webhook to unequip gifted sigil, got %s", friendAfter.EquippedCoreSigilID)
	}
	for _, sku := range friendAfter.OwnedSkus {
		if sku == "sigil_taiji_fortune" {
			t.Fatal("expected chargeback webhook to revoke gifted sigil from recipient OwnedSkus")
		}
	}
	buyerAfter := postJSON[loginResp](t, ts2.URL+"/api/v1/auth/login", map[string]any{
		"channel": "steam", "platform_tier": "pc_console", "external_user_id": "pay_u1", "nickname": "支付测试甲",
	})
	if buyerAfter.LightCardActive {
		t.Fatal("expected refund webhook to revoke light card active duration")
	}

	// Verify audit ledger rejects unsigned request (401) and exposes both refunded receipts when signed
	audUnauth, _ := http.Get(ts2.URL + "/api/v1/payment/audit?player_id=" + buyer.PlayerID)
	_ = audUnauth.Body.Close()
	if audUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unsigned payment audit request, got %d", audUnauth.StatusCode)
	}
	audReq, _ := http.NewRequest(http.MethodGet, ts2.URL+"/api/v1/payment/audit?player_id="+buyer.PlayerID, nil)
	audReq.Header.Set("X-TG-Signature", svc2.signBodyHex([]byte(buyer.PlayerID)))
	audResp, _ := http.DefaultClient.Do(audReq)
	var audData struct {
		OK      bool                 `json:"ok"`
		Records []PaymentAuditRecord `json:"records"`
	}
	_ = json.NewDecoder(audResp.Body).Decode(&audData)
	_ = audResp.Body.Close()
	if !audData.OK || len(audData.Records) != 2 || audData.Records[0].Status != "refunded" {
		t.Fatalf("expected 2 refunded audit records, got %+v", audData)
	}
}

func TestTacticalPuzzleWorkshopAndTrialVowsLifecycle(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "tg_puzzle_state.json")
	svc, err := NewService("pz-secret", "http://127.0.0.1:19200", "ws://127.0.0.1:19200", "http://127.0.0.1:19180")
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	if err := svc.EnablePersistence(stateFile); err != nil {
		t.Fatalf("EnablePersistence: %v", err)
	}
	ts := httptest.NewServer(svc.Handler())

	author := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{
		"channel": "steam", "platform_tier": "pc_console", "external_user_id": "pz_a1", "nickname": "出题宗师",
	})
	solver := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{
		"channel": "taptap", "platform_tier": "all", "external_user_id": "pz_s1", "nickname": "破局奇侠",
	})
	// Author buys a showcase card_bg & sigil so share cards carry them
	_ = postJSON[map[string]any](t, ts.URL+"/api/v1/store/purchase", map[string]any{"player_id": author.PlayerID, "sku_id": "card_bg_spring_gold"})
	_ = postJSON[map[string]any](t, ts.URL+"/api/v1/store/purchase", map[string]any{"player_id": author.PlayerID, "sku_id": "sigil_taiji_fortune"})

	// 1. Official 3 puzzles seeded on boot
	list0Resp, _ := http.Get(ts.URL + "/api/v1/puzzle/list?player_id=" + solver.PlayerID + "&tab=hot")
	var list0 struct {
		OK      bool         `json:"ok"`
		Puzzles []puzzleView `json:"puzzles"`
	}
	_ = json.NewDecoder(list0Resp.Body).Decode(&list0)
	_ = list0Resp.Body.Close()
	if !list0.OK || len(list0.Puzzles) != 3 {
		t.Fatalf("expected 3 official starter puzzles, got %+v", list0)
	}

	// 2. Content safety guard blocks off-platform URL/scam text
	rawBadTitle, _ := json.Marshal(map[string]any{
		"player_id": author.PlayerID, "title": "加微信代充领福利",
		"spec": map[string]any{"copper_budget": 100, "wave_count": 1, "core_hp_pct": 80, "enemy_count": 4},
	})
	badTitleResp, _ := http.Post(ts.URL+"/api/v1/puzzle/draft", "application/json", bytes.NewReader(rawBadTitle))
	_ = badTitleResp.Body.Close()
	if badTitleResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting unsafe puzzle title, got %d", badTitleResp.StatusCode)
	}

	// 3. Author creates draft -> solver cannot see private draft (403) -> author verifies & publishes
	draft := postJSON[struct {
		OK     bool       `json:"ok"`
		Puzzle puzzleView `json:"puzzle"`
	}](t, ts.URL+"/api/v1/puzzle/draft", map[string]any{
		"player_id": author.PlayerID, "title": "八卦双塔极简阵", "hint": "先卡口后补防",
		"spec": map[string]any{"copper_budget": 120, "lead_budget": 40, "wave_count": 2, "core_hp_pct": 60, "enemy_count": 6, "vow_mask": 3},
	})
	if !draft.OK || draft.Puzzle.State != "draft" || draft.Puzzle.AuthorCardBgID != "card_bg_spring_gold" {
		t.Fatalf("unexpected draft response: %+v", draft)
	}
	privResp, _ := http.Get(ts.URL + "/api/v1/puzzle/get?puzzle_id=" + draft.Puzzle.PuzzleID + "&player_id=" + solver.PlayerID)
	_ = privResp.Body.Close()
	if privResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 reading another player's private draft, got %d", privResp.StatusCode)
	}

	pub := postJSON[struct {
		OK        bool       `json:"ok"`
		ShareCode string     `json:"share_code"`
		Puzzle    puzzleView `json:"puzzle"`
	}](t, ts.URL+"/api/v1/puzzle/verify_publish", map[string]any{
		"player_id": author.PlayerID, "puzzle_id": draft.Puzzle.PuzzleID,
		"spec_revision": 1, "victory": true, "copper_spent": 96,
	})
	if !pub.OK || pub.Puzzle.State != "published" || pub.Puzzle.BestCopperSpent != 96 {
		t.Fatalf("verify_publish failed: %+v", pub)
	}

	// 4. Solver cannot like before clearing (403); author cannot self-like (403)
	rawLikeSolver, _ := json.Marshal(map[string]any{"player_id": solver.PlayerID, "puzzle_id": draft.Puzzle.PuzzleID})
	likeBefore, _ := http.Post(ts.URL+"/api/v1/puzzle/like", "application/json", bytes.NewReader(rawLikeSolver))
	_ = likeBefore.Body.Close()
	if likeBefore.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 liking before clear, got %d", likeBefore.StatusCode)
	}
	rawLikeSelf, _ := json.Marshal(map[string]any{"player_id": author.PlayerID, "puzzle_id": draft.Puzzle.PuzzleID})
	likeSelf, _ := http.Post(ts.URL+"/api/v1/puzzle/like", "application/json", bytes.NewReader(rawLikeSelf))
	_ = likeSelf.Body.Close()
	if likeSelf.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 author self-like, got %d", likeSelf.StatusCode)
	}

	// Solver clears with lower copper cost (80 < 96 -> new server record, 0 jade!) then likes
	clr := postJSON[struct {
		OK              bool       `json:"ok"`
		NewServerRecord bool       `json:"new_server_record"`
		GrantedJade     int        `json:"granted_jade"`
		CombatBonus     int        `json:"combat_bonus"`
		Puzzle          puzzleView `json:"puzzle"`
	}](t, ts.URL+"/api/v1/puzzle/clear", map[string]any{
		"player_id": solver.PlayerID, "puzzle_id": draft.Puzzle.PuzzleID, "victory": true, "copper_spent": 80,
	})
	if !clr.OK || !clr.NewServerRecord || clr.GrantedJade != 0 || clr.CombatBonus != 0 || clr.Puzzle.BestCopperSpent != 80 {
		t.Fatalf("unexpected clear response: %+v", clr)
	}
	liked := postJSON[struct {
		OK        bool `json:"ok"`
		LikeCount int  `json:"like_count"`
	}](t, ts.URL+"/api/v1/puzzle/like", map[string]any{"player_id": solver.PlayerID, "puzzle_id": draft.Puzzle.PuzzleID})
	if !liked.OK || liked.LikeCount != 1 {
		t.Fatalf("expected like_count=1 after clear, got %+v", liked)
	}

	// Editing published puzzle bumps spec_revision to 2 and demotes to draft (anti-impossible-edit)
	edited := postJSON[struct {
		OK     bool       `json:"ok"`
		Puzzle puzzleView `json:"puzzle"`
	}](t, ts.URL+"/api/v1/puzzle/draft", map[string]any{
		"player_id": author.PlayerID, "puzzle_id": draft.Puzzle.PuzzleID, "title": "八卦双塔极简阵二改",
		"spec": map[string]any{"copper_budget": 110, "lead_budget": 40, "wave_count": 2, "core_hp_pct": 50, "enemy_count": 8},
	})
	if edited.Puzzle.State != "draft" || edited.Puzzle.SpecRevision != 2 {
		t.Fatalf("expected edit to demote published puzzle to draft rev=2, got %+v", edited.Puzzle)
	}

	// 5. Self-imposed Trial Vows (out-of-range mask rejected; valid mask issues #TGV: card with card_bg & sigil)
	rawBadVow, _ := json.Marshal(map[string]any{"player_id": author.PlayerID, "vow_mask": 0x1F, "victory": true, "copper_spent": 120})
	badVowResp, _ := http.Post(ts.URL+"/api/v1/vow/record", "application/json", bytes.NewReader(rawBadVow))
	_ = badVowResp.Body.Close()
	if badVowResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for out-of-range vow_mask, got %d", badVowResp.StatusCode)
	}

	vowRec := postJSON[struct {
		OK          bool                   `json:"ok"`
		NewBest     bool                   `json:"new_best"`
		GrantedJade int                    `json:"granted_jade"`
		CombatBonus int                    `json:"combat_bonus"`
		Card        VowChallengeCardRecord `json:"card"`
	}](t, ts.URL+"/api/v1/vow/record", map[string]any{
		"player_id": author.PlayerID, "map_id": "jade_spring_realm", "vow_mask": 0x07, // 3 vows
		"victory": true, "waves_cleared": 5, "copper_spent": 150,
	})
	if !vowRec.OK || !vowRec.NewBest || vowRec.GrantedJade != 0 || vowRec.Card.VowCount != 3 ||
		vowRec.Card.OwnerCardBgID != "card_bg_spring_gold" || vowRec.Card.OwnerCoreSigilID != "sigil_taiji_fortune" {
		t.Fatalf("unexpected vow record card: %+v", vowRec)
	}

	// 6. Verify puzzles & vow cards survive process restart
	ts.Close()
	svc2, _ := NewService("pz-secret", "http://127.0.0.1:19200", "ws://127.0.0.1:19200", "http://127.0.0.1:19180")
	if err := svc2.EnablePersistence(stateFile); err != nil {
		t.Fatalf("EnablePersistence 2: %v", err)
	}
	ts2 := httptest.NewServer(svc2.Handler())
	defer ts2.Close()

	cardResp, _ := http.Get(ts2.URL + "/api/v1/vow/card?card_id=" + vowRec.Card.CardID)
	var cardData struct {
		OK   bool                   `json:"ok"`
		Card VowChallengeCardRecord `json:"card"`
	}
	_ = json.NewDecoder(cardResp.Body).Decode(&cardData)
	_ = cardResp.Body.Close()
	if !cardData.OK || cardData.Card.ShareCode != vowRec.Card.ShareCode || cardData.Card.VowCount != 3 {
		t.Fatalf("vow challenge card lost across restart: %+v", cardData)
	}
}

func TestSecurityAndSpiritJadeCurrencyLoop(t *testing.T) {
	svc, err := NewService("sec-loop", "http://127.0.0.1:19200", "ws://127.0.0.1:19200", "http://127.0.0.1:19180")
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	ts := httptest.NewServer(svc.Handler())
	defer ts.Close()

	pc := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{
		"channel": "steam", "platform_tier": "pc_console", "external_user_id": "jade_pc", "nickname": "端游道友",
	})
	mini := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{
		"channel": "wechat_mini", "platform_tier": "minigame_iaa_only", "external_user_id": "jade_mini", "nickname": "小游戏道友",
	})

	// 1. Rewarded ads blocked on pc_console buy-to-play tier (403)
	rawAd, _ := json.Marshal(map[string]any{"player_id": pc.PlayerID, "placement_id": "post_match_jade_double"})
	adResp, _ := http.Post(ts.URL+"/api/v1/ads/rewarded", "application/json", bytes.NewReader(rawAd))
	_ = adResp.Body.Close()
	if adResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for rewarded ad on pc_console, got %d", adResp.StatusCode)
	}

	// 2. Grant earned spirit jade via match settlement, then unlock pure cosmetic via payment_method=spirit_jade
	cbBody, _ := json.Marshal(map[string]any{
		"room_id": "rm-jade-1", "victory": true, "waves_cleared": 5, "combat_bonus": 0,
		"players": []map[string]any{
			{"player_id": mini.PlayerID, "built_count": 3, "kills_assist": 8, "pass_xp_earned": 120, "spirit_jade": 150},
		},
	})
	cbReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/match/settle", bytes.NewReader(cbBody))
	cbReq.Header.Set("Content-Type", "application/json")
	cbReq.Header.Set("X-TG-Signature", svc.signBodyHex(cbBody))
	cbResp, _ := http.DefaultClient.Do(cbReq)
	_ = cbResp.Body.Close()
	if cbResp.StatusCode != http.StatusOK {
		t.Fatalf("settlement callback failed: %d", cbResp.StatusCode)
	}

	jadeBuy := postJSON[struct {
		OK         bool     `json:"ok"`
		SpiritJade int      `json:"spirit_jade"`
		OwnedSkus  []string `json:"owned_skus"`
	}](t, ts.URL+"/api/v1/store/purchase", map[string]any{
		"player_id": mini.PlayerID, "sku_id": "vfx_golden_ingot_array", "payment_method": "spirit_jade",
	})
	if !jadeBuy.OK || jadeBuy.SpiritJade < 0 {
		t.Fatalf("expected spirit_jade purchase to succeed, got %+v", jadeBuy)
	}

	// 3. Receipt replay across distinct SKUs must fail with 409 Conflict
	_ = postJSON[map[string]any](t, ts.URL+"/api/v1/store/purchase", map[string]any{
		"player_id": pc.PlayerID, "sku_id": "skin_caishen_qdao", "receipt_id": "rcpt_shared_1",
	})
	rawCross, _ := json.Marshal(map[string]any{
		"player_id": pc.PlayerID, "sku_id": "vfx_golden_ingot_array", "receipt_id": "rcpt_shared_1",
	})
	crossResp, _ := http.Post(ts.URL+"/api/v1/store/purchase", "application/json", bytes.NewReader(rawCross))
	_ = crossResp.Body.Close()
	if crossResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on cross-SKU receipt replay, got %d", crossResp.StatusCode)
	}

	// 4. CloudSave rejects invalid JSON with 400
	rawBadSave, _ := json.Marshal(map[string]any{"player_id": pc.PlayerID, "expected_revision": 0, "payload_json": "{not-json"})
	badSaveResp, _ := http.Post(ts.URL+"/api/v1/cloudsave/put", "application/json", bytes.NewReader(rawBadSave))
	_ = badSaveResp.Body.Close()
	if badSaveResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid cloudsave JSON, got %d", badSaveResp.StatusCode)
	}
}
