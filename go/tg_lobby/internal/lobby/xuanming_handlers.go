package lobby

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/luyuan-cpp/tiangongxianzhen-server-platform/go/tg_lobby/internal/xuanming"
)

type matchQueueUnit struct {
	UnitID       string
	TargetSize   int
	RoomCode     string // Empty for solo queue unit; non-empty for atomic unsplittable pre-made party
	MemberIDs    []string
	QueuedAtMs   int64
}

type matchTicketState struct {
	PlayerID    string `json:"player_id"`
	UnitID      string `json:"unit_id"`
	State       string `json:"state"` // queued | matched | canceled
	TargetSize  int    `json:"target_team_size"`
	RoomID      string `json:"room_id"`
	RoomCode    string `json:"room_code"`
	BattleWSURL string `json:"battle_ws_url"`
	JoinTicket  string `json:"join_ticket"`
}

func defaultLoadoutMap() map[int]xuanming.BuildLoadoutPreset {
	m := make(map[int]xuanming.BuildLoadoutPreset)
	for _, p := range xuanming.DefaultLoadoutPresets() {
		m[p.Slot] = p
	}
	return m
}

func (s *Service) activeLoadoutLocked(playerID string) xuanming.BuildLoadoutPreset {
	rec, ok := s.players[playerID]
	if ok && rec.Loadouts != nil {
		if p, exists := rec.Loadouts[rec.ActiveLoadoutSlot]; exists {
			return p
		}
	}
	return xuanming.DefaultLoadoutPresets()[0]
}

func (s *Service) registerXuanmingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/rotation/status", s.handleRotationStatus)
	mux.HandleFunc("/api/v1/season/retro_target", s.handleSeasonRetroTarget)
	mux.HandleFunc("/api/v1/loadout/list", s.handleLoadoutList)
	mux.HandleFunc("/api/v1/loadout/save", s.handleLoadoutSave)
	mux.HandleFunc("/api/v1/loadout/equip", s.handleLoadoutEquip)
	mux.HandleFunc("/api/v1/match/enqueue", s.handleMatchEnqueue)
	mux.HandleFunc("/api/v1/match/cancel", s.handleMatchCancel)
	mux.HandleFunc("/api/v1/match/status", s.handleMatchStatus)
	mux.HandleFunc("/api/v1/store/series_bundle", s.handleSeriesBundlePreview)
	mux.HandleFunc("/api/v1/store/buy_series_bundle", s.handleBuySeriesBundle)
	mux.HandleFunc("/api/v1/social/firework_claim", s.handleFireworkClaim)
}

// --- 1. Weekly Wuxing Affix + 10-Season Infinite Cycle + Retro Honor Catch-Up + 4-Week Rollover Pool ---

type seasonHonorView struct {
	SeasonID      int    `json:"season_id"`
	Name          string `json:"name"`
	HonorTitle    string `json:"honor_title"`
	BadgeKey      string `json:"badge_key"`
	Unlocked      bool   `json:"unlocked"`
	IsActive      bool   `json:"is_active"`
	RetroProgress int    `json:"retro_progress"`
	MaxPoints     int    `json:"max_points"`
}

func (s *Service) handleRotationStatus(w http.ResponseWriter, r *http.Request) {
	pid := r.URL.Query().Get("player_id")
	nowMs := time.Now().UnixMilli()
	weekly := xuanming.ResolveWeeklyAffix(nowMs)
	season := xuanming.ResolveActiveSeason(nowMs)

	s.mu.Lock()
	defer s.mu.Unlock()
	var rollover xuanming.RolloverPoolState
	var seasonPts, retroTarget int
	honors := make([]seasonHonorView, 0, len(xuanming.TenSeasonPool))

	rec, hasPlayer := s.players[pid]
	if hasPlayer {
		rec.RolloverPool = xuanming.AdvanceRolloverPool(rec.RolloverPool, nowMs)
		s.syncPlayerSeasonTermLocked(rec, season)
		rollover = rec.RolloverPool
		seasonPts = rec.SeasonPoints
		retroTarget = rec.RetroTargetSeasonID
	} else {
		rollover = xuanming.AdvanceRolloverPool(xuanming.RolloverPoolState{}, nowMs)
	}

	for _, th := range xuanming.TenSeasonPool {
		unlocked := hasPlayer && rec.UnlockedHonors[th.SeasonID]
		rProg := 0
		if hasPlayer {
			rProg = rec.RetroProgress[th.SeasonID]
		}
		honors = append(honors, seasonHonorView{
			SeasonID:      th.SeasonID,
			Name:          th.Name,
			HonorTitle:    th.HonorTitle,
			BadgeKey:      th.BadgeKey,
			Unlocked:      unlocked,
			IsActive:      th.SeasonID == season.ActiveSeasonID,
			RetroProgress: rProg,
			MaxPoints:     xuanming.SeasonMaxPoints,
		})
	}

	writeJSON(w, http.StatusOK, struct {
		OK                  bool                       `json:"ok"`
		WeeklyAffix         xuanming.WeeklyWuxingAffix `json:"weekly_affix"`
		Season              xuanming.ActiveSeasonInfo  `json:"season"`
		SeasonPoints        int                        `json:"season_points"`
		RetroTargetSeasonID int                        `json:"retro_target_season_id"`
		RolloverPool        xuanming.RolloverPoolState `json:"rollover_pool"`
		RolloverRemaining   int                        `json:"rollover_remaining"`
		CombatBonus         int                        `json:"combat_bonus"`
		Honors              []seasonHonorView          `json:"honors"`
	}{
		OK:                  true,
		WeeklyAffix:         weekly,
		Season:              season,
		SeasonPoints:        seasonPts,
		RetroTargetSeasonID: retroTarget,
		RolloverPool:        rollover,
		RolloverRemaining:   maxZero(rollover.PoolCap - rollover.Used),
		CombatBonus:         0,
		Honors:              honors,
	})
}

func (s *Service) handleSeasonRetroTarget(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID       string `json:"player_id"`
		TargetSeasonID int    `json:"target_season_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.TargetSeasonID < 1 || req.TargetSeasonID > len(xuanming.TenSeasonPool) {
		writeErr(w, http.StatusBadRequest, "target_season_id must be 1..10")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.players[req.PlayerID]
	if !ok {
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	if rec.UnlockedHonors[req.TargetSeasonID] {
		writeErr(w, http.StatusConflict, "season honor already permanently unlocked")
		return
	}
	rec.RetroTargetSeasonID = req.TargetSeasonID
	s.mustPersistLocked("season_retro_target")
	writeJSON(w, http.StatusOK, struct {
		OK                  bool `json:"ok"`
		RetroTargetSeasonID int  `json:"retro_target_season_id"`
		CombatBonus         int  `json:"combat_bonus"`
	}{OK: true, RetroTargetSeasonID: rec.RetroTargetSeasonID, CombatBonus: 0})
}

func (s *Service) syncPlayerSeasonTermLocked(rec *PlayerRecord, info xuanming.ActiveSeasonInfo) {
	if rec.SeasonLastTerm == 0 {
		rec.SeasonLastTerm = info.SeasonTerm
		return
	}
	if rec.SeasonLastTerm < info.SeasonTerm {
		// New term started: reset light 12-point progress, NEVER revoke permanently unlocked honors
		rec.SeasonPoints = 0
		rec.SeasonLastTerm = info.SeasonTerm
	}
}

func (s *Service) applySeasonSettlementLocked(rec *PlayerRecord, victory bool, nowMs int64) {
	info := xuanming.ResolveActiveSeason(nowMs)
	s.syncPlayerSeasonTermLocked(rec, info)
	pts := 1
	if victory {
		pts = 2
	}
	used := 0
	if rec.SeasonPoints < xuanming.SeasonMaxPoints {
		need := xuanming.SeasonMaxPoints - rec.SeasonPoints
		if pts <= need {
			used = pts
		} else {
			used = need
		}
		rec.SeasonPoints += used
		if rec.SeasonPoints >= xuanming.SeasonMaxPoints {
			rec.UnlockedHonors[info.ActiveSeasonID] = true
			delete(rec.RetroProgress, info.ActiveSeasonID)
			if rec.RetroTargetSeasonID == info.ActiveSeasonID {
				rec.RetroTargetSeasonID = 0
			}
		}
	}
	// Overflow points automatically feed free retro honor catch-up (zero FOMO, never sold for cash)
	overflow := pts - used
	if overflow <= 0 {
		return
	}
	target := rec.RetroTargetSeasonID
	if target == 0 || rec.UnlockedHonors[target] {
		target = 0
		for _, th := range xuanming.TenSeasonPool {
			if th.SeasonID != info.ActiveSeasonID && !rec.UnlockedHonors[th.SeasonID] {
				target = th.SeasonID
				break
			}
		}
	}
	if target == 0 {
		return
	}
	rec.RetroProgress[target] += overflow
	if rec.RetroProgress[target] >= xuanming.SeasonMaxPoints {
		rec.UnlockedHonors[target] = true
		delete(rec.RetroProgress, target)
		if rec.RetroTargetSeasonID == target {
			rec.RetroTargetSeasonID = 0
		}
	}
}

// --- 2. Free Commander Skills, Free Single-Slot Array Seals & 7 Free Saved Loadout Presets ---

func (s *Service) handleLoadoutList(w http.ResponseWriter, r *http.Request) {
	pid := r.URL.Query().Get("player_id")
	s.mu.RLock()
	rec, ok := s.players[pid]
	if !ok {
		s.mu.RUnlock()
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	presets := make([]xuanming.BuildLoadoutPreset, 0, len(rec.Loadouts))
	for _, p := range rec.Loadouts {
		presets = append(presets, p)
	}
	sort.Slice(presets, func(i, j int) bool { return presets[i].Slot < presets[j].Slot })
	activeSlot := rec.ActiveLoadoutSlot
	maxTotalSlots := s.maxWritableLoadoutSlotsLocked(rec, time.Now().UnixMilli())
	s.mu.RUnlock()

	writeJSON(w, http.StatusOK, struct {
		OK            bool                          `json:"ok"`
		ActiveSlot    int                           `json:"active_slot"`
		MaxFreeSlots  int                           `json:"max_free_slots"`
		MaxTotalSlots int                           `json:"max_total_slots"`
		CombatBonus   int                           `json:"combat_bonus"`
		FreeSkills    []xuanming.CommanderSkillDef  `json:"free_skills"`
		FreeSeals     []xuanming.ArraySealDef       `json:"free_seals"`
		SavedPresets  []xuanming.BuildLoadoutPreset `json:"saved_presets"`
	}{
		OK:            true,
		ActiveSlot:    activeSlot,
		MaxFreeSlots:  xuanming.MaxLoadoutPresets,
		MaxTotalSlots: maxTotalSlots,
		CombatBonus:   0,
		FreeSkills:    xuanming.FreeCommanderSkills(),
		FreeSeals:     xuanming.FreeArraySeals(),
		SavedPresets:  presets,
	})
}

func (s *Service) handleLoadoutSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID string                      `json:"player_id"`
		Preset   xuanming.BuildLoadoutPreset `json:"preset"`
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
	maxSlots := s.maxWritableLoadoutSlotsLocked(rec, nowMs)
	if err := xuanming.ValidateLoadoutForCap(req.Preset, maxSlots); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	rec.Loadouts[req.Preset.Slot] = req.Preset
	rec.ActiveLoadoutSlot = req.Preset.Slot
	s.mustPersistLocked("loadout_save")
	writeJSON(w, http.StatusOK, struct {
		OK         bool                        `json:"ok"`
		ActiveSlot int                         `json:"active_slot"`
		Preset     xuanming.BuildLoadoutPreset `json:"preset"`
	}{OK: true, ActiveSlot: rec.ActiveLoadoutSlot, Preset: req.Preset})
}

func (s *Service) handleLoadoutEquip(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID string `json:"player_id"`
		Slot     int    `json:"slot"`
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
	p, exists := rec.Loadouts[req.Slot]
	if !exists {
		writeErr(w, http.StatusNotFound, "loadout slot empty")
		return
	}
	rec.ActiveLoadoutSlot = req.Slot
	s.mustPersistLocked("loadout_equip")
	writeJSON(w, http.StatusOK, struct {
		OK         bool                        `json:"ok"`
		ActiveSlot int                         `json:"active_slot"`
		Preset     xuanming.BuildLoadoutPreset `json:"preset"`
	}{OK: true, ActiveSlot: rec.ActiveLoadoutSlot, Preset: p})
}

// --- 3. Elastic Team-Size (1..5 Wuxing Squad) & Atomic Unsplittable Party Backfill Matchmaking ---

func (s *Service) handleMatchEnqueue(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID       string `json:"player_id"`
		RoomCode       string `json:"room_code"`
		TargetTeamSize int    `json:"target_team_size"` // 1..5
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	target := req.TargetTeamSize
	if target < 1 || target > xuanming.MaxPartyPlayers {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("target_team_size must be 1..%d", xuanming.MaxPartyPlayers))
		return
	}

	s.mu.Lock()
	if _, ok := s.players[req.PlayerID]; !ok {
		s.mu.Unlock()
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}

	memberIDs := []string{req.PlayerID}
	if req.RoomCode != "" {
		room, rok := s.partiesByCode[strings.ToUpper(req.RoomCode)]
		if !rok {
			s.mu.Unlock()
			writeErr(w, http.StatusNotFound, "party room not found")
			return
		}
		if len(room.Members) > target {
			s.mu.Unlock()
			writeErr(w, http.StatusBadRequest, "party size exceeds target_team_size")
			return
		}
		memberIDs = make([]string, 0, len(room.Members))
		for _, m := range room.Members {
			memberIDs = append(memberIDs, m.PlayerID)
		}
	}

	// Remove any stale tickets for these players
	for _, pid := range memberIDs {
		s.cancelPlayerTicketLocked(pid)
	}

	s.nextSeq++
	unit := &matchQueueUnit{
		UnitID:     fmt.Sprintf("mq_%d", s.nextSeq),
		TargetSize: target,
		RoomCode:   strings.ToUpper(req.RoomCode),
		MemberIDs:  memberIDs,
		QueuedAtMs: time.Now().UnixMilli(),
	}
	for _, pid := range memberIDs {
		s.playerMatch[pid] = &matchTicketState{
			PlayerID:   pid,
			UnitID:     unit.UnitID,
			State:      "queued",
			TargetSize: target,
		}
	}
	s.matchQueues[target] = append(s.matchQueues[target], unit)

	// Try to form an exact-N match keeping every pre-made party unsplittable
	matchedUnits := popExactTeamSubsetLocked(s.matchQueues, target)
	if len(matchedUnits) == 0 {
		ticketCopy := *s.playerMatch[req.PlayerID]
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, struct {
			OK     bool             `json:"ok"`
			Ticket matchTicketState `json:"ticket"`
		}{OK: true, Ticket: ticketCopy})
		return
	}

	// Build unified PartyRoom for the matched squad & provision battle room
	s.nextSeq++
	roomCode := fmt.Sprintf("QM%04d", s.nextSeq%10000)
	roomID := fmt.Sprintf("match_room_%d", s.nextSeq)
	members := make([]*PartyMember, 0, target)
	for _, u := range matchedUnits {
		for _, pid := range u.MemberIDs {
			rec := s.players[pid]
			if rec == nil {
				continue
			}
			members = append(members, &PartyMember{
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
	}
	room := &PartyRoom{
		RoomID:       roomID,
		RoomCode:     roomCode,
		HostPlayerID: members[0].PlayerID,
		Mode:         "standard",
		MapID:        "default_spirit_valley",
		MaxWaves:     5,
		Status:       "in_battle",
		Members:      members,
		BattleWSURL:  s.battlePublicWS + "/ws",
	}
	s.partiesByCode[roomCode] = room
	s.partiesByID[roomID] = room

	sharedTheme, _ := computeSharedVisualThemeLocked(room)
	sharedMapSkin, _ := computeSharedMapSkinLocked(room)
	nowMs := time.Now().UnixMilli()
	weekly := xuanming.ResolveWeeklyAffix(nowMs)
	season := xuanming.ResolveActiveSeason(nowMs)

	type seed struct {
		PlayerID        string `json:"player_id"`
		Nickname        string `json:"nickname"`
		SkinID          string `json:"skin_id"`
		RoomThemeID     string `json:"room_theme_id"`
		TurretVfxID     string `json:"turret_vfx_id"`
		BlueprintSealID string `json:"blueprint_seal_id"`
		Skill1ID        string `json:"skill_1_id"`
		Skill2ID        string `json:"skill_2_id"`
		SealID          string `json:"seal_id"`
		CombatBonus     int    `json:"combat_bonus"`
	}
	seeds := make([]seed, 0, len(members))
	for _, m := range members {
		ld := s.activeLoadoutLocked(m.PlayerID)
		vfxID := ""
		if pRec, ok := s.players[m.PlayerID]; ok && pRec.OwnedSkus["vfx_golden_ingot_array"] {
			vfxID = "vfx_golden_ingot_array"
		}
		seeds = append(seeds, seed{
			PlayerID: m.PlayerID, Nickname: m.Nickname, SkinID: m.SkinID, RoomThemeID: m.RoomThemeID,
			TurretVfxID: vfxID, BlueprintSealID: m.CoreSigilID,
			Skill1ID: ld.Skill1ID, Skill2ID: ld.Skill2ID, SealID: ld.SealID, CombatBonus: 0,
		})
	}
	battlePayload, _ := json.Marshal(struct {
		RoomID              string `json:"room_id"`
		RoomCode            string `json:"room_code"`
		Mode                string `json:"mode"`
		MapID               string `json:"map_id"`
		MaxWaves            int    `json:"max_waves"`
		WeeklyAffixID       int    `json:"weekly_affix_id"`
		SeasonID            int    `json:"season_id"`
		SharedThemeID       string `json:"shared_theme_id"`
		SharedMapSkinID     string `json:"shared_map_skin_id"`
		PlatformCallbackURL string `json:"platform_callback_url"`
		Players             []seed `json:"players"`
	}{
		RoomID: roomID, RoomCode: roomCode, Mode: "standard", MapID: room.MapID, MaxWaves: 5,
		WeeklyAffixID: weekly.ID, SeasonID: season.ActiveSeasonID,
		SharedThemeID: sharedTheme, SharedMapSkinID: sharedMapSkin,
		PlatformCallbackURL: s.publicCallback + "/api/v1/match/settle", Players: seeds,
	})
	s.mu.Unlock()

	resp, err := s.postBattleCreateRoom(battlePayload)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			_ = resp.Body.Close()
		}
		writeErr(w, http.StatusBadGateway, "match battle room creation failed")
		return
	}
	_ = resp.Body.Close()

	s.mu.Lock()
	for _, m := range room.Members {
		jt, _ := s.issueTicketLocked(room, m.PlayerID, false)
		if st, ok := s.playerMatch[m.PlayerID]; ok {
			st.State = "matched"
			st.RoomID = room.RoomID
			st.RoomCode = room.RoomCode
			st.BattleWSURL = room.BattleWSURL
			st.JoinTicket = jt
		}
	}
	ticketCopy := *s.playerMatch[req.PlayerID]
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, struct {
		OK     bool             `json:"ok"`
		Ticket matchTicketState `json:"ticket"`
	}{OK: true, Ticket: ticketCopy})
}

// popExactTeamSubsetLocked finds earliest-queued atomic units summing to exactly target.
// Pre-made parties are NEVER split.
func popExactTeamSubsetLocked(queues map[int][]*matchQueueUnit, target int) []*matchQueueUnit {
	q := queues[target]
	n := len(q)
	if n == 0 {
		return nil
	}
	var chosenIdx []int
	var dfs func(start, rem int, path []int) bool
	dfs = func(start, rem int, path []int) bool {
		if rem == 0 {
			chosenIdx = append([]int(nil), path...)
			return true
		}
		for i := start; i < n; i++ {
			sz := len(q[i].MemberIDs)
			if sz <= rem {
				if dfs(i+1, rem-sz, append(path, i)) {
					return true
				}
			}
		}
		return false
	}
	if !dfs(0, target, nil) {
		return nil
	}
	picked := make(map[int]bool, len(chosenIdx))
	res := make([]*matchQueueUnit, 0, len(chosenIdx))
	for _, idx := range chosenIdx {
		picked[idx] = true
		res = append(res, q[idx])
	}
	remaining := make([]*matchQueueUnit, 0, n-len(chosenIdx))
	for i, u := range q {
		if !picked[i] {
			remaining = append(remaining, u)
		}
	}
	queues[target] = remaining
	return res
}

func (s *Service) cancelPlayerTicketLocked(playerID string) {
	st, ok := s.playerMatch[playerID]
	if !ok || st.State != "queued" {
		return
	}
	unitID := st.UnitID
	q := s.matchQueues[st.TargetSize]
	filtered := make([]*matchQueueUnit, 0, len(q))
	for _, u := range q {
		if u.UnitID == unitID {
			// Atomic party cancel: cancelling by ANY member removes whole pre-made unit
			for _, mid := range u.MemberIDs {
				if mst, exists := s.playerMatch[mid]; exists && mst.UnitID == unitID {
					mst.State = "canceled"
				}
			}
			continue
		}
		filtered = append(filtered, u)
	}
	s.matchQueues[st.TargetSize] = filtered
}

func (s *Service) handleMatchCancel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID string `json:"player_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	s.mu.Lock()
	s.cancelPlayerTicketLocked(req.PlayerID)
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
	}{OK: true})
}

func (s *Service) handleMatchStatus(w http.ResponseWriter, r *http.Request) {
	pid := r.URL.Query().Get("player_id")
	s.mu.RLock()
	st, ok := s.playerMatch[pid]
	s.mu.RUnlock()
	if !ok {
		writeJSON(w, http.StatusOK, struct {
			OK     bool             `json:"ok"`
			Ticket matchTicketState `json:"ticket"`
		}{OK: true, Ticket: matchTicketState{PlayerID: pid, State: "idle"}})
		return
	}
	writeJSON(w, http.StatusOK, struct {
		OK     bool             `json:"ok"`
		Ticket matchTicketState `json:"ticket"`
	}{OK: true, Ticket: *st})
}

// --- 4. Steam-Style Complete-the-Set 8.5折 Series Bundle (Anti-Overcharge Quote Guard) ---

type seriesBundleQuote struct {
	OK                 bool     `json:"ok"`
	SeriesID           string   `json:"series_id"`
	Name               string   `json:"name"`
	DiscountBps        int      `json:"discount_bps"`
	MissingSkus        []string `json:"missing_skus"`
	OriginalPriceCents int      `json:"original_price_cents"`
	DiscountPriceCents int      `json:"discount_price_cents"`
	CombatBonus        int      `json:"combat_bonus"`
	Complete           bool     `json:"complete"`
}

func (s *Service) computeSeriesQuoteLocked(rec *PlayerRecord, seriesID string) (seriesBundleQuote, error) {
	def, ok := s.seriesByID[seriesID]
	if !ok {
		return seriesBundleQuote{}, fmt.Errorf("series not found: %s", seriesID)
	}
	missing := make([]string, 0)
	orig := 0
	for _, skuID := range def.MemberSkus {
		if rec.OwnedSkus[skuID] {
			continue
		}
		if item, exists := s.catalogByID[skuID]; exists {
			missing = append(missing, skuID)
			orig += item.PriceCents
		}
	}
	// Ceiling integer formula borrowed from xuanming B1-4 to prevent 0-cent rounding exploit
	disc := 0
	if orig > 0 {
		disc = (orig*def.DiscountBps + 9999) / 10000
	}
	return seriesBundleQuote{
		OK:                 true,
		SeriesID:           def.SeriesID,
		Name:               def.Name,
		DiscountBps:        def.DiscountBps,
		MissingSkus:        missing,
		OriginalPriceCents: orig,
		DiscountPriceCents: disc,
		CombatBonus:        0,
		Complete:           len(missing) == 0,
	}, nil
}

func (s *Service) handleSeriesBundlePreview(w http.ResponseWriter, r *http.Request) {
	pid := r.URL.Query().Get("player_id")
	sid := r.URL.Query().Get("series_id")
	if sid == "" {
		sid = "spring_wealth_series"
	}
	s.mu.RLock()
	rec, ok := s.players[pid]
	if !ok {
		s.mu.RUnlock()
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	quote, err := s.computeSeriesQuoteLocked(rec, sid)
	s.mu.RUnlock()
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, quote)
}

func (s *Service) handleBuySeriesBundle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID           string `json:"player_id"`
		SeriesID           string `json:"series_id"`
		ExpectedPriceCents int    `json:"expected_price_cents"`
		Channel            string `json:"channel"`
		ReceiptID          string `json:"receipt_id"`
		ReceiptSig         string `json:"receipt_sig"`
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
	if isNoLicenseMinigame(rec.PlatformTier) {
		writeErr(w, http.StatusForbidden, "iap disabled for no-license minigame tier")
		return
	}
	quote, err := s.computeSeriesQuoteLocked(rec, req.SeriesID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if quote.Complete {
		writeErr(w, http.StatusConflict, "series already complete")
		return
	}
	if req.ExpectedPriceCents > 0 && req.ExpectedPriceCents != quote.DiscountPriceCents {
		writeErr(w, http.StatusConflict, "series bundle quote changed; refresh required")
		return
	}
	payChannel := req.Channel
	if payChannel == "" {
		payChannel = rec.Channel
	}
	if err := s.verifyPaymentReceipt(payChannel, rec.PlayerID, quote.SeriesID, quote.DiscountPriceCents, req.ReceiptID, req.ReceiptSig); err != nil {
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	if req.ReceiptID != "" {
		if prevTarget, seen := s.processedReceipts[req.ReceiptID]; seen {
			if prevTarget != "series:"+quote.SeriesID {
				writeErr(w, http.StatusConflict, "receipt_id already claimed for a different item")
				return
			}
			writeJSON(w, http.StatusOK, struct {
				OK          bool     `json:"ok"`
				Duplicate   bool     `json:"duplicate"`
				SeriesID    string   `json:"series_id"`
				GrantedSkus []string `json:"granted_skus"`
				PaidCents   int      `json:"paid_cents"`
				CombatBonus int      `json:"combat_bonus"`
				OwnedSkus   []string `json:"owned_skus"`
			}{
				OK: true, Duplicate: true, SeriesID: quote.SeriesID, GrantedSkus: []string{},
				PaidCents: quote.DiscountPriceCents, CombatBonus: 0, OwnedSkus: sortedKeys(rec.OwnedSkus),
			})
			return
		}
		s.processedReceipts[req.ReceiptID] = "series:" + quote.SeriesID
		s.recordPaymentAuditLocked(PaymentAuditRecord{
			ReceiptID:   req.ReceiptID,
			Channel:     payChannel,
			PlayerID:    rec.PlayerID,
			RecipientID: rec.PlayerID,
			TargetKind:  "series",
			TargetID:    quote.SeriesID,
			GrantedSkus: quote.MissingSkus,
			AmountCents: quote.DiscountPriceCents,
			Status:      "settled",
			CreatedAtMs: nowMs,
		})
	}
	for _, skuID := range quote.MissingSkus {
		if item, exists := s.catalogByID[skuID]; exists {
			s.grantSkuLocked(rec, item, nowMs)
		}
	}
	s.mustPersistLocked("buy_series_bundle")
	writeJSON(w, http.StatusOK, struct {
		OK            bool     `json:"ok"`
		SeriesID      string   `json:"series_id"`
		GrantedSkus   []string `json:"granted_skus"`
		PaidCents     int      `json:"paid_cents"`
		CombatBonus   int      `json:"combat_bonus"`
		OwnedSkus     []string `json:"owned_skus"`
	}{
		OK: true, SeriesID: quote.SeriesID, GrantedSkus: quote.MissingSkus,
		PaidCents: quote.DiscountPriceCents, CombatBonus: 0, OwnedSkus: sortedKeys(rec.OwnedSkus),
	})
}

// --- 5. Co-op Celebration Firework Claim (Weekly Soft Cap = 300 Jade, Zero AFK Farming) ---

func (s *Service) handleFireworkClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID string `json:"player_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	nowMs := time.Now().UnixMilli()
	weekStart := xuanming.ResolveWeekStartMs(nowMs)

	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.players[req.PlayerID]
	if !ok {
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	if weekStart > rec.FireworkWeekStartMs {
		rec.FireworkWeekStartMs = weekStart
		rec.FireworkJadeThisWeek = 0
	}
	avail := xuanming.FireworkWeeklyJadeCap - rec.FireworkJadeThisWeek
	grant := 60
	if grant > avail {
		grant = maxZero(avail)
	}
	rec.FireworkJadeThisWeek += grant
	rec.SpiritJade += grant
	s.mustPersistLocked("firework_claim")
	writeJSON(w, http.StatusOK, struct {
		OK             bool `json:"ok"`
		GrantedJade    int  `json:"granted_jade"`
		WeeklyUsed     int  `json:"weekly_used"`
		WeeklyCap      int  `json:"weekly_cap"`
		CapReached     bool `json:"cap_reached"`
		CombatBonus    int  `json:"combat_bonus"`
	}{
		OK:          true,
		GrantedJade: grant,
		WeeklyUsed:  rec.FireworkJadeThisWeek,
		WeeklyCap:   xuanming.FireworkWeeklyJadeCap,
		CapReached:  rec.FireworkJadeThisWeek >= xuanming.FireworkWeeklyJadeCap,
		CombatBonus: 0,
	})
}

func maxZero(v int) int {
	if v < 0 {
		return 0
	}
	return v
}
