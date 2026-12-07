package fairplay

import (
	"errors"
	"fmt"
)

// Policy captures the four non-negotiable player experience & fair monetization redlines.
type Policy struct {
	OK                    bool   `json:"ok"`
	StaminaGate           bool   `json:"stamina_gate"`
	DailyChoreChain       bool   `json:"daily_chore_chain"`
	FomoLoginPenalty      bool   `json:"fomo_login_penalty"`
	PowerLeaderboard      bool   `json:"power_leaderboard"`
	PayToWin              bool   `json:"pay_to_win"`
	GachaEnabled          bool   `json:"gacha_enabled"`
	ForcedInterstitialAds bool   `json:"forced_interstitial_ads"`
	PassExpires           bool   `json:"pass_expires"`
	MaxCombatBonusAllowed int    `json:"max_combat_bonus_allowed"`
	Summary               string `json:"summary"`
}

// StoreItem defines a transparent, direct-buy zero-P2W SKU.
type StoreItem struct {
	SkuID                 string `json:"sku_id"`
	Name                  string `json:"name"`
	Category              string `json:"category"` // dlc | ad_free_card | skin | vfx_skin | banner | mvp_pose | frame | title | bubble | emote_pack | room_theme | bundle | permanent_pass
	PlatformTier          string `json:"platform_tier"` // pc_console | minigame_web | all
	PriceCents            int    `json:"price_cents"`
	SpiritJadePrice       int    `json:"spirit_jade_price"`
	CombatBonus           int    `json:"combat_bonus"` // HARD INVARIANT: ALWAYS 0
	IsGacha               bool   `json:"is_gacha"`     // HARD INVARIANT: ALWAYS false
	Expires               bool   `json:"expires"`      // HARD INVARIANT: ALWAYS false
	SharesVisualWithParty bool   `json:"shares_visual_with_party"`
	IconKey               string `json:"icon_key"`
	Description           string `json:"description"`
}

type PassTierDef struct {
	Tier        int    `json:"tier"`
	RequiredXP  int    `json:"required_xp"`
	RewardSkuID string `json:"reward_sku_id"`
	RewardName  string `json:"reward_name"`
	CombatBonus int    `json:"combat_bonus"` // HARD INVARIANT: ALWAYS 0
}

func DefaultPolicy() Policy {
	return Policy{
		OK:                    true,
		StaminaGate:           false,
		DailyChoreChain:       false,
		FomoLoginPenalty:      false,
		PowerLeaderboard:      false,
		PayToWin:              false,
		GachaEnabled:          false,
		ForcedInterstitialAds: false,
		PassExpires:           false,
		MaxCombatBonusAllowed: 0,
		Summary:               "不肝、不氪、不像上班、随时玩：零体力限制、零强制打卡、零数值售卖、零抽卡赌博、战令永不过期、小游戏无强制插屏广告。",
	}
}

func DefaultCatalog() []StoreItem {
	return []StoreItem{
		// Tier 1: PC / Console Buy-to-Play Content Expansions (Zero P2W)
		{
			SkuID: "dlc_spring_jade_realm", Name: "春节玉京秘境内容扩展包", Category: "dlc", PlatformTier: "pc_console",
			PriceCents: 1800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false,
			IconKey: "design-kit/icon-planet", Description: "新增玉京春节秘境关卡、机关工坊蓝图主题与道家Q版角色合集（纯内容扩展，0数值碾压）。",
		},
		{
			SkuID: "dlc_artisan_chronicles", Name: "天工百炼工坊合集 DLC", Category: "dlc", PlatformTier: "pc_console",
			PriceCents: 1200, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false,
			IconKey: "design-kit/icon-blueprint", Description: "解锁额外合作挑战地图与奇遇事件池（无任何战斗数值加成）。",
		},
		// Tier 2: Minigame & Web Voluntary-Ad Companion (One-time Permanent Ad-Free Card)
		{
			SkuID: "ad_free_forever_card", Name: "永久免广告特权卡", Category: "ad_free_card", PlatformTier: "minigame_web",
			PriceCents: 1200, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false,
			IconKey: "design-kit/round_badge_taiji", Description: "一次性买断，永久跳过所有自愿激励视频直接领取锦上添花奖励（绝不弹强制插屏）。",
		},
		// Tier 3: Cross-Platform Zero-Stat Direct-Buy Cosmetics & Permanent Pass
		{
			SkuID: "skin_caishen_qdao", Name: "招财财神 · 道家Q版建造灵偶皮肤", Category: "skin", PlatformTier: "all",
			PriceCents: 1800, SpiritJadePrice: 360, CombatBonus: 0, IsGacha: false, Expires: false,
			IconKey: "design-kit/icon-drone", Description: "明码标价直购，金元宝财神道袍外观（0数值加成）。",
		},
		{
			SkuID: "vfx_golden_ingot_array", Name: "招财进宝 · 法阵弹幕特效皮肤", Category: "vfx_skin", PlatformTier: "all",
			PriceCents: 1200, SpiritJadePrice: 240, CombatBonus: 0, IsGacha: false, Expires: false,
			IconKey: "design-kit/icon-turret", Description: "替换炮塔光环与仙阵脉冲为春节福字金元宝特效（纯视觉，0数值）。",
		},
		{
			SkuID: "theme_spring_wealth_hall", Name: "聚宝迎春 · 开黑房间全队视觉共鸣主题", Category: "room_theme", PlatformTier: "all",
			PriceCents: 2400, SpiritJadePrice: 480, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesVisualWithParty: true, IconKey: "design-kit/round_badge_compass",
			Description: "房内任意一名队友拥有即可全队共享红灯笼春联招财仙阵氛围（0战斗数值，支持赠礼好友）。",
		},
		{
			SkuID: "banner_spring_couplet", Name: "天官赐福 · 春联入场战旗", Category: "banner", PlatformTier: "all",
			PriceCents: 600, SpiritJadePrice: 120, CombatBonus: 0, IsGacha: false, Expires: false,
			IconKey: "design-kit/title_plate", Description: "联机开局展示春联横批入场战旗（0数值）。",
		},
		{
			SkuID: "mvp_jubao_celebration", Name: "聚宝盆齐鸣 · 结算 MVP 动作", Category: "mvp_pose", PlatformTier: "all",
			PriceCents: 800, SpiritJadePrice: 160, CombatBonus: 0, IsGacha: false, Expires: false,
			IconKey: "design-kit/icon-play", Description: "对局结算展示道家Q版锦鲤金蟾庆贺动作（0数值）。",
		},
		{
			SkuID: "frame_jinchan_blessing", Name: "三足金蟾头像框 + 称号", Category: "frame", PlatformTier: "all",
			PriceCents: 600, SpiritJadePrice: 120, CombatBonus: 0, IsGacha: false, Expires: false,
			IconKey: "design-kit/notice_icon", Description: "招财金蟾头像框与「天工纳财客」称号（0数值）。",
		},
		{
			SkuID: "emote_spring_wealth_pack", Name: "恭喜发财 · 联机快捷表情与聊天气泡包", Category: "emote_pack", PlatformTier: "all",
			PriceCents: 600, SpiritJadePrice: 100, CombatBonus: 0, IsGacha: false, Expires: false,
			IconKey: "design-kit/icon-network", Description: "含 8 枚春节招财道家Q版局内快捷表情与红灯笼气泡（0数值）。",
		},
		{
			SkuID: "bundle_spring_fortune_deluxe", Name: "新春纳财外观组合礼盒（7折直购）", Category: "bundle", PlatformTier: "all",
			PriceCents: 3800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesVisualWithParty: true, IconKey: "design-kit/factory-scene",
			Description: "打包财神皮肤+弹幕特效+房间视觉共鸣主题+表情包，拒绝抽卡（0数值）。",
		},
		{
			SkuID: "pass_spirit_journey_permanent", Name: "永不过期 · 灵境游历外观通行证", Category: "permanent_pass", PlatformTier: "all",
			PriceCents: 1800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false,
			IconKey: "design-kit/icon-research", Description: "买断后永久有效、绝不赛季清零逼肝，随时打几局自然领满全部纯外观装饰（0数值）。",
		},
	}
}

func DefaultPassTiers() []PassTierDef {
	return []PassTierDef{
		{Tier: 1, RequiredXP: 50, RewardSkuID: "emote_spring_wealth_pack", RewardName: "恭喜发财联机表情包", CombatBonus: 0},
		{Tier: 2, RequiredXP: 150, RewardSkuID: "frame_jinchan_blessing", RewardName: "三足金蟾头像框", CombatBonus: 0},
		{Tier: 3, RequiredXP: 300, RewardSkuID: "banner_spring_couplet", RewardName: "天官赐福春联战旗", CombatBonus: 0},
		{Tier: 4, RequiredXP: 500, RewardSkuID: "vfx_golden_ingot_array", RewardName: "招财进宝法阵弹幕特效", CombatBonus: 0},
		{Tier: 5, RequiredXP: 800, RewardSkuID: "theme_spring_wealth_hall", RewardName: "聚宝迎春全队视觉共鸣主题", CombatBonus: 0},
	}
}

// Validate enforces all four player-experience redlines and zero-P2W invariants at boot and test time.
func Validate(policy Policy, items []StoreItem, tiers []PassTierDef) error {
	if policy.StaminaGate || policy.DailyChoreChain || policy.FomoLoginPenalty ||
		policy.PowerLeaderboard || policy.PayToWin || policy.GachaEnabled ||
		policy.ForcedInterstitialAds || policy.PassExpires || policy.MaxCombatBonusAllowed != 0 {
		return errors.New("fairplay policy redline violated")
	}
	for _, it := range items {
		if it.CombatBonus != 0 {
			return fmt.Errorf("fairplay violation: sku %s has non-zero combat_bonus=%d", it.SkuID, it.CombatBonus)
		}
		if it.IsGacha {
			return fmt.Errorf("fairplay violation: sku %s enables gacha", it.SkuID)
		}
		if it.Expires {
			return fmt.Errorf("fairplay violation: sku %s has expiration/FOMO", it.SkuID)
		}
	}
	for _, tr := range tiers {
		if tr.CombatBonus != 0 {
			return fmt.Errorf("fairplay violation: pass tier %d has non-zero combat_bonus=%d", tr.Tier, tr.CombatBonus)
		}
	}
	return nil
}
