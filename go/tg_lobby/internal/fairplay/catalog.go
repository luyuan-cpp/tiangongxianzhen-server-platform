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
	Category                 string `json:"category"` // dlc | supporter_dlc | coop_4pack | coop_5pack | ad_free_card | light_card | map_skin_set | skin | vfx_skin | core_sigil | card_bg | banner | mvp_pose | frame | title | bubble | emote_pack | room_theme | social_fx | slot_expand | bundle | permanent_pass
	PlatformTier             string `json:"platform_tier"` // pc_console | minigame_web | all
	PriceCents               int    `json:"price_cents"`
	SpiritJadePrice          int    `json:"spirit_jade_price"`
	CombatBonus              int    `json:"combat_bonus"` // HARD INVARIANT: ALWAYS 0
	IsGacha                  bool   `json:"is_gacha"`     // HARD INVARIANT: ALWAYS false
	Expires                  bool   `json:"expires"`      // HARD INVARIANT: ALWAYS false (no FOMO shelf/permanent loss)
	SharesVisualWithParty    bool   `json:"shares_visual_with_party"`
	SharesDlcAccessWithParty bool   `json:"shares_dlc_access_with_party"`
	Giftable                 bool   `json:"giftable"`
	BundleSeats              int    `json:"bundle_seats"`
	PerkDurationDays         int    `json:"perk_duration_days"` // >0 for 30d/90d Light Card convenience plans (zero daily chores)
	VaultSlotDelta           int    `json:"vault_slot_delta"`   // >0 for optional blueprint vault slot expansion
	MaxPurchases             int    `json:"max_purchases"`      // 0 = unlimited/single unlock; >0 = lifetime cap
	MapID                    string `json:"map_id"`
	PassVolumeID             string `json:"pass_volume_id"`
	IconKey                  string `json:"icon_key"`
	Description              string `json:"description"`
}

type PassTierDef struct {
	Tier           int    `json:"tier"`
	RequiredXP     int    `json:"required_xp"`
	FreeRewardJade int    `json:"free_reward_jade"`
	FreeRewardName string `json:"free_reward_name"`
	RewardSkuID    string `json:"reward_sku_id"`
	RewardName     string `json:"reward_name"`
	CombatBonus    int    `json:"combat_bonus"` // HARD INVARIANT: ALWAYS 0
}

type PassVolumeDef struct {
	VolumeID    string        `json:"volume_id"`
	Title       string        `json:"title"`
	SkuID       string        `json:"sku_id"`
	Expires     bool          `json:"expires"` // HARD INVARIANT: ALWAYS false (permanent shelf)
	Description string        `json:"description"`
	Tiers       []PassTierDef `json:"tiers"`
}

// FestivalOfferDef implements Xuanming Spirit Shop V2 scheduled offers & deterministic choose-one boxes (zero gacha).
type FestivalOfferDef struct {
	OfferID            string   `json:"offer_id"`
	Name               string   `json:"name"`
	Description        string   `json:"description"`
	PlatformTier       string   `json:"platform_tier"` // pc_console | minigame_web | all
	GrantMode          string   `json:"grant_mode"`    // all | choose_one
	PriceCents         int      `json:"price_cents"`
	OriginalPriceCents int      `json:"original_price_cents"` // Strike-through reference (> PriceCents)
	LifetimeLimit      int      `json:"lifetime_limit"`
	StartTimeMs        int64    `json:"start_time_ms"` // 0 = immediate
	EndTimeMs          int64    `json:"end_time_ms"`   // 0 = permanent until paused
	CandidateSkus      []string `json:"candidate_skus"`
	CombatBonus        int      `json:"combat_bonus"` // HARD INVARIANT: ALWAYS 0
	IsGacha            bool     `json:"is_gacha"`     // HARD INVARIANT: ALWAYS false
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
		{
			SkuID: "dlc_founder_supporter_pack", Name: "天工创始支持者典藏包 DLC（90天轻享+限定阵纹底纹）", Category: "supporter_dlc", PlatformTier: "pc_console",
			PriceCents: 4800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false, PerkDurationDays: 90,
			IconKey: "design-kit/round_badge_taiji", Description: "面向 Steam/PC 创始支持者：直赠 90 天仙途季享礼遇 + 青城星宿仙核阵纹 + 金箔春联战报底纹 + 招财表情包（0数值）。",
		},
		{
			SkuID: "dlc_artbook_ost", Name: "天工仙阵 · 电子设定集与道家国风原声带 DLC", Category: "dlc", PlatformTier: "pc_console",
			PriceCents: 1800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false,
			IconKey: "design-kit/icon-research", Description: "纯局外数字画册与春节道家原声音乐，零游戏内数值加成。",
		},

		// Tier 2: Minigame & Web Voluntary-Ad Companion (One-time Permanent Ad-Free Card)
		{
			SkuID: "ad_free_forever_card", Name: "永久免广告特权卡", Category: "ad_free_card", PlatformTier: "minigame_web",
			PriceCents: 1200, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false,
			IconKey: "design-kit/round_badge_taiji", Description: "一次性买断，永久跳过所有自愿激励视频（奇遇重随/双倍灵玉/全图皮肤试用）秒领奖励，绝不弹强制插屏。",
		},

		// Tier 3: Cross-Platform Zero-Chore Light Cards, Flagship Map Skins, Showcase Cosmetics, Social FX, Vault Expand & 4-Volume Permanent Passes
		{
			SkuID: "light_card_30d", Name: "仙途轻享礼遇 · 30天（零打卡·周3次随心试穿+5蓝图槽）", Category: "light_card", PlatformTier: "all",
			PriceCents: 1800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false, PerkDurationDays: 30,
			IconKey: "design-kit/round_badge_compass", Description: "绝不发每日登录打卡灵玉！开卡直赠纪念排面，生效期每周 3 次未拥有全图皮肤单局随心试穿 + 额外 5 个云蓝图槽（叠加上限180天，0数值）。",
		},
		{
			SkuID: "light_card_90d", Name: "仙途季享礼遇 · 90天（省¥6·零打卡）", Category: "light_card", PlatformTier: "all",
			PriceCents: 4800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false, PerkDurationDays: 90,
			IconKey: "design-kit/round_badge_taiji", Description: "90 天高性价比轻享季卡：开卡直赠招财太极仙核阵纹 + 生效期周 3 次随心试穿 + 5 云蓝图槽（叠加上限180天，0数值）。",
		},
		{
			SkuID: "map_skin_spring_wealth_set", Name: "招财进宝 · 全图仙阵视觉套装（仙核/钻阵/传送带/弹幕）", Category: "map_skin_set", PlatformTier: "all",
			PriceCents: 2800, SpiritJadePrice: 560, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesVisualWithParty: true, Giftable: true, IconKey: "design-kit/factory-scene",
			Description: "满屏高颜值换皮主力：仙核化聚宝盆、钻阵化摇钱树、传送带化红绸运金带、弹幕化金元宝铜钱，房内一人装备全队共享视觉（0数值）。",
		},
		{
			SkuID: "map_skin_qingcheng_jade_set", Name: "青城青玉 · 全图仙阵视觉套装", Category: "map_skin_set", PlatformTier: "all",
			PriceCents: 2400, SpiritJadePrice: 480, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesVisualWithParty: true, Giftable: true, IconKey: "design-kit/icon-turret",
			Description: "青玉八卦仙核、竹韵灵矿钻阵与青莲脉冲特效全图外观套件（0数值，支持全队视觉共享）。",
		},
		{
			SkuID: "map_skin_xuanshui_vein_set", Name: "玄水灵脉 · 全图仙阵视觉套装", Category: "map_skin_set", PlatformTier: "all",
			PriceCents: 2400, SpiritJadePrice: 480, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesVisualWithParty: true, Giftable: true, IconKey: "design-kit/icon-power",
			Description: "沧澜碧水灵脉带、玄镜聚灵阵枢与碧莲水波弹幕全图换皮（0数值，全队视觉共享）。",
		},
		{
			SkuID: "map_skin_lihuo_furnace_set", Name: "离火丹炉 · 全图仙阵视觉套装", Category: "map_skin_set", PlatformTier: "all",
			PriceCents: 2400, SpiritJadePrice: 480, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesVisualWithParty: true, Giftable: true, IconKey: "design-kit/icon-furnace",
			Description: "朱雀丹炉仙核、红莲炼器台与赤焰流光弹幕全图换皮（0数值，全队视觉共享）。",
		},
		{
			SkuID: "skin_caishen_qdao", Name: "招财财神 · 道家Q版建造灵偶皮肤", Category: "skin", PlatformTier: "all",
			PriceCents: 1800, SpiritJadePrice: 360, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			IconKey: "design-kit/icon-drone", Description: "明码标价直购，金元宝财神道袍外观（0数值加成）。",
		},
		{
			SkuID: "vfx_golden_ingot_array", Name: "招财进宝 · 法阵弹幕特效皮肤", Category: "vfx_skin", PlatformTier: "all",
			PriceCents: 1200, SpiritJadePrice: 240, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			IconKey: "design-kit/icon-turret", Description: "替换炮塔光环与仙阵脉冲为春节福字金元宝特效（纯视觉，0数值）。",
		},
		{
			SkuID: "sigil_taiji_fortune", Name: "招财太极 · 仙核底座阵纹", Category: "core_sigil", PlatformTier: "all",
			PriceCents: 600, SpiritJadePrice: 120, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			IconKey: "design-kit/round_badge_taiji", Description: "高曝光仙核脚底八卦金纹光阵，全队联机与结算可见（纯视觉，0数值）。",
		},
		{
			SkuID: "sigil_qingcheng_star", Name: "青城星宿 · 仙核底座阵纹", Category: "core_sigil", PlatformTier: "all",
			PriceCents: 800, SpiritJadePrice: 160, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			IconKey: "design-kit/round_badge_compass", Description: "青玉北斗星阵脚底光环，建筑排面拉满（纯视觉，0数值）。",
		},
		{
			SkuID: "sigil_xuanshui_lotus", Name: "玄水碧莲 · 仙核底座阵纹", Category: "core_sigil", PlatformTier: "all",
			PriceCents: 800, SpiritJadePrice: 160, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			IconKey: "design-kit/icon-power", Description: "水波青莲底座阵纹（纯视觉，0数值）。",
		},
		{
			SkuID: "sigil_lihuo_vermilion", Name: "离火朱雀 · 仙核底座阵纹", Category: "core_sigil", PlatformTier: "all",
			PriceCents: 800, SpiritJadePrice: 160, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			IconKey: "design-kit/icon-furnace", Description: "朱雀焚天底座阵纹（纯视觉，0数值）。",
		},
		{
			SkuID: "card_bg_spring_gold", Name: "金箔春联 · 战报与阵图分享卡底纹", Category: "card_bg", PlatformTier: "all",
			PriceCents: 600, SpiritJadePrice: 120, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			IconKey: "design-kit/title_plate", Description: "结算名片、阵图分享卡片与联机房间专属金箔红绸底纹（0数值）。",
		},
		{
			SkuID: "card_bg_qingcheng_ink", Name: "青玉山河 · 战报与阵图分享卡底纹", Category: "card_bg", PlatformTier: "all",
			PriceCents: 600, SpiritJadePrice: 120, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			IconKey: "design-kit/window_frame", Description: "青城仙山宣纸青玉战报与阵图名片底纹（0数值）。",
		},
		{
			SkuID: "theme_spring_wealth_hall", Name: "聚宝迎春 · 开黑房间全队视觉共鸣主题", Category: "room_theme", PlatformTier: "all",
			PriceCents: 2400, SpiritJadePrice: 480, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesVisualWithParty: true, Giftable: true, IconKey: "design-kit/round_badge_compass",
			Description: "房内任意一名队友拥有即可全队共享红灯笼春联招财仙阵氛围（0战斗数值，支持赠礼好友）。",
		},
		{
			SkuID: "banner_spring_couplet", Name: "天官赐福 · 春联入场战旗", Category: "banner", PlatformTier: "all",
			PriceCents: 600, SpiritJadePrice: 120, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			IconKey: "design-kit/title_plate", Description: "联机开局展示春联横批入场战旗（0数值）。",
		},
		{
			SkuID: "mvp_jubao_celebration", Name: "聚宝盆齐鸣 · 结算 MVP 动作", Category: "mvp_pose", PlatformTier: "all",
			PriceCents: 800, SpiritJadePrice: 160, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			IconKey: "design-kit/icon-play", Description: "对局结算展示道家Q版锦鲤金蟾庆贺动作（0数值）。",
		},
		{
			SkuID: "frame_jinchan_blessing", Name: "三足金蟾头像框 + 称号", Category: "frame", PlatformTier: "all",
			PriceCents: 600, SpiritJadePrice: 120, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			IconKey: "design-kit/notice_icon", Description: "招财金蟾头像框与「天工纳财客」称号（0数值）。",
		},
		{
			SkuID: "emote_spring_wealth_pack", Name: "恭喜发财 · 联机快捷表情与聊天气泡包", Category: "emote_pack", PlatformTier: "all",
			PriceCents: 600, SpiritJadePrice: 100, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			IconKey: "design-kit/icon-network", Description: "含 8 枚春节招财道家Q版局内快捷表情与红灯笼气泡（0数值）。",
		},
		{
			SkuID: "fx_sky_lantern", Name: "天工祈福灵灯 · 全队同乐特效", Category: "social_fx", PlatformTier: "all",
			PriceCents: 200, SpiritJadePrice: 40, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesVisualWithParty: true, IconKey: "design-kit/notice_icon",
			Description: "轻消费社交氛围耗材：房内放飞祈福孔明灵灯，全队同乐领灵玉（共享300/周软顶防蹲点，0数值）。",
		},
		{
			SkuID: "fx_party_firework", Name: "仙阵同乐烟花 · 全队喜庆特效礼盒", Category: "social_fx", PlatformTier: "all",
			PriceCents: 600, SpiritJadePrice: 80, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesVisualWithParty: true, IconKey: "design-kit/notice_icon",
			Description: "联机对局燃放全屏春节招财烟花，全队成员可领少量外观灵玉（设周上限防蹲点，0数值）。",
		},
		{
			SkuID: "fx_tea_banquet", Name: "聚宝迎春仙茶席 · 全队庆功盛宴特效", Category: "social_fx", PlatformTier: "all",
			PriceCents: 1200, SpiritJadePrice: 180, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesVisualWithParty: true, IconKey: "design-kit/factory-scene",
			Description: "高规格开黑庆功仙茶席：全屏灯笼彩绸演出，全队共享外观灵玉小礼（共享300/周软顶，0数值）。",
		},
		{
			SkuID: "expand_blueprint_vault_5", Name: "天工蓝图秘匣扩容（永久 +5 云收藏位）", Category: "slot_expand", PlatformTier: "all",
			PriceCents: 600, SpiritJadePrice: 120, CombatBonus: 0, IsGacha: false, Expires: false,
			VaultSlotDelta: 5, MaxPurchases: 4, IconKey: "design-kit/icon-blueprint",
			Description: "免费 7 套流派蓝图槽已完全够用；重度建筑党可按需扩至最多 27 套收藏位（纯整理便利，0战斗数值）。",
		},
		{
			SkuID: "bundle_spring_fortune_deluxe", Name: "新春纳财全图尊享组合礼盒（7折直购）", Category: "bundle", PlatformTier: "all",
			PriceCents: 3800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false,
			SharesVisualWithParty: true, IconKey: "design-kit/factory-scene",
			Description: "打包招财全图仙阵套装+财神皮肤+弹幕特效+房间共鸣主题+表情包，拒绝抽卡（0数值）。",
		},
		{
			SkuID: "pass_spirit_journey_permanent", Name: "永不过期通行证 · 第一卷《新春招财卷》", Category: "permanent_pass", PlatformTier: "all",
			PriceCents: 1800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			PassVolumeID: "vol1_spring_fortune", IconKey: "design-kit/icon-research",
			Description: "先玩后买、永不下架、绝不赛季清零逼肝，随时切换激活卷自然打满 5 档春节典藏外观（0数值）。",
		},
		{
			SkuID: "pass_vol2_qingcheng_permanent", Name: "永不过期通行证 · 第二卷《青城天工卷》", Category: "permanent_pass", PlatformTier: "all",
			PriceCents: 1800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			PassVolumeID: "vol2_qingcheng_artisan", IconKey: "design-kit/icon-blueprint",
			Description: "永不下架复购货架第二卷：解锁青城青玉全图仙阵套装与机关工坊主题装饰（0数值）。",
		},
		{
			SkuID: "pass_vol3_xuanshui_permanent", Name: "永不过期通行证 · 第三卷《玄水灵脉卷》", Category: "permanent_pass", PlatformTier: "all",
			PriceCents: 1800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			PassVolumeID: "vol3_xuanshui_vein", IconKey: "design-kit/icon-power",
			Description: "永不下架复购货架第三卷：解锁玄水碧莲阵纹、青玉山河底纹与玄水灵脉全图套装（0数值）。",
		},
		{
			SkuID: "pass_vol4_lihuo_permanent", Name: "永不过期通行证 · 第四卷《离火丹炉卷》", Category: "permanent_pass", PlatformTier: "all",
			PriceCents: 1800, SpiritJadePrice: 0, CombatBonus: 0, IsGacha: false, Expires: false, Giftable: true,
			PassVolumeID: "vol4_lihuo_furnace", IconKey: "design-kit/icon-furnace",
			Description: "永不下架复购货架第四卷：解锁离火朱雀阵纹、金箔春联底纹与离火丹炉全图套装（0数值）。",
		},
	}
}

func DefaultPassVolumes() []PassVolumeDef {
	return []PassVolumeDef{
		{
			VolumeID: "vol1_spring_fortune", Title: "第一卷 · 新春招财游历手札", SkuID: "pass_spirit_journey_permanent",
			Expires: false, Description: "先玩后买、永久有效、双轨奖励（免费轨人人领灵玉，¥18典藏轨一键全领春节外观，绝不清零）。",
			Tiers: []PassTierDef{
				{Tier: 1, RequiredXP: 50, FreeRewardJade: 40, FreeRewardName: "免费外观灵玉 ×40", RewardSkuID: "emote_spring_wealth_pack", RewardName: "恭喜发财联机表情包", CombatBonus: 0},
				{Tier: 2, RequiredXP: 150, FreeRewardJade: 50, FreeRewardName: "免费外观灵玉 ×50", RewardSkuID: "frame_jinchan_blessing", RewardName: "三足金蟾头像框", CombatBonus: 0},
				{Tier: 3, RequiredXP: 300, FreeRewardJade: 60, FreeRewardName: "免费外观灵玉 ×60", RewardSkuID: "banner_spring_couplet", RewardName: "天官赐福春联战旗", CombatBonus: 0},
				{Tier: 4, RequiredXP: 500, FreeRewardJade: 80, FreeRewardName: "免费外观灵玉 ×80", RewardSkuID: "vfx_golden_ingot_array", RewardName: "招财进宝法阵弹幕特效", CombatBonus: 0},
				{Tier: 5, RequiredXP: 800, FreeRewardJade: 100, FreeRewardName: "免费外观灵玉 ×100", RewardSkuID: "theme_spring_wealth_hall", RewardName: "聚宝迎春全队视觉共鸣主题", CombatBonus: 0},
			},
		},
		{
			VolumeID: "vol2_qingcheng_artisan", Title: "第二卷 · 青城天工游历手札", SkuID: "pass_vol2_qingcheng_permanent",
			Expires: false, Description: "永不下架第二卷，满卷自动顺延防浪费 XP，终档典藏直领青城青玉全图仙阵视觉套装。",
			Tiers: []PassTierDef{
				{Tier: 1, RequiredXP: 50, FreeRewardJade: 40, FreeRewardName: "免费外观灵玉 ×40", RewardSkuID: "card_bg_qingcheng_ink", RewardName: "青玉山河分享卡底纹", CombatBonus: 0},
				{Tier: 2, RequiredXP: 160, FreeRewardJade: 50, FreeRewardName: "免费外观灵玉 ×50", RewardSkuID: "sigil_qingcheng_star", RewardName: "青城星宿仙核阵纹", CombatBonus: 0},
				{Tier: 3, RequiredXP: 320, FreeRewardJade: 60, FreeRewardName: "免费外观灵玉 ×60", RewardSkuID: "mvp_jubao_celebration", RewardName: "聚宝盆齐鸣 MVP 动作", CombatBonus: 0},
				{Tier: 4, RequiredXP: 560, FreeRewardJade: 100, FreeRewardName: "免费外观灵玉 ×100", RewardSkuID: "map_skin_qingcheng_jade_set", RewardName: "青城青玉全图仙阵视觉套装", CombatBonus: 0},
			},
		},
		{
			VolumeID: "vol3_xuanshui_vein", Title: "第三卷 · 玄水灵脉游历手札", SkuID: "pass_vol3_xuanshui_permanent",
			Expires: false, Description: "永不下架第三卷，打满先看全亮奖励再自愿解锁，终档直领玄水灵脉全图视觉套装。",
			Tiers: []PassTierDef{
				{Tier: 1, RequiredXP: 50, FreeRewardJade: 40, FreeRewardName: "免费外观灵玉 ×40", RewardSkuID: "sigil_xuanshui_lotus", RewardName: "玄水碧莲仙核阵纹", CombatBonus: 0},
				{Tier: 2, RequiredXP: 180, FreeRewardJade: 60, FreeRewardName: "免费外观灵玉 ×60", RewardSkuID: "card_bg_qingcheng_ink", RewardName: "青玉山河分享卡底纹", CombatBonus: 0},
				{Tier: 3, RequiredXP: 360, FreeRewardJade: 80, FreeRewardName: "免费外观灵玉 ×80", RewardSkuID: "banner_spring_couplet", RewardName: "天官赐福春联战旗", CombatBonus: 0},
				{Tier: 4, RequiredXP: 600, FreeRewardJade: 100, FreeRewardName: "免费外观灵玉 ×100", RewardSkuID: "map_skin_xuanshui_vein_set", RewardName: "玄水灵脉全图仙阵视觉套装", CombatBonus: 0},
			},
		},
		{
			VolumeID: "vol4_lihuo_furnace", Title: "第四卷 · 离火丹炉游历手札", SkuID: "pass_vol4_lihuo_permanent",
			Expires: false, Description: "永不下架第四卷，离火丹炉主题视觉与朱雀阵纹，绝不过期、随时回来接着攒 XP。",
			Tiers: []PassTierDef{
				{Tier: 1, RequiredXP: 50, FreeRewardJade: 40, FreeRewardName: "免费外观灵玉 ×40", RewardSkuID: "sigil_lihuo_vermilion", RewardName: "离火朱雀仙核阵纹", CombatBonus: 0},
				{Tier: 2, RequiredXP: 180, FreeRewardJade: 60, FreeRewardName: "免费外观灵玉 ×60", RewardSkuID: "card_bg_spring_gold", RewardName: "金箔春联分享卡底纹", CombatBonus: 0},
				{Tier: 3, RequiredXP: 360, FreeRewardJade: 80, FreeRewardName: "免费外观灵玉 ×80", RewardSkuID: "skin_caishen_qdao", RewardName: "招财财神建造灵偶皮肤", CombatBonus: 0},
				{Tier: 4, RequiredXP: 600, FreeRewardJade: 100, FreeRewardName: "免费外观灵玉 ×100", RewardSkuID: "map_skin_lihuo_furnace_set", RewardName: "离火丹炉全图仙阵视觉套装", CombatBonus: 0},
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
		{
			SeriesID:    "qingcheng_artisan_series",
			Name:        "青城天工排面合集（按缺口 8.5 折补齐）",
			DiscountBps: 8500,
			MemberSkus: []string{
				"map_skin_qingcheng_jade_set",
				"sigil_qingcheng_star",
				"card_bg_qingcheng_ink",
				"mvp_jubao_celebration",
			},
			CombatBonus: 0,
		},
	}
}

func DefaultFestivalOffers() []FestivalOfferDef {
	return []FestivalOfferDef{
		{
			OfferID:            "fest_spring_choose_one",
			Name:               "新春秘宝自选匣（四选一·零抽卡）",
			Description:        "从 4 款高颜值纯外观中亲自任选 1 款直接入柜，不塞凑数废品、拒绝随机抽奖（限购2份，0数值）。",
			PlatformTier:       "all",
			GrantMode:          "choose_one",
			PriceCents:         1200,
			OriginalPriceCents: 1800,
			LifetimeLimit:      2,
			StartTimeMs:        0,
			EndTimeMs:          0,
			CandidateSkus: []string{
				"skin_caishen_qdao",
				"vfx_golden_ingot_array",
				"sigil_taiji_fortune",
				"card_bg_spring_gold",
			},
			CombatBonus: 0,
			IsGacha:     false,
		},
		{
			OfferID:            "fest_spring_four_blessings",
			Name:               "新春四喜纪念大礼盒（4合1·6.4折）",
			Description:        "一次打包财神皮肤 + 金元宝弹幕 + 招财太极仙核阵纹 + 金箔春联战报底纹（限购1份，0数值）。",
			PlatformTier:       "all",
			GrantMode:          "all",
			PriceCents:         2800,
			OriginalPriceCents: 4400,
			LifetimeLimit:      1,
			StartTimeMs:        0,
			EndTimeMs:          0,
			CandidateSkus: []string{
				"skin_caishen_qdao",
				"vfx_golden_ingot_array",
				"sigil_taiji_fortune",
				"card_bg_spring_gold",
			},
			CombatBonus: 0,
			IsGacha:     false,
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

// ValidateOffers enforces Xuanming V2 scheduled/choose-one offer redlines (zero gacha, honest strike-through, valid windows).
func ValidateOffers(offers []FestivalOfferDef, catalogByID map[string]StoreItem) error {
	for _, o := range offers {
		if o.CombatBonus != 0 {
			return fmt.Errorf("fairplay violation: offer %s has non-zero combat_bonus=%d", o.OfferID, o.CombatBonus)
		}
		if o.IsGacha {
			return fmt.Errorf("fairplay violation: offer %s enables gacha", o.OfferID)
		}
		if o.PriceCents <= 0 {
			return fmt.Errorf("invalid offer %s price_cents=%d", o.OfferID, o.PriceCents)
		}
		if o.OriginalPriceCents > 0 && o.OriginalPriceCents <= o.PriceCents {
			return fmt.Errorf("invalid strike-through original_price_cents=%d <= price_cents=%d for offer %s", o.OriginalPriceCents, o.PriceCents, o.OfferID)
		}
		if o.StartTimeMs > 0 && o.EndTimeMs > 0 && o.EndTimeMs <= o.StartTimeMs {
			return fmt.Errorf("invalid offer %s sale window", o.OfferID)
		}
		if o.GrantMode == "choose_one" && len(o.CandidateSkus) < 2 {
			return fmt.Errorf("choose_one offer %s requires >= 2 candidate skus", o.OfferID)
		}
		if o.GrantMode != "all" && o.GrantMode != "choose_one" {
			return fmt.Errorf("invalid offer %s grant_mode=%s", o.OfferID, o.GrantMode)
		}
		for _, skuID := range o.CandidateSkus {
			if _, ok := catalogByID[skuID]; !ok {
				return fmt.Errorf("offer %s references unknown sku %s", o.OfferID, skuID)
			}
		}
	}
	return nil
}
