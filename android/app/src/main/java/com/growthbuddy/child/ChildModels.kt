package com.growthbuddy.child

import org.json.JSONArray
import org.json.JSONObject

data class LevelSpec(val xp: Int, val name: String, val talk: String)

data class AvatarPalette(val shirt: Int, val hair: Int, val skin: Int, val style: String)

data class FamilyInfo(val id: String, val name: String, val familyCode: String)

data class EquippedBadge(
    val id: String,
    val challengeId: String,
    val badgeName: String,
    val badgeEmoji: String,
    val badgeTier: String = "gold",
    val targetDays: Int,
    val taskLabel: String,
    val completedDate: String = ""
)

data class ChildInfo(
    val id: String,
    val name: String,
    val avatarIdx: Int,
    val avatarUrl: String,
    val petName: String,
    val xp: Int,
    val activePetXp: Int = 0,
    val level: Int,
    val coupons: Int,
    val activeCompanion: String?,
    val activePetId: String = "",
    val needsStarterPet: Boolean = false,
    val muted: Boolean,
    val petHealth: String = "normal",
    val healProgress: Int = 0,
    val healTarget: Int = 0,
    val age: Int = 7,
    val quizDifficulty: String = "normal",
    val discoverModules: List<String> = GrowthMeta.DEFAULT_DISCOVER_MODULES,
    val healthMetrics: List<String> = HealthMeta.DEFAULT_CHILD_METRICS,
    val maxOwnedGroups: Int = 3,
    val unreadLetters: Int = 0,
    val unreadChat: Int = 0,
    val pendingFriendRequests: Int = 0,
    val adventureXpToday: Int = 0,
    val adventureXpLimit: Int = 10,
    val adventureWinsByDiff: Map<String, Int> = emptyMap(),
    val equippedBadge: EquippedBadge? = null,
    val badgeCount: Int = 0,
    val petChatEnabled: Boolean = true,
    val petChatNudgeAfter: Int = PetChatBoundary.DEFAULT_NUDGE_AFTER,
    val petChatSleepStart: String = PetChatBoundary.DEFAULT_SLEEP_START,
    val petChatStreak: Int = 0
) {
    fun qualifyingWinsToday(minDiff: String): Int {
        val e = adventureWinsByDiff["easy"] ?: 0
        val n = adventureWinsByDiff["normal"] ?: 0
        val h = adventureWinsByDiff["hard"] ?: 0
        return when (GrowthMeta.normalizeMinDifficulty(minDiff)) {
            "hard" -> h
            "normal" -> n + h
            else -> e + n + h
        }
    }
}

data class ChildPet(
    val id: String,
    val childId: String,
    val speciesId: String,
    val petName: String,
    val isCustomName: Boolean = false,
    val isActive: Boolean,
    val petHealth: String = "normal",
    val healProgress: Int = 0,
    val healTarget: Int = 0,
    val xp: Int = 0,
    val level: Int = 0,
    val adoptedDate: String,
    val createdAt: Long = 0L
)

data class TaskItem(
    val id: String,
    val emoji: String,
    val iconUrl: String = "",
    val label: String,
    val pts: Int,
    val scope: String,
    val taskType: String,
    val durationSec: Int,
    val targetCount: Int,
    val minDifficulty: String = "any",
    val timerMode: String = "none",
    val requirePhoto: Boolean = false,
    val maxPhotos: Int = 1
) {
    fun effectiveMaxCheckins(): Int = if (requirePhoto && maxPhotos > 1) maxPhotos else 1

    fun effectiveAdventureWinsTarget(): Int = if (taskType == "adventure") targetCount.coerceIn(1, 10) else 1

    fun matchesRopeSession(actualCount: Int, actualDuration: Int): Boolean =
        taskType == "rope_jump" && actualCount >= targetCount && actualDuration >= durationSec

    fun adventureDiffLabel(): String = when (GrowthMeta.normalizeMinDifficulty(minDifficulty)) {
        "easy" -> "简单及以上"
        "normal" -> "普通及以上"
        "hard" -> "困难难度"
        else -> "不限难度"
    }
}

data class SpeciesItem(
    val id: String,
    val name: String,
    val color: String,
    val ear: String,
    val acc: String,
    val tail: String,
    val mouth: String,
    val base: String,
    val hint: String,
    val ahoge: Int = 0
) : java.io.Serializable

data class CheckinLog(
    val id: String,
    val taskId: String,
    val taskLabel: String,
    val pts: Int,
    val actualCount: Int?,
    val actualDuration: Int?,
    val hasPhoto: Boolean,
    val photoUrl: String,
    val checkinDate: String,
    val aiReviewComment: String = "",
    val createdAt: Long = 0L,
    val logType: String = "checkin"
)

data class PolaroidItem(
    val id: String,
    val avatarIdx: Int,
    val avatarUrl: String,
    val petRef: String,
    val petName: String = "",
    val petLv: Int,
    val photoDate: String,
    val note: String,
    val aiCaption: String = ""
)

data class ChildState(
    val today: String,
    val family: FamilyInfo,
    val child: ChildInfo,
    val childCount: Int,
    val tasks: List<TaskItem>,
    val todayDoneIds: Set<String>,
    val todayTaskCounts: Map<String, Int> = emptyMap(),
    val todayPhotoCounts: Map<String, Int> = emptyMap(),
    val logs: List<CheckinLog>,
    val catalog: List<SpeciesItem>,
    val owned: Map<String, String>,
    val pets: List<ChildPet> = emptyList(),
    val polaroids: List<PolaroidItem>,
    val activeChallenges: List<ChildChallengeItem> = emptyList(),
    val availableChallengeCount: Int = 0
)

object GrowthMeta {
    val DEFAULT_DISCOVER_MODULES = listOf("focus", "adventure", "dex", "rope_jump", "timetable", "challenges", "health", "dino_word")

    fun normalizeMinDifficulty(raw: String?): String = when (raw?.trim()?.lowercase()) {
        "easy", "normal", "hard" -> raw.trim().lowercase()
        else -> "any"
    }

    fun adventureDiffRank(raw: String?): Int = when (normalizeMinDifficulty(raw)) {
        "easy" -> 1
        "normal" -> 2
        "hard" -> 3
        else -> 0
    }
    val LEVELS = listOf(
        LevelSpec(0, "一颗蛋", "抱抱我，完成一件小事我就会慢慢破壳哦。"),
        LevelSpec(10, "破壳啦", "哇，外面的世界好暖和！快带我去看看吧。"),
        LevelSpec(30, "幼年体", "我已经长出小耳朵啦！今天你完成了什么呀？"),
        LevelSpec(60, "少年体", "听说图鉴里有好多好朋友，带一位出来陪我玩吧！"),
        LevelSpec(120, "成年体", "你好呀老朋友！神秘蛋也解锁啦，一起去看看惊喜吧。"),
        LevelSpec(200, "守护兽", "守护兽达成！我们一起记录每一天的成长闪光吧！")
    )

    val AVATARS = listOf(
        AvatarPalette(0xFF5B8DEF.toInt(), 0xFF4A3227.toInt(), 0xFFF2C9A0.toInt(), "short"),
        AvatarPalette(0xFFE86A6A.toInt(), 0xFF2E2A26.toInt(), 0xFFF0C39A.toInt(), "bun"),
        AvatarPalette(0xFF58B368.toInt(), 0xFF7A5230.toInt(), 0xFFF4CDA6.toInt(), "short"),
        AvatarPalette(0xFF9A6FCA.toInt(), 0xFF242B4D.toInt(), 0xFFF2C9A0.toInt(), "bob"),
        AvatarPalette(0xFFE8913A.toInt(), 0xFF5A3A1E.toInt(), 0xFFF7D3AD.toInt(), "short"),
        AvatarPalette(0xFF4A9F9F.toInt(), 0xFFC9A344.toInt(), 0xFFF2C9A0.toInt(), "bob"),
        AvatarPalette(0xFFD9668F.toInt(), 0xFF3B2A20.toInt(), 0xFFF4CDA6.toInt(), "long"),
        AvatarPalette(0xFF3F6EA8.toInt(), 0xFF2B2420.toInt(), 0xFFEEC29A.toInt(), "glasses"),
        AvatarPalette(0xFF6C8F4E.toInt(), 0xFF1F1B18.toInt(), 0xFFE9B98F.toInt(), "beard"),
        AvatarPalette(0xFFC58B3D.toInt(), 0xFF9A948C.toInt(), 0xFFF2C9A0.toInt(), "bun"),
        AvatarPalette(0xFF5AA4D6.toInt(), 0xFF3A2A1C.toInt(), 0xFFF2C9A0.toInt(), "cap"),
        AvatarPalette(0xFFB57EDC.toInt(), 0xFFE0A03A.toInt(), 0xFFF7D3AD.toInt(), "pigtails")
    )

    val PAT_LINES = listOf(
        "嘿嘿，摸头好舒服呀！",
        "今天也要元气满满哦~",
        "你真棒，我会一直陪着你的！",
        "完成任务就能喂我吃零食啦！",
        "一起加油向下一阶进化吧！"
    )

    fun levelForXp(xp: Int): Int {
        var lv = 0
        for (i in LEVELS.indices) {
            if (xp >= LEVELS[i].xp) lv = i
        }
        return lv
    }

    /** 默认宠物名称：优先使用当前激活图鉴物种名，形如「柚子的小团子」。 */
    fun defaultPetDisplayName(
        childName: String,
        activeComp: SpeciesItem?,
        fallbackSpeciesName: String = "小团子"
    ): String {
        val petSpeciesName = activeComp?.name?.trim()?.ifEmpty { null }
            ?: fallbackSpeciesName.trim().ifEmpty { "小团子" }
        val cleanChildName = childName.trim()
        return if (cleanChildName.isEmpty()) petSpeciesName else "${cleanChildName}的${petSpeciesName}"
    }

    /** 按激活标记或宠物 ID 解析当前陪伴的宠物实例。 */
    fun findActivePet(pets: List<ChildPet>, activePetId: String = ""): ChildPet? =
        pets.find { it.isActive }
            ?: pets.find { activePetId.isNotBlank() && it.id == activePetId }
            ?: pets.firstOrNull()

    /** 解析宠物展示名称：尚未领取初始宠时提示待选择，否则优先使用当前宠物独立名称或「孩子名+宠物名」。 */
    fun resolvePetDisplayName(
        child: ChildInfo,
        catalog: List<SpeciesItem> = emptyList(),
        activePet: ChildPet? = null
    ): String {
        if (child.needsStarterPet && activePet == null) return "🥚 待领养初始宠物蛋"
        val petCustom = activePet?.petName?.trim().orEmpty()
        if (petCustom.isNotEmpty()) return petCustom
        val custom = child.petName.trim()
        if (custom.isNotEmpty()) return custom
        val activeComp = catalog.find { it.id == (activePet?.speciesId ?: child.activeCompanion) }
        val defaultSpecies = catalog.firstOrNull()?.name?.ifBlank { null } ?: "小团子"
        return defaultPetDisplayName(child.name, activeComp, defaultSpecies)
    }

    fun parseChildState(obj: JSONObject): ChildState {
        val famObj = obj.getJSONObject("family")
        val childObj = obj.getJSONObject("child")

        val tasks = mutableListOf<TaskItem>()
        val tArr = obj.optJSONArray("tasks") ?: JSONArray()
        for (i in 0 until tArr.length()) {
            val t = tArr.getJSONObject(i)
            tasks.add(
                TaskItem(
                    id = t.getString("id"),
                    emoji = t.optString("emoji", "✨"),
                    iconUrl = t.optString("icon_url", ""),
                    label = t.optString("label", "习惯任务"),
                    pts = t.optInt("pts", 3),
                    scope = t.optString("scope", "all"),
                    taskType = t.optString("task_type", "normal"),
                    durationSec = t.optInt("duration_sec", 60),
                    targetCount = t.optInt("target_count", 60),
                    minDifficulty = normalizeMinDifficulty(t.optString("min_difficulty", "any")),
                    timerMode = t.optString("timer_mode", "none"),
                    requirePhoto = t.optBoolean("require_photo", false),
                    maxPhotos = t.optInt("max_photos", 1).coerceIn(1, 20)
                )
            )
        }

        val todayStr = obj.optString("today", "")
        val doneSet = mutableSetOf<String>()
        val dArr = obj.optJSONArray("today_done_ids") ?: JSONArray()
        for (i in 0 until dArr.length()) doneSet.add(dArr.getString(i))

        val countMap = mutableMapOf<String, Int>()
        val tcObj = obj.optJSONObject("today_task_counts")
        if (tcObj != null) {
            val keys = tcObj.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                countMap[k] = tcObj.optInt(k, 0).coerceAtLeast(0)
            }
        }

        val photoCountMap = mutableMapOf<String, Int>()
        val pcObj = obj.optJSONObject("today_photo_counts")
        if (pcObj != null) {
            val keys = pcObj.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                photoCountMap[k] = pcObj.optInt(k, 0).coerceAtLeast(0)
            }
        }

        val logCountByTask = mutableMapOf<String, Int>()
        val logPhotoCountByTask = mutableMapOf<String, Int>()
        val logs = mutableListOf<CheckinLog>()
        val lArr = obj.optJSONArray("logs") ?: JSONArray()
        for (i in 0 until lArr.length()) {
            val l = lArr.getJSONObject(i)
            val tid = l.optString("task_id", "")
            val cDate = l.optString("checkin_date", "")
            val logType = l.optString("log_type", "checkin").ifBlank { "checkin" }
            val hasPhoto = l.optBoolean("has_photo", false)
            if (todayStr.isNotEmpty() && cDate == todayStr && tid.isNotEmpty()) {
                if (logType != "photo") {
                    logCountByTask[tid] = (logCountByTask[tid] ?: 0) + 1
                }
                if (hasPhoto) {
                    logPhotoCountByTask[tid] = (logPhotoCountByTask[tid] ?: 0) + 1
                }
            }
            logs.add(
                CheckinLog(
                    id = l.optString("id", ""),
                    taskId = tid,
                    taskLabel = l.optString("task_label", ""),
                    pts = l.optInt("pts", 0),
                    actualCount = if (l.isNull("actual_count")) null else l.optInt("actual_count"),
                    actualDuration = if (l.isNull("actual_duration")) null else l.optInt("actual_duration"),
                    hasPhoto = hasPhoto,
                    photoUrl = l.optString("photo_url", ""),
                    checkinDate = cDate,
                    aiReviewComment = l.optJSONObject("ai_review")?.optString("comment", "") ?: "",
                    createdAt = l.optLong("created_at", 0L),
                    logType = logType
                )
            )
        }
        for ((tid, cnt) in logCountByTask) {
            countMap[tid] = maxOf(countMap[tid] ?: 0, cnt)
        }
        for ((tid, cnt) in logPhotoCountByTask) {
            photoCountMap[tid] = maxOf(photoCountMap[tid] ?: 0, cnt)
        }
        for (t in tasks) {
            if ((countMap[t.id] ?: 0) >= t.effectiveMaxCheckins()) {
                doneSet.add(t.id)
            }
        }

        val catalog = mutableListOf<SpeciesItem>()
        val cArr = obj.optJSONArray("catalog") ?: JSONArray()
        for (i in 0 until cArr.length()) {
            val s = cArr.getJSONObject(i)
            catalog.add(
                SpeciesItem(
                    id = s.getString("id"),
                    name = s.optString("name", "伙伴"),
                    color = s.optString("color", "#ec9844"),
                    ear = s.optString("ear", "round"),
                    acc = s.optString("acc", "none"),
                    tail = s.optString("tail", "puff"),
                    mouth = s.optString("mouth", "smile"),
                    base = s.optString("base", "grass"),
                    hint = s.optString("hint", ""),
                    ahoge = s.optInt("ahoge", 0)
                )
            )
        }

        val owned = mutableMapOf<String, String>()
        val oObj = obj.optJSONObject("owned")
        if (oObj != null) {
            val keys = oObj.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                owned[k] = oObj.optString(k, "")
            }
        }

        val polaroids = mutableListOf<PolaroidItem>()
        val pArr = obj.optJSONArray("polaroids") ?: JSONArray()
        for (i in 0 until pArr.length()) {
            val p = pArr.getJSONObject(i)
            polaroids.add(
                PolaroidItem(
                    id = p.optString("id", ""),
                    avatarIdx = p.optInt("avatar_idx", 0),
                    avatarUrl = p.optString("avatar_url", ""),
                    petRef = p.optString("pet_ref", "main"),
                    petName = p.optString("pet_name", ""),
                    petLv = p.optInt("pet_lv", 0),
                    photoDate = p.optString("photo_date", ""),
                    note = p.optString("note", ""),
                    aiCaption = p.optString("ai_caption", "")
                )
            )
        }

        val pets = mutableListOf<ChildPet>()
        val petArr = obj.optJSONArray("pets") ?: JSONArray()
        for (i in 0 until petArr.length()) {
            val pt = petArr.getJSONObject(i)
            pets.add(
                ChildPet(
                    id = pt.optString("id", ""),
                    childId = pt.optString("child_id", ""),
                    speciesId = pt.optString("species_id", "b0"),
                    petName = pt.optString("pet_name", ""),
                    isCustomName = pt.optBoolean("is_custom_name", false),
                    isActive = pt.optBoolean("is_active", false),
                    petHealth = pt.optString("pet_health", "normal").ifBlank { "normal" },
                    healProgress = pt.optInt("heal_progress", 0),
                    healTarget = pt.optInt("heal_target", 0),
                    xp = pt.optInt("xp", 0),
                    level = pt.optInt("level", levelForXp(pt.optInt("xp", 0))),
                    adoptedDate = pt.optString("adopted_date", ""),
                    createdAt = pt.optLong("created_at", 0L)
                )
            )
        }

        val activePet = findActivePet(pets, childObj.optString("active_pet_id", ""))
        val comp = if (childObj.isNull("active_companion")) activePet?.speciesId
        else childObj.optString("active_companion", "").ifEmpty { activePet?.speciesId }

        return ChildState(
            today = obj.optString("today", ""),
            family = FamilyInfo(
                id = famObj.optString("id", ""),
                name = famObj.optString("name", "我的家"),
                familyCode = famObj.optString("family_code", "")
            ),
            child = ChildInfo(
                id = childObj.getString("id"),
                name = childObj.optString("name", "小朋友"),
                avatarIdx = childObj.optInt("avatar_idx", 0),
                avatarUrl = childObj.optString("avatar_url", ""),
                petName = childObj.optString("pet_name", "").ifEmpty { activePet?.petName ?: "" },
                xp = childObj.optInt("xp", 0),
                activePetXp = activePet?.xp ?: childObj.optInt("active_pet_xp", 0),
                level = activePet?.level ?: childObj.optInt("level", levelForXp(childObj.optInt("active_pet_xp", 0))),
                coupons = childObj.optInt("coupons", 0),
                activeCompanion = comp,
                activePetId = childObj.optString("active_pet_id", "").ifEmpty { activePet?.id ?: "" },
                needsStarterPet = childObj.optBoolean("needs_starter_pet", pets.isEmpty()),
                muted = childObj.optBoolean("muted", false),
                petHealth = activePet?.petHealth ?: childObj.optString("pet_health", "normal"),
                healProgress = activePet?.healProgress ?: childObj.optInt("heal_progress", 0),
                healTarget = activePet?.healTarget ?: childObj.optInt("heal_target", 0),
                age = childObj.optInt("age", 7).coerceIn(3, 14),
                quizDifficulty = childObj.optString("quiz_difficulty", "normal").ifBlank { "normal" },
                discoverModules = run {
                    if (childObj.has("discover_modules") && !childObj.isNull("discover_modules")) {
                        val arr = childObj.optJSONArray("discover_modules")
                        val list = mutableListOf<String>()
                        if (arr != null) {
                            for (i in 0 until arr.length()) {
                                val mod = arr.optString(i, "").trim().lowercase()
                                if (mod.isNotEmpty() && !list.contains(mod)) list.add(mod)
                            }
                        }
                        list
                    } else {
                        DEFAULT_DISCOVER_MODULES
                    }
                },
                healthMetrics = if (childObj.has("health_metrics") && !childObj.isNull("health_metrics")) {
                    HealthMeta.parseMetricsArray(childObj.optJSONArray("health_metrics"))
                } else {
                    HealthMeta.DEFAULT_CHILD_METRICS
                },
                unreadLetters = childObj.optInt("unread_letters", 0),
                maxOwnedGroups = childObj.optInt("max_owned_groups", 3).coerceIn(0, 20),
                unreadChat = childObj.optInt("unread_chat", 0),
                pendingFriendRequests = childObj.optInt("pending_friend_requests", 0),
                adventureXpToday = childObj.optInt("adventure_xp_today", 0),
                adventureXpLimit = childObj.optInt("adventure_xp_limit", 10),
                adventureWinsByDiff = run {
                    val m = mutableMapOf<String, Int>()
                    val wObj = childObj.optJSONObject("adventure_wins_by_diff")
                    if (wObj != null) {
                        for (k in listOf("easy", "normal", "hard")) {
                            m[k] = wObj.optInt(k, 0).coerceAtLeast(0)
                        }
                    }
                    m
                },
                equippedBadge = childObj.optJSONObject("equipped_badge")?.let { eb ->
                    val ebId = eb.optString("id", "").trim()
                    val bName = eb.optString("badge_name", "").trim()
                    if (ebId.isNotEmpty() && bName.isNotEmpty()) {
                        EquippedBadge(
                            id = ebId,
                            challengeId = eb.optString("challenge_id", ""),
                            badgeName = bName,
                            badgeEmoji = eb.optString("badge_emoji", "🏅").ifBlank { "🏅" },
                            badgeTier = ChallengeMeta.normalizeBadgeTier(eb.optString("badge_tier", "gold")),
                            targetDays = eb.optInt("target_days", 1),
                            taskLabel = eb.optString("task_label", ""),
                            completedDate = eb.optString("completed_date", "")
                        )
                    } else null
                },
                badgeCount = childObj.optInt("badge_count", 0),
                petChatEnabled = childObj.optBoolean("pet_chat_enabled", true),
                petChatNudgeAfter = childObj.optInt("pet_chat_nudge_after", PetChatBoundary.DEFAULT_NUDGE_AFTER).coerceIn(2, 20),
                petChatSleepStart = childObj.optString("pet_chat_sleep_start", PetChatBoundary.DEFAULT_SLEEP_START).ifBlank { PetChatBoundary.DEFAULT_SLEEP_START },
                petChatStreak = childObj.optInt("pet_chat_streak", 0).coerceAtLeast(0)
            ),
            childCount = obj.optInt("child_count", 1),
            tasks = tasks,
            todayDoneIds = doneSet,
            todayTaskCounts = countMap,
            todayPhotoCounts = photoCountMap,
            logs = logs,
            catalog = catalog,
            owned = owned,
            pets = pets,
            polaroids = polaroids,
            activeChallenges = ChallengeMeta.parseChallengeArray(obj.optJSONArray("active_challenges")),
            availableChallengeCount = obj.optInt("available_challenge_count", 0).coerceAtLeast(0)
        )
    }
}

object PetChatBoundary {
    const val DEFAULT_NUDGE_AFTER = 4
    const val DEFAULT_SLEEP_START = "21:00"

    fun parseSleepStartMinutes(sleepStart: String): Int? {
        val clean = sleepStart.trim().lowercase()
        if (clean == "off" || clean == "none") return null
        val parts = clean.split(":")
        if (parts.size == 2) {
            val h = parts[0].toIntOrNull()
            val m = parts[1].toIntOrNull()
            if (h != null && m != null && h in 18..23 && m in 0..59) {
                return h * 60 + m
            }
        }
        return 21 * 60
    }

    fun isNightCurfewHourMinute(hour24: Int, minute: Int, sleepStart: String = DEFAULT_SLEEP_START): Boolean {
        val startMins = parseSleepStartMinutes(sleepStart) ?: return false
        val mins = hour24 * 60 + minute
        return mins >= startMins || mins < 6 * 60 + 30
    }

    fun isNightCurfewNow(
        sleepStart: String = DEFAULT_SLEEP_START,
        cal: java.util.Calendar = java.util.Calendar.getInstance()
    ): Boolean {
        return isNightCurfewHourMinute(
            cal.get(java.util.Calendar.HOUR_OF_DAY),
            cal.get(java.util.Calendar.MINUTE),
            sleepStart
        )
    }

    fun sleepReminderMessage(petName: String, sleepStart: String = DEFAULT_SLEEP_START): String {
        val timeLabel = if (parseSleepStartMinutes(sleepStart) == null) DEFAULT_SLEEP_START else sleepStart
        return "🌙 已经到晚上 $timeLabel 啦，${petName}钻进被窝要休息睡觉咯~ 小朋友也快去洗漱睡觉长高高，明天醒来我们再一起元气打卡吧，晚安！"
    }
}
