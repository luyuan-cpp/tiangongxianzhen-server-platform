package lobby

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/luyuan-cpp/tiangongxianzhen-server-platform/go/tg_lobby/internal/xuanming"
)

// shortcut: single-file atomic JSON snapshot, move to PostgreSQL/SQLite before >10k concurrent accounts
type persistedState struct {
	Version           int                                    `json:"version"`
	SavedAtMs         int64                                  `json:"saved_at_ms"`
	NextSeq           int                                    `json:"next_seq"`
	Players           map[string]*PlayerRecord               `json:"players"`
	ByExternalKey     map[string]string                      `json:"by_external_key"`
	SettledRooms      map[string]int64                       `json:"settled_rooms"`
	ProcessedReceipts map[string]string                      `json:"processed_receipts"`
	GiftOrders        map[string]*GiftOrderRecord            `json:"gift_orders"`
	PaymentAudits     map[string]*PaymentAuditRecord         `json:"payment_audits"`
	Puzzles           map[string]*TacticalPuzzleRecord       `json:"puzzles"`
	PuzzleClears      map[string]map[string]*PuzzleClearRecord `json:"puzzle_clears"`
	VowCards          map[string]*VowChallengeCardRecord     `json:"vow_cards"`
}

// EnablePersistence loads existing state (if present) and enables crash-safe atomic writes on mutations.
func (s *Service) EnablePersistence(path string) error {
	if path == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	s.mu.Lock()
	s.stateFile = path
	raw, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			s.mu.Unlock()
			return err
		}
		// Fresh file: write clean initial snapshot
		err = s.persistLocked()
		s.mu.Unlock()
		return err
	}

	var st persistedState
	if err := json.Unmarshal(raw, &st); err != nil {
		s.mu.Unlock()
		return err
	}
	if st.NextSeq > s.nextSeq {
		s.nextSeq = st.NextSeq
	}
	if st.Players != nil {
		defaultVol := s.passVolumes[0].VolumeID
		for pid, rec := range st.Players {
			if rec == nil {
				continue
			}
			if rec.ActivePassVolumeID == "" {
				rec.ActivePassVolumeID = defaultVol
			}
			if rec.VolumeXP == nil {
				rec.VolumeXP = map[string]int{rec.ActivePassVolumeID: rec.PassXP}
			}
			if rec.OwnedSkus == nil {
				rec.OwnedSkus = make(map[string]bool)
			}
			if rec.ClaimedVolumeTiers == nil {
				rec.ClaimedVolumeTiers = make(map[string]map[int]bool)
			}
			if rec.ClaimedFreeTiers == nil {
				rec.ClaimedFreeTiers = make(map[string]map[int]bool)
			}
			if rec.FreeTrialUsedSkus == nil {
				rec.FreeTrialUsedSkus = make(map[string]bool)
			}
			if rec.SkuPurchaseCounts == nil {
				rec.SkuPurchaseCounts = make(map[string]int)
			}
			if rec.OfferPurchaseCounts == nil {
				rec.OfferPurchaseCounts = make(map[string]int)
			}
			if rec.AdClaimsThisWeek == nil {
				rec.AdClaimsThisWeek = make(map[string]int)
			}
			if rec.Achievements == nil {
				rec.Achievements = make(map[string]bool)
			}
			if rec.UnlockedHonors == nil {
				rec.UnlockedHonors = make(map[int]bool)
			}
			if rec.RetroProgress == nil {
				rec.RetroProgress = make(map[int]int)
			}
			if len(rec.Loadouts) == 0 {
				rec.Loadouts = defaultLoadoutMap()
				if rec.ActiveLoadoutSlot == 0 {
					rec.ActiveLoadoutSlot = 1
				}
			}
			if rec.RolloverPool.PoolCap == 0 {
				rec.RolloverPool = xuanming.AdvanceRolloverPool(rec.RolloverPool, time.Now().UnixMilli())
			}
			s.players[pid] = rec
		}
	}
	if st.ByExternalKey != nil {
		s.byExternalKey = st.ByExternalKey
	}
	if st.SettledRooms != nil {
		s.settledRooms = st.SettledRooms
	}
	if st.ProcessedReceipts != nil {
		s.processedReceipts = st.ProcessedReceipts
	}
	if st.GiftOrders != nil {
		s.giftOrders = st.GiftOrders
	}
	if st.PaymentAudits != nil {
		s.paymentAudits = st.PaymentAudits
	}
	if st.Puzzles != nil {
		s.puzzles = st.Puzzles
	}
	if st.PuzzleClears != nil {
		s.puzzleClears = st.PuzzleClears
	}
	if st.VowCards != nil {
		s.vowCards = st.VowCards
	}
	s.ensureOfficialPuzzlesLocked()
	s.mu.Unlock()
	return nil
}

// SaveState writes a consistent atomic snapshot of durable player/commerce/settlement state.
func (s *Service) SaveState() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.persistLocked()
}

// persistLocked marshals state while s.mu (read or write) is held, then performs an atomic fsync+rename.
// Lock order is strictly s.mu -> s.saveMu (never reversed), preventing deadlock.
func (s *Service) persistLocked() error {
	if s.stateFile == "" {
		return nil
	}
	st := persistedState{
		Version:           3,
		SavedAtMs:         time.Now().UnixMilli(),
		NextSeq:           s.nextSeq,
		Players:           s.players,
		ByExternalKey:     s.byExternalKey,
		SettledRooms:      s.settledRooms,
		ProcessedReceipts: s.processedReceipts,
		GiftOrders:        s.giftOrders,
		PaymentAudits:     s.paymentAudits,
		Puzzles:           s.puzzles,
		PuzzleClears:      s.puzzleClears,
		VowCards:          s.vowCards,
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}

	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	tmpPath := s.stateFile + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, s.stateFile)
}

func (s *Service) mustPersistLocked(op string) {
	if err := s.persistLocked(); err != nil {
		log.Printf("[tg-lobby] persistence write failed on %s: %v", op, err)
	}
}
