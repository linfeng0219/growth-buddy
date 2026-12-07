package com.growthbuddy.child

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ChallengeModelsTest {

    @Test
    fun parsesChallengesBoardAndRewardSummary() {
        val raw = JSONObject(
            """
            {
              "equipped_badge_id": "cc_2",
              "available": [
                {
                  "challenge_id": "ch_1",
                  "task_id": "t_read",
                  "task_label": "阅读15分钟",
                  "title": "连续7天阅读",
                  "target_days": 7,
                  "badge_name": "故事小书虫",
                  "badge_emoji": "📖",
                  "bonus_xp": 5,
                  "bonus_coupons": 1,
                  "status": "available",
                  "today_checked": true
                }
              ],
              "active": [
                {
                  "id": "cc_1",
                  "challenge_id": "ch_2",
                  "task_id": "t_rope",
                  "task_label": "跳绳",
                  "title": "跳绳7天挑战",
                  "target_days": 7,
                  "badge_name": "活力小飞侠",
                  "badge_emoji": "⚡",
                  "status": "active",
                  "current_streak": 3,
                  "today_checked": true
                }
              ],
              "badges": [
                {
                  "id": "cc_2",
                  "challenge_id": "ch_3",
                  "task_id": "t_math",
                  "task_label": "口算",
                  "title": "口算达人",
                  "target_days": 5,
                  "badge_name": "神算小天才",
                  "badge_emoji": "🔢",
                  "status": "completed",
                  "completed_date": "2026-12-07",
                  "equipped": true
                }
              ]
            }
            """.trimIndent()
        )
        val board = ChallengeMeta.parseChallengesBoard(raw)
        assertEquals(1, board.available.size)
        assertEquals(1, board.active.size)
        assertEquals(1, board.badges.size)
        assertEquals("story" != "read", board.available[0].todayChecked)
        assertEquals(3, board.active[0].currentStreak)
        assertTrue(board.badges[0].equipped)
        assertFalse(board.active[0].equipped)
        assertEquals("+5 成长值 · +1 神秘蛋券", ChallengeMeta.rewardSummary(5, 1))
        assertEquals("", ChallengeMeta.rewardSummary(0, 0))
    }

    @Test
    fun parsesUnlockedChallengesArrayAndDefaultDiscoverModule() {
        val arr = JSONArray(
            """
            [
              {
                "child_challenge_id": "cc_9",
                "challenge_id": "ch_9",
                "title": "连续3天练琴",
                "task_label": "练琴",
                "target_days": 3,
                "badge_name": "指尖魔法师",
                "badge_emoji": "🎵",
                "bonus_xp": 6,
                "bonus_coupons": 0,
                "completed_date": "2026-12-07"
              }
            ]
            """.trimIndent()
        )
        val unlocked = ChallengeMeta.parseUnlockedList(arr)
        assertEquals(1, unlocked.size)
        assertEquals("指尖魔法师", unlocked[0].badgeName)
        assertEquals("gold", unlocked[0].badgeTier)
        assertTrue(GrowthMeta.DEFAULT_DISCOVER_MODULES.contains("challenges"))
    }

    @Test
    fun badgeTierStylesAndChildStateAdventureRopeMatching() {
        val gold = ChallengeMeta.tierStyle("gold")
        val silver = ChallengeMeta.tierStyle("silver")
        val bronze = ChallengeMeta.tierStyle("bronze")
        assertEquals("金牌徽章", gold.label)
        assertEquals("银牌徽章", silver.label)
        assertEquals("铜牌徽章", bronze.label)
        assertEquals("gold", ChallengeMeta.normalizeBadgeTier("unknown"))

        val stateJson = JSONObject(
            """
            {
              "today": "2026-12-07",
              "family": {"id": "fam_1", "name": "家", "family_code": "123456"},
              "child": {
                "id": "c_1",
                "name": "乐乐",
                "xp": 30,
                "adventure_wins_by_diff": {"easy": 2, "normal": 1, "hard": 1},
                "equipped_badge": {
                  "id": "cc_10",
                  "challenge_id": "ch_10",
                  "badge_name": "铜牌冲锋号",
                  "badge_emoji": "🥉",
                  "badge_tier": "bronze",
                  "target_days": 3,
                  "task_label": "跳绳"
                }
              },
              "tasks": [
                {
                  "id": "t_adv",
                  "emoji": "⚔️",
                  "label": "勇闯怪兽岛",
                  "pts": 5,
                  "scope": "all",
                  "task_type": "adventure",
                  "min_difficulty": "normal",
                  "target_count": 2
                },
                {
                  "id": "t_rope",
                  "emoji": "🪢",
                  "label": "晨间跳绳",
                  "pts": 4,
                  "scope": "all",
                  "task_type": "rope_jump",
                  "duration_sec": 30,
                  "target_count": 40
                }
              ],
              "available_challenge_count": 2,
              "active_challenges": [
                {
                  "id": "cc_active",
                  "challenge_id": "ch_11",
                  "task_id": "t_rope",
                  "task_label": "晨间跳绳",
                  "title": "跳绳三日挑战",
                  "target_days": 3,
                  "badge_name": "跳绳银飞侠",
                  "badge_emoji": "🥈",
                  "badge_tier": "silver",
                  "status": "active",
                  "current_streak": 1,
                  "today_checked": false
                }
              ],
              "logs": [],
              "catalog": [],
              "owned": {},
              "pets": [],
              "polaroids": []
            }
            """.trimIndent()
        )
        val parsed = GrowthMeta.parseChildState(stateJson)
        assertEquals(2, parsed.availableChallengeCount)
        assertEquals(1, parsed.activeChallenges.size)
        assertEquals("silver", parsed.activeChallenges[0].badgeTier)
        assertEquals("bronze", parsed.child.equippedBadge?.badgeTier)
        assertEquals(4, parsed.child.qualifyingWinsToday("any"))
        assertEquals(4, parsed.child.qualifyingWinsToday("easy"))
        assertEquals(2, parsed.child.qualifyingWinsToday("normal"))
        assertEquals(1, parsed.child.qualifyingWinsToday("hard"))

        val advTask = parsed.tasks.first { it.id == "t_adv" }
        assertEquals("normal", advTask.minDifficulty)
        assertEquals(2, advTask.effectiveAdventureWinsTarget())

        val ropeTask = parsed.tasks.first { it.id == "t_rope" }
        assertTrue(ropeTask.matchesRopeSession(65, 35))
        assertFalse(ropeTask.matchesRopeSession(39, 60))
        assertFalse(ropeTask.matchesRopeSession(65, 25))
        assertFalse(advTask.matchesRopeSession(100, 100))
    }
}
