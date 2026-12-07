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
	TrialMapSkinID       string // 1-match voluntary-ad trial of full-map skin set
	EquippedRoomThemeID  string
	ExtraEncounterReroll bool
	OwnedSkus            map[string]bool
	ClaimedVolumeTiers   map[string]map[int]bool
	Achievements         map[string]bool
	CloudRevision        int
	CloudPayloadJSON     string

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
	players           map[string]*PlayerRecord
	byExternalKey     map[string]string
	settledRooms      map[string]int64
	processedReceipts map[string]string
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
	volByID := make(map[string]fairplay.PassVolumeDef, len(vols))
	for _, v := range vols {
		volByID[v.VolumeID] = v
	}
	seriesByID := make(map[string]fairplay.SeriesBundleDef)
	for _, sb := range fairplay.DefaultSeriesBundles() {
		seriesByID[sb.SeriesID] = sb
	}
	return &Service{
		secret:         secret,
		battleBaseURL:  strings.TrimRight(battleBaseURL, "/"),
		battlePublicWS: strings.TrimRight(battlePublicWS, "/"),
		publicCallback: strings.TrimRight(publicCallback, "/"),
		httpCli:        &http.Client{Timeout: 5 * time.Second},
		policy:         pol,
		catalog:        cat,
		catalogByID:    byID,
		passVolumes:    vols,
		passVolByID:    volByID,
		seriesByID:     seriesByID,
		players:           make(map[string]*PlayerRecord),
		byExternalKey:     make(map[string]string),
		settledRooms:      make(map[string]int64),
		processedReceipts: make(map[string]string),
		partiesByCode:     make(map[string]*PartyRoom),
		partiesByID:       make(map[string]*PartyRoom),
		matchQueues:       make(map[int][]*matchQueueUnit),
		playerMatch:       make(map[string]*matchTicketState),
		nextSeq:           1000,
	}, nil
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
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, struct {
		OK                 bool   `json:"ok"`
		Service            string `json:"service"`
		UpstreamIsolated   bool   `json:"upstream_isolated"`
		FairPlayValidated  bool   `json:"fairplay_validated"`
		PersistenceEnabled bool   `json:"persistence_enabled"`
		CombatBonusMax     int    `json:"combat_bonus_max"`
		PassVolumeCount    int    `json:"pass_volume_count"`
	}{
		OK:                 true,
		Service:            "tiangongxianzhen-tg-lobby",
		UpstreamIsolated:   true,
		FairPlayValidated:  true,
		PersistenceEnabled: persisted,
		CombatBonusMax:     0,
		PassVolumeCount:    len(s.passVolumes),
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
	OK                  bool     `json:"ok"`
	PlayerID            string   `json:"player_id"`
	SessionToken        string   `json:"session_token"`
	Nickname            string   `json:"nickname"`
	PlatformTier        string   `json:"platform_tier"`
	SpiritJade          int      `json:"spirit_jade"`
	PassXP              int      `json:"pass_xp"`
	ActivePassVolumeID  string   `json:"active_pass_volume_id"`
	OwnsAdFreeCard      bool     `json:"owns_ad_free_card"`
	EquippedSkinID      string   `json:"equipped_skin_id"`
	EquippedMapSkinID   string   `json:"equipped_map_skin_id"`
	EquippedRoomThemeID string   `json:"equipped_room_theme_id"`
	OwnedSkus           []string `json:"owned_skus"`
	Achievements        []string `json:"achievements"`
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
			OwnedSkus:          make(map[string]bool),
			ClaimedVolumeTiers: make(map[string]map[int]bool),
			Achievements:       make(map[string]bool),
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
	resp := loginResp{
		OK:                  true,
		PlayerID:            rec.PlayerID,
		SessionToken:        s.signBodyHex([]byte(rec.PlayerID + ":" + rec.ExternalUserID)),
		Nickname:            rec.Nickname,
		PlatformTier:        rec.PlatformTier,
		SpiritJade:          rec.SpiritJade,
		PassXP:              rec.VolumeXP[rec.ActivePassVolumeID],
		ActivePassVolumeID:  rec.ActivePassVolumeID,
		OwnsAdFreeCard:      rec.OwnsAdFreeCard,
		EquippedSkinID:      rec.EquippedSkinID,
		EquippedMapSkinID:   effectiveMapSkin(rec),
		EquippedRoomThemeID: rec.EquippedRoomThemeID,
		OwnedSkus:           sortedKeys(rec.OwnedSkus),
		Achievements:        sortedKeys(rec.Achievements),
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
	filtered := make([]fairplay.StoreItem, 0, len(s.catalog))
	for _, it := range s.catalog {
		if tier == "all" || it.PlatformTier == "all" || it.PlatformTier == tier {
			filtered = append(filtered, it)
		}
	}
	writeJSON(w, http.StatusOK, struct {
		OK               bool                 `json:"ok"`
		PlatformTier     string               `json:"platform_tier"`
		FairPlayVerified bool                 `json:"fairplay_verified"`
		MaxCombatBonus   int                  `json:"max_combat_bonus"`
		Items            []fairplay.StoreItem `json:"items"`
	}{
		OK:               true,
		PlatformTier:     tier,
		FairPlayVerified: true,
		MaxCombatBonus:   0,
		Items:            filtered,
	})
}

type purchaseReq struct {
	PlayerID       string `json:"player_id"`
	SkuID          string `json:"sku_id"`
	ReceiptID      string `json:"receipt_id"`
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

	s.mu.Lock()
	defer s.mu.Unlock()
	buyer, ok := s.players[req.PlayerID]
	if !ok {
		writeErr(w, http.StatusNotFound, "buyer not found")
		return
	}
	recipient := buyer
	if req.GiftToPlayerID != "" && req.GiftToPlayerID != req.PlayerID {
		target, tok := s.players[req.GiftToPlayerID]
		if !tok {
			writeErr(w, http.StatusNotFound, "gift recipient not found")
			return
		}
		recipient = target
	}

	duplicate := false
	if req.ReceiptID != "" {
		if _, seen := s.processedReceipts[req.ReceiptID]; seen {
			duplicate = true
		} else {
			s.processedReceipts[req.ReceiptID] = item.SkuID
		}
	}
	if !duplicate {
		s.grantSkuLocked(recipient, item)
		s.mustPersistLocked("store_purchase")
	}
	msg := fmt.Sprintf("已直购 %s（0 数值纯外观/内容，永不过期）", item.Name)
	if duplicate {
		msg = fmt.Sprintf("订单 %s 已处理（幂等返回，绝不重复扣费）", req.ReceiptID)
	} else if recipient.PlayerID != buyer.PlayerID {
		msg = fmt.Sprintf("已成功赠礼 %s 给好友 %s（0 数值纯外观）", item.Name, recipient.Nickname)
	}
	writeJSON(w, http.StatusOK, struct {
		OK                  bool     `json:"ok"`
		Duplicate           bool     `json:"duplicate"`
		SkuID               string   `json:"sku_id"`
		CombatBonus         int      `json:"combat_bonus"`
		OwnsAdFreeCard      bool     `json:"owns_ad_free_card"`
		EquippedMapSkinID   string   `json:"equipped_map_skin_id"`
		EquippedRoomThemeID string   `json:"equipped_room_theme_id"`
		ActivePassVolumeID  string   `json:"active_pass_volume_id"`
		Message             string   `json:"message"`
		OwnedSkus           []string `json:"owned_skus"`
	}{
		OK:                  true,
		Duplicate:           duplicate,
		SkuID:               item.SkuID,
		CombatBonus:         0,
		OwnsAdFreeCard:      recipient.OwnsAdFreeCard,
		EquippedMapSkinID:   effectiveMapSkin(recipient),
		EquippedRoomThemeID: recipient.EquippedRoomThemeID,
		ActivePassVolumeID:  recipient.ActivePassVolumeID,
		Message:             msg,
		OwnedSkus:           sortedKeys(recipient.OwnedSkus),
	})
}

func (s *Service) handleCosmeticsEquip(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID    string `json:"player_id"`
		SkinID      string `json:"skin_id"`
		MapSkinID   string `json:"map_skin_id"`
		RoomThemeID string `json:"room_theme_id"`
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
	s.mustPersistLocked("cosmetics_equip")
	writeJSON(w, http.StatusOK, struct {
		OK                  bool   `json:"ok"`
		EquippedSkinID      string `json:"equipped_skin_id"`
		EquippedMapSkinID   string `json:"equipped_map_skin_id"`
		EquippedRoomThemeID string `json:"equipped_room_theme_id"`
		CombatBonus         int    `json:"combat_bonus"`
	}{
		OK:                  true,
		EquippedSkinID:      rec.EquippedSkinID,
		EquippedMapSkinID:   effectiveMapSkin(rec),
		EquippedRoomThemeID: rec.EquippedRoomThemeID,
		CombatBonus:         0,
	})
}

func (s *Service) grantSkuLocked(rec *PlayerRecord, item fairplay.StoreItem) {
	rec.OwnedSkus[item.SkuID] = true
	switch item.Category {
	case "ad_free_card":
		rec.OwnsAdFreeCard = true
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
		PlacementID string `json:"placement_id"` // post_match_jade_double | encounter_extra_reroll | trial_map_skin_1match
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
	bonusJade := 30
	bonusXP := 25
	grantedTrialSkin := ""
	grantedExtraReroll := false
	switch req.PlacementID {
	case "trial_map_skin_1match":
		rec.TrialMapSkinID = "map_skin_spring_wealth_set"
		grantedTrialSkin = rec.TrialMapSkinID
		bonusJade = 15
	case "encounter_extra_reroll":
		rec.ExtraEncounterReroll = true
		grantedExtraReroll = true
		bonusJade = 10
	case "post_match_jade_double":
		bonusJade = 60
	}
	rec.SpiritJade += bonusJade
	rec.VolumeXP[rec.ActivePassVolumeID] += bonusXP
	rec.PassXP = rec.VolumeXP[rec.ActivePassVolumeID]
	s.mustPersistLocked("voluntary_ad")

	msg := "已发放自愿激励奖励（锦上添花，绝不强制弹窗）"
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
		CombatBonus:         0,
		Message:             msg,
	})
}

type passTierView struct {
	Tier        int    `json:"tier"`
	RequiredXP  int    `json:"required_xp"`
	RewardSkuID string `json:"reward_sku_id"`
	RewardName  string `json:"reward_name"`
	CombatBonus int    `json:"combat_bonus"`
	Unlocked    bool   `json:"unlocked"`
	Claimed     bool   `json:"claimed"`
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
	owned := rec.OwnedSkus[vol.SkuID] || rec.OwnsPermanentPass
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
		Tier     int    `json:"tier"`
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
	volID := req.VolumeID
	if volID == "" {
		volID = rec.ActivePassVolumeID
	}
	vol, vok := s.passVolByID[volID]
	if !vok {
		writeErr(w, http.StatusNotFound, "pass volume not found")
		return
	}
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
	if rec.VolumeXP[vol.VolumeID] < target.RequiredXP {
		writeErr(w, http.StatusBadRequest, "insufficient pass xp")
		return
	}
	if rec.ClaimedVolumeTiers[vol.VolumeID] == nil {
		rec.ClaimedVolumeTiers[vol.VolumeID] = make(map[int]bool)
	}
	rec.ClaimedVolumeTiers[vol.VolumeID][target.Tier] = true
	if sku, exists := s.catalogByID[target.RewardSkuID]; exists {
		s.grantSkuLocked(rec, sku)
	}
	s.mustPersistLocked("pass_claim")
	writeJSON(w, http.StatusOK, struct {
		OK        bool           `json:"ok"`
		VolumeID  string         `json:"volume_id"`
		Owned     bool           `json:"owned"`
		Expires   bool           `json:"expires"`
		CurrentXP int            `json:"current_xp"`
		Tiers     []passTierView `json:"tiers"`
	}{
		OK: true, VolumeID: vol.VolumeID, Owned: rec.OwnedSkus[vol.SkuID] || rec.OwnsPermanentPass,
		Expires: false, CurrentXP: rec.VolumeXP[vol.VolumeID], Tiers: s.buildPassViewsLocked(rec, vol),
	})
}

func (s *Service) buildPassViewsLocked(rec *PlayerRecord, vol fairplay.PassVolumeDef) []passTierView {
	xp := rec.VolumeXP[vol.VolumeID]
	claimedMap := rec.ClaimedVolumeTiers[vol.VolumeID]
	out := make([]passTierView, 0, len(vol.Tiers))
	for _, t := range vol.Tiers {
		out = append(out, passTierView{
			Tier:        t.Tier,
			RequiredXP:  t.RequiredXP,
			RewardSkuID: t.RewardSkuID,
			RewardName:  t.RewardName,
			CombatBonus: 0,
			Unlocked:    xp >= t.RequiredXP,
			Claimed:     claimedMap != nil && claimedMap[t.Tier],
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
	room := &PartyRoom{
		RoomID:       roomID,
		RoomCode:     code,
		HostPlayerID: rec.PlayerID,
		Mode:         mode,
		MapID:        mapID,
		MaxWaves:     maxWaves,
		Status:       "waiting",
		Affixes:      append([]string(nil), req.Affixes...),
		Members: []*PartyMember{{
			PlayerID:    rec.PlayerID,
			Nickname:    rec.Nickname,
			SkinID:      rec.EquippedSkinID,
			MapSkinID:   effectiveMapSkin(rec),
			RoomThemeID: rec.EquippedRoomThemeID,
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
		PlayerID    string `json:"player_id"`
		Nickname    string `json:"nickname"`
		SkinID      string `json:"skin_id"`
		RoomThemeID string `json:"room_theme_id"`
		Skill1ID    string `json:"skill_1_id"`
		Skill2ID    string `json:"skill_2_id"`
		SealID      string `json:"seal_id"`
		CombatBonus int    `json:"combat_bonus"`
	}
	seeds := make([]seed, 0, len(room.Members))
	for _, m := range room.Members {
		ld := s.activeLoadoutLocked(m.PlayerID)
		seeds = append(seeds, seed{
			PlayerID: m.PlayerID, Nickname: m.Nickname, SkinID: m.SkinID, RoomThemeID: m.RoomThemeID,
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
		rec.VolumeXP[rec.ActivePassVolumeID] += p.PassXPEarned
		rec.PassXP = rec.VolumeXP[rec.ActivePassVolumeID]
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
	payload, _ := json.Marshal(struct {
		RoomID      string `json:"room_id"`
		PlayerID    string `json:"player_id"`
		Nickname    string `json:"nickname"`
		SkinID      string `json:"skin_id"`
		RoomThemeID string `json:"room_theme_id"`
		CombatBonus int    `json:"combat_bonus"`
		ExpiresUnix int64  `json:"expires_unix"`
		IsReconnect bool   `json:"is_reconnect"`
	}{
		RoomID:      room.RoomID,
		PlayerID:    member.PlayerID,
		Nickname:    member.Nickname,
		SkinID:      member.SkinID,
		RoomThemeID: sharedTheme,
		CombatBonus: 0,
		ExpiresUnix: time.Now().Add(30 * time.Minute).Unix(),
		IsReconnect: isReconnect,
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
