package lobby

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/luyuan-cpp/tiangongxianzhen-server-platform/go/tg_lobby/internal/xuanming"
)

// PaymentAuditRecord stores verified purchase & refund/chargeback records for reconciliation and anti-fraud.
type PaymentAuditRecord struct {
	ReceiptID    string `json:"receipt_id"`
	Channel      string `json:"channel"` // steam | appstore | googleplay | wechat_mini | douyin_mini | taptap | dev
	PlayerID     string `json:"player_id"`
	RecipientID  string `json:"recipient_id"`
	TargetKind   string `json:"target_kind"` // sku | offer | series
	TargetID     string `json:"target_id"`
	GrantedSkus  []string `json:"granted_skus"`
	AmountCents  int    `json:"amount_cents"`
	GiftID       string `json:"gift_id"`
	Status       string `json:"status"` // settled | refunded
	CreatedAtMs  int64  `json:"created_at_ms"`
	RefundedAtMs int64  `json:"refunded_at_ms"`
}

var allowedPaymentChannels = map[string]bool{
	"steam":       true,
	"appstore":    true,
	"googleplay":  true,
	"wechat_mini": true,
	"douyin_mini": true,
	"taptap":      true,
	"dev":         true,
}

// SetStrictReceiptMode enforces mandatory signed payment receipts on all IAP endpoints (enabled in TG_ENV=production).
func (s *Service) SetStrictReceiptMode(strict bool) {
	s.mu.Lock()
	s.strictReceipts = strict
	s.mu.Unlock()
}

// SignReceipt produces the authoritative HMAC-SHA256 signature for a verified platform payment receipt.
// In production, the payment edge/verifier signs verified Steam/AppStore/GooglePlay/WeChat/Douyin receipts with TG_SHARED_SECRET.
func (s *Service) SignReceipt(channel, playerID, targetID string, amountCents int, receiptID string) string {
	ch := normalizePayChannel(channel)
	msg := fmt.Sprintf("%s|%s|%s|%d|%s", ch, playerID, targetID, amountCents, receiptID)
	mac := hmac.New(sha256.New, []byte(s.secret))
	mac.Write([]byte(msg))
	return hex.EncodeToString(mac.Sum(nil))
}

func normalizePayChannel(ch string) string {
	c := strings.ToLower(strings.TrimSpace(ch))
	if c == "" {
		return "dev"
	}
	return c
}

// verifyPaymentReceipt validates channel receipt signatures when strictReceipts is enabled or a signature is provided.
func (s *Service) verifyPaymentReceipt(channel, playerID, targetID string, amountCents int, receiptID, receiptSig string) error {
	ch := normalizePayChannel(channel)
	if !allowedPaymentChannels[ch] {
		return fmt.Errorf("unsupported payment channel: %s", ch)
	}
	if !s.strictReceipts && receiptSig == "" {
		return nil
	}
	if receiptID == "" {
		return fmt.Errorf("receipt_id required for verified payment")
	}
	if receiptSig == "" {
		return fmt.Errorf("missing payment receipt_sig in production mode")
	}
	expected := s.SignReceipt(ch, playerID, targetID, amountCents, receiptID)
	if !hmac.Equal([]byte(strings.ToLower(strings.TrimSpace(receiptSig))), []byte(expected)) {
		return fmt.Errorf("invalid payment receipt signature")
	}
	return nil
}

func (s *Service) recordPaymentAuditLocked(rec PaymentAuditRecord) {
	if rec.ReceiptID == "" {
		return
	}
	if s.paymentAudits == nil {
		s.paymentAudits = make(map[string]*PaymentAuditRecord)
	}
	cp := rec
	cp.Channel = normalizePayChannel(rec.Channel)
	cp.GrantedSkus = append([]string(nil), rec.GrantedSkus...)
	if cp.Status == "" {
		cp.Status = "settled"
	}
	s.paymentAudits[cp.ReceiptID] = &cp
}

func (s *Service) revokeSkuFromPlayerLocked(rec *PlayerRecord, skuID string, nowMs int64) {
	if rec == nil || skuID == "" {
		return
	}
	item, hasDef := s.catalogByID[skuID]
	delete(rec.OwnedSkus, skuID)
	if rec.EquippedSkinID == skuID {
		rec.EquippedSkinID = ""
	}
	if rec.EquippedMapSkinID == skuID {
		rec.EquippedMapSkinID = ""
	}
	if rec.EquippedRoomThemeID == skuID {
		rec.EquippedRoomThemeID = ""
	}
	if rec.EquippedCoreSigilID == skuID {
		rec.EquippedCoreSigilID = ""
	}
	if rec.EquippedCardBgID == skuID {
		rec.EquippedCardBgID = ""
	}
	if hasDef {
		switch item.Category {
		case "ad_free_card":
			rec.OwnsAdFreeCard = false
		case "slot_expand":
			if rec.SkuPurchaseCounts != nil && rec.SkuPurchaseCounts[skuID] > 0 {
				rec.SkuPurchaseCounts[skuID]--
			}
		}
		if item.PerkDurationDays > 0 && rec.LightCardExpiresAtMs > nowMs {
			deduct := int64(item.PerkDurationDays) * xuanming.DayMs
			if rec.LightCardExpiresAtMs-deduct <= nowMs {
				rec.LightCardExpiresAtMs = nowMs
			} else {
				rec.LightCardExpiresAtMs -= deduct
			}
		}
	}
}

func (s *Service) registerPaymentRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/payment/webhook", s.handlePaymentWebhook)
	mux.HandleFunc("/api/v1/payment/audit", s.handlePaymentAuditList)
}

// handlePaymentWebhook processes HMAC-signed platform payment/refund/chargeback notifications
// (Steam Microtransactions, Apple App Store S2S, Google Play RTDN, WeChat/Douyin Pay) and automatically
// revokes gifted or self-owned cosmetics/light-card days on refund/chargeback with zero economic leakage.
func (s *Service) handlePaymentWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sig := r.Header.Get("X-TG-Signature")
	if sig == "" || !hmac.Equal([]byte(sig), []byte(s.signBodyHex(body))) {
		writeErr(w, http.StatusUnauthorized, "missing or invalid webhook signature")
		return
	}
	var req struct {
		EventType string `json:"event_type"` // refund | chargeback | verify_settled
		Channel   string `json:"channel"`
		ReceiptID string `json:"receipt_id"`
		Reason    string `json:"reason"`
	}
	if err := json.Unmarshal(body, &req); err != nil || req.ReceiptID == "" {
		writeErr(w, http.StatusBadRequest, "receipt_id and event_type required")
		return
	}
	if req.EventType != "refund" && req.EventType != "chargeback" && req.EventType != "verify_settled" {
		writeErr(w, http.StatusBadRequest, "event_type must be refund, chargeback, or verify_settled")
		return
	}

	nowMs := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	audit, ok := s.paymentAudits[req.ReceiptID]
	if !ok {
		writeErr(w, http.StatusNotFound, "payment receipt not found in audit ledger")
		return
	}

	if req.EventType == "verify_settled" {
		writeJSON(w, http.StatusOK, struct {
			OK        bool               `json:"ok"`
			Audit     PaymentAuditRecord `json:"audit"`
			Revoked   bool               `json:"revoked"`
			Duplicate bool               `json:"duplicate"`
		}{OK: true, Audit: *audit, Revoked: audit.Status == "refunded", Duplicate: false})
		return
	}

	alreadyRefunded := audit.Status == "refunded"
	revokedSkus := make([]string, 0)
	if !alreadyRefunded {
		audit.Status = "refunded"
		audit.RefundedAtMs = nowMs
		if audit.GiftID != "" {
			if order, gok := s.giftOrders[audit.GiftID]; gok && !order.Revoked {
				order.Revoked = true
				order.RevokedAtMs = nowMs
			}
		}
		if recipient, rok := s.players[audit.RecipientID]; rok {
			for _, skuID := range audit.GrantedSkus {
				s.revokeSkuFromPlayerLocked(recipient, skuID, nowMs)
				revokedSkus = append(revokedSkus, skuID)
			}
		}
		s.mustPersistLocked("payment_webhook_refund")
	}

	writeJSON(w, http.StatusOK, struct {
		OK          bool     `json:"ok"`
		ReceiptID   string   `json:"receipt_id"`
		EventType   string   `json:"event_type"`
		Status      string   `json:"status"`
		Duplicate   bool     `json:"duplicate"`
		GiftID      string   `json:"gift_id"`
		RevokedSkus []string `json:"revoked_skus"`
	}{
		OK:          true,
		ReceiptID:   audit.ReceiptID,
		EventType:   req.EventType,
		Status:      audit.Status,
		Duplicate:   alreadyRefunded,
		GiftID:      audit.GiftID,
		RevokedSkus: revokedSkus,
	})
}

func (s *Service) handlePaymentAuditList(w http.ResponseWriter, r *http.Request) {
	pid := r.URL.Query().Get("player_id")
	sig := strings.ToLower(strings.TrimSpace(r.Header.Get("X-TG-Signature")))
	if sig == "" || !hmac.Equal([]byte(sig), []byte(s.signBodyHex([]byte(pid)))) {
		writeErr(w, http.StatusUnauthorized, "missing or invalid X-TG-Signature")
		return
	}
	s.mu.RLock()
	list := make([]PaymentAuditRecord, 0)
	for _, a := range s.paymentAudits {
		if pid == "" || a.PlayerID == pid || a.RecipientID == pid {
			list = append(list, *a)
		}
	}
	s.mu.RUnlock()
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAtMs > list[j].CreatedAtMs })
	writeJSON(w, http.StatusOK, struct {
		OK      bool                 `json:"ok"`
		Records []PaymentAuditRecord `json:"records"`
	}{OK: true, Records: list})
}
