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
	SkuID                    string `json:"sku_id"`
	Name                     string `json:"name"`
	Category                 string `json:"category"` // dlc | coop_4pack | ad_free_card | map_skin_set | skin | vfx_skin | banner | mvp_pose | frame | title | bubble | emote_pack | room_theme | bundle | permanent_pass
	PlatformTier             string `json:"platform_tier"` // pc_console | minigame_web | all
	PriceCents               int    `json:"price_cents"`
	SpiritJadePrice          int    `json:"spirit_jade_price"`
	CombatBonus              int    `json:"combat_bonus"` // HARD INVARIANT: ALWAYS 0
	IsGacha                  bool   `json:"is_gacha"`     // HARD INVARIANT: ALWAYS false
	Expires                  bool   `json:"expires"`      // HARD INVARIANT: ALWAYS false
	SharesVisualWithParty    bool   `json:"shares_visual_with_party"`
	SharesDlcAccessWithParty bool   `json:"shares_dlc_access_with_party"`
	BundleSeats              int    `json:"bundle_seats"`
	MapID                    string `json:"map_id"`
	PassVolumeID             string `json:"pass_volume_id"`
	IconKey                  string `json:"icon_key"`
	Description              string `json:"description"`
}

type PassTierDef struct {
	Tier        int    `json:"tier"`
	RequiredXP  int    `json:"required_xp"`
	RewardSkuID string `json:"reward_sku_id"`
	RewardName  string `json:"reward_name"`
	CombatBonus int    `json:"combat_bonus"` // HARD INVARIANT: ALWAYS 0
}

type PassVolumeDef struct {
	VolumeID    string        `json:"volume_id"`
	Title       string        `json:"title"`
	SkuID       string        `json:"sku_id"`
	Expires     bool          `json:"expires"` // HARD INVARIANT: ALWAYS false (permanent shelf)
	Description string        `json:"description"`
	Tiers       []PassTierDef `json:"tiers"`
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
		Summary:               "不肝、不氪、不像上班、随时玩：零体力限制、零强制打卡、零数值售卖、零抽卡赌博、多卷通行证永不过期、小游戏无强制插屏广告。",
	}
}

func DefaultCatalog() []StoreItem {
	return []StoreItem{
		// Tier 1: PC / Console Buy-to-Play Co-op 4/5-Pack & Host-Shared Content DLCs (Zero P2W)
		{
			SkuID: "pack_pc_coop_4pack", Name: "天工道友 · 四人同行开黑折上折包（7.5折）", Category: "coop_4pack", PlatformTier: "pc_console",
			PriceCents: 5800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false, BundleSeats: 4,
			IconKey: "design-kit/icon-network", Description: "含 4 份买断本体激活资格（1 人发车拉 3 位好友，附赠招财表情包，0数值）。",
		},
		{
			SkuID: "pack_pc_wuxing_5pack", Name: "天工道友 · 五行五黑开黑折上折包（7折）", Category: "coop_5pack", PlatformTier: "pc_console",
			PriceCents: 6800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false, BundleSeats: 5,
			IconKey: "design-kit/icon-network", Description: "含 5 份买断本体激活资格（宿舍/熟人五行齐阵 5 人发车，附赠招财表情包，0数值）。",
		},
		{
			SkuID: "dlc_spring_jade_realm", Name: "春节玉京秘境内容扩展包（房主购买全队畅玩）", Category: "dlc", PlatformTier: "pc_console",
			PriceCents: 1800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesDlcAccessWithParty: true, MapID: "jade_spring_realm",
			IconKey: "design-kit/icon-planet", Description: "新增玉京春节秘境地形与主题原声；房主拥有即可带全队最多 5 人共同游玩新秘境（0数值碾压）。",
		},
		{
			SkuID: "dlc_artisan_chronicles", Name: "天工百炼工坊合集 DLC（房主购买全队畅玩）", Category: "dlc", PlatformTier: "pc_console",
			PriceCents: 1200, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesDlcAccessWithParty: true, MapID: "artisan_foundry",
			IconKey: "design-kit/icon-blueprint", Description: "解锁双通道工坊秘境地形与高阶奇遇事件池；开黑房一人拥有全队可进（0数值）。",
		},

		// Tier 2: Minigame & Web Voluntary-Ad Companion (One-time Permanent Ad-Free Card)
		{
			SkuID: "ad_free_forever_card", Name: "永久免广告特权卡", Category: "ad_free_card", PlatformTier: "minigame_web",
			PriceCents: 1200, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false,
			IconKey: "design-kit/round_badge_taiji", Description: "一次性买断，永久跳过所有自愿激励视频（奇遇重随/双倍灵玉/全图皮肤试用）秒领奖励，绝不弹强制插屏。",
		},

		// Tier 3: Cross-Platform Flagship Full-Map Visual Sets, Cosmetics, Bundles & Multi-Volume Permanent Passes
		{
			SkuID: "map_skin_spring_wealth_set", Name: "招财进宝 · 全图仙阵视觉套装（仙核/钻阵/传送带/弹幕）", Category: "map_skin_set", PlatformTier: "all",
			PriceCents: 2800, SpiritJadePrice: 560, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesVisualWithParty: true, IconKey: "design-kit/factory-scene",
			Description: "满屏高颜值换皮主力：仙核化聚宝盆、钻阵化摇钱树、传送带化红绸运金带、弹幕化金元宝铜钱，房内一人装备全队共享视觉（0数值）。",
		},
		{
			SkuID: "map_skin_qingcheng_jade_set", Name: "青城青玉 · 全图仙阵视觉套装", Category: "map_skin_set", PlatformTier: "all",
			PriceCents: 2400, SpiritJadePrice: 480, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesVisualWithParty: true, IconKey: "design-kit/icon-turret",
			Description: "青玉八卦仙核、竹韵灵矿钻阵与青莲脉冲特效全图外观套件（0数值，支持全队视觉共享）。",
		},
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
			SkuID: "fx_party_firework", Name: "仙阵同乐烟花 · 全队喜庆特效礼盒", Category: "social_fx", PlatformTier: "all",
			PriceCents: 600, SpiritJadePrice: 80, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesVisualWithParty: true, IconKey: "design-kit/notice_icon",
			Description: "联机对局燃放全屏春节招财烟花，全队成员可领少量外观灵玉（设周上限防蹲点，0数值）。",
		},
		{
			SkuID: "bundle_spring_fortune_deluxe", Name: "新春纳财全图尊享组合礼盒（7折直购）", Category: "bundle", PlatformTier: "all",
			PriceCents: 3800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesVisualWithParty: true, IconKey: "design-kit/factory-scene",
			Description: "打包招财全图仙阵套装+财神皮肤+弹幕特效+房间共鸣主题+表情包，拒绝抽卡（0数值）。",
		},
		{
			SkuID: "pass_spirit_journey_permanent", Name: "永不过期通行证 · 第一卷《新春招财卷》", Category: "permanent_pass", PlatformTier: "all",
			PriceCents: 1800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false,
			PassVolumeID: "vol1_spring_fortune", IconKey: "design-kit/icon-research",
			Description: "永不下架、绝不赛季清零逼肝，随时切换激活卷自然打满 5 档春节外观（0数值）。",
		},
		{
			SkuID: "pass_vol2_qingcheng_permanent", Name: "永不过期通行证 · 第二卷《青城天工卷》", Category: "permanent_pass", PlatformTier: "all",
			PriceCents: 1800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false,
			PassVolumeID: "vol2_qingcheng_artisan", IconKey: "design-kit/icon-blueprint",
			Description: "永不下架复购货架第二卷：解锁青城青玉全图仙阵套装与机关工坊主题装饰（0数值）。",
		},
	}
}

func DefaultPassVolumes() []PassVolumeDef {
	return []PassVolumeDef{
		{
			VolumeID: "vol1_spring_fortune", Title: "第一卷 · 新春招财游历手札", SkuID: "pass_spirit_journey_permanent",
			Expires: false, Description: "永久有效、随时激活累积经验，含招财表情/头像框/战旗/弹幕特效与房间共鸣主题。",
			Tiers: []PassTierDef{
				{Tier: 1, RequiredXP: 50, RewardSkuID: "emote_spring_wealth_pack", RewardName: "恭喜发财联机表情包", CombatBonus: 0},
				{Tier: 2, RequiredXP: 150, RewardSkuID: "frame_jinchan_blessing", RewardName: "三足金蟾头像框", CombatBonus: 0},
				{Tier: 3, RequiredXP: 300, RewardSkuID: "banner_spring_couplet", RewardName: "天官赐福春联战旗", CombatBonus: 0},
				{Tier: 4, RequiredXP: 500, RewardSkuID: "vfx_golden_ingot_array", RewardName: "招财进宝法阵弹幕特效", CombatBonus: 0},
				{Tier: 5, RequiredXP: 800, RewardSkuID: "theme_spring_wealth_hall", RewardName: "聚宝迎春全队视觉共鸣主题", CombatBonus: 0},
			},
		},
		{
			VolumeID: "vol2_qingcheng_artisan", Title: "第二卷 · 青城天工游历手札", SkuID: "pass_vol2_qingcheng_permanent",
			Expires: false, Description: "永不下架第二卷，切换激活卷不清空第一卷进度，终档直领青城青玉全图仙阵套装。",
			Tiers: []PassTierDef{
				{Tier: 1, RequiredXP: 50, RewardSkuID: "banner_spring_couplet", RewardName: "青城仙阵入场战旗", CombatBonus: 0},
				{Tier: 2, RequiredXP: 160, RewardSkuID: "mvp_jubao_celebration", RewardName: "聚宝盆齐鸣 MVP 动作", CombatBonus: 0},
				{Tier: 3, RequiredXP: 320, RewardSkuID: "skin_caishen_qdao", RewardName: "招财财神建造灵偶皮肤", CombatBonus: 0},
				{Tier: 4, RequiredXP: 560, RewardSkuID: "map_skin_qingcheng_jade_set", RewardName: "青城青玉全图仙阵视觉套装", CombatBonus: 0},
			},
		},
	}
}

func DefaultPassTiers() []PassTierDef {
	return DefaultPassVolumes()[0].Tiers
}

// SeriesBundleDef supports Steam-style Complete-the-Set 8.5x discount on missing items only.
type SeriesBundleDef struct {
	SeriesID    string   `json:"series_id"`
	Name        string   `json:"name"`
	DiscountBps int      `json:"discount_bps"` // 8500 = 8.5折
	MemberSkus  []string `json:"member_skus"`
	CombatBonus int      `json:"combat_bonus"` // Always 0
}

func DefaultSeriesBundles() []SeriesBundleDef {
	return []SeriesBundleDef{
		{
			SeriesID:    "spring_wealth_series",
			Name:        "新春招财典藏合集（按缺口 8.5 折补齐）",
			DiscountBps: 8500,
			MemberSkus: []string{
				"map_skin_spring_wealth_set",
				"skin_caishen_qdao",
				"vfx_golden_ingot_array",
				"theme_spring_wealth_hall",
				"emote_spring_wealth_pack",
			},
			CombatBonus: 0,
		},
	}
}

// Validate enforces all four player-experience redlines and zero-P2W invariants at boot and test time.
func Validate(policy Policy, items []StoreItem, volumes []PassVolumeDef) error {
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
	for _, vol := range volumes {
		if vol.Expires {
			return fmt.Errorf("fairplay violation: pass volume %s cannot expire", vol.VolumeID)
		}
		for _, tr := range vol.Tiers {
			if tr.CombatBonus != 0 {
				return fmt.Errorf("fairplay violation: volume %s tier %d has non-zero combat_bonus=%d", vol.VolumeID, tr.Tier, tr.CombatBonus)
			}
		}
	}
	return nil
}
