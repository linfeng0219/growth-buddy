package com.growthbuddy.child

import org.json.JSONArray
import org.json.JSONObject

data class ChildChallengeItem(
    val id: String = "",
    val challengeId: String,
    val taskId: String,
    val taskLabel: String,
    val title: String,
    val targetDays: Int,
    val badgeName: String,
    val badgeEmoji: String,
    val badgeTier: String = "gold",
    val bonusXp: Int = 0,
    val bonusCoupons: Int = 0,
    val status: String, // available | active | completed
    val claimedDate: String = "",
    val currentStreak: Int = 0,
    val lastCheckinDate: String = "",
    val todayChecked: Boolean = false,
    val completedDate: String = "",
    val equipped: Boolean = false
)

data class UnlockedChallengeItem(
    val childChallengeId: String,
    val challengeId: String,
    val title: String,
    val taskLabel: String,
    val targetDays: Int,
    val badgeName: String,
    val badgeEmoji: String,
    val badgeTier: String = "gold",
    val bonusXp: Int = 0,
    val bonusCoupons: Int = 0,
    val completedDate: String = ""
)

data class BadgeTierStyle(
    val key: String,
    val emoji: String,
    val label: String,
    val cardBgHex: Int,
    val pillBgHex: Int,
    val borderHex: Int,
    val accentHex: Int
)

data class ChallengesBoardData(
    val available: List<ChildChallengeItem>,
    val active: List<ChildChallengeItem>,
    val badges: List<ChildChallengeItem>,
    val equippedBadgeId: String
)

object ChallengeMeta {

    fun normalizeBadgeTier(raw: String?): String {
        return when (raw?.trim()?.lowercase()) {
            "bronze" -> "bronze"
            "silver" -> "silver"
            else -> "gold"
        }
    }

    fun tierStyle(raw: String?): BadgeTierStyle {
        return when (normalizeBadgeTier(raw)) {
            "bronze" -> BadgeTierStyle(
                key = "bronze",
                emoji = "🥉",
                label = "铜牌徽章",
                cardBgHex = 0xFFFFF7F1.toInt(),
                pillBgHex = 0xFFFAECE2.toInt(),
                borderHex = 0xFFD99A6C.toInt(),
                accentHex = 0xFF9A4D1E.toInt()
            )
            "silver" -> BadgeTierStyle(
                key = "silver",
                emoji = "🥈",
                label = "银牌徽章",
                cardBgHex = 0xFFF8FAFC.toInt(),
                pillBgHex = 0xFFE6ECF3.toInt(),
                borderHex = 0xFF9FB0C4.toInt(),
                accentHex = 0xFF3E5166.toInt()
            )
            else -> BadgeTierStyle(
                key = "gold",
                emoji = "🥇",
                label = "金牌徽章",
                cardBgHex = 0xFFFFF8E8.toInt(),
                pillBgHex = 0xFFFEF0C7.toInt(),
                borderHex = 0xFFE8A838.toInt(),
                accentHex = 0xFF9C5E08.toInt()
            )
        }
    }

    fun parseChallengeArray(arr: JSONArray?): List<ChildChallengeItem> {
        if (arr == null) return emptyList()
        val out = mutableListOf<ChildChallengeItem>()
        for (i in 0 until arr.length()) {
            val o = arr.optJSONObject(i) ?: continue
            val chId = o.optString("challenge_id", "").trim()
            if (chId.isEmpty()) continue
            out.add(
                ChildChallengeItem(
                    id = o.optString("id", ""),
                    challengeId = chId,
                    taskId = o.optString("task_id", ""),
                    taskLabel = o.optString("task_label", ""),
                    title = o.optString("title", ""),
                    targetDays = o.optInt("target_days", 1).coerceAtLeast(1),
                    badgeName = o.optString("badge_name", "荣誉徽章"),
                    badgeEmoji = o.optString("badge_emoji", "🏅").ifBlank { "🏅" },
                    badgeTier = normalizeBadgeTier(o.optString("badge_tier", "gold")),
                    bonusXp = o.optInt("bonus_xp", 0).coerceAtLeast(0),
                    bonusCoupons = o.optInt("bonus_coupons", 0).coerceAtLeast(0),
                    status = o.optString("status", "available"),
                    claimedDate = o.optString("claimed_date", ""),
                    currentStreak = o.optInt("current_streak", 0).coerceAtLeast(0),
                    lastCheckinDate = o.optString("last_checkin_date", ""),
                    todayChecked = o.optBoolean("today_checked", false),
                    completedDate = o.optString("completed_date", ""),
                    equipped = o.optBoolean("equipped", false)
                )
            )
        }
        return out
    }

    fun parseChallengesBoard(obj: JSONObject?): ChallengesBoardData {
        if (obj == null) {
            return ChallengesBoardData(emptyList(), emptyList(), emptyList(), "")
        }
        return ChallengesBoardData(
            available = parseChallengeArray(obj.optJSONArray("available")),
            active = parseChallengeArray(obj.optJSONArray("active")),
            badges = parseChallengeArray(obj.optJSONArray("badges")),
            equippedBadgeId = obj.optString("equipped_badge_id", "")
        )
    }

    fun parseUnlockedList(arr: JSONArray?): List<UnlockedChallengeItem> {
        if (arr == null) return emptyList()
        val out = mutableListOf<UnlockedChallengeItem>()
        for (i in 0 until arr.length()) {
            val o = arr.optJSONObject(i) ?: continue
            val bName = o.optString("badge_name", "").trim()
            if (bName.isEmpty()) continue
            out.add(
                UnlockedChallengeItem(
                    childChallengeId = o.optString("child_challenge_id", ""),
                    challengeId = o.optString("challenge_id", ""),
                    title = o.optString("title", ""),
                    taskLabel = o.optString("task_label", ""),
                    targetDays = o.optInt("target_days", 1).coerceAtLeast(1),
                    badgeName = bName,
                    badgeEmoji = o.optString("badge_emoji", "🏅").ifBlank { "🏅" },
                    badgeTier = normalizeBadgeTier(o.optString("badge_tier", "gold")),
                    bonusXp = o.optInt("bonus_xp", 0).coerceAtLeast(0),
                    bonusCoupons = o.optInt("bonus_coupons", 0).coerceAtLeast(0),
                    completedDate = o.optString("completed_date", "")
                )
            )
        }
        return out
    }

    fun rewardSummary(bonusXp: Int, bonusCoupons: Int): String {
        val parts = mutableListOf<String>()
        if (bonusXp > 0) parts.add("+$bonusXp 成长值")
        if (bonusCoupons > 0) parts.add("+$bonusCoupons 神秘蛋券")
        return parts.joinToString(" · ")
    }
}
