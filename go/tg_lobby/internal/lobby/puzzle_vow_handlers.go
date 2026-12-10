package lobby

import (
	"encoding/json"
	"fmt"
	"math/bits"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxPuzzlesPerPlayer   = 10
	MaxVowCardsPerPlayer  = 10
	MaxValidVowMask       = 0x0F // 4 orthogonal vows: 1|2|4|8
)

// PuzzleSpec defines a deterministic zero-progression-gap tactical array puzzle.
type PuzzleSpec struct {
	CopperBudget int    `json:"copper_budget"` // 40..400
	LeadBudget   int    `json:"lead_budget"`   // 0..300
	WaveCount    int    `json:"wave_count"`    // 1..3
	CoreHPPct    int    `json:"core_hp_pct"`   // 15..100
	EnemyCount   int    `json:"enemy_count"`   // 2..24
	VowMask      int    `json:"vow_mask"`      // 0..15 optional tactical constraint
	MapID        string `json:"map_id"`
}

// TacticalPuzzleRecord is the authoritative server record for a UGC or official puzzle.
type TacticalPuzzleRecord struct {
	PuzzleID            string     `json:"puzzle_id"`
	AuthorID            string     `json:"author_id"`
	AuthorNickname      string     `json:"author_nickname"`
	AuthorCardBgID      string     `json:"author_card_bg_id"`
	Title               string     `json:"title"`
	Hint                string     `json:"hint"`
	State               string     `json:"state"` // draft | published
	SpecRevision        int        `json:"spec_revision"`
	Spec                PuzzleSpec `json:"spec"`
	VerifiedCopperSpent int        `json:"verified_copper_spent"`
	BestCopperSpent     int        `json:"best_copper_spent"`
	BestHolderName      string     `json:"best_holder_name"`
	AttemptCount        int        `json:"attempt_count"`
	ClearCount          int        `json:"clear_count"`
	LikeCount           int        `json:"like_count"`
	CreatedAtMs         int64      `json:"created_at_ms"`
	UpdatedAtMs         int64      `json:"updated_at_ms"`
}

// PuzzleClearRecord stores per-(puzzle, player) clear & like state (strictly 0 currency/economy output).
type PuzzleClearRecord struct {
	Cleared         bool  `json:"cleared"`
	BestCopperSpent int   `json:"best_copper_spent"`
	Liked           bool  `json:"liked"`
	UpdatedAtMs     int64 `json:"updated_at_ms"`
}

// TrialVowDef defines one orthogonal self-imposed tactical challenge constraint (zero P2W, zero daily chores).
type TrialVowDef struct {
	Bit         int    `json:"bit"`
	Name        string `json:"name"`
	Description string `json:"description"`
	CombatBonus int    `json:"combat_bonus"` // Always 0
}

// VowChallengeCardRecord is an authoritative share card (#TGV:<card_id>#) showcasing player card_bg & core_sigil.
type VowChallengeCardRecord struct {
	CardID           string `json:"card_id"`
	ShareCode        string `json:"share_code"`
	OwnerID          string `json:"owner_id"`
	OwnerNickname    string `json:"owner_nickname"`
	OwnerCardBgID    string `json:"owner_card_bg_id"`
	OwnerCoreSigilID string `json:"owner_core_sigil_id"`
	MapID            string `json:"map_id"`
	VowMask          int    `json:"vow_mask"`
	VowCount         int    `json:"vow_count"`
	WavesCleared     int    `json:"waves_cleared"`
	CopperSpent      int    `json:"copper_spent"`
	CreatedAtMs      int64  `json:"created_at_ms"`
	CombatBonus      int    `json:"combat_bonus"` // Always 0
}

var blockedContentTokens = []string{
	"http://", "https://", "www.", "微信", "vx", "v信", "qq群", "代充", "转账", "收款码", "外挂", "私聊交易",
}

func validateSafeText(s string, minRunes, maxRunes int) error {
	trimmed := strings.TrimSpace(s)
	n := utf8.RuneCountInString(trimmed)
	if n < minRunes || n > maxRunes {
		return fmt.Errorf("text length must be %d..%d chars", minRunes, maxRunes)
	}
	lower := strings.ToLower(trimmed)
	for _, bad := range blockedContentTokens {
		if strings.Contains(lower, bad) {
			return fmt.Errorf("text rejected by content safety guard")
		}
	}
	return nil
}

func validatePuzzleSpec(sp PuzzleSpec) error {
	if sp.CopperBudget < 40 || sp.CopperBudget > 400 {
		return fmt.Errorf("copper_budget must be 40..400")
	}
	if sp.LeadBudget < 0 || sp.LeadBudget > 300 {
		return fmt.Errorf("lead_budget must be 0..300")
	}
	if sp.WaveCount < 1 || sp.WaveCount > 3 {
		return fmt.Errorf("wave_count must be 1..3")
	}
	if sp.CoreHPPct < 15 || sp.CoreHPPct > 100 {
		return fmt.Errorf("core_hp_pct must be 15..100")
	}
	if sp.EnemyCount < 2 || sp.EnemyCount > 24 {
		return fmt.Errorf("enemy_count must be 2..24")
	}
	if sp.VowMask < 0 || sp.VowMask > MaxValidVowMask {
		return fmt.Errorf("vow_mask must be 0..%d", MaxValidVowMask)
	}
	return nil
}

func DefaultTrialVows() []TrialVowDef {
	return []TrialVowDef{
		{Bit: 1, Name: "禁技破阵", Description: "禁用掌阵主动技，纯凭仙阵炮塔与灵脉布局守核", CombatBonus: 0},
		{Bit: 2, Name: "极简灵铜", Description: "开局灵铜减半，精打细算每一座钻阵与炮塔", CombatBonus: 0},
		{Bit: 4, Name: "脆核背水", Description: "仙核初始耐久减半，零容错布局护防线", CombatBonus: 0},
		{Bit: 8, Name: "急潮连波", Description: "妖潮波次间隔缩短、行进提速，考验极限手速与蓝图", CombatBonus: 0},
	}
}

func defaultOfficialPuzzles() []*TacticalPuzzleRecord {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	return []*TacticalPuzzleRecord{
		{
			PuzzleID: "pz_official_1", AuthorID: "official_tiangong", AuthorNickname: "天工宗师", AuthorCardBgID: "card_bg_spring_gold",
			Title: "一塔破千军·双弩卡口", Hint: "90 灵铜巧摆双管灵弩+玄铜护墙卡住双路来袭",
			State: "published", SpecRevision: 1,
			Spec:                PuzzleSpec{CopperBudget: 90, LeadBudget: 40, WaveCount: 1, CoreHPPct: 100, EnemyCount: 4, VowMask: 1, MapID: "default_spirit_valley"},
			VerifiedCopperSpent: 70, BestCopperSpent: 70, BestHolderName: "天工宗师", AttemptCount: 12, ClearCount: 9, LikeCount: 6,
			CreatedAtMs: now, UpdatedAtMs: now,
		},
		{
			PuzzleID: "pz_official_2", AuthorID: "official_tiangong", AuthorNickname: "天工宗师", AuthorCardBgID: "card_bg_qingcheng_ink",
			Title: "聚灵回春·残血守核", Hint: "仙核仅剩 35% 血，先放愈阵保核再补炮塔",
			State: "published", SpecRevision: 1,
			Spec:                PuzzleSpec{CopperBudget: 130, LeadBudget: 80, WaveCount: 2, CoreHPPct: 35, EnemyCount: 8, VowMask: 4, MapID: "jade_spring_realm"},
			VerifiedCopperSpent: 105, BestCopperSpent: 105, BestHolderName: "天工宗师", AttemptCount: 20, ClearCount: 7, LikeCount: 9,
			CreatedAtMs: now + 1000, UpdatedAtMs: now + 1000,
		},
		{
			PuzzleID: "pz_official_3", AuthorID: "official_tiangong", AuthorNickname: "天工宗师", AuthorCardBgID: "card_bg_spring_gold",
			Title: "离火焚甲·极简百铜", Hint: "百铜极限预算迎战两波急潮，善用一键蓝图",
			State: "published", SpecRevision: 1,
			Spec:                PuzzleSpec{CopperBudget: 100, LeadBudget: 60, WaveCount: 2, CoreHPPct: 60, EnemyCount: 10, VowMask: 10, MapID: "artisan_foundry"},
			VerifiedCopperSpent: 82, BestCopperSpent: 82, BestHolderName: "天工宗师", AttemptCount: 15, ClearCount: 4, LikeCount: 8,
			CreatedAtMs: now + 2000, UpdatedAtMs: now + 2000,
		},
	}
}

func (s *Service) ensureOfficialPuzzlesLocked() {
	if s.puzzles == nil {
		s.puzzles = make(map[string]*TacticalPuzzleRecord)
	}
	if s.puzzleClears == nil {
		s.puzzleClears = make(map[string]map[string]*PuzzleClearRecord)
	}
	if s.vowCards == nil {
		s.vowCards = make(map[string]*VowChallengeCardRecord)
	}
	for _, pz := range defaultOfficialPuzzles() {
		if _, exists := s.puzzles[pz.PuzzleID]; !exists {
			cp := *pz
			s.puzzles[pz.PuzzleID] = &cp
		}
	}
}

func puzzleHonorTitle(totalClears int) string {
	switch {
	case totalClears >= 30:
		return "万象奇师"
	case totalClears >= 15:
		return "破局国手"
	case totalClears >= 5:
		return "弈棋能手"
	case totalClears >= 1:
		return "初窥门径"
	default:
		return "问阵新秀"
	}
}

func (s *Service) registerPuzzleVowRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/puzzle/list", s.handlePuzzleList)
	mux.HandleFunc("/api/v1/puzzle/get", s.handlePuzzleGet)
	mux.HandleFunc("/api/v1/puzzle/draft", s.handlePuzzleDraft)
	mux.HandleFunc("/api/v1/puzzle/verify_publish", s.handlePuzzleVerifyPublish)
	mux.HandleFunc("/api/v1/puzzle/clear", s.handlePuzzleClear)
	mux.HandleFunc("/api/v1/puzzle/like", s.handlePuzzleLike)
	mux.HandleFunc("/api/v1/puzzle/delete", s.handlePuzzleDelete)
	mux.HandleFunc("/api/v1/vow/status", s.handleVowStatus)
	mux.HandleFunc("/api/v1/vow/record", s.handleVowRecord)
	mux.HandleFunc("/api/v1/vow/card", s.handleVowCardGet)
}

type puzzleView struct {
	TacticalPuzzleRecord
	ShareCode      string `json:"share_code"`
	PlayerCleared  bool   `json:"player_cleared"`
	PlayerLiked    bool   `json:"player_liked"`
	PlayerBestCost int    `json:"player_best_copper"`
	CombatBonus    int    `json:"combat_bonus"` // Always 0
}

func (s *Service) buildPuzzleViewLocked(pz *TacticalPuzzleRecord, playerID string) puzzleView {
	v := puzzleView{
		TacticalPuzzleRecord: *pz,
		ShareCode:            fmt.Sprintf("#TGZ:%s#", pz.PuzzleID),
		CombatBonus:          0,
	}
	if playerID != "" {
		if m, ok := s.puzzleClears[pz.PuzzleID]; ok {
			if cr, cok := m[playerID]; cok {
				v.PlayerCleared = cr.Cleared
				v.PlayerLiked = cr.Liked
				v.PlayerBestCost = cr.BestCopperSpent
			}
		}
	}
	return v
}

func (s *Service) handlePuzzleList(w http.ResponseWriter, r *http.Request) {
	pid := r.URL.Query().Get("player_id")
	tab := r.URL.Query().Get("tab") // hot | latest | hard | mine
	if tab == "" {
		tab = "hot"
	}

	s.mu.RLock()
	items := make([]puzzleView, 0, len(s.puzzles))
	totalCleared := 0
	totalAuthorLikes := 0
	for _, pz := range s.puzzles {
		if pid != "" {
			if m := s.puzzleClears[pz.PuzzleID]; m != nil && m[pid] != nil && m[pid].Cleared {
				totalCleared++
			}
			if pz.AuthorID == pid {
				totalAuthorLikes += pz.LikeCount
			}
		}
		if tab == "mine" {
			if pz.AuthorID != pid {
				continue
			}
		} else {
			if pz.State != "published" {
				continue
			}
			if tab == "hard" && pz.AttemptCount < 3 {
				continue
			}
		}
		items = append(items, s.buildPuzzleViewLocked(pz, pid))
	}
	s.mu.RUnlock()

	sort.Slice(items, func(i, j int) bool {
		switch tab {
		case "latest":
			return items[i].UpdatedAtMs > items[j].UpdatedAtMs
		case "hard":
			ri := float64(items[i].ClearCount) / float64(maxOne(items[i].AttemptCount))
			rj := float64(items[j].ClearCount) / float64(maxOne(items[j].AttemptCount))
			if ri != rj {
				return ri < rj
			}
			return items[i].AttemptCount > items[j].AttemptCount
		default: // hot & mine
			if items[i].LikeCount != items[j].LikeCount {
				return items[i].LikeCount > items[j].LikeCount
			}
			return items[i].ClearCount > items[j].ClearCount
		}
	})

	writeJSON(w, http.StatusOK, struct {
		OK               bool         `json:"ok"`
		Tab              string       `json:"tab"`
		TotalCleared     int          `json:"total_cleared"`
		TotalAuthorLikes int          `json:"total_author_likes"`
		HonorTitle       string       `json:"honor_title"`
		CombatBonus      int          `json:"combat_bonus"`
		Puzzles          []puzzleView `json:"puzzles"`
	}{
		OK:               true,
		Tab:              tab,
		TotalCleared:     totalCleared,
		TotalAuthorLikes: totalAuthorLikes,
		HonorTitle:       puzzleHonorTitle(totalCleared),
		CombatBonus:      0,
		Puzzles:          items,
	})
}

func (s *Service) handlePuzzleGet(w http.ResponseWriter, r *http.Request) {
	pzID := r.URL.Query().Get("puzzle_id")
	pid := r.URL.Query().Get("player_id")
	s.mu.RLock()
	pz, ok := s.puzzles[pzID]
	if !ok {
		s.mu.RUnlock()
		writeErr(w, http.StatusNotFound, "puzzle not found")
		return
	}
	if pz.State != "published" && pz.AuthorID != pid {
		s.mu.RUnlock()
		writeErr(w, http.StatusForbidden, "draft puzzle is private to author")
		return
	}
	view := s.buildPuzzleViewLocked(pz, pid)
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, struct {
		OK     bool       `json:"ok"`
		Puzzle puzzleView `json:"puzzle"`
	}{OK: true, Puzzle: view})
}

func (s *Service) handlePuzzleDraft(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID string     `json:"player_id"`
		PuzzleID string     `json:"puzzle_id"` // Empty to create new; non-empty to edit own puzzle
		Title    string     `json:"title"`
		Hint     string     `json:"hint"`
		Spec     PuzzleSpec `json:"spec"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateSafeText(req.Title, 2, 24); err != nil {
		writeErr(w, http.StatusBadRequest, "title: "+err.Error())
		return
	}
	if req.Hint != "" {
		if err := validateSafeText(req.Hint, 0, 48); err != nil {
			writeErr(w, http.StatusBadRequest, "hint: "+err.Error())
			return
		}
	}
	if err := validatePuzzleSpec(req.Spec); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Spec.MapID == "" {
		req.Spec.MapID = "default_spirit_valley"
	}

	nowMs := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	author, ok := s.players[req.PlayerID]
	if !ok {
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}

	var pz *TacticalPuzzleRecord
	if req.PuzzleID != "" {
		existing, exists := s.puzzles[req.PuzzleID]
		if !exists {
			writeErr(w, http.StatusNotFound, "puzzle not found")
			return
		}
		if existing.AuthorID != author.PlayerID {
			writeErr(w, http.StatusForbidden, "only puzzle author can edit")
			return
		}
		// Editing an already-published puzzle bumps spec_revision and demotes back to draft (anti-impossible-edit rule)
		existing.Title = strings.TrimSpace(req.Title)
		existing.Hint = strings.TrimSpace(req.Hint)
		existing.Spec = req.Spec
		existing.AuthorCardBgID = author.EquippedCardBgID
		existing.SpecRevision++
		existing.State = "draft"
		existing.VerifiedCopperSpent = 0
		existing.UpdatedAtMs = nowMs
		pz = existing
	} else {
		ownedCount := 0
		for _, p := range s.puzzles {
			if p.AuthorID == author.PlayerID {
				ownedCount++
			}
		}
		if ownedCount >= MaxPuzzlesPerPlayer {
			writeErr(w, http.StatusConflict, fmt.Sprintf("max %d custom puzzles per player reached", MaxPuzzlesPerPlayer))
			return
		}
		s.nextSeq++
		pzID := fmt.Sprintf("pz_%d", s.nextSeq)
		pz = &TacticalPuzzleRecord{
			PuzzleID:       pzID,
			AuthorID:       author.PlayerID,
			AuthorNickname: author.Nickname,
			AuthorCardBgID: author.EquippedCardBgID,
			Title:          strings.TrimSpace(req.Title),
			Hint:           strings.TrimSpace(req.Hint),
			State:          "draft",
			SpecRevision:   1,
			Spec:           req.Spec,
			CreatedAtMs:    nowMs,
			UpdatedAtMs:    nowMs,
		}
		s.puzzles[pzID] = pz
	}
	s.mustPersistLocked("puzzle_draft")
	writeJSON(w, http.StatusOK, struct {
		OK     bool       `json:"ok"`
		Puzzle puzzleView `json:"puzzle"`
	}{OK: true, Puzzle: s.buildPuzzleViewLocked(pz, author.PlayerID)})
}

func (s *Service) handlePuzzleVerifyPublish(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID     string `json:"player_id"`
		PuzzleID     string `json:"puzzle_id"`
		SpecRevision int    `json:"spec_revision"`
		Victory      bool   `json:"victory"`
		CopperSpent  int    `json:"copper_spent"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !req.Victory {
		writeErr(w, http.StatusBadRequest, "author must clear puzzle with victory=true before publishing")
		return
	}
	nowMs := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	pz, ok := s.puzzles[req.PuzzleID]
	if !ok {
		writeErr(w, http.StatusNotFound, "puzzle not found")
		return
	}
	if pz.AuthorID != req.PlayerID {
		writeErr(w, http.StatusForbidden, "only puzzle author can verify and publish")
		return
	}
	if req.SpecRevision != pz.SpecRevision {
		writeErr(w, http.StatusConflict, "spec_revision mismatch; re-verify latest puzzle revision")
		return
	}
	if req.CopperSpent <= 0 || req.CopperSpent > pz.Spec.CopperBudget {
		writeErr(w, http.StatusBadRequest, "copper_spent must be within 1..copper_budget")
		return
	}
	pz.State = "published"
	pz.VerifiedCopperSpent = req.CopperSpent
	if pz.BestCopperSpent == 0 || req.CopperSpent < pz.BestCopperSpent {
		pz.BestCopperSpent = req.CopperSpent
		pz.BestHolderName = pz.AuthorNickname
	}
	pz.UpdatedAtMs = nowMs
	s.mustPersistLocked("puzzle_verify_publish")
	writeJSON(w, http.StatusOK, struct {
		OK        bool       `json:"ok"`
		ShareCode string     `json:"share_code"`
		Puzzle    puzzleView `json:"puzzle"`
	}{OK: true, ShareCode: fmt.Sprintf("#TGZ:%s#", pz.PuzzleID), Puzzle: s.buildPuzzleViewLocked(pz, req.PlayerID)})
}

func (s *Service) handlePuzzleClear(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID    string `json:"player_id"`
		PuzzleID    string `json:"puzzle_id"`
		Victory     bool   `json:"victory"`
		CopperSpent int    `json:"copper_spent"`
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
	pz, exists := s.puzzles[req.PuzzleID]
	if !exists || pz.State != "published" {
		writeErr(w, http.StatusNotFound, "published puzzle not found")
		return
	}
	pz.AttemptCount++
	newServerRecord := false
	if req.Victory {
		if req.CopperSpent <= 0 || req.CopperSpent > pz.Spec.CopperBudget {
			writeErr(w, http.StatusBadRequest, "copper_spent must be within 1..copper_budget")
			return
		}
		if s.puzzleClears[pz.PuzzleID] == nil {
			s.puzzleClears[pz.PuzzleID] = make(map[string]*PuzzleClearRecord)
		}
		cr := s.puzzleClears[pz.PuzzleID][rec.PlayerID]
		if cr == nil {
			cr = &PuzzleClearRecord{}
			s.puzzleClears[pz.PuzzleID][rec.PlayerID] = cr
		}
		if !cr.Cleared {
			cr.Cleared = true
			pz.ClearCount++
		}
		if cr.BestCopperSpent == 0 || req.CopperSpent < cr.BestCopperSpent {
			cr.BestCopperSpent = req.CopperSpent
		}
		cr.UpdatedAtMs = nowMs
		if pz.BestCopperSpent == 0 || req.CopperSpent < pz.BestCopperSpent {
			pz.BestCopperSpent = req.CopperSpent
			pz.BestHolderName = rec.Nickname
			newServerRecord = true
		}
	}
	s.mustPersistLocked("puzzle_clear")
	writeJSON(w, http.StatusOK, struct {
		OK              bool       `json:"ok"`
		NewServerRecord bool       `json:"new_server_record"`
		GrantedJade     int        `json:"granted_jade"` // HARD INVARIANT: ALWAYS 0 (anti-farming)
		CombatBonus     int        `json:"combat_bonus"` // HARD INVARIANT: ALWAYS 0
		Puzzle          puzzleView `json:"puzzle"`
	}{
		OK:              true,
		NewServerRecord: newServerRecord,
		GrantedJade:     0,
		CombatBonus:     0,
		Puzzle:          s.buildPuzzleViewLocked(pz, rec.PlayerID),
	})
}

func (s *Service) handlePuzzleLike(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID string `json:"player_id"`
		PuzzleID string `json:"puzzle_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pz, ok := s.puzzles[req.PuzzleID]
	if !ok || pz.State != "published" {
		writeErr(w, http.StatusNotFound, "published puzzle not found")
		return
	}
	if pz.AuthorID == req.PlayerID {
		writeErr(w, http.StatusForbidden, "cannot like own puzzle")
		return
	}
	cr := (*PuzzleClearRecord)(nil)
	if m := s.puzzleClears[pz.PuzzleID]; m != nil {
		cr = m[req.PlayerID]
	}
	if cr == nil || !cr.Cleared {
		writeErr(w, http.StatusForbidden, "must clear puzzle before liking")
		return
	}
	if !cr.Liked {
		cr.Liked = true
		pz.LikeCount++
		s.mustPersistLocked("puzzle_like")
	}
	writeJSON(w, http.StatusOK, struct {
		OK        bool `json:"ok"`
		LikeCount int  `json:"like_count"`
		Liked     bool `json:"liked"`
	}{OK: true, LikeCount: pz.LikeCount, Liked: true})
}

func (s *Service) handlePuzzleDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID string `json:"player_id"`
		PuzzleID string `json:"puzzle_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pz, ok := s.puzzles[req.PuzzleID]
	if !ok {
		writeErr(w, http.StatusNotFound, "puzzle not found")
		return
	}
	if pz.AuthorID != req.PlayerID {
		writeErr(w, http.StatusForbidden, "only author can delete puzzle")
		return
	}
	delete(s.puzzles, req.PuzzleID)
	delete(s.puzzleClears, req.PuzzleID)
	s.mustPersistLocked("puzzle_delete")
	writeJSON(w, http.StatusOK, struct {
		OK       bool   `json:"ok"`
		PuzzleID string `json:"puzzle_id"`
	}{OK: true, PuzzleID: req.PuzzleID})
}

// --- Self-Imposed Trial Vows (4 Orthogonal Constraints) + Authoritative Challenge Share Cards (#TGV:<id>#) ---

func (s *Service) handleVowStatus(w http.ResponseWriter, r *http.Request) {
	pid := r.URL.Query().Get("player_id")
	s.mu.RLock()
	rec := s.players[pid]
	cards := make([]VowChallengeCardRecord, 0)
	for _, c := range s.vowCards {
		if pid == "" || c.OwnerID == pid {
			cards = append(cards, *c)
		}
	}
	bestMask, bestCount, bestCopper := 0, 0, 0
	if rec != nil {
		bestMask = rec.BestVowMask
		bestCount = rec.BestVowCount
		bestCopper = rec.BestVowCopperSpent
	}
	s.mu.RUnlock()
	sort.Slice(cards, func(i, j int) bool { return cards[i].CreatedAtMs > cards[j].CreatedAtMs })
	writeJSON(w, http.StatusOK, struct {
		OK                 bool                     `json:"ok"`
		BestVowMask        int                      `json:"best_vow_mask"`
		BestVowCount       int                      `json:"best_vow_count"`
		BestVowCopperSpent int                      `json:"best_vow_copper_spent"`
		CombatBonus        int                      `json:"combat_bonus"`
		Vows               []TrialVowDef            `json:"vows"`
		ShareCards         []VowChallengeCardRecord `json:"share_cards"`
	}{
		OK:                 true,
		BestVowMask:        bestMask,
		BestVowCount:       bestCount,
		BestVowCopperSpent: bestCopper,
		CombatBonus:        0,
		Vows:               DefaultTrialVows(),
		ShareCards:         cards,
	})
}

func (s *Service) handleVowRecord(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerID     string `json:"player_id"`
		MapID        string `json:"map_id"`
		VowMask      int    `json:"vow_mask"`
		Victory      bool   `json:"victory"`
		WavesCleared int    `json:"waves_cleared"`
		CopperSpent  int    `json:"copper_spent"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.VowMask <= 0 || req.VowMask > MaxValidVowMask {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("vow_mask must be 1..%d", MaxValidVowMask))
		return
	}
	if !req.Victory || req.CopperSpent <= 0 {
		writeErr(w, http.StatusBadRequest, "vow record requires victory=true and copper_spent>0")
		return
	}
	if req.MapID == "" {
		req.MapID = "default_spirit_valley"
	}
	vowCount := bits.OnesCount(uint(req.VowMask))
	nowMs := time.Now().UnixMilli()

	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.players[req.PlayerID]
	if !ok {
		writeErr(w, http.StatusNotFound, "player not found")
		return
	}
	newBest := false
	if vowCount > rec.BestVowCount || (vowCount == rec.BestVowCount && (rec.BestVowCopperSpent == 0 || req.CopperSpent < rec.BestVowCopperSpent)) {
		rec.BestVowCount = vowCount
		rec.BestVowMask = req.VowMask
		rec.BestVowCopperSpent = req.CopperSpent
		newBest = true
	}

	// Issue authoritative share card showcasing player's equipped card_bg_id & core_sigil_id (FIFO cap = 10 per player)
	s.nextSeq++
	cardID := fmt.Sprintf("vc_%d", s.nextSeq)
	card := &VowChallengeCardRecord{
		CardID:           cardID,
		ShareCode:        fmt.Sprintf("#TGV:%s#", cardID),
		OwnerID:          rec.PlayerID,
		OwnerNickname:    rec.Nickname,
		OwnerCardBgID:    rec.EquippedCardBgID,
		OwnerCoreSigilID: rec.EquippedCoreSigilID,
		MapID:            req.MapID,
		VowMask:          req.VowMask,
		VowCount:         vowCount,
		WavesCleared:     req.WavesCleared,
		CopperSpent:      req.CopperSpent,
		CreatedAtMs:      nowMs,
		CombatBonus:      0,
	}
	if s.vowCards == nil {
		s.vowCards = make(map[string]*VowChallengeCardRecord)
	}
	s.vowCards[cardID] = card

	// Enforce bounded per-player share card quota (evict oldest beyond MaxVowCardsPerPlayer)
	var mine []*VowChallengeCardRecord
	for _, c := range s.vowCards {
		if c.OwnerID == rec.PlayerID {
			mine = append(mine, c)
		}
	}
	if len(mine) > MaxVowCardsPerPlayer {
		sort.Slice(mine, func(i, j int) bool { return mine[i].CreatedAtMs < mine[j].CreatedAtMs })
		for i := 0; i < len(mine)-MaxVowCardsPerPlayer; i++ {
			delete(s.vowCards, mine[i].CardID)
		}
	}

	s.mustPersistLocked("vow_record")
	writeJSON(w, http.StatusOK, struct {
		OK          bool                   `json:"ok"`
		NewBest     bool                   `json:"new_best"`
		GrantedJade int                    `json:"granted_jade"` // Always 0 (anti-farming)
		CombatBonus int                    `json:"combat_bonus"` // Always 0
		Card        VowChallengeCardRecord `json:"card"`
	}{OK: true, NewBest: newBest, GrantedJade: 0, CombatBonus: 0, Card: *card})
}

func (s *Service) handleVowCardGet(w http.ResponseWriter, r *http.Request) {
	cardID := r.URL.Query().Get("card_id")
	s.mu.RLock()
	c, ok := s.vowCards[cardID]
	s.mu.RUnlock()
	if !ok {
		writeErr(w, http.StatusNotFound, "vow challenge card not found")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		OK   bool                   `json:"ok"`
		Card VowChallengeCardRecord `json:"card"`
	}{OK: true, Card: *c})
}

func maxOne(v int) int {
	if v < 1 {
		return 1
	}
	return v
}
