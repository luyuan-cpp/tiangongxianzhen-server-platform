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

	"github.com/luyuan-java/tiangongxianzhen-server-platform/go/tg_lobby/internal/fairplay"
)

type PlayerRecord struct {
	PlayerID            string
	Channel             string
	PlatformTier        string
	ExternalUserID      string
	Nickname            string
	SpiritJade          int
	PassXP              int
	OwnsAdFreeCard      bool
	OwnsPermanentPass   bool
	EquippedSkinID      string
	EquippedRoomThemeID string
	OwnedSkus           map[string]bool
	ClaimedPassTiers    map[int]bool
	Achievements        map[string]bool
	CloudRevision       int
	CloudPayloadJSON    string
}

type PartyMember struct {
	PlayerID    string `json:"player_id"`
	Nickname    string `json:"nickname"`
	SkinID      string `json:"skin_id"`
	RoomThemeID string `json:"room_theme_id"`
	Ready       bool   `json:"ready"`
	CombatBonus int    `json:"combat_bonus"`
}

type PartyRoom struct {
	RoomID       string
	RoomCode     string
	HostPlayerID string
	Mode         string
	MaxWaves     int
	Status       string // waiting | in_battle | finished
	Affixes      []string
	Members      []*PartyMember
	BattleWSURL  string
}

type Service struct {
	mu              sync.RWMutex
	secret          string
	battleBaseURL   string
	battlePublicWS  string
	publicCallback  string
	httpCli         *http.Client
	policy          fairplay.Policy
	catalog         []fairplay.StoreItem
	catalogByID     map[string]fairplay.StoreItem
	passTiers       []fairplay.PassTierDef
	players         map[string]*PlayerRecord
	byExternalKey   map[string]string
	partiesByCode   map[string]*PartyRoom
	partiesByID     map[string]*PartyRoom
	nextSeq         int
}

func NewService(secret, battleBaseURL, battlePublicWS, publicCallback string) (*Service, error) {
	pol := fairplay.DefaultPolicy()
	cat := fairplay.DefaultCatalog()
	tiers := fairplay.DefaultPassTiers()
	if err := fairplay.Validate(pol, cat, tiers); err != nil {
		return nil, err
	}
	byID := make(map[string]fairplay.StoreItem, len(cat))
	for _, it := range cat {
		byID[it.SkuID] = it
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
		passTiers:      tiers,
		players:        make(map[string]*PlayerRecord),
		byExternalKey:  make(map[string]string),
		partiesByCode:  make(map[string]*PartyRoom),
		partiesByID:    make(map[string]*PartyRoom),
		nextSeq:        1000,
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
	mux.HandleFunc("/api/v1/ads/rewarded", s.handleVoluntaryRewardedAd)
	mux.HandleFunc("/api/v1/pass/status", s.handlePassStatus)
	mux.HandleFunc("/api/v1/pass/claim", s.handlePassClaim)
	mux.HandleFunc("/api/v1/party/create", s.handlePartyCreate)
	mux.HandleFunc("/api/v1/party/join", s.handlePartyJoin)
	mux.HandleFunc("/api/v1/party/ready", s.handlePartyReady)
	mux.HandleFunc("/api/v1/party/affix", s.handlePartyAffix)
	mux.HandleFunc("/api/v1/party/start", s.handlePartyStart)
	mux.HandleFunc("/api/v1/party/reconnect", s.handlePartyReconnect)
	mux.HandleFunc("/api/v1/match/settle", s.handleMatchSettle)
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
	writeJSON(w, http.StatusOK, struct {
		OK                bool   `json:"ok"`
		Service           string `json:"service"`
		UpstreamIsolated  bool   `json:"upstream_isolated"`
		FairPlayValidated bool   `json:"fairplay_validated"`
		CombatBonusMax    int    `json:"combat_bonus_max"`
	}{
		OK:                true,
		Service:           "tiangongxianzhen-tg-lobby",
		UpstreamIsolated:  true,
		FairPlayValidated: true,
		CombatBonusMax:    0,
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
	OwnsAdFreeCard      bool     `json:"owns_ad_free_card"`
	EquippedSkinID      string   `json:"equipped_skin_id"`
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
		rec = &PlayerRecord{
			PlayerID:         pid,
			Channel:          req.Channel,
			PlatformTier:     req.PlatformTier,
			ExternalUserID:   req.ExternalUserID,
			Nickname:         req.Nickname,
			SpiritJade:       200,
			OwnsAdFreeCard:   req.PlatformTier == "pc_console",
			OwnedSkus:        make(map[string]bool),
			ClaimedPassTiers: make(map[int]bool),
			Achievements:     make(map[string]bool),
			CloudRevision:    0,
			CloudPayloadJSON: "{}",
		}
		s.players[pid] = rec
		s.byExternalKey[extKey] = pid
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
		PassXP:              rec.PassXP,
		OwnsAdFreeCard:      rec.OwnsAdFreeCard,
		EquippedSkinID:      rec.EquippedSkinID,
		EquippedRoomThemeID: rec.EquippedRoomThemeID,
		OwnedSkus:           sortedKeys(rec.OwnedSkus),
		Achievements:        sortedKeys(rec.Achievements),
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, resp)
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

	s.grantSkuLocked(recipient, item)
	msg := fmt.Sprintf("已直购 %s（0 数值纯外观/内容，永不过期）", item.Name)
	if recipient.PlayerID != buyer.PlayerID {
		msg = fmt.Sprintf("已成功赠礼 %s 给好友 %s（0 数值纯外观）", item.Name, recipient.Nickname)
	}
	writeJSON(w, http.StatusOK, struct {
		OK             bool     `json:"ok"`
		SkuID          string   `json:"sku_id"`
		CombatBonus    int      `json:"combat_bonus"`
		OwnsAdFreeCard bool     `json:"owns_ad_free_card"`
		Message        string   `json:"message"`
		OwnedSkus      []string `json:"owned_skus"`
	}{
		OK:             true,
		SkuID:          item.SkuID,
		CombatBonus:    0,
		OwnsAdFreeCard: recipient.OwnsAdFreeCard,
		Message:        msg,
		OwnedSkus:      sortedKeys(recipient.OwnedSkus),
	})
}

func (s *Service) grantSkuLocked(rec *PlayerRecord, item fairplay.StoreItem) {
	rec.OwnedSkus[item.SkuID] = true
	switch item.Category {
	case "ad_free_card":
		rec.OwnsAdFreeCard = true
	case "permanent_pass":
		rec.OwnsPermanentPass = true
	case "skin":
		rec.EquippedSkinID = item.SkuID
	case "room_theme":
		rec.EquippedRoomThemeID = item.SkuID
	case "bundle":
		rec.OwnedSkus["skin_caishen_qdao"] = true
		rec.OwnedSkus["vfx_golden_ingot_array"] = true
		rec.OwnedSkus["theme_spring_wealth_hall"] = true
		rec.OwnedSkus["emote_spring_wealth_pack"] = true
		rec.EquippedSkinID = "skin_caishen_qdao"
		rec.EquippedRoomThemeID = "theme_spring_wealth_hall"
	}
}

func (s *Service) handleVoluntaryRewardedAd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID    string `json:"player_id"`
		PlacementID string `json:"placement_id"`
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
	rec.SpiritJade += 30
	rec.PassXP += 25
	msg := "已发放自愿激励奖励（锦上添花，绝不强制弹窗）"
	if rec.OwnsAdFreeCard {
		msg = "永久免广告特权卡生效：直接跳过广告领取奖励！"
	}
	writeJSON(w, http.StatusOK, struct {
		OK               bool   `json:"ok"`
		AdSkippedViaCard bool   `json:"ad_skipped_via_card"`
		BonusSpiritJade  int    `json:"bonus_spirit_jade"`
		BonusPassXP      int    `json:"bonus_pass_xp"`
		CombatBonus      int    `json:"combat_bonus"`
		Message          string `json:"message"`
	}{
		OK:               true,
		AdSkippedViaCard: rec.OwnsAdFreeCard,
		BonusSpiritJade:  30,
		BonusPassXP:      25,
		CombatBonus:      0,
		Message:          msg,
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

func (s *Service) handlePassStatus(w http.ResponseWriter, r *http.Request) {
	pid := r.URL.Query().Get("player_id")
	s.mu.RLock()
	rec, ok := s.players[pid]
	if !ok {
		s.mu.RUnlock()
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	views := s.buildPassViewsLocked(rec)
	owned := rec.OwnsPermanentPass
	xp := rec.PassXP
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, struct {
		OK        bool           `json:"ok"`
		Owned     bool           `json:"owned"`
		Expires   bool           `json:"expires"` // Always false
		CurrentXP int            `json:"current_xp"`
		Tiers     []passTierView `json:"tiers"`
	}{
		OK: true, Owned: owned, Expires: false, CurrentXP: xp, Tiers: views,
	})
}

func (s *Service) handlePassClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID string `json:"player_id"`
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
	var target *fairplay.PassTierDef
	for i := range s.passTiers {
		if s.passTiers[i].Tier == req.Tier {
			target = &s.passTiers[i]
			break
		}
	}
	if target == nil {
		writeErr(w, http.StatusNotFound, "pass tier not found")
		return
	}
	if rec.PassXP < target.RequiredXP {
		writeErr(w, http.StatusBadRequest, "insufficient pass xp")
		return
	}
	rec.ClaimedPassTiers[target.Tier] = true
	if sku, exists := s.catalogByID[target.RewardSkuID]; exists {
		s.grantSkuLocked(rec, sku)
	}
	writeJSON(w, http.StatusOK, struct {
		OK        bool           `json:"ok"`
		Owned     bool           `json:"owned"`
		Expires   bool           `json:"expires"`
		CurrentXP int            `json:"current_xp"`
		Tiers     []passTierView `json:"tiers"`
	}{
		OK: true, Owned: rec.OwnsPermanentPass, Expires: false, CurrentXP: rec.PassXP, Tiers: s.buildPassViewsLocked(rec),
	})
}

func (s *Service) buildPassViewsLocked(rec *PlayerRecord) []passTierView {
	out := make([]passTierView, 0, len(s.passTiers))
	for _, t := range s.passTiers {
		out = append(out, passTierView{
			Tier:        t.Tier,
			RequiredXP:  t.RequiredXP,
			RewardSkuID: t.RewardSkuID,
			RewardName:  t.RewardName,
			CombatBonus: 0,
			Unlocked:    rec.PassXP >= t.RequiredXP,
			Claimed:     rec.ClaimedPassTiers[t.Tier],
		})
	}
	return out
}

type partyReq struct {
	PlayerID string   `json:"player_id"`
	RoomCode string   `json:"room_code"`
	Mode     string   `json:"mode"`
	MaxWaves int      `json:"max_waves"`
	Affixes  []string `json:"affixes"`
	Ready    bool     `json:"ready"`
}

type partyResp struct {
	OK                     bool           `json:"ok"`
	RoomID                 string         `json:"room_id"`
	RoomCode               string         `json:"room_code"`
	Mode                   string         `json:"mode"`
	MaxWaves               int            `json:"max_waves"`
	Status                 string         `json:"status"`
	SharedThemeID          string         `json:"shared_theme_id"`
	SharedThemeProvider    string         `json:"shared_theme_provider"`
	SharedThemeCombatBonus int            `json:"shared_theme_combat_bonus"`
	Affixes                []string       `json:"affixes"`
	Members                []PartyMember  `json:"members"`
	BattleWSURL            string         `json:"battle_ws_url"`
	JoinTicket             string         `json:"join_ticket"`
	Error                  string         `json:"error"`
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
	room := &PartyRoom{
		RoomID:       roomID,
		RoomCode:     code,
		HostPlayerID: rec.PlayerID,
		Mode:         mode,
		MaxWaves:     maxWaves,
		Status:       "waiting",
		Affixes:      append([]string(nil), req.Affixes...),
		Members: []*PartyMember{{
			PlayerID:    rec.PlayerID,
			Nickname:    rec.Nickname,
			SkinID:      rec.EquippedSkinID,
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
	if len(room.Members) >= 4 {
		writeErr(w, http.StatusConflict, "party full (max 4)")
		return
	}
	found := false
	for _, m := range room.Members {
		if m.PlayerID == rec.PlayerID {
			m.SkinID = rec.EquippedSkinID
			m.RoomThemeID = rec.EquippedRoomThemeID
			found = true
		}
	}
	if !found {
		room.Members = append(room.Members, &PartyMember{
			PlayerID:    rec.PlayerID,
			Nickname:    rec.Nickname,
			SkinID:      rec.EquippedSkinID,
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
	// Refresh member skins/themes from latest player records
	for _, m := range room.Members {
		if rec, ok := s.players[m.PlayerID]; ok {
			m.SkinID = rec.EquippedSkinID
			m.RoomThemeID = rec.EquippedRoomThemeID
		}
	}
	sharedTheme, _ := computeSharedVisualThemeLocked(room)
	type seed struct {
		PlayerID    string `json:"player_id"`
		Nickname    string `json:"nickname"`
		SkinID      string `json:"skin_id"`
		RoomThemeID string `json:"room_theme_id"`
		CombatBonus int    `json:"combat_bonus"`
	}
	seeds := make([]seed, 0, len(room.Members))
	for _, m := range room.Members {
		seeds = append(seeds, seed{
			PlayerID: m.PlayerID, Nickname: m.Nickname, SkinID: m.SkinID, RoomThemeID: m.RoomThemeID, CombatBonus: 0,
		})
	}
	battlePayload, _ := json.Marshal(struct {
		RoomID              string   `json:"room_id"`
		RoomCode            string   `json:"room_code"`
		Mode                string   `json:"mode"`
		MaxWaves            int      `json:"max_waves"`
		Affixes             []string `json:"affixes"`
		SharedThemeID       string   `json:"shared_theme_id"`
		PlatformCallbackURL string   `json:"platform_callback_url"`
		Players             []seed   `json:"players"`
	}{
		RoomID:              room.RoomID,
		RoomCode:            room.RoomCode,
		Mode:                room.Mode,
		MaxWaves:            room.MaxWaves,
		Affixes:             room.Affixes,
		SharedThemeID:       sharedTheme,
		PlatformCallbackURL: s.publicCallback + "/api/v1/match/settle",
		Players:             seeds,
	})
	s.mu.Unlock()

	resp, err := s.httpCli.Post(s.battleBaseURL+"/internal/rooms", "application/json", bytes.NewReader(battlePayload))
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
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sig := r.Header.Get("X-TG-Signature")
	if sig != "" && !hmac.Equal([]byte(sig), []byte(s.signBodyHex(body))) {
		writeErr(w, http.StatusUnauthorized, "invalid settlement signature")
		return
	}

	var cb struct {
		RoomID        string `json:"room_id"`
		RoomCode      string `json:"room_code"`
		Victory       bool   `json:"victory"`
		WavesCleared  int    `json:"waves_cleared"`
		Endless       bool   `json:"endless"`
		EnemiesSlain  int    `json:"enemies_slain"`
		DurationSec   int    `json:"duration_sec"`
		SharedThemeID string `json:"shared_theme_id"`
		CombatBonus   int    `json:"combat_bonus"`
		Players       []struct {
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
	if room, ok := s.partiesByID[cb.RoomID]; ok {
		room.Status = "finished"
	}
	for _, p := range cb.Players {
		rec, ok := s.players[p.PlayerID]
		if !ok {
			continue
		}
		rec.PassXP += p.PassXPEarned
		rec.SpiritJade += p.SpiritJade
		if cb.Victory {
			rec.Achievements["ach_first_victory"] = true
		}
		if p.BuiltCount >= 2 {
			rec.Achievements["ach_coop_artisan"] = true
		}
		if cb.SharedThemeID != "" {
			rec.Achievements["ach_spring_visual_resonance"] = true
		}
	}
	writeJSON(w, http.StatusOK, struct {
		OK          bool   `json:"ok"`
		RoomID      string `json:"room_id"`
		CombatBonus int    `json:"combat_bonus"`
	}{OK: true, RoomID: cb.RoomID, CombatBonus: 0})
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
	members := make([]PartyMember, 0, len(room.Members))
	for _, m := range room.Members {
		members = append(members, *m)
	}
	return partyResp{
		OK:                     true,
		RoomID:                 room.RoomID,
		RoomCode:               room.RoomCode,
		Mode:                   room.Mode,
		MaxWaves:               room.MaxWaves,
		Status:                 room.Status,
		SharedThemeID:          sharedTheme,
		SharedThemeProvider:    provider,
		SharedThemeCombatBonus: 0,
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
