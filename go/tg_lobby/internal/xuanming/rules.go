package xuanming

import (
	"fmt"
	"time"
)

// Shared UTC+8 Monday 05:00 game-week epoch borrowed from xuanming-server-mmo
// (1970-01-05 05:00:00 UTC+8 = 334,800,000 ms) so weekly rotations & rollover pools
// stay deterministic across all server nodes and clients without daily chores.
const (
	DayMs               int64 = 86_400_000
	WeekMs              int64 = 7 * DayMs
	FirstMonday05Utc8Ms int64 = 3*DayMs + 21*3_600_000 // 334,800,000

	RolloverWeeklyGrant   = 400
	RolloverMaxWeeks      = 4
	RolloverMaxPoolCap    = RolloverWeeklyGrant * RolloverMaxWeeks // 1,600
	FireworkWeeklyJadeCap = 300                                    // Anti-chore / anti-AFK weekly soft cap
	SeasonMaxPoints       = 12                                     // Light 12-point progression, no daily cap
	SeasonCycleDays       = 28                                     // 28 days per term in infinite 10-season loop
	MaxLoadoutPresets     = 7                                      // 7 free saved build presets
	MaxPartyPlayers       = 5                                      // Elastic 1..5 Wuxing co-op squad cap
)

// WeeklyWuxingAffix rotates every Monday 05:00 UTC+8 (1 Metal .. 5 Earth).
// Symmetric design: 1 positive build enabler + 1 readable tactical twist, 0 P2W.
type WeeklyWuxingAffix struct {
	ID             int    `json:"id"`
	Element        string `json:"element"`
	Name           string `json:"name"`
	PositiveEffect string `json:"positive_effect"`
	ChallengeTwist string `json:"challenge_twist"`
	Recommended    string `json:"recommended_build"`
	WeekStartMs    int64  `json:"week_start_ms"`
	NextRotateMs   int64  `json:"next_rotate_ms"`
}

var weeklyAffixCatalog = []WeeklyWuxingAffix{
	{
		ID: 1, Element: "金", Name: "金 · 锋芒破阵周",
		PositiveEffect: "炮塔击中破甲或低血敌军伤害 +18%",
		ChallengeTwist: "敌军入场获得 10% 金甲护盾",
		Recommended:    "紫霄雷阵 + 破阵锐印（破甲聚火）",
	},
	{
		ID: 2, Element: "木", Name: "木 · 灵脉涤尘周",
		PositiveEffect: "愈阵脉冲/青莲润生修复建筑时返还 +10 灵铜",
		ChallengeTwist: "偶数波次敌方首领获得缓慢自愈",
		Recommended:    "青莲润生 + 枯荣济印（续航清秽）",
	},
	{
		ID: 3, Element: "水", Name: "水 · 蓄势聚灵周",
		PositiveEffect: "聚灵阵枢联动射速 +15%，掌阵技能冷却 -15%",
		ChallengeTwist: "敌军行进速度 +10%",
		Recommended:    "玄镜催阵 + 聚息援印（快节奏阵枢流）",
	},
	{
		ID: 4, Element: "火", Name: "火 · 烈焰连携周",
		PositiveEffect: "双管塔与天火炮命中追加灼烧伤害",
		ChallengeTwist: "波次整备间隔缩短 15%",
		Recommended:    "离火焚阵 + 离火灼印（灼烧连携爆发）",
	},
	{
		ID: 5, Element: "土", Name: "土 · 守御反震周",
		PositiveEffect: "乾坤护盾吸伤反弹 15% 震荡伤害，玄铜墙耐久 +20%",
		ChallengeTwist: "敌方 Merui/Fortress 攻击力 +12%",
		Recommended:    "太清灵盾 + 固阵守印（铁壁反震防线）",
	},
}

func ResolveWeekStartMs(nowMs int64) int64 {
	if nowMs < FirstMonday05Utc8Ms {
		return FirstMonday05Utc8Ms
	}
	weeks := (nowMs - FirstMonday05Utc8Ms) / WeekMs
	return FirstMonday05Utc8Ms + weeks*WeekMs
}

func ResolveWeeklyAffix(nowMs int64) WeeklyWuxingAffix {
	ws := ResolveWeekStartMs(nowMs)
	weekIdx := (ws - FirstMonday05Utc8Ms) / WeekMs
	idx := int(weekIdx % int64(len(weeklyAffixCatalog)))
	if idx < 0 {
		idx = 0
	}
	a := weeklyAffixCatalog[idx]
	a.WeekStartMs = ws
	a.NextRotateMs = ws + WeekMs
	return a
}

// SeasonTheme defines one season in the 10-season infinite automatic rotation pool (S1..S10).
type SeasonTheme struct {
	SeasonID   int    `json:"season_id"`
	Name       string `json:"name"`
	HonorTitle string `json:"honor_title"`
	BadgeKey   string `json:"badge_key"`
	Focus      string `json:"focus"`
}

var TenSeasonPool = []SeasonTheme{
	{SeasonID: 1, Name: "S1 · 破阵之季", HonorTitle: "破阵宗师", BadgeKey: "design-kit/icon-turret", Focus: "破盾压制与双层弹幕破甲"},
	{SeasonID: 2, Name: "S2 · 玄脉之季", HonorTitle: "玄脉行者", BadgeKey: "design-kit/icon-drill", Focus: "灵脉产线加速与急救稳防"},
	{SeasonID: 3, Name: "S3 · 离火之季", HonorTitle: "离火尊者", BadgeKey: "design-kit/icon-furnace", Focus: "灼烧连携与天火重炮"},
	{SeasonID: 4, Name: "S4 · 青木之季", HonorTitle: "青木济世", BadgeKey: "design-kit/round_badge_taiji", Focus: "生生不息愈阵与长线续航"},
	{SeasonID: 5, Name: "S5 · 玄水之季", HonorTitle: "玄水清流", BadgeKey: "design-kit/icon-power", Focus: "聚灵降耗与控场节奏"},
	{SeasonID: 6, Name: "S6 · 厚土之季", HonorTitle: "厚土宗师", BadgeKey: "design-kit/icon-blueprint", Focus: "乾坤护盾铁壁固守"},
	{SeasonID: 7, Name: "S7 · 庚金之季", HonorTitle: "庚金剑首", BadgeKey: "design-kit/icon-play", Focus: "单点破核与首领斩杀"},
	{SeasonID: 8, Name: "S8 · 太阴之季", HonorTitle: "太阴巡夜", BadgeKey: "design-kit/round_badge_compass", Focus: "持续侵蚀与灵活避锋"},
	{SeasonID: 9, Name: "S9 · 天雷之季", HonorTitle: "天雷御使", BadgeKey: "design-kit/icon-network", Focus: "紫霄引雷阵枢连锁"},
	{SeasonID: 10, Name: "S10 · 混元之季", HonorTitle: "混元大宗", BadgeKey: "design-kit/icon-planet", Focus: "五行合流两仪均衡"},
}

type ActiveSeasonInfo struct {
	SeasonTerm     int         `json:"season_term"`
	CycleIndex     int         `json:"cycle_index"`
	ActiveSeasonID int         `json:"active_season_id"`
	Theme          SeasonTheme `json:"theme"`
	TermStartMs    int64       `json:"term_start_ms"`
	TermEndMs      int64       `json:"term_end_ms"`
	MaxPoints      int         `json:"max_points"`
}

// SeasonAnchorMs anchors Term 1 at 2026-12-01 00:00:00 UTC so 28-day terms roll deterministically forever.
var SeasonAnchorMs = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixMilli()

func ResolveActiveSeason(nowMs int64) ActiveSeasonInfo {
	periodMs := int64(SeasonCycleDays) * DayMs
	elapsed := int64(0)
	if nowMs > SeasonAnchorMs {
		elapsed = (nowMs - SeasonAnchorMs) / periodMs
	}
	poolLen := int64(len(TenSeasonPool))
	theme := TenSeasonPool[int(elapsed%poolLen)]
	startMs := SeasonAnchorMs + elapsed*periodMs
	return ActiveSeasonInfo{
		SeasonTerm:     int(elapsed) + 1,
		CycleIndex:     int(elapsed/poolLen) + 1,
		ActiveSeasonID: theme.SeasonID,
		Theme:          theme,
		TermStartMs:    startMs,
		TermEndMs:      startMs + periodMs,
		MaxPoints:      SeasonMaxPoints,
	}
}

// CommanderSkillDef & ArraySealDef implement xuanming's zero-P2W free seasonal skills + single-slot seal + resonance.
type CommanderSkillDef struct {
	SkillID     string `json:"skill_id"`
	Name        string `json:"name"`
	CooldownSec int    `json:"cooldown_sec"`
	Description string `json:"description"`
	CombatCost  int    `json:"combat_bonus"` // Always 0: free for every player
}

type ArraySealDef struct {
	SealID           string `json:"seal_id"`
	Name             string `json:"name"`
	ResonanceSkillID string `json:"resonance_skill_id"`
	EffectDesc       string `json:"effect_desc"`
	ResonanceDesc    string `json:"resonance_desc"`
	CombatBonus      int    `json:"combat_bonus"` // Always 0: free 4-choose-1, no upgrade/reforge
}

func FreeCommanderSkills() []CommanderSkillDef {
	return []CommanderSkillDef{
		{SkillID: "skill_pozhen_leizhen", Name: "紫霄雷阵", CooldownSec: 18, Description: "【金】召雷打击范围 6.5 格敌军并附加 6 秒破甲易伤（免费全开）", CombatCost: 0},
		{SkillID: "skill_qinglian_runsheng", Name: "青莲润生", CooldownSec: 20, Description: "【木】大范围修复 6.5 格内受损防线与仙核耐久（免费全开）", CombatCost: 0},
		{SkillID: "skill_xuanjing_yufa", Name: "玄镜催阵", CooldownSec: 24, Description: "【水】令全场钻阵与炮塔进入 8 秒灵脉共振加速（免费全开）", CombatCost: 0},
		{SkillID: "skill_lihuo_fenzhen", Name: "离火焚阵", CooldownSec: 19, Description: "【火】引动离火灼烧范围 6.5 格敌军并持续焚甲（免费全开）", CombatCost: 0},
		{SkillID: "skill_taiping_lingdun", Name: "太清灵盾", CooldownSec: 22, Description: "【土】为仙核与防线施加独立临时护盾（免费全开）", CombatCost: 0},
	}
}

func FreeArraySeals() []ArraySealDef {
	return []ArraySealDef{
		{SealID: "seal_pozhen_rui", Name: "破阵锐印", ResonanceSkillID: "skill_pozhen_leizhen", EffectDesc: "【金】炮塔击中破甲目标额外削盾", ResonanceDesc: "搭配「紫霄雷阵」触发技印共鸣：冷却返还 30%", CombatBonus: 0},
		{SealID: "seal_kudong_ji", Name: "枯荣济印", ResonanceSkillID: "skill_qinglian_runsheng", EffectDesc: "【木】低血建筑(≤40%)受疗提升 20%", ResonanceDesc: "搭配「青莲润生」触发技印共鸣：冷却缩短 25%", CombatBonus: 0},
		{SealID: "seal_juxi_yuan", Name: "聚息援印", ResonanceSkillID: "skill_xuanjing_yufa", EffectDesc: "【水】钻阵采集额外加快技能回转", ResonanceDesc: "搭配「玄镜催阵」触发技印共鸣：额外产出 +15 灵铜", CombatBonus: 0},
		{SealID: "seal_lihuo_zhuo", Name: "离火灼印", ResonanceSkillID: "skill_lihuo_fenzhen", EffectDesc: "【火】命中灼烧敌军触发火焰溅射", ResonanceDesc: "搭配「离火焚阵」触发技印共鸣：灼烧翻倍并追加爆裂伤害", CombatBonus: 0},
		{SealID: "seal_guzhen_shou", Name: "固阵守印", ResonanceSkillID: "skill_taiping_lingdun", EffectDesc: "【土】前 2 波建筑受击轻度减伤", ResonanceDesc: "搭配「太清灵盾」触发技印共鸣：护盾量 +15%", CombatBonus: 0},
	}
}

// RolloverPoolState implements xuanming's anti-chore 4-week rollover cap (clock-rollback safe).
type RolloverPoolState struct {
	WeekStartMs int64 `json:"week_start_ms"`
	PoolCap     int   `json:"pool_cap"`
	Used        int   `json:"used"`
}

func AdvanceRolloverPool(prev RolloverPoolState, nowMs int64) RolloverPoolState {
	curWeek := ResolveWeekStartMs(nowMs)
	if prev.WeekStartMs == 0 {
		return RolloverPoolState{WeekStartMs: curWeek, PoolCap: RolloverWeeklyGrant, Used: 0}
	}
	// Clock rollback guard: never reset or double-grant when curWeek < prev.WeekStartMs
	if curWeek <= prev.WeekStartMs {
		return prev
	}
	weeksElapsed := int((curWeek - prev.WeekStartMs) / WeekMs)
	if weeksElapsed < 1 {
		weeksElapsed = 1
	}
	if weeksElapsed > RolloverMaxWeeks {
		weeksElapsed = RolloverMaxWeeks
	}
	carry := prev.PoolCap - prev.Used
	if carry < 0 {
		carry = 0
	}
	newCap := carry + weeksElapsed*RolloverWeeklyGrant
	if newCap > RolloverMaxPoolCap {
		newCap = RolloverMaxPoolCap
	}
	return RolloverPoolState{WeekStartMs: curWeek, PoolCap: newCap, Used: 0}
}

// BuildLoadoutPreset holds one of the 7 free saved build presets (skills + seal + blueprint).
type BuildLoadoutPreset struct {
	Slot        int    `json:"slot"` // 1..7
	Name        string `json:"name"`
	Skill1ID    string `json:"skill_1_id"`
	Skill2ID    string `json:"skill_2_id"`
	SealID      string `json:"seal_id"`
	BlueprintID string `json:"blueprint_id"`
}

func DefaultLoadoutPresets() []BuildLoadoutPreset {
	return []BuildLoadoutPreset{
		{Slot: 1, Name: "破阵雷霆默认套", Skill1ID: "skill_pozhen_leizhen", Skill2ID: "skill_taiping_lingdun", SealID: "seal_pozhen_rui", BlueprintID: "twin_duo_bunker"},
		{Slot: 2, Name: "铁壁愈阵守护套", Skill1ID: "skill_taiping_lingdun", Skill2ID: "skill_qinglian_runsheng", SealID: "seal_guzhen_shou", BlueprintID: "regen_bastion"},
		{Slot: 3, Name: "灵脉极速采矿套", Skill1ID: "skill_xuanjing_yufa", Skill2ID: "skill_pozhen_leizhen", SealID: "seal_juxi_yuan", BlueprintID: "drill_supply_line"},
		{Slot: 4, Name: "离火灼阵爆发套", Skill1ID: "skill_lihuo_fenzhen", Skill2ID: "skill_xuanjing_yufa", SealID: "seal_lihuo_zhuo", BlueprintID: "twin_duo_bunker"},
	}
}

func ValidateLoadout(p BuildLoadoutPreset) error {
	return ValidateLoadoutForCap(p, MaxLoadoutPresets)
}

func ValidateLoadoutForCap(p BuildLoadoutPreset, maxSlots int) error {
	if maxSlots < MaxLoadoutPresets {
		maxSlots = MaxLoadoutPresets
	}
	if p.Slot < 1 || p.Slot > maxSlots {
		return fmt.Errorf("preset slot must be 1..%d", maxSlots)
	}
	if p.Skill1ID == "" || p.Skill2ID == "" || p.Skill1ID == p.Skill2ID {
		return fmt.Errorf("loadout requires 2 distinct free commander skills")
	}
	if p.SealID == "" {
		return fmt.Errorf("loadout requires 1 free array seal")
	}
	return nil
}
