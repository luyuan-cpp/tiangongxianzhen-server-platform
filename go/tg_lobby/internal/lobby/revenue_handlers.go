package lobby

import (
	"crypto/hmac"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"time"

	"github.com/luyuan-cpp/tiangongxianzhen-server-platform/go/tg_lobby/internal/fairplay"
	"github.com/luyuan-cpp/tiangongxianzhen-server-platform/go/tg_lobby/internal/xuanming"
)

const (
	LightCardMaxStackDays   = 180
	LightCardWeeklyTrials   = 3
	LightCardBonusVaultSlot = 5
	WeeklyGiftLimit         = 5
)

// GiftOrderRecord tracks cosmetic/pass friend gifts so payment reversals can surgically revoke gifted cosmetics.
type GiftOrderRecord struct {
	GiftID      string `json:"gift_id"`
	SenderID    string `json:"sender_id"`
	RecipientID string `json:"recipient_id"`
	SkuID       string `json:"sku_id"`
	ReceiptID   string `json:"receipt_id"`
	CreatedAtMs int64  `json:"created_at_ms"`
	Revoked     bool   `json:"revoked"`
	RevokedAtMs int64  `json:"revoked_at_ms"`
}

func isNoLicenseMinigame(platformTier string) bool {
	return platformTier == "minigame_iaa_only"
}

func isLightCardActive(rec *PlayerRecord, nowMs int64) bool {
	return rec != nil && rec.LightCardExpiresAtMs > nowMs
}

func lightCardRemainingSec(rec *PlayerRecord, nowMs int64) int64 {
	if !isLightCardActive(rec, nowMs) {
		return 0
	}
	return (rec.LightCardExpiresAtMs - nowMs) / 1000
}

func (s *Service) maxWritableLoadoutSlotsLocked(rec *PlayerRecord, nowMs int64) int {
	total := xuanming.MaxLoadoutPresets
	if rec != nil {
		if rec.SkuPurchaseCounts != nil {
			total += rec.SkuPurchaseCounts["expand_blueprint_vault_5"] * 5
		}
		if isLightCardActive(rec, nowMs) {
			total += LightCardBonusVaultSlot
		}
	}
	return total
}

func syncLightCardTrialWeekLocked(rec *PlayerRecord, nowMs int64) {
	ws := xuanming.ResolveWeekStartMs(nowMs)
	if ws > rec.LightCardTrialWeekMs {
		rec.LightCardTrialWeekMs = ws
		rec.LightCardTrialUsed = 0
	}
}

func syncGiftWeekLocked(rec *PlayerRecord, nowMs int64) {
	ws := xuanming.ResolveWeekStartMs(nowMs)
	if ws > rec.GiftWeekStartMs {
		rec.GiftWeekStartMs = ws
		rec.GiftsSentThisWeek = 0
	}
}

func syncAdWeekLocked(rec *PlayerRecord, nowMs int64) {
	ws := xuanming.ResolveWeekStartMs(nowMs)
	if ws > rec.AdWeekStartMs {
		rec.AdWeekStartMs = ws
		rec.AdClaimsThisWeek = make(map[string]int)
	}
	if rec.AdClaimsThisWeek == nil {
		rec.AdClaimsThisWeek = make(map[string]int)
	}
}

func adWeeklyCapForPlacement(placementID string) int {
	switch placementID {
	case "post_match_jade_double":
		return 14
	case "encounter_extra_reroll", "trial_map_skin_1match", "trial_showcase_1match":
		return 7
	default:
		return 7
	}
}

// addPassXPLocked credits XP ONLY to the player's single active permanent pass volume,
// then auto-advances ActivePassVolumeID to the next unfinished volume once capped (never double-grants).
func (s *Service) addPassXPLocked(rec *PlayerRecord, xp int) {
	if xp <= 0 || len(s.passVolumes) == 0 {
		return
	}
	if rec.ActivePassVolumeID == "" {
		rec.ActivePassVolumeID = s.passVolumes[0].VolumeID
	}
	if rec.VolumeXP == nil {
		rec.VolumeXP = make(map[string]int)
	}
	vol, ok := s.passVolByID[rec.ActivePassVolumeID]
	if !ok {
		vol = s.passVolumes[0]
		rec.ActivePassVolumeID = vol.VolumeID
	}
	rec.VolumeXP[vol.VolumeID] += xp
	rec.PassXP = rec.VolumeXP[vol.VolumeID]

	maxXP := volumeMaxXP(vol)
	if maxXP > 0 && rec.VolumeXP[vol.VolumeID] >= maxXP {
		for _, cand := range s.passVolumes {
			if cand.VolumeID == vol.VolumeID {
				continue
			}
			cMax := volumeMaxXP(cand)
			if cMax > 0 && rec.VolumeXP[cand.VolumeID] < cMax {
				rec.ActivePassVolumeID = cand.VolumeID
				rec.PassXP = rec.VolumeXP[cand.VolumeID]
				break
			}
		}
	}
}

func volumeMaxXP(vol fairplay.PassVolumeDef) int {
	m := 0
	for _, t := range vol.Tiers {
		if t.RequiredXP > m {
			m = t.RequiredXP
		}
	}
	return m
}

func (s *Service) registerRevenueRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/lightcard/status", s.handleLightCardStatus)
	mux.HandleFunc("/api/v1/cosmetics/trial", s.handleCosmeticTrial)
	mux.HandleFunc("/api/v1/store/offers", s.handleStoreOffers)
	mux.HandleFunc("/api/v1/store/buy_offer", s.handleBuyOffer)
	mux.HandleFunc("/api/v1/store/revoke_gift", s.handleRevokeGift)
	mux.HandleFunc("/api/v1/store/series_bundles", s.handleSeriesBundlesList)
}

// --- 1. Light Card Status (30d/90d, zero daily login chore, 180d stack cap) ---

func (s *Service) handleLightCardStatus(w http.ResponseWriter, r *http.Request) {
	pid := r.URL.Query().Get("player_id")
	nowMs := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.players[pid]
	if !ok {
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	syncLightCardTrialWeekLocked(rec, nowMs)
	active := isLightCardActive(rec, nowMs)
	trialsRem := 0
	if active {
		trialsRem = maxZero(LightCardWeeklyTrials - rec.LightCardTrialUsed)
	}
	writeJSON(w, http.StatusOK, struct {
		OK                   bool   `json:"ok"`
		Active               bool   `json:"active"`
		ExpiresAtMs          int64  `json:"expires_at_ms"`
		RemainingSec         int64  `json:"remaining_sec"`
		MaxStackDays         int    `json:"max_stack_days"`
		WeeklyTrialQuota     int    `json:"weekly_trial_quota"`
		WeeklyTrialRemaining int    `json:"weekly_trial_remaining"`
		BonusVaultSlots      int    `json:"bonus_vault_slots"`
		MaxTotalLoadoutSlots int    `json:"max_total_loadout_slots"`
		DailyLoginChore      bool   `json:"daily_login_chore"` // Always false
		CombatBonus          int    `json:"combat_bonus"`      // Always 0
		Summary              string `json:"summary"`
	}{
		OK:                   true,
		Active:               active,
		ExpiresAtMs:          rec.LightCardExpiresAtMs,
		RemainingSec:         lightCardRemainingSec(rec, nowMs),
		MaxStackDays:         LightCardMaxStackDays,
		WeeklyTrialQuota:     LightCardWeeklyTrials,
		WeeklyTrialRemaining: trialsRem,
		BonusVaultSlots:      LightCardBonusVaultSlot,
		MaxTotalLoadoutSlots: s.maxWritableLoadoutSlotsLocked(rec, nowMs),
		DailyLoginChore:      false,
		CombatBonus:          0,
		Summary:              "零每日登录打卡：开卡直赠纪念排面，生效期周3次全图皮肤随心试穿 + 5云蓝图槽（180天叠加上限，0数值）。",
	})
}

// --- 2. Try-Before-Buy 1-Match Cosmetic Trial (Lifetime 1x Free + Light Card Weekly 3x) ---

func (s *Service) handleCosmeticTrial(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID string `json:"player_id"`
		SkuID    string `json:"sku_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	item, exists := s.catalogByID[req.SkuID]
	if !exists || item.Category != "map_skin_set" {
		writeErr(w, http.StatusBadRequest, "only unowned map_skin_set supports 1-match trial")
		return
	}
	nowMs := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.players[req.PlayerID]
	if !ok {
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	if rec.OwnedSkus[req.SkuID] {
		writeErr(w, http.StatusConflict, "cosmetic already owned; equip directly for free")
		return
	}
	if rec.FreeTrialUsedSkus == nil {
		rec.FreeTrialUsedSkus = make(map[string]bool)
	}
	syncLightCardTrialWeekLocked(rec, nowMs)

	source := ""
	if !rec.FreeTrialUsedSkus[req.SkuID] {
		rec.FreeTrialUsedSkus[req.SkuID] = true
		source = "lifetime_free_trial"
	} else if isLightCardActive(rec, nowMs) && rec.LightCardTrialUsed < LightCardWeeklyTrials {
		rec.LightCardTrialUsed++
		source = "light_card_weekly_trial"
	} else {
		writeErr(w, http.StatusForbidden, "free trial already used; activate light card or use voluntary rewarded ad for another 1-match trial")
		return
	}

	// Trial NEVER grants permanent ownership (OwnedSkus stays untouched)
	rec.TrialMapSkinID = req.SkuID
	s.mustPersistLocked("cosmetic_trial")
	writeJSON(w, http.StatusOK, struct {
		OK                   bool   `json:"ok"`
		TrialMapSkinID       string `json:"trial_map_skin_id"`
		Source               string `json:"source"`
		PermanentGranted     bool   `json:"permanent_granted"` // Always false
		LightCardTrialsLeft  int    `json:"light_card_trials_left"`
		CombatBonus          int    `json:"combat_bonus"`
		Message              string `json:"message"`
	}{
		OK:                  true,
		TrialMapSkinID:      rec.TrialMapSkinID,
		Source:              source,
		PermanentGranted:    false,
		LightCardTrialsLeft: maxZero(LightCardWeeklyTrials - rec.LightCardTrialUsed),
		CombatBonus:         0,
		Message:             fmt.Sprintf("已开启「%s」单局全队视觉试穿（先试后买，不授永久权，0数值）", item.Name),
	})
}

// --- 3. Xuanming Spirit Shop V2: Scheduled Offers + Deterministic Choose-One Box (Zero Gacha) ---

type festivalOfferView struct {
	OfferID            string   `json:"offer_id"`
	Name               string   `json:"name"`
	Description        string   `json:"description"`
	GrantMode          string   `json:"grant_mode"` // all | choose_one
	PriceCents         int      `json:"price_cents"`
	OriginalPriceCents int      `json:"original_price_cents"`
	LifetimeLimit      int      `json:"lifetime_limit"`
	BoughtCount        int      `json:"bought_count"`
	RemainingLimit     int      `json:"remaining_limit"`
	StartTimeMs        int64    `json:"start_time_ms"`
	EndTimeMs          int64    `json:"end_time_ms"`
	CandidateSkus      []string `json:"candidate_skus"`
	CombatBonus        int      `json:"combat_bonus"`
	IsGacha            bool     `json:"is_gacha"`
}

func isOfferInWindow(o fairplay.FestivalOfferDef, nowMs int64) bool {
	if o.StartTimeMs > 0 && nowMs < o.StartTimeMs {
		return false
	}
	if o.EndTimeMs > 0 && nowMs >= o.EndTimeMs {
		return false
	}
	return true
}

func (s *Service) handleStoreOffers(w http.ResponseWriter, r *http.Request) {
	pid := r.URL.Query().Get("player_id")
	tier := r.URL.Query().Get("platform_tier")
	nowMs := time.Now().UnixMilli()

	s.mu.RLock()
	rec := s.players[pid]
	if tier == "" && rec != nil {
		tier = rec.PlatformTier
	}
	if tier == "" {
		tier = "all"
	}
	if isNoLicenseMinigame(tier) {
		s.mu.RUnlock()
		writeJSON(w, http.StatusOK, struct {
			OK           bool                `json:"ok"`
			IAPEnabled   bool                `json:"iap_enabled"`
			ServerTimeMs int64               `json:"server_time_ms"`
			Offers       []festivalOfferView `json:"offers"`
		}{OK: true, IAPEnabled: false, ServerTimeMs: nowMs, Offers: []festivalOfferView{}})
		return
	}

	out := make([]festivalOfferView, 0, len(s.offers))
	for _, o := range s.offers {
		if !isOfferInWindow(o, nowMs) {
			continue
		}
		if tier != "all" && o.PlatformTier != "all" && o.PlatformTier != tier {
			continue
		}
		bought := 0
		if rec != nil && rec.OfferPurchaseCounts != nil {
			bought = rec.OfferPurchaseCounts[o.OfferID]
		}
		out = append(out, festivalOfferView{
			OfferID:            o.OfferID,
			Name:               o.Name,
			Description:        o.Description,
			GrantMode:          o.GrantMode,
			PriceCents:         o.PriceCents,
			OriginalPriceCents: o.OriginalPriceCents,
			LifetimeLimit:      o.LifetimeLimit,
			BoughtCount:        bought,
			RemainingLimit:     maxZero(o.LifetimeLimit - bought),
			StartTimeMs:        o.StartTimeMs,
			EndTimeMs:          o.EndTimeMs,
			CandidateSkus:      append([]string(nil), o.CandidateSkus...),
			CombatBonus:        0,
			IsGacha:            false,
		})
	}
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, struct {
		OK           bool                `json:"ok"`
		IAPEnabled   bool                `json:"iap_enabled"`
		ServerTimeMs int64               `json:"server_time_ms"`
		Offers       []festivalOfferView `json:"offers"`
	}{OK: true, IAPEnabled: true, ServerTimeMs: nowMs, Offers: out})
}

func (s *Service) handleBuyOffer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID           string `json:"player_id"`
		OfferID            string `json:"offer_id"`
		ChosenSkuID        string `json:"chosen_sku_id"`
		ExpectedPriceCents int    `json:"expected_price_cents"`
		Channel            string `json:"channel"`
		ReceiptID          string `json:"receipt_id"`
		ReceiptSig         string `json:"receipt_sig"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	offer, exists := s.offerByID[req.OfferID]
	if !exists {
		writeErr(w, http.StatusNotFound, "offer not found")
		return
	}
	if offer.CombatBonus != 0 || offer.IsGacha {
		writeErr(w, http.StatusForbidden, "fairplay violation blocked")
		return
	}
	nowMs := time.Now().UnixMilli()
	if !isOfferInWindow(offer, nowMs) {
		writeErr(w, http.StatusConflict, "offer not in sale window")
		return
	}
	if req.ExpectedPriceCents > 0 && req.ExpectedPriceCents != offer.PriceCents {
		writeErr(w, http.StatusConflict, "offer price changed; refresh required")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.players[req.PlayerID]
	if !ok {
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	if isNoLicenseMinigame(rec.PlatformTier) {
		writeErr(w, http.StatusForbidden, "iap disabled for no-license minigame tier")
		return
	}
	payChannel := req.Channel
	if payChannel == "" {
		payChannel = rec.Channel
	}
	if err := s.verifyPaymentReceipt(payChannel, rec.PlayerID, offer.OfferID, offer.PriceCents, req.ReceiptID, req.ReceiptSig); err != nil {
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}

	if req.ReceiptID != "" {
		if prevTarget, seen := s.processedReceipts[req.ReceiptID]; seen {
			if prevTarget != "offer:"+offer.OfferID {
				writeErr(w, http.StatusConflict, "receipt_id already claimed for a different item")
				return
			}
			writeJSON(w, http.StatusOK, struct {
				OK          bool     `json:"ok"`
				Duplicate   bool     `json:"duplicate"`
				OfferID     string   `json:"offer_id"`
				GrantedSkus []string `json:"granted_skus"`
				PaidCents   int      `json:"paid_cents"`
				CombatBonus int      `json:"combat_bonus"`
				OwnedSkus   []string `json:"owned_skus"`
			}{
				OK: true, Duplicate: true, OfferID: offer.OfferID,
				GrantedSkus: []string{}, PaidCents: offer.PriceCents, CombatBonus: 0, OwnedSkus: sortedKeys(rec.OwnedSkus),
			})
			return
		}
	}

	if rec.OfferPurchaseCounts == nil {
		rec.OfferPurchaseCounts = make(map[string]int)
	}
	if offer.LifetimeLimit > 0 && rec.OfferPurchaseCounts[offer.OfferID] >= offer.LifetimeLimit {
		writeErr(w, http.StatusConflict, "offer lifetime limit reached")
		return
	}

	var toGrant []string
	if offer.GrantMode == "choose_one" {
		validChoice := false
		for _, cand := range offer.CandidateSkus {
			if cand == req.ChosenSkuID {
				validChoice = true
				break
			}
		}
		if !validChoice {
			writeErr(w, http.StatusBadRequest, "invalid chosen_sku_id for choose_one offer")
			return
		}
		if rec.OwnedSkus[req.ChosenSkuID] {
			writeErr(w, http.StatusConflict, "chosen cosmetic already owned")
			return
		}
		toGrant = []string{req.ChosenSkuID}
	} else {
		allOwned := true
		for _, cand := range offer.CandidateSkus {
			if !rec.OwnedSkus[cand] {
				allOwned = false
				break
			}
		}
		if allOwned {
			writeErr(w, http.StatusConflict, "all offer cosmetics already owned")
			return
		}
		toGrant = append([]string(nil), offer.CandidateSkus...)
	}

	if req.ReceiptID != "" {
		s.processedReceipts[req.ReceiptID] = "offer:" + offer.OfferID
		s.recordPaymentAuditLocked(PaymentAuditRecord{
			ReceiptID:   req.ReceiptID,
			Channel:     payChannel,
			PlayerID:    rec.PlayerID,
			RecipientID: rec.PlayerID,
			TargetKind:  "offer",
			TargetID:    offer.OfferID,
			GrantedSkus: toGrant,
			AmountCents: offer.PriceCents,
			Status:      "settled",
			CreatedAtMs: nowMs,
		})
	}
	for _, skuID := range toGrant {
		if item, ok := s.catalogByID[skuID]; ok {
			s.grantSkuLocked(rec, item, nowMs)
		}
	}
	rec.OfferPurchaseCounts[offer.OfferID]++
	s.mustPersistLocked("buy_offer")

	writeJSON(w, http.StatusOK, struct {
		OK          bool     `json:"ok"`
		Duplicate   bool     `json:"duplicate"`
		OfferID     string   `json:"offer_id"`
		GrantedSkus []string `json:"granted_skus"`
		PaidCents   int      `json:"paid_cents"`
		CombatBonus int      `json:"combat_bonus"`
		OwnedSkus   []string `json:"owned_skus"`
	}{
		OK: true, Duplicate: false, OfferID: offer.OfferID,
		GrantedSkus: toGrant, PaidCents: offer.PriceCents, CombatBonus: 0, OwnedSkus: sortedKeys(rec.OwnedSkus),
	})
}

// --- 4. Payment Reversal Gift Revocation (Anti-Fraud Chargeback Guard, HMAC-Authenticated) ---

func (s *Service) handleRevokeGift(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sig := r.Header.Get("X-TG-Signature")
	if sig == "" || !hmac.Equal([]byte(sig), []byte(s.signBodyHex(body))) {
		writeErr(w, http.StatusUnauthorized, "missing or invalid revoke signature")
		return
	}
	var req struct {
		GiftID string `json:"gift_id"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(body, &req); err != nil || req.GiftID == "" {
		writeErr(w, http.StatusBadRequest, "gift_id required")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	order, ok := s.giftOrders[req.GiftID]
	if !ok {
		writeErr(w, http.StatusNotFound, "gift order not found")
		return
	}
	alreadyRevoked := order.Revoked
	if !order.Revoked {
		order.Revoked = true
		order.RevokedAtMs = time.Now().UnixMilli()
		if recipient, rok := s.players[order.RecipientID]; rok {
			delete(recipient.OwnedSkus, order.SkuID)
			if recipient.EquippedSkinID == order.SkuID {
				recipient.EquippedSkinID = ""
			}
			if recipient.EquippedMapSkinID == order.SkuID {
				recipient.EquippedMapSkinID = ""
			}
			if recipient.EquippedRoomThemeID == order.SkuID {
				recipient.EquippedRoomThemeID = ""
			}
			if recipient.EquippedCoreSigilID == order.SkuID {
				recipient.EquippedCoreSigilID = ""
			}
			if recipient.EquippedCardBgID == order.SkuID {
				recipient.EquippedCardBgID = ""
			}
		}
		s.mustPersistLocked("revoke_gift")
	}
	writeJSON(w, http.StatusOK, struct {
		OK             bool   `json:"ok"`
		GiftID         string `json:"gift_id"`
		RecipientID    string `json:"recipient_id"`
		RevokedSkuID   string `json:"revoked_sku_id"`
		AlreadyRevoked bool   `json:"already_revoked"`
	}{
		OK:             true,
		GiftID:         order.GiftID,
		RecipientID:    order.RecipientID,
		RevokedSkuID:   order.SkuID,
		AlreadyRevoked: alreadyRevoked,
	})
}

// --- 5. Multi-Series 8.5x Complete-the-Set Bundle Listing ---

func (s *Service) handleSeriesBundlesList(w http.ResponseWriter, r *http.Request) {
	pid := r.URL.Query().Get("player_id")
	s.mu.RLock()
	rec, ok := s.players[pid]
	if !ok {
		s.mu.RUnlock()
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	keys := make([]string, 0, len(s.seriesByID))
	for k := range s.seriesByID {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	quotes := make([]seriesBundleQuote, 0, len(keys))
	for _, k := range keys {
		if q, err := s.computeSeriesQuoteLocked(rec, k); err == nil {
			quotes = append(quotes, q)
		}
	}
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, struct {
		OK          bool                `json:"ok"`
		CombatBonus int                 `json:"combat_bonus"`
		Series      []seriesBundleQuote `json:"series"`
	}{OK: true, CombatBonus: 0, Series: quotes})
}
