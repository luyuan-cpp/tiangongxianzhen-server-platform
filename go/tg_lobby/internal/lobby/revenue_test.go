package lobby

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/luyuan-cpp/tiangongxianzhen-server-platform/go/tg_lobby/internal/fairplay"
)

func TestFairPlayOfferValidatorRejectsGachaAndFakeDiscount(t *testing.T) {
	cat := fairplay.DefaultCatalog()
	byID := make(map[string]fairplay.StoreItem, len(cat))
	for _, it := range cat {
		byID[it.SkuID] = it
	}
	offers := fairplay.DefaultFestivalOffers()
	if err := fairplay.ValidateOffers(offers, byID); err != nil {
		t.Fatalf("default offers should pass: %v", err)
	}

	badGacha := append([]fairplay.FestivalOfferDef(nil), offers...)
	badGacha[0].IsGacha = true
	if err := fairplay.ValidateOffers(badGacha, byID); err == nil {
		t.Fatal("expected ValidateOffers to reject gacha offer")
	}

	badStrike := append([]fairplay.FestivalOfferDef(nil), offers...)
	badStrike[0].OriginalPriceCents = badStrike[0].PriceCents
	if err := fairplay.ValidateOffers(badStrike, byID); err == nil {
		t.Fatal("expected ValidateOffers to reject dishonest strike-through price")
	}

	badP2W := append([]fairplay.FestivalOfferDef(nil), offers...)
	badP2W[0].CombatBonus = 1
	if err := fairplay.ValidateOffers(badP2W, byID); err == nil {
		t.Fatal("expected ValidateOffers to reject non-zero combat_bonus offer")
	}
}

func TestRevenuePlayFirstDualTrackPassAndAutoRollover(t *testing.T) {
	svc, err := NewService("rev-secret", "http://127.0.0.1:19200", "ws://127.0.0.1:19200", "http://127.0.0.1:19180")
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	ts := httptest.NewServer(svc.Handler())
	defer ts.Close()

	p := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{
		"channel": "steam", "platform_tier": "pc_console", "external_user_id": "pass_u1", "nickname": "先玩后买道友",
	})

	// Settle enough XP to cap Vol 1 (800 XP) -> auto-advance active volume to Vol 2 (no double-grant!)
	settleBody, _ := json.Marshal(map[string]any{
		"room_id": "r_pass_1", "victory": true, "waves_cleared": 5, "combat_bonus": 0,
		"players": []map[string]any{{"player_id": p.PlayerID, "pass_xp_earned": 850, "spirit_jade": 50}},
	})
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/match/settle", bytes.NewReader(settleBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-TG-Signature", svc.signBodyHex(settleBody))
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("settle failed: err=%v status=%d", err, resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Verify 4 permanent volumes & Vol 1 capped while active auto-advanced to Vol 2 (Vol 2 still 0 XP)
	volsResp, _ := http.Get(ts.URL + "/api/v1/pass/volumes?player_id=" + p.PlayerID)
	var vols struct {
		OK                 bool             `json:"ok"`
		ActivePassVolumeID string           `json:"active_pass_volume_id"`
		AnyVolumeExpires   bool             `json:"any_volume_expires"`
		Volumes            []passVolumeView `json:"volumes"`
	}
	_ = json.NewDecoder(volsResp.Body).Decode(&vols)
	_ = volsResp.Body.Close()
	if !vols.OK || vols.AnyVolumeExpires || len(vols.Volumes) != 4 {
		t.Fatalf("expected 4 permanent volumes, got %+v", vols)
	}
	if vols.ActivePassVolumeID != "vol2_qingcheng_artisan" || vols.Volumes[0].CurrentXP != 850 || vols.Volumes[1].CurrentXP != 0 {
		t.Fatalf("expected auto-rollover to vol2 without double-grant, got active=%s v1=%d v2=%d",
			vols.ActivePassVolumeID, vols.Volumes[0].CurrentXP, vols.Volumes[1].CurrentXP)
	}

	// Before unlocking premium: claiming free track all tiers succeeds, premium track MUST return 403!
	freeClaim := postJSON[struct {
		OK           bool `json:"ok"`
		ClaimedCount int  `json:"claimed_count"`
		GrantedJade  int  `json:"granted_jade"`
	}](t, ts.URL+"/api/v1/pass/claim", map[string]any{
		"player_id": p.PlayerID, "volume_id": "vol1_spring_fortune", "tier": 0, "track": "free",
	})
	if !freeClaim.OK || freeClaim.ClaimedCount != 5 || freeClaim.GrantedJade <= 0 {
		t.Fatalf("expected 5 free track rewards claimed, got %+v", freeClaim)
	}

	rawPrem, _ := json.Marshal(map[string]any{
		"player_id": p.PlayerID, "volume_id": "vol1_spring_fortune", "tier": 0, "track": "premium",
	})
	premDenied, _ := http.Post(ts.URL+"/api/v1/pass/claim", "application/json", bytes.NewReader(rawPrem))
	_ = premDenied.Body.Close()
	if premDenied.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 claiming unowned premium track, got %d", premDenied.StatusCode)
	}

	// Play-first-buy-later: unlock Vol 1 after finishing XP, then one-click claim all 5 premium cosmetics
	_ = postJSON[map[string]any](t, ts.URL+"/api/v1/store/purchase", map[string]any{
		"player_id": p.PlayerID, "sku_id": "pass_spirit_journey_permanent", "receipt_id": "rcpt_pass_v1",
	})
	premClaim := postJSON[struct {
		OK           bool     `json:"ok"`
		ClaimedCount int      `json:"claimed_count"`
		GrantedSkus  []string `json:"granted_skus"`
	}](t, ts.URL+"/api/v1/pass/claim", map[string]any{
		"player_id": p.PlayerID, "volume_id": "vol1_spring_fortune", "tier": 0, "track": "premium",
	})
	if !premClaim.OK || premClaim.ClaimedCount != 5 || len(premClaim.GrantedSkus) != 5 {
		t.Fatalf("expected all 5 Vol1 premium cosmetics claimed, got %+v", premClaim)
	}

	// Buying Vol 1 must NOT leak Vol 2 ownership!
	stV2Resp, _ := http.Get(ts.URL + "/api/v1/pass/status?player_id=" + p.PlayerID + "&volume_id=vol2_qingcheng_artisan")
	var stV2 struct{ Owned bool `json:"owned"` }
	_ = json.NewDecoder(stV2Resp.Body).Decode(&stV2)
	_ = stV2Resp.Body.Close()
	if stV2.Owned {
		t.Fatal("owning Vol 1 must not mark Vol 2 as owned")
	}
}

func TestRevenueLightCardTrialsVaultAndShowcaseEquip(t *testing.T) {
	svc, err := NewService("rev-secret", "http://127.0.0.1:19200", "ws://127.0.0.1:19200", "http://127.0.0.1:19180")
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	ts := httptest.NewServer(svc.Handler())
	defer ts.Close()

	p := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{
		"channel": "steam", "platform_tier": "pc_console", "external_user_id": "lc_u1", "nickname": "轻享道友",
	})

	// 1. Lifetime 1x free trial of unowned full-map skin (never grants permanent ownership!)
	tr1 := postJSON[struct {
		OK               bool   `json:"ok"`
		Source           string `json:"source"`
		PermanentGranted bool   `json:"permanent_granted"`
	}](t, ts.URL+"/api/v1/cosmetics/trial", map[string]any{
		"player_id": p.PlayerID, "sku_id": "map_skin_spring_wealth_set",
	})
	if !tr1.OK || tr1.Source != "lifetime_free_trial" || tr1.PermanentGranted {
		t.Fatalf("expected lifetime_free_trial with permanent_granted=false, got %+v", tr1)
	}

	// Unowned equip MUST fail with 403 (trial does not grant permanent ownership!)
	rawEquipUnowned, _ := json.Marshal(map[string]any{
		"player_id": p.PlayerID, "map_skin_id": "map_skin_spring_wealth_set",
	})
	eqDenied, _ := http.Post(ts.URL+"/api/v1/cosmetics/equip", "application/json", bytes.NewReader(rawEquipUnowned))
	_ = eqDenied.Body.Close()
	if eqDenied.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 equipping trialed-but-unowned map skin, got %d", eqDenied.StatusCode)
	}

	// 2nd trial without Light Card rejected (403)
	rawTrial2, _ := json.Marshal(map[string]any{"player_id": p.PlayerID, "sku_id": "map_skin_spring_wealth_set"})
	trDenied, _ := http.Post(ts.URL+"/api/v1/cosmetics/trial", "application/json", bytes.NewReader(rawTrial2))
	_ = trDenied.Body.Close()
	if trDenied.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on 2nd free trial without light card, got %d", trDenied.StatusCode)
	}

	// 2. Buy 2x 90d Light Card (180d OK), 3rd 30d Light Card exceeds 180d cap -> 409!
	lc1 := postJSON[struct {
		OK              bool   `json:"ok"`
		LightCardActive bool   `json:"light_card_active"`
		EquippedSigil   string `json:"equipped_core_sigil_id"`
	}](t, ts.URL+"/api/v1/store/purchase", map[string]any{
		"player_id": p.PlayerID, "sku_id": "light_card_90d", "receipt_id": "rcpt_lc_1",
	})
	if !lc1.OK || !lc1.LightCardActive || lc1.EquippedSigil != "sigil_taiji_fortune" {
		t.Fatalf("expected 90d light card active + sigil_taiji_fortune bonus, got %+v", lc1)
	}
	_ = postJSON[map[string]any](t, ts.URL+"/api/v1/store/purchase", map[string]any{
		"player_id": p.PlayerID, "sku_id": "light_card_90d", "receipt_id": "rcpt_lc_2",
	})
	rawLC3, _ := json.Marshal(map[string]any{"player_id": p.PlayerID, "sku_id": "light_card_30d", "receipt_id": "rcpt_lc_3"})
	lc3Resp, _ := http.Post(ts.URL+"/api/v1/store/purchase", "application/json", bytes.NewReader(rawLC3))
	_ = lc3Resp.Body.Close()
	if lc3Resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 exceeding 180-day light card stack cap, got %d", lc3Resp.StatusCode)
	}

	// 3. Light Card enables 3 weekly trials (4th blocked) + +5 extra blueprint/loadout slots (slot 12 writable)
	for i := 0; i < LightCardWeeklyTrials; i++ {
		tr := postJSON[struct {
			OK     bool   `json:"ok"`
			Source string `json:"source"`
		}](t, ts.URL+"/api/v1/cosmetics/trial", map[string]any{
			"player_id": p.PlayerID, "sku_id": "map_skin_spring_wealth_set",
		})
		if !tr.OK || tr.Source != "light_card_weekly_trial" {
			t.Fatalf("expected light_card_weekly_trial #%d, got %+v", i+1, tr)
		}
	}
	tr4Resp, _ := http.Post(ts.URL+"/api/v1/cosmetics/trial", "application/json", bytes.NewReader(rawTrial2))
	_ = tr4Resp.Body.Close()
	if tr4Resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on 4th weekly light card trial, got %d", tr4Resp.StatusCode)
	}

	save12 := postJSON[map[string]any](t, ts.URL+"/api/v1/loadout/save", map[string]any{
		"player_id": p.PlayerID,
		"preset": map[string]any{
			"slot": 12, "name": "轻享扩展槽12",
			"skill_1_id": "skill_pozhen_leizhen", "skill_2_id": "skill_taiping_lingdun",
			"seal_id": "seal_pozhen_rui", "blueprint_id": "twin_duo_bunker",
		},
	})
	if save12["ok"] != true {
		t.Fatalf("expected slot 12 save ok with light card, got %+v", save12)
	}

	// 4. Vault slot expansion lifetime cap (max 4 purchases -> 5th returns 409)
	for i := 0; i < 4; i++ {
		_ = postJSON[map[string]any](t, ts.URL+"/api/v1/store/purchase", map[string]any{
			"player_id": p.PlayerID, "sku_id": "expand_blueprint_vault_5",
		})
	}
	rawVault5, _ := json.Marshal(map[string]any{"player_id": p.PlayerID, "sku_id": "expand_blueprint_vault_5"})
	v5Resp, _ := http.Post(ts.URL+"/api/v1/store/purchase", "application/json", bytes.NewReader(rawVault5))
	_ = v5Resp.Body.Close()
	if v5Resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on 5th vault expansion purchase, got %d", v5Resp.StatusCode)
	}
}

func TestRevenueOffersGiftRevokeNoLicenseComplianceAndRestart(t *testing.T) {
	secret := "rev-prod-secret-0123456789abcdef"
	stateFile := filepath.Join(t.TempDir(), "tg_rev_state.json")

	svc, err := NewService(secret, "http://127.0.0.1:19200", "ws://127.0.0.1:19200", "http://127.0.0.1:19180")
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	if err := svc.EnablePersistence(stateFile); err != nil {
		t.Fatalf("EnablePersistence: %v", err)
	}
	ts := httptest.NewServer(svc.Handler())

	sender := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{
		"channel": "steam", "platform_tier": "pc_console", "external_user_id": "rev_sender", "nickname": "赠礼道友",
	})
	friend := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{
		"channel": "taptap", "platform_tier": "all", "external_user_id": "rev_friend", "nickname": "收礼道友",
	})
	noLic := postJSON[loginResp](t, ts.URL+"/api/v1/auth/login", map[string]any{
		"channel": "wechat_mini", "platform_tier": "minigame_iaa_only", "external_user_id": "wx_nolic", "nickname": "无版号小游戏玩家",
	})

	// 1. Choose-one offer (zero gacha!) + quote guard + duplicate owned prevention + lifetime cap
	offersResp, _ := http.Get(ts.URL + "/api/v1/store/offers?player_id=" + sender.PlayerID)
	var offersData struct {
		OK         bool                `json:"ok"`
		IAPEnabled bool                `json:"iap_enabled"`
		Offers     []festivalOfferView `json:"offers"`
	}
	_ = json.NewDecoder(offersResp.Body).Decode(&offersData)
	_ = offersResp.Body.Close()
	if !offersData.OK || !offersData.IAPEnabled || len(offersData.Offers) != 2 {
		t.Fatalf("expected 2 active offers, got %+v", offersData)
	}

	buyChoice1 := postJSON[struct {
		OK          bool     `json:"ok"`
		GrantedSkus []string `json:"granted_skus"`
		CombatBonus int      `json:"combat_bonus"`
	}](t, ts.URL+"/api/v1/store/buy_offer", map[string]any{
		"player_id": sender.PlayerID, "offer_id": "fest_spring_choose_one",
		"chosen_sku_id": "card_bg_spring_gold", "expected_price_cents": 1200, "receipt_id": "rcpt_off_1",
	})
	if !buyChoice1.OK || len(buyChoice1.GrantedSkus) != 1 || buyChoice1.GrantedSkus[0] != "card_bg_spring_gold" || buyChoice1.CombatBonus != 0 {
		t.Fatalf("choose_one offer failed: %+v", buyChoice1)
	}

	// Buying the same already-owned choice must fail 409 (anti-waste)
	rawDupChoice, _ := json.Marshal(map[string]any{
		"player_id": sender.PlayerID, "offer_id": "fest_spring_choose_one",
		"chosen_sku_id": "card_bg_spring_gold", "expected_price_cents": 1200,
	})
	dupChoiceResp, _ := http.Post(ts.URL+"/api/v1/store/buy_offer", "application/json", bytes.NewReader(rawDupChoice))
	_ = dupChoiceResp.Body.Close()
	if dupChoiceResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 choosing already-owned cosmetic, got %d", dupChoiceResp.StatusCode)
	}

	// 2. Safe friend gifting: non-giftable blocked (403), valid gift succeeds & records gift_id, dup gift blocked (409)
	rawBadGift, _ := json.Marshal(map[string]any{
		"player_id": sender.PlayerID, "sku_id": "light_card_30d", "gift_to_player_id": friend.PlayerID,
	})
	badGiftResp, _ := http.Post(ts.URL+"/api/v1/store/purchase", "application/json", bytes.NewReader(rawBadGift))
	_ = badGiftResp.Body.Close()
	if badGiftResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 gifting non-giftable light_card_30d, got %d", badGiftResp.StatusCode)
	}

	giftRes := postJSON[struct {
		OK     bool   `json:"ok"`
		GiftID string `json:"gift_id"`
	}](t, ts.URL+"/api/v1/store/purchase", map[string]any{
		"player_id": sender.PlayerID, "sku_id": "sigil_qingcheng_star", "gift_to_player_id": friend.PlayerID, "receipt_id": "rcpt_gift_1",
	})
	if !giftRes.OK || giftRes.GiftID == "" {
		t.Fatalf("expected gift_id on friend gift, got %+v", giftRes)
	}

	rawDupGift, _ := json.Marshal(map[string]any{
		"player_id": sender.PlayerID, "sku_id": "sigil_qingcheng_star", "gift_to_player_id": friend.PlayerID,
	})
	dupGiftResp, _ := http.Post(ts.URL+"/api/v1/store/purchase", "application/json", bytes.NewReader(rawDupGift))
	_ = dupGiftResp.Body.Close()
	if dupGiftResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 gifting already-owned sku, got %d", dupGiftResp.StatusCode)
	}

	// 3. No-license minigame compliance: catalog empty + iap_enabled=false, purchase blocked 403, rewarded ad allowed up to weekly cap (7 -> 8th 429)
	catNoLicResp, _ := http.Get(ts.URL + "/api/v1/store/catalog?platform_tier=minigame_iaa_only")
	var catNoLic struct {
		IAPEnabled bool                 `json:"iap_enabled"`
		Items      []fairplay.StoreItem `json:"items"`
	}
	_ = json.NewDecoder(catNoLicResp.Body).Decode(&catNoLic)
	_ = catNoLicResp.Body.Close()
	if catNoLic.IAPEnabled || len(catNoLic.Items) != 0 {
		t.Fatalf("expected iap_enabled=false and 0 items for minigame_iaa_only, got %+v", catNoLic)
	}
	rawNoLicBuy, _ := json.Marshal(map[string]any{"player_id": noLic.PlayerID, "sku_id": "skin_caishen_qdao"})
	noLicBuyResp, _ := http.Post(ts.URL+"/api/v1/store/purchase", "application/json", bytes.NewReader(rawNoLicBuy))
	_ = noLicBuyResp.Body.Close()
	if noLicBuyResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on IAP for minigame_iaa_only, got %d", noLicBuyResp.StatusCode)
	}
	for i := 0; i < 7; i++ {
		adRes := postJSON[struct {
			OK         bool `json:"ok"`
			WeeklyUsed int  `json:"weekly_used"`
			WeeklyCap  int  `json:"weekly_cap"`
		}](t, ts.URL+"/api/v1/ads/rewarded", map[string]any{
			"player_id": noLic.PlayerID, "placement_id": "trial_showcase_1match",
		})
		if !adRes.OK || adRes.WeeklyUsed != i+1 || adRes.WeeklyCap != 7 {
			t.Fatalf("unexpected ad claim #%d: %+v", i+1, adRes)
		}
	}
	rawAd8, _ := json.Marshal(map[string]any{"player_id": noLic.PlayerID, "placement_id": "trial_showcase_1match"})
	ad8Resp, _ := http.Post(ts.URL+"/api/v1/ads/rewarded", "application/json", bytes.NewReader(rawAd8))
	_ = ad8Resp.Body.Close()
	if ad8Resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on 8th weekly ad claim, got %d", ad8Resp.StatusCode)
	}

	// 4. Multi-series bundle list returns both series
	sbListResp, _ := http.Get(ts.URL + "/api/v1/store/series_bundles?player_id=" + sender.PlayerID)
	var sbList struct {
		OK     bool                `json:"ok"`
		Series []seriesBundleQuote `json:"series"`
	}
	_ = json.NewDecoder(sbListResp.Body).Decode(&sbList)
	_ = sbListResp.Body.Close()
	if !sbList.OK || len(sbList.Series) != 2 {
		t.Fatalf("expected 2 series bundles, got %+v", sbList)
	}

	// 5. Simulate restart -> verify gift order survived & HMAC-authenticated revoke surgically clears recipient cosmetic!
	ts.Close()
	svc2, err := NewService(secret, "http://127.0.0.1:19200", "ws://127.0.0.1:19200", "http://127.0.0.1:19180")
	if err != nil {
		t.Fatalf("NewService 2: %v", err)
	}
	if err := svc2.EnablePersistence(stateFile); err != nil {
		t.Fatalf("EnablePersistence 2: %v", err)
	}
	ts2 := httptest.NewServer(svc2.Handler())
	defer ts2.Close()

	revBody, _ := json.Marshal(map[string]any{"gift_id": giftRes.GiftID, "reason": "chargeback"})
	unauthRev, _ := http.Post(ts2.URL+"/api/v1/store/revoke_gift", "application/json", bytes.NewReader(revBody))
	_ = unauthRev.Body.Close()
	if unauthRev.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unsigned revoke_gift, got %d", unauthRev.StatusCode)
	}

	revReq, _ := http.NewRequest(http.MethodPost, ts2.URL+"/api/v1/store/revoke_gift", bytes.NewReader(revBody))
	revReq.Header.Set("Content-Type", "application/json")
	revReq.Header.Set("X-TG-Signature", svc2.signBodyHex(revBody))
	revResp, err := http.DefaultClient.Do(revReq)
	if err != nil || revResp.StatusCode != http.StatusOK {
		t.Fatalf("signed revoke_gift failed: err=%v status=%d", err, revResp.StatusCode)
	}
	_ = revResp.Body.Close()

	friendAfter := postJSON[loginResp](t, ts2.URL+"/api/v1/auth/login", map[string]any{
		"channel": "taptap", "platform_tier": "all", "external_user_id": "rev_friend", "nickname": "收礼道友",
	})
	if friendAfter.EquippedCoreSigilID != "" {
		t.Fatalf("expected revoked gift unequipped, got %s", friendAfter.EquippedCoreSigilID)
	}
	for _, s := range friendAfter.OwnedSkus {
		if s == "sigil_qingcheng_star" {
			t.Fatal("expected revoked gift removed from recipient OwnedSkus")
		}
	}
}
