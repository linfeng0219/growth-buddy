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
        assertTrue(GrowthMeta.DEFAULT_DISCOVER_MODULES.contains("challenges"))
    }
}
