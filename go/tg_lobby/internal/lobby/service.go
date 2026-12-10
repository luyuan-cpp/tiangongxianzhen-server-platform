package lobby

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/luyuan-cpp/tiangongxianzhen-server-platform/go/tg_lobby/internal/fairplay"
	"github.com/luyuan-cpp/tiangongxianzhen-server-platform/go/tg_lobby/internal/xuanming"
)

type PlayerRecord struct {
	PlayerID             string
	Channel              string
	PlatformTier         string
	ExternalUserID       string
	Nickname             string
	SpiritJade           int
	PassXP               int // Tracks XP in default/active volume for backward compatibility
	ActivePassVolumeID   string
	VolumeXP             map[string]int
	OwnsAdFreeCard       bool
	OwnsPermanentPass    bool
	EquippedSkinID       string
	EquippedMapSkinID    string
	TrialMapSkinID       string // 1-match voluntary-ad or free/light-card trial of full-map skin set
	EquippedRoomThemeID  string
	EquippedCoreSigilID  string
	EquippedCardBgID     string
	ExtraEncounterReroll bool
	OwnedSkus            map[string]bool
	ClaimedVolumeTiers   map[string]map[int]bool // Premium track claims
	ClaimedFreeTiers     map[string]map[int]bool // Free track claims
	Achievements         map[string]bool
	CloudRevision        int
	CloudPayloadJSON     string

	// Zero-chore Light Card, Cosmetic Trials, Offer/Vault caps, Safe Gifting & Weekly Ad caps
	LightCardExpiresAtMs int64
	LightCardTrialWeekMs int64
	LightCardTrialUsed   int
	FreeTrialUsedSkus    map[string]bool
	SkuPurchaseCounts    map[string]int
	OfferPurchaseCounts  map[string]int
	GiftWeekStartMs      int64
	GiftsSentThisWeek    int
	AdWeekStartMs        int64
	AdClaimsThisWeek     map[string]int
	BestVowMask          int
	BestVowCount         int
	BestVowCopperSpent   int

	// Xuanming-inspired zero-chore / zero-P2W progression & loadout state
	RolloverPool         xuanming.RolloverPoolState
	FireworkWeekStartMs  int64
	FireworkJadeThisWeek int
	SeasonLastTerm       int
	SeasonPoints         int
	UnlockedHonors       map[int]bool
	RetroTargetSeasonID  int
	RetroProgress        map[int]int
	ActiveLoadoutSlot    int
	Loadouts             map[int]xuanming.BuildLoadoutPreset
}

type PartyMember struct {
	PlayerID    string `json:"player_id"`
	Nickname    string `json:"nickname"`
	SkinID      string `json:"skin_id"`
	MapSkinID   string `json:"map_skin_id"`
	RoomThemeID string `json:"room_theme_id"`
	CoreSigilID string `json:"core_sigil_id"`
	CardBgID    string `json:"card_bg_id"`
	Ready       bool   `json:"ready"`
	CombatBonus int    `json:"combat_bonus"`
}

type PartyRoom struct {
	RoomID       string
	RoomCode     string
	HostPlayerID string
	Mode         string
	MapID        string
	MaxWaves     int
	VowMask      int
	Status       string // waiting | in_battle | finished
	Affixes      []string
	Members      []*PartyMember
	BattleWSURL  string
}

type Service struct {
	mu                sync.RWMutex
	saveMu            sync.Mutex
	stateFile         string
	secret            string
	strictReceipts    bool
	battleBaseURL     string
	battlePublicWS    string
	publicCallback    string
	httpCli           *http.Client
	policy            fairplay.Policy
	catalog           []fairplay.StoreItem
	catalogByID       map[string]fairplay.StoreItem
	passVolumes       []fairplay.PassVolumeDef
	passVolByID       map[string]fairplay.PassVolumeDef
	seriesByID        map[string]fairplay.SeriesBundleDef
	offers            []fairplay.FestivalOfferDef
	offerByID         map[string]fairplay.FestivalOfferDef
	players           map[string]*PlayerRecord
	byExternalKey     map[string]string
	settledRooms      map[string]int64
	processedReceipts map[string]string
	giftOrders        map[string]*GiftOrderRecord
	paymentAudits     map[string]*PaymentAuditRecord
	puzzles           map[string]*TacticalPuzzleRecord
	puzzleClears      map[string]map[string]*PuzzleClearRecord
	vowCards          map[string]*VowChallengeCardRecord
	partiesByCode     map[string]*PartyRoom
	partiesByID       map[string]*PartyRoom
	matchQueues       map[int][]*matchQueueUnit
	playerMatch       map[string]*matchTicketState
	nextSeq           int
}

func NewService(secret, battleBaseURL, battlePublicWS, publicCallback string) (*Service, error) {
	pol := fairplay.DefaultPolicy()
	cat := fairplay.DefaultCatalog()
	vols := fairplay.DefaultPassVolumes()
	if err := fairplay.Validate(pol, cat, vols); err != nil {
		return nil, err
	}
	byID := make(map[string]fairplay.StoreItem, len(cat))
	for _, it := range cat {
		byID[it.SkuID] = it
	}
	offers := fairplay.DefaultFestivalOffers()
	if err := fairplay.ValidateOffers(offers, byID); err != nil {
		return nil, err
	}
	offerByID := make(map[string]fairplay.FestivalOfferDef, len(offers))
	for _, o := range offers {
		offerByID[o.OfferID] = o
	}
	volByID := make(map[string]fairplay.PassVolumeDef, len(vols))
	for _, v := range vols {
		volByID[v.VolumeID] = v
	}
	seriesByID := make(map[string]fairplay.SeriesBundleDef)
	for _, sb := range fairplay.DefaultSeriesBundles() {
		seriesByID[sb.SeriesID] = sb
	}
	svc := &Service{
		secret:            secret,
		battleBaseURL:     strings.TrimRight(battleBaseURL, "/"),
		battlePublicWS:    strings.TrimRight(battlePublicWS, "/"),
		publicCallback:    strings.TrimRight(publicCallback, "/"),
		httpCli:           &http.Client{Timeout: 5 * time.Second},
		policy:            pol,
		catalog:           cat,
		catalogByID:       byID,
		passVolumes:       vols,
		passVolByID:       volByID,
		seriesByID:        seriesByID,
		offers:            offers,
		offerByID:         offerByID,
		players:           make(map[string]*PlayerRecord),
		byExternalKey:     make(map[string]string),
		settledRooms:      make(map[string]int64),
		processedReceipts: make(map[string]string),
		giftOrders:        make(map[string]*GiftOrderRecord),
		paymentAudits:     make(map[string]*PaymentAuditRecord),
		puzzles:           make(map[string]*TacticalPuzzleRecord),
		puzzleClears:      make(map[string]map[string]*PuzzleClearRecord),
		vowCards:          make(map[string]*VowChallengeCardRecord),
		partiesByCode:     make(map[string]*PartyRoom),
		partiesByID:       make(map[string]*PartyRoom),
		matchQueues:       make(map[int][]*matchQueueUnit),
		playerMatch:       make(map[string]*matchTicketState),
		nextSeq:           1000,
	}
	svc.ensureOfficialPuzzlesLocked()
	return svc, nil
}

func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/api/v1/policy/fairplay", s.handleFairPlayPolicy)
	mux.HandleFunc("/api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("/api/v1/cloudsave/get", s.handleCloudSaveGet)
	mux.HandleFunc("/api/v1/cloudsave/put", s.handleCloudSavePut)
	mux.HandleFunc("/api/v1/store/catalog", s.handleStoreCatalog)
	mux.HandleFunc("/api/v1/store/purchase", s.handleStorePurchase)
	mux.HandleFunc("/api/v1/cosmetics/equip", s.handleCosmeticsEquip)
	mux.HandleFunc("/api/v1/ads/rewarded", s.handleVoluntaryRewardedAd)
	mux.HandleFunc("/api/v1/pass/status", s.handlePassStatus)
	mux.HandleFunc("/api/v1/pass/volumes", s.handlePassVolumes)
	mux.HandleFunc("/api/v1/pass/activate", s.handlePassActivate)
	mux.HandleFunc("/api/v1/pass/claim", s.handlePassClaim)
	mux.HandleFunc("/api/v1/party/create", s.handlePartyCreate)
	mux.HandleFunc("/api/v1/party/join", s.handlePartyJoin)
	mux.HandleFunc("/api/v1/party/ready", s.handlePartyReady)
	mux.HandleFunc("/api/v1/party/affix", s.handlePartyAffix)
	mux.HandleFunc("/api/v1/party/start", s.handlePartyStart)
	mux.HandleFunc("/api/v1/party/reconnect", s.handlePartyReconnect)
	mux.HandleFunc("/api/v1/match/settle", s.handleMatchSettle)
	s.registerXuanmingRoutes(mux)
	s.registerRevenueRoutes(mux)
	s.registerPaymentRoutes(mux)
	s.registerPuzzleVowRoutes(mux)
	return corsMiddleware(mux)
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-TG-Platform, X-TG-Ticket, X-TG-Signature")
		w.Header().Set("Access-Control-Max-Age", "86400")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Service) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	persisted := s.stateFile != ""
	strictPay := s.strictReceipts
	puzzleCount := len(s.puzzles)
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, struct {
		OK                 bool   `json:"ok"`
		Service            string `json:"service"`
		UpstreamIsolated   bool   `json:"upstream_isolated"`
		FairPlayValidated  bool   `json:"fairplay_validated"`
		PersistenceEnabled bool   `json:"persistence_enabled"`
		StrictReceipts     bool   `json:"strict_receipts"`
		CombatBonusMax     int    `json:"combat_bonus_max"`
		PassVolumeCount    int    `json:"pass_volume_count"`
		PuzzleCount        int    `json:"puzzle_count"`
	}{
		OK:                 true,
		Service:            "tiangongxianzhen-tg-lobby",
		UpstreamIsolated:   true,
		FairPlayValidated:  true,
		PersistenceEnabled: persisted,
		StrictReceipts:     strictPay,
		CombatBonusMax:     0,
		PassVolumeCount:    len(s.passVolumes),
		PuzzleCount:        puzzleCount,
	})
}

func (s *Service) handleFairPlayPolicy(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.policy)
}

type loginReq struct {
	Channel        string `json:"channel"`
	PlatformTier   string `json:"platform_tier"`
	ExternalUserID string `json:"external_user_id"`
	Nickname       string `json:"nickname"`
	AuthTicket     string `json:"auth_ticket"`
}

type loginResp struct {
	OK                    bool     `json:"ok"`
	PlayerID              string   `json:"player_id"`
	SessionToken          string   `json:"session_token"`
	Nickname              string   `json:"nickname"`
	PlatformTier          string   `json:"platform_tier"`
	SpiritJade            int      `json:"spirit_jade"`
	PassXP                int      `json:"pass_xp"`
	ActivePassVolumeID    string   `json:"active_pass_volume_id"`
	OwnsAdFreeCard        bool     `json:"owns_ad_free_card"`
	LightCardActive       bool     `json:"light_card_active"`
	LightCardRemainingSec int64    `json:"light_card_remaining_sec"`
	EquippedSkinID        string   `json:"equipped_skin_id"`
	EquippedMapSkinID     string   `json:"equipped_map_skin_id"`
	EquippedRoomThemeID   string   `json:"equipped_room_theme_id"`
	EquippedCoreSigilID   string   `json:"equipped_core_sigil_id"`
	EquippedCardBgID      string   `json:"equipped_card_bg_id"`
	OwnedSkus             []string `json:"owned_skus"`
	Achievements          []string `json:"achievements"`
}

func (s *Service) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Channel == "" {
		req.Channel = "localguest"
	}
	if req.PlatformTier == "" {
		req.PlatformTier = "pc_console"
	}
	if req.ExternalUserID == "" {
		req.ExternalUserID = fmt.Sprintf("guest_%d", time.Now().UnixNano())
	}
	if req.Nickname == "" {
		req.Nickname = "天工道友"
	}
	extKey := req.Channel + ":" + req.ExternalUserID

	s.mu.Lock()
	pid, exists := s.byExternalKey[extKey]
	var rec *PlayerRecord
	if !exists {
		s.nextSeq++
		pid = fmt.Sprintf("tg_u_%d", s.nextSeq)
		defaultVol := s.passVolumes[0].VolumeID
		rec = &PlayerRecord{
			PlayerID:           pid,
			Channel:            req.Channel,
			PlatformTier:       req.PlatformTier,
			ExternalUserID:     req.ExternalUserID,
			Nickname:           req.Nickname,
			SpiritJade:         200,
			ActivePassVolumeID: defaultVol,
			VolumeXP:           map[string]int{defaultVol: 0},
			OwnsAdFreeCard:     req.PlatformTier == "pc_console",
			OwnedSkus:           make(map[string]bool),
			ClaimedVolumeTiers:  make(map[string]map[int]bool),
			ClaimedFreeTiers:    make(map[string]map[int]bool),
			FreeTrialUsedSkus:   make(map[string]bool),
			SkuPurchaseCounts:   make(map[string]int),
			OfferPurchaseCounts: make(map[string]int),
			AdClaimsThisWeek:    make(map[string]int),
			Achievements:        make(map[string]bool),
			CloudRevision:      0,
			CloudPayloadJSON:   "{}",
			RolloverPool:       xuanming.AdvanceRolloverPool(xuanming.RolloverPoolState{}, time.Now().UnixMilli()),
			UnlockedHonors:     make(map[int]bool),
			RetroProgress:      make(map[int]int),
			ActiveLoadoutSlot:  1,
			Loadouts:           defaultLoadoutMap(),
		}
		s.players[pid] = rec
		s.byExternalKey[extKey] = pid
		s.mustPersistLocked("login_create")
	} else {
		rec = s.players[pid]
		rec.PlatformTier = req.PlatformTier
	}
	nowMs := time.Now().UnixMilli()
	resp := loginResp{
		OK:                    true,
		PlayerID:              rec.PlayerID,
		SessionToken:          s.signBodyHex([]byte(rec.PlayerID + ":" + rec.ExternalUserID)),
		Nickname:              rec.Nickname,
		PlatformTier:          rec.PlatformTier,
		SpiritJade:            rec.SpiritJade,
		PassXP:                rec.VolumeXP[rec.ActivePassVolumeID],
		ActivePassVolumeID:    rec.ActivePassVolumeID,
		OwnsAdFreeCard:        rec.OwnsAdFreeCard,
		LightCardActive:       isLightCardActive(rec, nowMs),
		LightCardRemainingSec: lightCardRemainingSec(rec, nowMs),
		EquippedSkinID:        rec.EquippedSkinID,
		EquippedMapSkinID:     effectiveMapSkin(rec),
		EquippedRoomThemeID:   rec.EquippedRoomThemeID,
		EquippedCoreSigilID:   rec.EquippedCoreSigilID,
		EquippedCardBgID:      rec.EquippedCardBgID,
		OwnedSkus:             sortedKeys(rec.OwnedSkus),
		Achievements:          sortedKeys(rec.Achievements),
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, resp)
}

func effectiveMapSkin(rec *PlayerRecord) string {
	if rec.EquippedMapSkinID != "" {
		return rec.EquippedMapSkinID
	}
	return rec.TrialMapSkinID
}

type cloudSaveReq struct {
	PlayerID         string `json:"player_id"`
	ExpectedRevision int    `json:"expected_revision"`
	PayloadJSON      string `json:"payload_json"`
}

type cloudSaveResp struct {
	OK          bool   `json:"ok"`
	PlayerID    string `json:"player_id"`
	Revision    int    `json:"revision"`
	PayloadJSON string `json:"payload_json"`
	Error       string `json:"error"`
}

func (s *Service) handleCloudSaveGet(w http.ResponseWriter, r *http.Request) {
	var req cloudSaveReq
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.PlayerID == "" {
		req.PlayerID = r.URL.Query().Get("player_id")
	}
	s.mu.RLock()
	rec, ok := s.players[req.PlayerID]
	s.mu.RUnlock()
	if !ok {
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	writeJSON(w, http.StatusOK, cloudSaveResp{
		OK: true, PlayerID: rec.PlayerID, Revision: rec.CloudRevision, PayloadJSON: rec.CloudPayloadJSON,
	})
}

func (s *Service) handleCloudSavePut(w http.ResponseWriter, r *http.Request) {
	var req cloudSaveReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.PayloadJSON) > 65536 || (req.PayloadJSON != "" && !json.Valid([]byte(req.PayloadJSON))) {
		writeErr(w, http.StatusBadRequest, "payload_json must be valid JSON <= 64KiB")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.players[req.PlayerID]
	if !ok {
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	if req.ExpectedRevision != rec.CloudRevision {
		writeJSON(w, http.StatusConflict, cloudSaveResp{
			OK: false, PlayerID: rec.PlayerID, Revision: rec.CloudRevision, PayloadJSON: rec.CloudPayloadJSON,
			Error: "cloudsave revision conflict",
		})
		return
	}
	rec.CloudRevision++
	rec.CloudPayloadJSON = req.PayloadJSON
	s.mustPersistLocked("cloudsave_put")
	writeJSON(w, http.StatusOK, cloudSaveResp{
		OK: true, PlayerID: rec.PlayerID, Revision: rec.CloudRevision, PayloadJSON: rec.CloudPayloadJSON,
	})
}

func (s *Service) handleStoreCatalog(w http.ResponseWriter, r *http.Request) {
	tier := r.URL.Query().Get("platform_tier")
	if tier == "" {
		tier = "all"
	}
	if isNoLicenseMinigame(tier) {
		writeJSON(w, http.StatusOK, struct {
			OK               bool                 `json:"ok"`
			PlatformTier     string               `json:"platform_tier"`
			IAPEnabled       bool                 `json:"iap_enabled"`
			FairPlayVerified bool                 `json:"fairplay_verified"`
			MaxCombatBonus   int                  `json:"max_combat_bonus"`
			Items            []fairplay.StoreItem `json:"items"`
		}{
			OK:               true,
			PlatformTier:     tier,
			IAPEnabled:       false,
			FairPlayVerified: true,
			MaxCombatBonus:   0,
			Items:            []fairplay.StoreItem{},
		})
		return
	}
	filtered := make([]fairplay.StoreItem, 0, len(s.catalog))
	for _, it := range s.catalog {
		if tier == "all" || it.PlatformTier == "all" || it.PlatformTier == tier {
			filtered = append(filtered, it)
		}
	}
	writeJSON(w, http.StatusOK, struct {
		OK               bool                 `json:"ok"`
		PlatformTier     string               `json:"platform_tier"`
		IAPEnabled       bool                 `json:"iap_enabled"`
		FairPlayVerified bool                 `json:"fairplay_verified"`
		MaxCombatBonus   int                  `json:"max_combat_bonus"`
		Items            []fairplay.StoreItem `json:"items"`
	}{
		OK:               true,
		PlatformTier:     tier,
		IAPEnabled:       true,
		FairPlayVerified: true,
		MaxCombatBonus:   0,
		Items:            filtered,
	})
}

type purchaseReq struct {
	PlayerID       string `json:"player_id"`
	SkuID          string `json:"sku_id"`
	PaymentMethod  string `json:"payment_method"` // "" | "rmb" | "spirit_jade"
	Channel        string `json:"channel"`
	ReceiptID      string `json:"receipt_id"`
	ReceiptSig     string `json:"receipt_sig"`
	GiftToPlayerID string `json:"gift_to_player_id"`
}

func (s *Service) handleStorePurchase(w http.ResponseWriter, r *http.Request) {
	var req purchaseReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	item, exists := s.catalogByID[req.SkuID]
	if !exists {
		writeErr(w, http.StatusNotFound, "sku not found")
		return
	}
	if item.CombatBonus != 0 || item.IsGacha || item.Expires {
		writeErr(w, http.StatusForbidden, "fairplay violation blocked")
		return
	}

	payMethod := strings.ToLower(strings.TrimSpace(req.PaymentMethod))
	useSpiritJade := payMethod == "spirit_jade"

	nowMs := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	buyer, ok := s.players[req.PlayerID]
	if !ok {
		writeErr(w, http.StatusNotFound, "buyer not found")
		return
	}
	if !useSpiritJade && isNoLicenseMinigame(buyer.PlatformTier) {
		writeErr(w, http.StatusForbidden, "iap disabled for no-license minigame tier")
		return
	}
	payChannel := req.Channel
	if payChannel == "" {
		payChannel = buyer.Channel
	}
	if useSpiritJade {
		if item.SpiritJadePrice <= 0 {
			writeErr(w, http.StatusBadRequest, "sku cannot be purchased with spirit_jade")
			return
		}
	} else {
		if err := s.verifyPaymentReceipt(payChannel, buyer.PlayerID, item.SkuID, item.PriceCents, req.ReceiptID, req.ReceiptSig); err != nil {
			writeErr(w, http.StatusUnauthorized, err.Error())
			return
		}
	}
	recipient := buyer
	isGift := req.GiftToPlayerID != "" && req.GiftToPlayerID != req.PlayerID
	if isGift {
		if useSpiritJade {
			writeErr(w, http.StatusForbidden, "spirit_jade purchases cannot be gifted")
			return
		}
		if !item.Giftable {
			writeErr(w, http.StatusForbidden, "sku is not giftable; only pure cosmetics and permanent pass volumes can be gifted")
			return
		}
		target, tok := s.players[req.GiftToPlayerID]
		if !tok {
			writeErr(w, http.StatusNotFound, "gift recipient not found")
			return
		}
		recipient = target
	}

	duplicate := false
	if req.ReceiptID != "" && !useSpiritJade {
		if prevTarget, seen := s.processedReceipts[req.ReceiptID]; seen {
			if prevTarget != item.SkuID && prevTarget != "sku:"+item.SkuID {
				writeErr(w, http.StatusConflict, "receipt_id already claimed for a different item")
				return
			}
			duplicate = true
		}
	}

	giftID := ""
	if !duplicate {
		// Pre-commit guards (fail-closed before mutating any state or recording receipt)
		if useSpiritJade {
			if buyer.OwnedSkus[item.SkuID] && item.VaultSlotDelta == 0 {
				writeErr(w, http.StatusConflict, "sku already owned")
				return
			}
			if buyer.SpiritJade < item.SpiritJadePrice {
				writeErr(w, http.StatusConflict, "insufficient spirit_jade")
				return
			}
		}
		if isGift {
			if recipient.OwnedSkus[item.SkuID] {
				writeErr(w, http.StatusConflict, "gift recipient already owns sku")
				return
			}
			syncGiftWeekLocked(buyer, nowMs)
			if buyer.GiftsSentThisWeek >= WeeklyGiftLimit {
				writeErr(w, http.StatusTooManyRequests, "weekly gift limit reached (max 5/week)")
				return
			}
		}
		if item.MaxPurchases > 0 && recipient.SkuPurchaseCounts != nil && recipient.SkuPurchaseCounts[item.SkuID] >= item.MaxPurchases {
			writeErr(w, http.StatusConflict, "sku lifetime purchase limit reached")
			return
		}
		if item.PerkDurationDays > 0 {
			baseMs := nowMs
			if recipient.LightCardExpiresAtMs > baseMs {
				baseMs = recipient.LightCardExpiresAtMs
			}
			nextMs := baseMs + int64(item.PerkDurationDays)*xuanming.DayMs
			if nextMs-nowMs > int64(LightCardMaxStackDays)*xuanming.DayMs {
				writeErr(w, http.StatusConflict, "light card remaining duration exceeds 180-day stack cap")
				return
			}
		}

		if useSpiritJade {
			buyer.SpiritJade -= item.SpiritJadePrice
		} else if req.ReceiptID != "" {
			s.processedReceipts[req.ReceiptID] = item.SkuID
		}
		s.grantSkuLocked(recipient, item, nowMs)
		if isGift {
			buyer.GiftsSentThisWeek++
			s.nextSeq++
			giftID = fmt.Sprintf("gift_%d", s.nextSeq)
			s.giftOrders[giftID] = &GiftOrderRecord{
				GiftID:      giftID,
				SenderID:    buyer.PlayerID,
				RecipientID: recipient.PlayerID,
				SkuID:       item.SkuID,
				ReceiptID:   req.ReceiptID,
				CreatedAtMs: nowMs,
			}
		}
		if !useSpiritJade && req.ReceiptID != "" {
			s.recordPaymentAuditLocked(PaymentAuditRecord{
				ReceiptID:   req.ReceiptID,
				Channel:     payChannel,
				PlayerID:    buyer.PlayerID,
				RecipientID: recipient.PlayerID,
				TargetKind:  "sku",
				TargetID:    item.SkuID,
				GrantedSkus: []string{item.SkuID},
				AmountCents: item.PriceCents,
				GiftID:      giftID,
				Status:      "settled",
				CreatedAtMs: nowMs,
			})
		}
		s.mustPersistLocked("store_purchase")
	}
	msg := fmt.Sprintf("已直购 %s（0 数值纯外观/内容，永不过期）", item.Name)
	if duplicate {
		msg = fmt.Sprintf("订单 %s 已处理（幂等返回，绝不重复扣费）", req.ReceiptID)
	} else if isGift {
		msg = fmt.Sprintf("已成功赠礼 %s 给好友 %s（0 数值纯外观，支持防拒付审计）", item.Name, recipient.Nickname)
	}
	writeJSON(w, http.StatusOK, struct {
		OK                    bool     `json:"ok"`
		Duplicate             bool     `json:"duplicate"`
		SkuID                 string   `json:"sku_id"`
		GiftID                string   `json:"gift_id"`
		CombatBonus           int      `json:"combat_bonus"`
		SpiritJade            int      `json:"spirit_jade"`
		OwnsAdFreeCard        bool     `json:"owns_ad_free_card"`
		LightCardActive       bool     `json:"light_card_active"`
		LightCardRemainingSec int64    `json:"light_card_remaining_sec"`
		EquippedMapSkinID     string   `json:"equipped_map_skin_id"`
		EquippedRoomThemeID   string   `json:"equipped_room_theme_id"`
		EquippedCoreSigilID   string   `json:"equipped_core_sigil_id"`
		EquippedCardBgID      string   `json:"equipped_card_bg_id"`
		ActivePassVolumeID    string   `json:"active_pass_volume_id"`
		Message               string   `json:"message"`
		OwnedSkus             []string `json:"owned_skus"`
	}{
		OK:                    true,
		Duplicate:             duplicate,
		SkuID:                 item.SkuID,
		GiftID:                giftID,
		CombatBonus:           0,
		SpiritJade:            buyer.SpiritJade,
		OwnsAdFreeCard:        recipient.OwnsAdFreeCard,
		LightCardActive:       isLightCardActive(recipient, nowMs),
		LightCardRemainingSec: lightCardRemainingSec(recipient, nowMs),
		EquippedMapSkinID:     effectiveMapSkin(recipient),
		EquippedRoomThemeID:   recipient.EquippedRoomThemeID,
		EquippedCoreSigilID:   recipient.EquippedCoreSigilID,
		EquippedCardBgID:      recipient.EquippedCardBgID,
		ActivePassVolumeID:    recipient.ActivePassVolumeID,
		Message:               msg,
		OwnedSkus:             sortedKeys(recipient.OwnedSkus),
	})
}

func (s *Service) handleCosmeticsEquip(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID    string `json:"player_id"`
		SkinID      string `json:"skin_id"`
		MapSkinID   string `json:"map_skin_id"`
		RoomThemeID string `json:"room_theme_id"`
		CoreSigilID string `json:"core_sigil_id"`
		CardBgID    string `json:"card_bg_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.players[req.PlayerID]
	if !ok {
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	if req.SkinID != "" {
		if !rec.OwnedSkus[req.SkinID] {
			writeErr(w, http.StatusForbidden, "skin not owned")
			return
		}
		rec.EquippedSkinID = req.SkinID
	}
	if req.MapSkinID != "" {
		if !rec.OwnedSkus[req.MapSkinID] {
			writeErr(w, http.StatusForbidden, "map skin set not owned")
			return
		}
		rec.EquippedMapSkinID = req.MapSkinID
	}
	if req.RoomThemeID != "" {
		if !rec.OwnedSkus[req.RoomThemeID] {
			writeErr(w, http.StatusForbidden, "room theme not owned")
			return
		}
		rec.EquippedRoomThemeID = req.RoomThemeID
	}
	if req.CoreSigilID != "" {
		if !rec.OwnedSkus[req.CoreSigilID] {
			writeErr(w, http.StatusForbidden, "core sigil not owned")
			return
		}
		rec.EquippedCoreSigilID = req.CoreSigilID
	}
	if req.CardBgID != "" {
		if !rec.OwnedSkus[req.CardBgID] {
			writeErr(w, http.StatusForbidden, "card background not owned")
			return
		}
		rec.EquippedCardBgID = req.CardBgID
	}
	s.mustPersistLocked("cosmetics_equip")
	writeJSON(w, http.StatusOK, struct {
		OK                  bool   `json:"ok"`
		EquippedSkinID      string `json:"equipped_skin_id"`
		EquippedMapSkinID   string `json:"equipped_map_skin_id"`
		EquippedRoomThemeID string `json:"equipped_room_theme_id"`
		EquippedCoreSigilID string `json:"equipped_core_sigil_id"`
		EquippedCardBgID    string `json:"equipped_card_bg_id"`
		CombatBonus         int    `json:"combat_bonus"`
	}{
		OK:                  true,
		EquippedSkinID:      rec.EquippedSkinID,
		EquippedMapSkinID:   effectiveMapSkin(rec),
		EquippedRoomThemeID: rec.EquippedRoomThemeID,
		EquippedCoreSigilID: rec.EquippedCoreSigilID,
		EquippedCardBgID:    rec.EquippedCardBgID,
		CombatBonus:         0,
	})
}

func (s *Service) grantSkuLocked(rec *PlayerRecord, item fairplay.StoreItem, nowMs int64) {
	if rec.OwnedSkus == nil {
		rec.OwnedSkus = make(map[string]bool)
	}
	if rec.SkuPurchaseCounts == nil {
		rec.SkuPurchaseCounts = make(map[string]int)
	}
	rec.OwnedSkus[item.SkuID] = true
	rec.SkuPurchaseCounts[item.SkuID]++
	if item.PerkDurationDays > 0 {
		baseMs := nowMs
		if rec.LightCardExpiresAtMs > baseMs {
			baseMs = rec.LightCardExpiresAtMs
		}
		rec.LightCardExpiresAtMs = baseMs + int64(item.PerkDurationDays)*xuanming.DayMs
	}
	switch item.Category {
	case "ad_free_card":
		rec.OwnsAdFreeCard = true
	case "light_card":
		if item.SkuID == "light_card_90d" {
			rec.OwnedSkus["sigil_taiji_fortune"] = true
			if rec.EquippedCoreSigilID == "" {
				rec.EquippedCoreSigilID = "sigil_taiji_fortune"
			}
		}
	case "supporter_dlc":
		rec.OwnedSkus["sigil_qingcheng_star"] = true
		rec.OwnedSkus["card_bg_spring_gold"] = true
		rec.OwnedSkus["emote_spring_wealth_pack"] = true
		if rec.EquippedCoreSigilID == "" {
			rec.EquippedCoreSigilID = "sigil_qingcheng_star"
		}
		if rec.EquippedCardBgID == "" {
			rec.EquippedCardBgID = "card_bg_spring_gold"
		}
	case "coop_4pack", "coop_5pack":
		rec.OwnedSkus["emote_spring_wealth_pack"] = true
	case "permanent_pass":
		rec.OwnsPermanentPass = true
		if item.PassVolumeID != "" {
			rec.ActivePassVolumeID = item.PassVolumeID
		}
	case "skin":
		rec.EquippedSkinID = item.SkuID
	case "map_skin_set":
		rec.EquippedMapSkinID = item.SkuID
	case "room_theme":
		rec.EquippedRoomThemeID = item.SkuID
	case "core_sigil":
		rec.EquippedCoreSigilID = item.SkuID
	case "card_bg":
		rec.EquippedCardBgID = item.SkuID
	case "bundle":
		rec.OwnedSkus["map_skin_spring_wealth_set"] = true
		rec.OwnedSkus["skin_caishen_qdao"] = true
		rec.OwnedSkus["vfx_golden_ingot_array"] = true
		rec.OwnedSkus["theme_spring_wealth_hall"] = true
		rec.OwnedSkus["emote_spring_wealth_pack"] = true
		rec.EquippedMapSkinID = "map_skin_spring_wealth_set"
		rec.EquippedSkinID = "skin_caishen_qdao"
		rec.EquippedRoomThemeID = "theme_spring_wealth_hall"
	}
}

func (s *Service) handleVoluntaryRewardedAd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID    string `json:"player_id"`
		PlacementID string `json:"placement_id"` // post_match_jade_double | encounter_extra_reroll | trial_map_skin_1match | trial_showcase_1match
		TargetSkuID string `json:"target_sku_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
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
	if rec.PlatformTier == "pc_console" {
		writeErr(w, http.StatusForbidden, "rewarded ads are disabled on pc_console buy-to-play tier")
		return
	}
	syncAdWeekLocked(rec, nowMs)
	weeklyCap := adWeeklyCapForPlacement(req.PlacementID)
	if rec.AdClaimsThisWeek[req.PlacementID] >= weeklyCap {
		writeErr(w, http.StatusTooManyRequests, "weekly voluntary ad cap reached (anti-chore limit)")
		return
	}
	bonusJade := 30
	bonusXP := 25
	grantedTrialSkin := ""
	grantedExtraReroll := false
	switch req.PlacementID {
	case "trial_map_skin_1match":
		rec.TrialMapSkinID = "map_skin_spring_wealth_set"
		grantedTrialSkin = rec.TrialMapSkinID
		bonusJade = 15
	case "trial_showcase_1match":
		target := "map_skin_qingcheng_jade_set"
		if req.TargetSkuID != "" {
			if it, ok := s.catalogByID[req.TargetSkuID]; ok && it.Category == "map_skin_set" {
				target = req.TargetSkuID
			}
		}
		rec.TrialMapSkinID = target
		grantedTrialSkin = rec.TrialMapSkinID
		bonusJade = 15
	case "encounter_extra_reroll":
		rec.ExtraEncounterReroll = true
		grantedExtraReroll = true
		bonusJade = 10
	case "post_match_jade_double":
		bonusJade = 60
	}
	rec.AdClaimsThisWeek[req.PlacementID]++
	rec.SpiritJade += bonusJade
	s.addPassXPLocked(rec, bonusXP)
	s.mustPersistLocked("voluntary_ad")

	msg := "已发放自愿激励奖励（锦上添花，周上限零日清打卡，绝不强制弹窗）"
	if rec.OwnsAdFreeCard {
		msg = "永久免广告特权卡生效：直接跳过广告秒领奖励！"
	}
	writeJSON(w, http.StatusOK, struct {
		OK                  bool   `json:"ok"`
		AdSkippedViaCard    bool   `json:"ad_skipped_via_card"`
		PlacementID         string `json:"placement_id"`
		BonusSpiritJade     int    `json:"bonus_spirit_jade"`
		BonusPassXP         int    `json:"bonus_pass_xp"`
		GrantedTrialMapSkin string `json:"granted_trial_map_skin"`
		GrantedExtraReroll  bool   `json:"granted_extra_reroll"`
		WeeklyUsed          int    `json:"weekly_used"`
		WeeklyCap           int    `json:"weekly_cap"`
		CombatBonus         int    `json:"combat_bonus"`
		Message             string `json:"message"`
	}{
		OK:                  true,
		AdSkippedViaCard:    rec.OwnsAdFreeCard,
		PlacementID:         req.PlacementID,
		BonusSpiritJade:     bonusJade,
		BonusPassXP:         bonusXP,
		GrantedTrialMapSkin: grantedTrialSkin,
		GrantedExtraReroll:  grantedExtraReroll,
		WeeklyUsed:          rec.AdClaimsThisWeek[req.PlacementID],
		WeeklyCap:           weeklyCap,
		CombatBonus:         0,
		Message:             msg,
	})
}

type passTierView struct {
	Tier           int    `json:"tier"`
	RequiredXP     int    `json:"required_xp"`
	FreeRewardJade int    `json:"free_reward_jade"`
	FreeRewardName string `json:"free_reward_name"`
	RewardSkuID    string `json:"reward_sku_id"`
	RewardName     string `json:"reward_name"`
	CombatBonus    int    `json:"combat_bonus"`
	Unlocked       bool   `json:"unlocked"`
	FreeClaimed    bool   `json:"free_claimed"`
	PremiumClaimed bool   `json:"premium_claimed"`
	Claimed        bool   `json:"claimed"`
}

type passVolumeView struct {
	VolumeID    string         `json:"volume_id"`
	Title       string         `json:"title"`
	SkuID       string         `json:"sku_id"`
	Owned       bool           `json:"owned"`
	Active      bool           `json:"active"`
	Expires     bool           `json:"expires"` // Always false
	CurrentXP   int            `json:"current_xp"`
	Description string         `json:"description"`
	Tiers       []passTierView `json:"tiers"`
}

func (s *Service) handlePassStatus(w http.ResponseWriter, r *http.Request) {
	pid := r.URL.Query().Get("player_id")
	volID := r.URL.Query().Get("volume_id")
	s.mu.RLock()
	rec, ok := s.players[pid]
	if !ok {
		s.mu.RUnlock()
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	if volID == "" {
		volID = rec.ActivePassVolumeID
	}
	vol, vok := s.passVolByID[volID]
	if !vok {
		vol = s.passVolumes[0]
	}
	views := s.buildPassViewsLocked(rec, vol)
	owned := rec.OwnedSkus[vol.SkuID]
	xp := rec.VolumeXP[vol.VolumeID]
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, struct {
		OK        bool           `json:"ok"`
		VolumeID  string         `json:"volume_id"`
		Title     string         `json:"title"`
		Owned     bool           `json:"owned"`
		Expires   bool           `json:"expires"` // Always false
		CurrentXP int            `json:"current_xp"`
		Tiers     []passTierView `json:"tiers"`
	}{
		OK: true, VolumeID: vol.VolumeID, Title: vol.Title, Owned: owned, Expires: false, CurrentXP: xp, Tiers: views,
	})
}

func (s *Service) handlePassVolumes(w http.ResponseWriter, r *http.Request) {
	pid := r.URL.Query().Get("player_id")
	s.mu.RLock()
	rec, ok := s.players[pid]
	if !ok {
		s.mu.RUnlock()
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	list := make([]passVolumeView, 0, len(s.passVolumes))
	for _, v := range s.passVolumes {
		list = append(list, passVolumeView{
			VolumeID:    v.VolumeID,
			Title:       v.Title,
			SkuID:       v.SkuID,
			Owned:       rec.OwnedSkus[v.SkuID],
			Active:      rec.ActivePassVolumeID == v.VolumeID,
			Expires:     false,
			CurrentXP:   rec.VolumeXP[v.VolumeID],
			Description: v.Description,
			Tiers:       s.buildPassViewsLocked(rec, v),
		})
	}
	activeVol := rec.ActivePassVolumeID
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, struct {
		OK                 bool             `json:"ok"`
		ActivePassVolumeID string           `json:"active_pass_volume_id"`
		AnyVolumeExpires   bool             `json:"any_volume_expires"` // Always false
		Volumes            []passVolumeView `json:"volumes"`
	}{
		OK: true, ActivePassVolumeID: activeVol, AnyVolumeExpires: false, Volumes: list,
	})
}

func (s *Service) handlePassActivate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID string `json:"player_id"`
		VolumeID string `json:"volume_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.players[req.PlayerID]
	if !ok {
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	vol, vok := s.passVolByID[req.VolumeID]
	if !vok {
		writeErr(w, http.StatusNotFound, "pass volume not found")
		return
	}
	rec.ActivePassVolumeID = vol.VolumeID
	rec.PassXP = rec.VolumeXP[vol.VolumeID]
	s.mustPersistLocked("pass_activate")
	writeJSON(w, http.StatusOK, struct {
		OK                 bool   `json:"ok"`
		ActivePassVolumeID string `json:"active_pass_volume_id"`
		CurrentXP          int    `json:"current_xp"`
		Expires            bool   `json:"expires"`
	}{
		OK: true, ActivePassVolumeID: vol.VolumeID, CurrentXP: rec.VolumeXP[vol.VolumeID], Expires: false,
	})
}

func (s *Service) handlePassClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID string `json:"player_id"`
		VolumeID string `json:"volume_id"`
		Tier     int    `json:"tier"`  // 0 = claim all unlocked rewards on selected track (Xuanming play-first-buy-later)
		Track    string `json:"track"` // "" or "free" (default) | "premium" | "both"
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	track := req.Track
	if track == "" {
		track = "free"
	}
	if track != "free" && track != "premium" && track != "both" {
		writeErr(w, http.StatusBadRequest, "track must be free, premium, or both")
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
	volID := req.VolumeID
	if volID == "" {
		volID = rec.ActivePassVolumeID
	}
	vol, vok := s.passVolByID[volID]
	if !vok {
		writeErr(w, http.StatusNotFound, "pass volume not found")
		return
	}
	ownedPremium := rec.OwnedSkus[vol.SkuID]
	if (track == "premium" || track == "both") && !ownedPremium {
		writeErr(w, http.StatusForbidden, "pass volume premium not unlocked; play first and unlock anytime")
		return
	}
	if rec.ClaimedFreeTiers == nil {
		rec.ClaimedFreeTiers = make(map[string]map[int]bool)
	}
	if rec.ClaimedFreeTiers[vol.VolumeID] == nil {
		rec.ClaimedFreeTiers[vol.VolumeID] = make(map[int]bool)
	}
	if rec.ClaimedVolumeTiers == nil {
		rec.ClaimedVolumeTiers = make(map[string]map[int]bool)
	}
	if rec.ClaimedVolumeTiers[vol.VolumeID] == nil {
		rec.ClaimedVolumeTiers[vol.VolumeID] = make(map[int]bool)
	}

	xp := rec.VolumeXP[vol.VolumeID]
	claimedCount := 0
	grantedJade := 0
	grantedSkus := make([]string, 0)

	claimOne := func(t fairplay.PassTierDef) error {
		if xp < t.RequiredXP {
			return errors.New("insufficient pass xp")
		}
		didAny := false
		if track == "free" || track == "both" {
			if !rec.ClaimedFreeTiers[vol.VolumeID][t.Tier] {
				rec.ClaimedFreeTiers[vol.VolumeID][t.Tier] = true
				rec.SpiritJade += t.FreeRewardJade
				grantedJade += t.FreeRewardJade
				claimedCount++
				didAny = true
			}
		}
		if track == "premium" || track == "both" {
			if !rec.ClaimedVolumeTiers[vol.VolumeID][t.Tier] {
				rec.ClaimedVolumeTiers[vol.VolumeID][t.Tier] = true
				if sku, exists := s.catalogByID[t.RewardSkuID]; exists {
					s.grantSkuLocked(rec, sku, nowMs)
					grantedSkus = append(grantedSkus, sku.SkuID)
				}
				claimedCount++
				didAny = true
			}
		}
		if !didAny && req.Tier > 0 {
			return errors.New("pass tier already claimed")
		}
		return nil
	}

	if req.Tier == 0 {
		for _, t := range vol.Tiers {
			if xp >= t.RequiredXP {
				_ = claimOne(t)
			}
		}
	} else {
		var target *fairplay.PassTierDef
		for i := range vol.Tiers {
			if vol.Tiers[i].Tier == req.Tier {
				target = &vol.Tiers[i]
				break
			}
		}
		if target == nil {
			writeErr(w, http.StatusNotFound, "pass tier not found")
			return
		}
		if err := claimOne(*target); err != nil {
			code := http.StatusBadRequest
			if err.Error() == "pass tier already claimed" {
				code = http.StatusConflict
			}
			writeErr(w, code, err.Error())
			return
		}
	}
	if claimedCount > 0 {
		s.mustPersistLocked("pass_claim")
	}
	writeJSON(w, http.StatusOK, struct {
		OK           bool           `json:"ok"`
		VolumeID     string         `json:"volume_id"`
		Track        string         `json:"track"`
		Owned        bool           `json:"owned"`
		Expires      bool           `json:"expires"`
		CurrentXP    int            `json:"current_xp"`
		ClaimedCount int            `json:"claimed_count"`
		GrantedJade  int            `json:"granted_jade"`
		GrantedSkus  []string       `json:"granted_skus"`
		CombatBonus  int            `json:"combat_bonus"`
		Tiers        []passTierView `json:"tiers"`
	}{
		OK: true, VolumeID: vol.VolumeID, Track: track, Owned: ownedPremium,
		Expires: false, CurrentXP: xp, ClaimedCount: claimedCount,
		GrantedJade: grantedJade, GrantedSkus: grantedSkus, CombatBonus: 0,
		Tiers: s.buildPassViewsLocked(rec, vol),
	})
}

func (s *Service) buildPassViewsLocked(rec *PlayerRecord, vol fairplay.PassVolumeDef) []passTierView {
	xp := rec.VolumeXP[vol.VolumeID]
	premMap := rec.ClaimedVolumeTiers[vol.VolumeID]
	freeMap := rec.ClaimedFreeTiers[vol.VolumeID]
	out := make([]passTierView, 0, len(vol.Tiers))
	for _, t := range vol.Tiers {
		fc := freeMap != nil && freeMap[t.Tier]
		pc := premMap != nil && premMap[t.Tier]
		out = append(out, passTierView{
			Tier:           t.Tier,
			RequiredXP:     t.RequiredXP,
			FreeRewardJade: t.FreeRewardJade,
			FreeRewardName: t.FreeRewardName,
			RewardSkuID:    t.RewardSkuID,
			RewardName:     t.RewardName,
			CombatBonus:    0,
			Unlocked:       xp >= t.RequiredXP,
			FreeClaimed:    fc,
			PremiumClaimed: pc,
			Claimed:        fc || pc,
		})
	}
	return out
}

type partyReq struct {
	PlayerID string   `json:"player_id"`
	RoomCode string   `json:"room_code"`
	Mode     string   `json:"mode"`
	MapID    string   `json:"map_id"`
	MaxWaves int      `json:"max_waves"`
	VowMask  int      `json:"vow_mask"`
	Affixes  []string `json:"affixes"`
	Ready    bool     `json:"ready"`
}

type partyResp struct {
	OK                     bool          `json:"ok"`
	RoomID                 string        `json:"room_id"`
	RoomCode               string        `json:"room_code"`
	Mode                   string        `json:"mode"`
	MapID                  string        `json:"map_id"`
	MaxWaves               int           `json:"max_waves"`
	Status                 string        `json:"status"`
	SharedThemeID          string        `json:"shared_theme_id"`
	SharedThemeProvider    string        `json:"shared_theme_provider"`
	SharedMapSkinID        string        `json:"shared_map_skin_id"`
	SharedMapSkinProvider  string        `json:"shared_map_skin_provider"`
	SharedThemeCombatBonus int           `json:"shared_theme_combat_bonus"`
	SharedDlcIDs           []string      `json:"shared_dlc_ids"`
	Affixes                []string      `json:"affixes"`
	Members                []PartyMember `json:"members"`
	BattleWSURL            string        `json:"battle_ws_url"`
	JoinTicket             string        `json:"join_ticket"`
	Error                  string        `json:"error"`
}

func (s *Service) handlePartyCreate(w http.ResponseWriter, r *http.Request) {
	var req partyReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.players[req.PlayerID]
	if !ok {
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	s.nextSeq++
	code := fmt.Sprintf("TG%04d", s.nextSeq%10000)
	roomID := fmt.Sprintf("room_%d", s.nextSeq)
	mode := req.Mode
	if mode == "" {
		mode = "standard"
	}
	maxWaves := req.MaxWaves
	if maxWaves <= 0 {
		maxWaves = 5
	}
	mapID := req.MapID
	if mapID == "" {
		mapID = "default_spirit_valley"
	}
	if req.VowMask < 0 || req.VowMask > MaxValidVowMask {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("vow_mask must be 0..%d", MaxValidVowMask))
		return
	}
	room := &PartyRoom{
		RoomID:       roomID,
		RoomCode:     code,
		HostPlayerID: rec.PlayerID,
		Mode:         mode,
		MapID:        mapID,
		MaxWaves:     maxWaves,
		VowMask:      req.VowMask,
		Status:       "waiting",
		Affixes:      append([]string(nil), req.Affixes...),
		Members: []*PartyMember{{
			PlayerID:    rec.PlayerID,
			Nickname:    rec.Nickname,
			SkinID:      rec.EquippedSkinID,
			MapSkinID:   effectiveMapSkin(rec),
			RoomThemeID: rec.EquippedRoomThemeID,
			CoreSigilID: rec.EquippedCoreSigilID,
			CardBgID:    rec.EquippedCardBgID,
			Ready:       true,
			CombatBonus: 0,
		}},
	}
	s.partiesByCode[code] = room
	s.partiesByID[roomID] = room
	writeJSON(w, http.StatusOK, s.partyRespLocked(room, "", ""))
}

func (s *Service) handlePartyJoin(w http.ResponseWriter, r *http.Request) {
	var req partyReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.players[req.PlayerID]
	if !ok {
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	room, rok := s.partiesByCode[strings.ToUpper(strings.TrimSpace(req.RoomCode))]
	if !rok {
		writeErr(w, http.StatusNotFound, "room code not found")
		return
	}
	if len(room.Members) >= xuanming.MaxPartyPlayers {
		writeErr(w, http.StatusConflict, fmt.Sprintf("party full (max %d)", xuanming.MaxPartyPlayers))
		return
	}
	found := false
	for _, m := range room.Members {
		if m.PlayerID == rec.PlayerID {
			m.SkinID = rec.EquippedSkinID
			m.MapSkinID = effectiveMapSkin(rec)
			m.RoomThemeID = rec.EquippedRoomThemeID
			m.CoreSigilID = rec.EquippedCoreSigilID
			m.CardBgID = rec.EquippedCardBgID
			found = true
		}
	}
	if !found {
		room.Members = append(room.Members, &PartyMember{
			PlayerID:    rec.PlayerID,
			Nickname:    rec.Nickname,
			SkinID:      rec.EquippedSkinID,
			MapSkinID:   effectiveMapSkin(rec),
			RoomThemeID: rec.EquippedRoomThemeID,
			CoreSigilID: rec.EquippedCoreSigilID,
			CardBgID:    rec.EquippedCardBgID,
			Ready:       true,
			CombatBonus: 0,
		})
	}
	writeJSON(w, http.StatusOK, s.partyRespLocked(room, "", ""))
}

func (s *Service) handlePartyReady(w http.ResponseWriter, r *http.Request) {
	var req partyReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	room, rok := s.partiesByCode[strings.ToUpper(req.RoomCode)]
	if !rok {
		writeErr(w, http.StatusNotFound, "room not found")
		return
	}
	for _, m := range room.Members {
		if m.PlayerID == req.PlayerID {
			m.Ready = req.Ready
		}
	}
	writeJSON(w, http.StatusOK, s.partyRespLocked(room, "", ""))
}

func (s *Service) handlePartyAffix(w http.ResponseWriter, r *http.Request) {
	var req partyReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	room, rok := s.partiesByCode[strings.ToUpper(req.RoomCode)]
	if !rok {
		writeErr(w, http.StatusNotFound, "room not found")
		return
	}
	room.Affixes = append([]string(nil), req.Affixes...)
	if req.Mode != "" {
		room.Mode = req.Mode
	}
	if req.MapID != "" {
		room.MapID = req.MapID
	}
	if req.VowMask >= 0 && req.VowMask <= MaxValidVowMask {
		room.VowMask = req.VowMask
	}
	writeJSON(w, http.StatusOK, s.partyRespLocked(room, "", ""))
}

func (s *Service) handlePartyStart(w http.ResponseWriter, r *http.Request) {
	var req partyReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	room, rok := s.partiesByCode[strings.ToUpper(req.RoomCode)]
	if !rok {
		s.mu.Unlock()
		writeErr(w, http.StatusNotFound, "room not found")
		return
	}
	extraRerolls := 0
	for _, m := range room.Members {
		if rec, ok := s.players[m.PlayerID]; ok {
			m.SkinID = rec.EquippedSkinID
			m.MapSkinID = effectiveMapSkin(rec)
			m.RoomThemeID = rec.EquippedRoomThemeID
			m.CoreSigilID = rec.EquippedCoreSigilID
			m.CardBgID = rec.EquippedCardBgID
			if rec.ExtraEncounterReroll {
				extraRerolls = 1
				rec.ExtraEncounterReroll = false
			}
			// Clear 1-match trial flag after consuming it into this match
			if rec.TrialMapSkinID != "" {
				rec.TrialMapSkinID = ""
			}
		}
	}
	sharedTheme, _ := computeSharedVisualThemeLocked(room)
	sharedMapSkin, _ := computeSharedMapSkinLocked(room)
	sharedDlcs := s.computeSharedDlcsLocked(room)
	mapID := room.MapID
	if mapID == "default_spirit_valley" && len(sharedDlcs) > 0 {
		// Automatically allow host-shared DLC realm if selected or unlocked by party
		if item, ok := s.catalogByID[sharedDlcs[0]]; ok && item.MapID != "" && req.MapID == item.MapID {
			mapID = item.MapID
		}
	}
	if req.MapID != "" {
		mapID = req.MapID
	}
	room.MapID = mapID

	type seed struct {
		PlayerID        string `json:"player_id"`
		Nickname        string `json:"nickname"`
		SkinID          string `json:"skin_id"`
		RoomThemeID     string `json:"room_theme_id"`
		TurretVfxID     string `json:"turret_vfx_id"`
		BlueprintSealID string `json:"blueprint_seal_id"`
		IsFriendPass    bool   `json:"is_friend_pass"`
		Skill1ID        string `json:"skill_1_id"`
		Skill2ID        string `json:"skill_2_id"`
		SealID          string `json:"seal_id"`
		CombatBonus     int    `json:"combat_bonus"`
	}
	seeds := make([]seed, 0, len(room.Members))
	for _, m := range room.Members {
		ld := s.activeLoadoutLocked(m.PlayerID)
		vfxID := ""
		if pRec, exists := s.players[m.PlayerID]; exists && pRec.OwnedSkus["vfx_golden_ingot_array"] {
			vfxID = "vfx_golden_ingot_array"
		}
		seeds = append(seeds, seed{
			PlayerID: m.PlayerID, Nickname: m.Nickname, SkinID: m.SkinID, RoomThemeID: m.RoomThemeID,
			TurretVfxID: vfxID, BlueprintSealID: m.CoreSigilID, IsFriendPass: len(sharedDlcs) > 0,
			Skill1ID: ld.Skill1ID, Skill2ID: ld.Skill2ID, SealID: ld.SealID, CombatBonus: 0,
		})
	}
	nowMs := time.Now().UnixMilli()
	weeklyAffix := xuanming.ResolveWeeklyAffix(nowMs)
	activeSeason := xuanming.ResolveActiveSeason(nowMs)
	battlePayload, _ := json.Marshal(struct {
		RoomID              string   `json:"room_id"`
		RoomCode            string   `json:"room_code"`
		Mode                string   `json:"mode"`
		MapID               string   `json:"map_id"`
		MaxWaves            int      `json:"max_waves"`
		ExtraRerolls        int      `json:"extra_rerolls"`
		WeeklyAffixID       int      `json:"weekly_affix_id"`
		SeasonID            int      `json:"season_id"`
		VowMask             int      `json:"vow_mask"`
		Affixes             []string `json:"affixes"`
		SharedThemeID       string   `json:"shared_theme_id"`
		SharedMapSkinID     string   `json:"shared_map_skin_id"`
		PlatformCallbackURL string   `json:"platform_callback_url"`
		Players             []seed   `json:"players"`
	}{
		RoomID:              room.RoomID,
		RoomCode:            room.RoomCode,
		Mode:                room.Mode,
		MapID:               room.MapID,
		MaxWaves:            room.MaxWaves,
		ExtraRerolls:        extraRerolls,
		WeeklyAffixID:       weeklyAffix.ID,
		SeasonID:            activeSeason.ActiveSeasonID,
		VowMask:             room.VowMask,
		Affixes:             room.Affixes,
		SharedThemeID:       sharedTheme,
		SharedMapSkinID:     sharedMapSkin,
		PlatformCallbackURL: s.publicCallback + "/api/v1/match/settle",
		Players:             seeds,
	})
	s.mu.Unlock()

	resp, err := s.postBattleCreateRoom(battlePayload)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "battle server unreachable: "+err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		writeErr(w, http.StatusBadGateway, "battle server error: "+string(body))
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	room.Status = "in_battle"
	room.BattleWSURL = s.battlePublicWS + "/ws"
	ticket, err := s.issueTicketLocked(room, req.PlayerID, false)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.partyRespLocked(room, room.BattleWSURL, ticket))
}

func (s *Service) handlePartyReconnect(w http.ResponseWriter, r *http.Request) {
	var req partyReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	room, rok := s.partiesByCode[strings.ToUpper(req.RoomCode)]
	if !rok {
		writeErr(w, http.StatusNotFound, "room not found")
		return
	}
	ticket, err := s.issueTicketLocked(room, req.PlayerID, true)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.partyRespLocked(room, room.BattleWSURL, ticket))
}

func (s *Service) handleMatchSettle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sig := r.Header.Get("X-TG-Signature")
	if sig == "" || !hmac.Equal([]byte(sig), []byte(s.signBodyHex(body))) {
		writeErr(w, http.StatusUnauthorized, "missing or invalid settlement signature")
		return
	}

	var cb struct {
		RoomID          string `json:"room_id"`
		RoomCode        string `json:"room_code"`
		Victory         bool   `json:"victory"`
		WavesCleared    int    `json:"waves_cleared"`
		Endless         bool   `json:"endless"`
		EnemiesSlain    int    `json:"enemies_slain"`
		DurationSec     int    `json:"duration_sec"`
		SharedThemeID   string `json:"shared_theme_id"`
		SharedMapSkinID string `json:"shared_map_skin_id"`
		CombatBonus     int    `json:"combat_bonus"`
		Players         []struct {
			PlayerID     string `json:"player_id"`
			BuiltCount   int    `json:"built_count"`
			KillsAssist  int    `json:"kills_assist"`
			PassXPEarned int    `json:"pass_xp_earned"`
			SpiritJade   int    `json:"spirit_jade"`
		} `json:"players"`
	}
	if err := json.Unmarshal(body, &cb); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if cb.CombatBonus != 0 {
		writeErr(w, http.StatusForbidden, "fairplay violation: non-zero combat_bonus settlement rejected")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if cb.RoomID != "" {
		if _, already := s.settledRooms[cb.RoomID]; already {
			writeJSON(w, http.StatusOK, struct {
				OK          bool   `json:"ok"`
				Duplicate   bool   `json:"duplicate"`
				RoomID      string `json:"room_id"`
				CombatBonus int    `json:"combat_bonus"`
			}{OK: true, Duplicate: true, RoomID: cb.RoomID, CombatBonus: 0})
			return
		}
	}
	if room, ok := s.partiesByID[cb.RoomID]; ok {
		room.Status = "finished"
	}
	nowMs := time.Now().UnixMilli()
	if cb.RoomID != "" {
		s.settledRooms[cb.RoomID] = nowMs
	}
	for _, p := range cb.Players {
		rec, ok := s.players[p.PlayerID]
		if !ok {
			continue
		}
		s.addPassXPLocked(rec, p.PassXPEarned)
		// Rollover pool grants 2x Spirit Jade bonus from accumulated anti-chore weekly reservoir
		rec.RolloverPool = xuanming.AdvanceRolloverPool(rec.RolloverPool, nowMs)
		poolAvail := rec.RolloverPool.PoolCap - rec.RolloverPool.Used
		bonusFromPool := p.SpiritJade
		if bonusFromPool > poolAvail {
			bonusFromPool = poolAvail
		}
		if bonusFromPool > 0 {
			rec.RolloverPool.Used += bonusFromPool
		}
		rec.SpiritJade += p.SpiritJade + bonusFromPool
		// Award light 12-point season progress + free retro honor overflow
		s.applySeasonSettlementLocked(rec, cb.Victory, nowMs)

		if cb.Victory {
			rec.Achievements["ach_first_victory"] = true
		}
		if p.BuiltCount >= 2 {
			rec.Achievements["ach_coop_artisan"] = true
		}
		if cb.SharedThemeID != "" || cb.SharedMapSkinID != "" {
			rec.Achievements["ach_spring_visual_resonance"] = true
		}
	}
	s.mustPersistLocked("match_settle")
	writeJSON(w, http.StatusOK, struct {
		OK          bool   `json:"ok"`
		Duplicate   bool   `json:"duplicate"`
		RoomID      string `json:"room_id"`
		CombatBonus int    `json:"combat_bonus"`
	}{OK: true, Duplicate: false, RoomID: cb.RoomID, CombatBonus: 0})
}

func (s *Service) postBattleCreateRoom(payload []byte) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodPost, s.battleBaseURL+"/internal/rooms", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-TG-Signature", s.signBodyHex(payload))
	return s.httpCli.Do(req)
}

func (s *Service) issueTicketLocked(room *PartyRoom, playerID string, isReconnect bool) (string, error) {
	var member *PartyMember
	for _, m := range room.Members {
		if m.PlayerID == playerID {
			member = m
			break
		}
	}
	if member == nil {
		return "", errors.New("player is not in party")
	}
	sharedTheme, _ := computeSharedVisualThemeLocked(room)
	vfxID := ""
	if pRec, ok := s.players[member.PlayerID]; ok && pRec.OwnedSkus["vfx_golden_ingot_array"] {
		vfxID = "vfx_golden_ingot_array"
	}
	payload, _ := json.Marshal(struct {
		RoomID          string `json:"room_id"`
		PlayerID        string `json:"player_id"`
		Nickname        string `json:"nickname"`
		SkinID          string `json:"skin_id"`
		RoomThemeID     string `json:"room_theme_id"`
		TurretVfxID     string `json:"turret_vfx_id"`
		BlueprintSealID string `json:"blueprint_seal_id"`
		CombatBonus     int    `json:"combat_bonus"`
		ExpiresUnix     int64  `json:"expires_unix"`
		IsReconnect     bool   `json:"is_reconnect"`
	}{
		RoomID:          room.RoomID,
		PlayerID:        member.PlayerID,
		Nickname:        member.Nickname,
		SkinID:          member.SkinID,
		RoomThemeID:     sharedTheme,
		TurretVfxID:     vfxID,
		BlueprintSealID: member.CoreSigilID,
		CombatBonus:     0,
		ExpiresUnix:     time.Now().Add(30 * time.Minute).Unix(),
		IsReconnect:     isReconnect,
	})
	enc := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, []byte(s.secret))
	mac.Write([]byte(enc))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return enc + "." + sig, nil
}

func (s *Service) partyRespLocked(room *PartyRoom, wsURL, ticket string) partyResp {
	sharedTheme, provider := computeSharedVisualThemeLocked(room)
	sharedMapSkin, mapSkinProvider := computeSharedMapSkinLocked(room)
	sharedDlcs := s.computeSharedDlcsLocked(room)
	members := make([]PartyMember, 0, len(room.Members))
	for _, m := range room.Members {
		members = append(members, *m)
	}
	return partyResp{
		OK:                     true,
		RoomID:                 room.RoomID,
		RoomCode:               room.RoomCode,
		Mode:                   room.Mode,
		MapID:                  room.MapID,
		MaxWaves:               room.MaxWaves,
		Status:                 room.Status,
		SharedThemeID:          sharedTheme,
		SharedThemeProvider:    provider,
		SharedMapSkinID:        sharedMapSkin,
		SharedMapSkinProvider:  mapSkinProvider,
		SharedThemeCombatBonus: 0,
		SharedDlcIDs:           sharedDlcs,
		Affixes:                append([]string(nil), room.Affixes...),
		Members:                members,
		BattleWSURL:            wsURL,
		JoinTicket:             ticket,
	}
}

func computeSharedVisualThemeLocked(room *PartyRoom) (string, string) {
	for _, m := range room.Members {
		if m.RoomThemeID != "" {
			return m.RoomThemeID, m.Nickname
		}
	}
	return "", ""
}

func computeSharedMapSkinLocked(room *PartyRoom) (string, string) {
	for _, m := range room.Members {
		if m.MapSkinID != "" {
			return m.MapSkinID, m.Nickname
		}
	}
	return "", ""
}

func (s *Service) computeSharedDlcsLocked(room *PartyRoom) []string {
	set := make(map[string]bool)
	for _, m := range room.Members {
		rec, ok := s.players[m.PlayerID]
		if !ok {
			continue
		}
		for skuID, owned := range rec.OwnedSkus {
			if !owned {
				continue
			}
			if it, ok := s.catalogByID[skuID]; ok && it.SharesDlcAccessWithParty {
				set[skuID] = true
			}
		}
	}
	return sortedKeys(set)
}

func (s *Service) signBodyHex(body []byte) string {
	mac := hmac.New(sha256.New, []byte(s.secret))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		if v {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}{OK: false, Error: msg})
}
