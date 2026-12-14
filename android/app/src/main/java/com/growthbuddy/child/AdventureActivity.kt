package com.growthbuddy.child

import android.content.Intent
import android.content.res.ColorStateList
import android.content.res.Configuration
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.LinearLayout
import android.widget.TextView
import android.widget.Toast
import androidx.appcompat.app.AlertDialog
import androidx.appcompat.app.AppCompatActivity
import com.growthbuddy.child.databinding.ActivityAdventureBinding
import org.json.JSONArray
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.concurrent.Executors

data class QuizItem(
    val category: String,
    val question: String,
    val options: List<String>,
    val answerIdx: Int,
    val difficulty: String = "normal",
    val id: String = "",
    val explain: String = "",
    val isCustom: Boolean = false,
    val isAiBoss: Boolean = false
)

/**
 * 独立「冒险小剧场」页面：
 * 接入云端分龄分级在线题库（按孩子年龄与难度动态匹配），答对给宠物充能击败拖延怪，并在胜利时弹出祝贺弹窗与音效。
 */
class AdventureActivity : AppCompatActivity() {

    companion object {
        const val EXTRA_PET_STAGE = "pet_stage"
        const val EXTRA_PET_ASLEEP = "pet_asleep"
        const val EXTRA_PET_NAME = "pet_name"
        const val EXTRA_SPECIES_ITEM = "species_item"
        const val EXTRA_CHILD_AGE = "child_age"
        const val EXTRA_QUIZ_DIFFICULTY = "quiz_difficulty"
        const val EXTRA_ADVENTURE_XP_TODAY = "adventure_xp_today"
        const val EXTRA_ADVENTURE_XP_LIMIT = "adventure_xp_limit"
        const val EXTRA_TASK_ID = "task_id"
        const val EXTRA_TASK_LABEL = "task_label"
        const val EXTRA_MIN_DIFFICULTY = "min_difficulty"
        const val EXTRA_TARGET_WINS = "target_wins"
        const val EXTRA_ADVENTURE_RESULT_JSON = "adventure_result_json"
    }

    private lateinit var binding: ActivityAdventureBinding
    private lateinit var api: ApiClient
    private lateinit var sound: NativeSoundEngine
    private val io = Executors.newSingleThreadExecutor()

    private val questions = mutableListOf<QuizItem>()
    private val seenQuestionIds = LinkedHashSet<String>()
    private val seenQuestionTexts = LinkedHashSet<String>()
    private var qIndex = 0
    private var monsterHp = 5
    private val maxHp = 5
    private var petHp = 5
    private val maxPetHp = 5
    private var busy = false
    private var childAge: Int = 7
    private var currentDiff: String = "normal"
    private var roundsCleared: Int = 0
    private var wrongCountInRound: Int = 0
    private var fastCritCountInRound: Int = 0
    private var adventureXpToday: Int = 0
    private var adventureXpLimit: Int = 10
    private var linkedTaskId: String = ""
    private var linkedTaskLabel: String = ""
    private var linkedMinDiff: String = "any"
    private var linkedTargetWins: Int = 1
    private var sessionTotalWins: Int = 0
    private val sessionWinsByDiff = mutableMapOf("easy" to 0, "normal" to 0, "hard" to 0)
    private var serverWinsByDiff: JSONObject? = null
    private var serverAgeLabel: String = ""
    private var petDisplayName: String = "你的宠物"
    private var aiEnabled: Boolean = false
    private var aiBossFetchInFlight: Boolean = false
    private var lastWrongChoice: String = ""
    private var explainLoading: Boolean = false

    private val mainHandler = Handler(Looper.getMainLooper())
    private var questionShownAtMs: Long = 0L
    private var pausedAtMs: Long = 0L
    private var isResumed: Boolean = false

    private val chargeTicker = object : Runnable {
        override fun run() {
            if (!isResumed) return
            updateSlimeChargeBar()
            mainHandler.postDelayed(this, 100L)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        binding = ActivityAdventureBinding.inflate(layoutInflater)
        setContentView(binding.root)

        api = ApiClient(this)
        sound = NativeSoundEngine(this).apply {
            bindCloudTts(api) { msg ->
                if (!isFinishing && !isDestroyed) {
                    Toast.makeText(this@AdventureActivity, msg, Toast.LENGTH_LONG).show()
                }
            }
        }
        val petStage = intent.getIntExtra(EXTRA_PET_STAGE, 0).coerceIn(0, 5)
        val petAsleep = intent.getBooleanExtra(EXTRA_PET_ASLEEP, false)
        petDisplayName = intent.getStringExtra(EXTRA_PET_NAME)?.takeIf { it.isNotBlank() } ?: "你的宠物"
        childAge = intent.getIntExtra(EXTRA_CHILD_AGE, 7).coerceIn(3, 14)
        currentDiff = normalizeDiff(intent.getStringExtra(EXTRA_QUIZ_DIFFICULTY))
        linkedTaskId = intent.getStringExtra(EXTRA_TASK_ID).orEmpty().trim()
        linkedTaskLabel = intent.getStringExtra(EXTRA_TASK_LABEL).orEmpty().trim()
        linkedMinDiff = GrowthMeta.normalizeMinDifficulty(intent.getStringExtra(EXTRA_MIN_DIFFICULTY))
        linkedTargetWins = intent.getIntExtra(EXTRA_TARGET_WINS, 1).coerceIn(1, 10)
        if (linkedTaskId.isNotEmpty() && GrowthMeta.adventureDiffRank(currentDiff) < GrowthMeta.adventureDiffRank(linkedMinDiff)) {
            currentDiff = if (linkedMinDiff in listOf("easy", "normal", "hard")) linkedMinDiff else "normal"
        }
        adventureXpToday = intent.getIntExtra(EXTRA_ADVENTURE_XP_TODAY, 0).coerceAtLeast(0)
        adventureXpLimit = intent.getIntExtra(EXTRA_ADVENTURE_XP_LIMIT, 10).coerceAtLeast(1)
        serverAgeLabel = "${childAge}岁"
        @Suppress("DEPRECATION")
        val speciesItem = intent.getSerializableExtra(EXTRA_SPECIES_ITEM) as? SpeciesItem
        binding.advBattleStage.setPet(speciesItem, petStage, petAsleep)
        binding.advBattleStage.setMonsterHp(monsterHp, maxHp)
        binding.advBattleStage.setPetHp(petHp, maxPetHp)

        binding.btnAdvExit.setOnClickListener { finish() }
        binding.btnOpt0.setOnClickListener { submitAnswer(0) }
        binding.btnOpt1.setOnClickListener { submitAnswer(1) }
        binding.btnOpt2.setOnClickListener { submitAnswer(2) }
        binding.btnAdvNextRound.setOnClickListener { resetRound() }

        binding.btnDiffEasy.setOnClickListener { switchDifficulty("easy") }
        binding.btnDiffNormal.setOnClickListener { switchDifficulty("normal") }
        binding.btnDiffHard.setOnClickListener { switchDifficulty("hard") }
        binding.btnQuizExplainAsk.setOnClickListener { requestAiQuizExplanation() }
        binding.btnQuizExplainSpeak.setOnClickListener {
            val txt = binding.tvQuizExplainBody.text.toString().trim()
            if (txt.isNotEmpty() && !sound.isMuted()) {
                sound.speakWithCloudFallback(txt, allowPreset = false)
            }
        }

        updateDifficultyChips()
        updateHpUi()
        applyResponsiveLayout()
        loadFallbackQuestions()
        showCurrentQuestion()
        fetchOnlineQuestions()
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        applyResponsiveLayout()
    }

    private fun applyResponsiveLayout() {
        val m = ResponsiveUi.metrics(this)
        val dp = { v: Int -> ResponsiveUi.dp(this, v) }
        ResponsiveUi.applyCenteredMaxWidth(this, binding.advTopBar, 1140, horizontalReserveDp = 32)

        val leftLp = binding.advLeftPane.layoutParams as LinearLayout.LayoutParams
        val rightLp = binding.advRightPane.layoutParams as LinearLayout.LayoutParams
        val stageLp = binding.advBattleStage.layoutParams

        if (m.isDesktopSplit) {
            binding.advBodySplit.orientation = LinearLayout.HORIZONTAL
            binding.advBodySplit.gravity = Gravity.TOP
            ResponsiveUi.applyCenteredMaxWidth(this, binding.advBodySplit, 1140, horizontalReserveDp = 32)
            leftLp.width = 0
            leftLp.weight = 0.95f
            rightLp.width = 0
            rightLp.weight = 1.05f
            rightLp.marginStart = dp(18)
            rightLp.topMargin = 0
            stageLp.height = dp(248)
            binding.tvQuizQuestion.setTextSize(TypedValue.COMPLEX_UNIT_SP, 19f)
        } else {
            binding.advBodySplit.orientation = LinearLayout.VERTICAL
            ResponsiveUi.applyCenteredMaxWidth(
                this,
                binding.advBodySplit,
                if (m.isTablet) 680 else 1200,
                horizontalReserveDp = 32
            )
            leftLp.width = ViewGroup.LayoutParams.MATCH_PARENT
            leftLp.weight = 0f
            rightLp.width = ViewGroup.LayoutParams.MATCH_PARENT
            rightLp.weight = 0f
            rightLp.marginStart = 0
            rightLp.topMargin = dp(10)
            stageLp.height = dp(if (m.isTablet) 196 else if (m.isLandscape) 118 else 148)
            binding.tvQuizQuestion.setTextSize(TypedValue.COMPLEX_UNIT_SP, if (m.isTablet) 18f else 17f)
        }
        binding.advLeftPane.layoutParams = leftLp
        binding.advRightPane.layoutParams = rightLp
        binding.advBattleStage.layoutParams = stageLp
    }

    override fun onResume() {
        super.onResume()
        isResumed = true
        if (pausedAtMs > 0L && questionShownAtMs > 0L) {
            questionShownAtMs += (SystemClock.uptimeMillis() - pausedAtMs)
            pausedAtMs = 0L
        }
        mainHandler.removeCallbacks(chargeTicker)
        mainHandler.post(chargeTicker)
    }

    override fun onPause() {
        isResumed = false
        pausedAtMs = SystemClock.uptimeMillis()
        mainHandler.removeCallbacks(chargeTicker)
        super.onPause()
    }

    private fun normalizeDiff(raw: String?): String = when (raw?.trim()?.lowercase()) {
        "easy" -> "easy"
        "hard" -> "hard"
        else -> "normal"
    }

    private fun diffLabel(diff: String): String = when (diff) {
        "easy" -> "简单"
        "hard" -> "挑战"
        else -> "适中"
    }

    private fun switchDifficulty(newDiff: String) {
        if (busy || currentDiff == newDiff) return
        currentDiff = newDiff
        sound.playPat()
        updateDifficultyChips()
        resetChargeClock()
        binding.tvAdvStatus.text = "正在加载 ${childAge}岁 · ${diffLabel(currentDiff)} 难度在线题库..."
        fetchOnlineQuestions()
    }

    private fun updateDifficultyChips() {
        val baseLabel = serverAgeLabel.ifBlank { "${childAge}岁 · 在线题库" }
        val taskGoalHint = if (linkedTaskId.isNotEmpty()) {
            " · 🎯 任务「$linkedTaskLabel」需胜${linkedTargetWins}场"
        } else {
            ""
        }
        binding.tvQuizLevelInfo.text = "🌐 $baseLabel · 今日战利品 $adventureXpToday/$adventureXpLimit$taskGoalHint"
        val map = listOf(
            binding.btnDiffEasy to "easy",
            binding.btnDiffNormal to "normal",
            binding.btnDiffHard to "hard"
        )
        map.forEach { (btn, code) ->
            val active = code == currentDiff
            btn.backgroundTintList = ColorStateList.valueOf(
                Color.parseColor(if (active) "#2F6B4F" else "#E8EFEA")
            )
            btn.setTextColor(Color.parseColor(if (active) "#FFFFFF" else "#2F6B4F"))
        }
    }

    private fun loadFallbackQuestions() {
        val pool = when {
            childAge <= 5 -> listOf(
                QuizItem("生活", "过马路看到红灯亮起时，我们要怎么做？", listOf("停下来等绿灯", "赶紧跑过去", "闭上眼睛走"), 0, currentDiff),
                QuizItem("数学", "2 加 3 等于几？", listOf("4", "5", "6"), 1, currentDiff),
                QuizItem("认知", "熟了的大香蕉是什么颜色的？", listOf("黄色", "蓝色", "紫色"), 0, currentDiff),
                QuizItem("儿歌", "“白毛浮绿水，红掌拨清波”写的是哪种动物？", listOf("大白鹅", "小花猫", "长颈鹿"), 0, currentDiff)
            )
            childAge <= 7 -> listOf(
                QuizItem("语文", "“床前明月光”的下一句是什么？", listOf("疑是地上霜", "低头思故乡", "春眠不觉晓"), 0, currentDiff),
                QuizItem("数学", "8 + 5 等于多少？", listOf("12", "13", "14"), 1, currentDiff),
                QuizItem("科学", "太阳每天从哪个方向升起？", listOf("东边", "西边", "北边"), 0, currentDiff),
                QuizItem("趣味", "什么东西越洗越脏？", listOf("水", "肥皂", "毛巾"), 0, currentDiff)
            )
            childAge == 8 -> listOf(
                QuizItem("数学", "6 × 7 等于多少？", listOf("36", "42", "48"), 1, currentDiff),
                QuizItem("语文", "“白日依山尽”的下一句是？", listOf("黄河入海流", "欲穷千里目", "更上一层楼"), 0, currentDiff),
                QuizItem("科学", "1 米等于多少厘米？", listOf("10 厘米", "100 厘米", "1000 厘米"), 1, currentDiff),
                QuizItem("趣味", "把 18 个苹果平均分在 3 个盘子里，每盘几个？", listOf("6 个", "5 个", "9 个"), 0, currentDiff)
            )
            childAge <= 10 -> listOf(
                QuizItem("语文", "“飞流直下三千尺”描写的是哪座名山？", listOf("庐山", "泰山", "黄山"), 0, currentDiff),
                QuizItem("数学", "15 × 4 等于多少？", listOf("45", "60", "75"), 1, currentDiff),
                QuizItem("科学", "地球自转一周大约需要多长时间？", listOf("24 小时", "30 天", "365 天"), 0, currentDiff),
                QuizItem("英语", "英文 “Wednesday” 是星期几？", listOf("星期三", "星期二", "星期四"), 0, currentDiff)
            )
            else -> listOf(
                QuizItem("语文", "“落霞与孤鹜齐飞”出自王勃的哪篇作品？", listOf("《滕王阁序》", "《岳阳楼记》", "《醉翁亭记》"), 0, currentDiff),
                QuizItem("数学", "1 到 100 所有整数相加的和是多少？", listOf("5000", "5050", "4950"), 1, currentDiff),
                QuizItem("科学", "空气中体积占比最高的气体是哪种？", listOf("氮气（约 78%）", "氧气（约 21%）", "二氧化碳"), 0, currentDiff),
                QuizItem("英语", "“Practice makes perfect.” 意思是？", listOf("熟能生巧", "有志者事竟成", "千里之行始于足下"), 0, currentDiff)
            )
        }
        questions.clear()
        questions.addAll(pool.shuffled())
    }

    private fun fetchOnlineQuestions(appendMode: Boolean = false) {
        val baseUrl = ServerPrefs.getServerUrl(this).trimEnd('/')
        val token = ServerPrefs.getChildToken(this)
        if (baseUrl.isBlank() || token.isBlank()) return

        val reqAge = childAge
        val reqDiff = currentDiff
        val excludeParam = synchronized(seenQuestionIds) {
            seenQuestionIds.toList().takeLast(160).joinToString(",")
        }
        io.execute {
            try {
                val encodedExclude = URLEncoder.encode(excludeParam, "UTF-8")
                val url = "$baseUrl/api/child/questions?age=$reqAge&difficulty=$reqDiff&limit=40&exclude=$encodedExclude"
                val conn = (URL(url).openConnection() as HttpURLConnection).apply {
                    requestMethod = "GET"
                    setRequestProperty("Authorization", "Bearer $token")
                    connectTimeout = 5000
                    readTimeout = 5000
                }
                if (conn.responseCode == 200) {
                    val body = conn.inputStream.bufferedReader().readText()
                    val root = JSONObject(body)
                    val arr = root.optJSONArray("questions")
                    val fetchedAgeLabel = root.optString("age_label", "${reqAge}岁")
                    val serverAiEnabled = root.optBoolean("ai_enabled", false)
                    if (arr != null && arr.length() > 0) {
                        val loaded = mutableListOf<QuizItem>()
                        for (i in 0 until arr.length()) {
                            val o = arr.getJSONObject(i)
                            val optsArr = o.optJSONArray("options") ?: continue
                            val opts = (0 until optsArr.length()).map { optsArr.getString(it) }
                            val qText = o.optString("question", "")
                            if (opts.size >= 2 && qText.isNotBlank()) {
                                loaded.add(
                                    QuizItem(
                                        category = o.optString("category", "综合"),
                                        question = qText,
                                        options = opts,
                                        answerIdx = o.optInt("answer_idx", 0),
                                        difficulty = o.optString("difficulty", reqDiff),
                                        id = o.optString("id", ""),
                                        explain = o.optString("explain", ""),
                                        isCustom = o.optBoolean("is_custom", false),
                                        isAiBoss = false
                                    )
                                )
                            }
                        }
                        if (loaded.isNotEmpty()) {
                            // 家长推送的定制闯关题保持优先靠前出现，普通大题库打乱混排
                            val customs = loaded.filter { it.isCustom }.toMutableList()
                            val normals = loaded.filter { !it.isCustom }.toMutableList().apply { shuffle() }
                            val merged = customs + normals
                            runOnUiThread {
                                if (currentDiff != reqDiff) return@runOnUiThread
                                aiEnabled = serverAiEnabled
                                this@AdventureActivity.serverAgeLabel = fetchedAgeLabel.ifBlank { "${reqAge}岁" }
                                updateDifficultyChips()
                                val existingTexts = questions.map { it.question }.toSet()
                                val unseen = merged.filter {
                                    !seenQuestionTexts.contains(it.question) && !existingTexts.contains(it.question)
                                }
                                if (appendMode) {
                                    questions.addAll(if (unseen.isNotEmpty()) unseen else merged)
                                } else {
                                    questions.clear()
                                    questions.addAll(if (unseen.isNotEmpty()) unseen else merged)
                                    qIndex = 0
                                    if (monsterHp > 0) {
                                        showCurrentQuestion()
                                        val customHint = if (customs.isNotEmpty()) "含 ${customs.size} 道爸妈定制题 · " else ""
                                        val diffHint = if (reqDiff == "hard") "进阶挑战（含英语与数学拓展）" else "${diffLabel(reqDiff)}难度"
                                        binding.tvAdvStatus.text = "${customHint}大题库已就绪（${diffHint}），答对充能击败怪兽！"
                                    }
                                    if (aiEnabled) {
                                        fetchAiBossQuestions()
                                    }
                                }
                            }
                        }
                    }
                }
                conn.disconnect()
            } catch (_: Exception) {
                // 离线时使用适配当前年龄的本地兜底题库
            }
        }
    }

    private fun fastCritThresholdMs(): Long = if (childAge <= 5) 10_000L else 8_000L

    private fun slimeChargeIntervalMs(): Long = when (currentDiff) {
        "easy" -> 0L // 简单模式不设超时压迫，仅在答错时史莱姆反击
        "hard" -> if (childAge <= 5) 28_000L else 22_000L
        else -> if (childAge <= 5) 35_000L else 28_000L
    }

    private fun resetChargeClock() {
        questionShownAtMs = SystemClock.uptimeMillis()
        binding.pbSlimeCharge.progress = 0
    }

    private fun updateHpUi() {
        val hearts = "💖".repeat(petHp) + "🤍".repeat((maxPetHp - petHp).coerceAtLeast(0))
        binding.tvPetHp.text = "$hearts ${petDisplayName}元气 $petHp/$maxPetHp"
        binding.pbPetHp.max = maxPetHp
        binding.pbPetHp.progress = petHp
        binding.tvAdvHp.text = "史莱姆 $monsterHp/$maxHp"
        binding.tvSlimeHpBarLabel.text = "🫧 拖延史莱姆 $monsterHp/$maxHp"
        binding.pbMonsterHp.max = maxHp
        binding.pbMonsterHp.progress = monsterHp
    }

    private fun updateSlimeChargeBar() {
        if (busy || monsterHp <= 0 || petHp <= 0 || questions.isEmpty()) return
        val interval = slimeChargeIntervalMs()
        val fastSec = (fastCritThresholdMs() / 1000L).toInt()
        if (interval <= 0L) {
            binding.pbSlimeCharge.progress = 0
            binding.tvSlimeCharge.text = "🌱 简单模式不限时 · ${fastSec}秒内答对可触发 ⚡ 闪电暴击"
            return
        }
        val now = SystemClock.uptimeMillis()
        if (questionShownAtMs <= 0L) questionShownAtMs = now
        val elapsed = (now - questionShownAtMs).coerceAtLeast(0L)
        val pct = ((elapsed * 100L) / interval).toInt().coerceIn(0, 100)
        binding.pbSlimeCharge.progress = pct
        val remainSec = (((interval - elapsed) + 999L) / 1000L).coerceAtLeast(0L)
        if (elapsed <= fastCritThresholdMs()) {
            val fastRemain = (((fastCritThresholdMs() - elapsed) + 999L) / 1000L).coerceAtLeast(1L)
            binding.tvSlimeCharge.text = "⚡ ${fastRemain}s 内答对触发闪电暴击 · 史莱姆蓄力 ${remainSec}s"
        } else {
            binding.tvSlimeCharge.text = "🫧 史莱姆泡泡蓄力中（${remainSec}s 后吐泡泡攻击）"
        }
        if (elapsed >= interval) {
            triggerSlimeCounterAttack(attackLabel = "懒洋洋泡泡!", advanceQuestion = false, reasonText = "🫧 史莱姆泡泡蓄满啦！回答加快节奏就能打断它哦~")
        }
    }

    private fun showCurrentQuestion() {
        if (questions.isEmpty()) return
        val q = questions[qIndex % questions.size]
        if (q.id.isNotBlank()) {
            synchronized(seenQuestionIds) {
                seenQuestionIds.add(q.id)
            }
        }
        seenQuestionTexts.add(q.question)
        lastWrongChoice = ""
        explainLoading = false
        binding.btnQuizExplainAsk.visibility = View.GONE
        binding.btnQuizExplainAsk.isEnabled = true
        binding.llQuizExplainCard.visibility = View.GONE

        when {
            q.isCustom -> {
                binding.tvQuizCat.text = "👨‍👩‍👧 爸妈定制 · ${q.category}"
                binding.tvQuizCat.setTextColor(Color.parseColor("#4338CA"))
                binding.tvQuizCat.setBackgroundColor(Color.parseColor("#EEF2FF"))
            }
            q.isAiBoss -> {
                binding.tvQuizCat.text = "✨ AI 奇思妙想 Boss 题（双倍重击） · ${q.category}"
                binding.tvQuizCat.setTextColor(Color.parseColor("#B8621B"))
                binding.tvQuizCat.setBackgroundColor(Color.parseColor("#FFF4E5"))
            }
            else -> {
                binding.tvQuizCat.text = "${q.category} · ${diffLabel(q.difficulty)}"
                binding.tvQuizCat.setTextColor(Color.parseColor("#2F6B4F"))
                binding.tvQuizCat.setBackgroundColor(Color.parseColor("#E8F2EC"))
            }
        }
        binding.tvQuizQuestion.text = q.question

        val btns = listOf(binding.btnOpt0, binding.btnOpt1, binding.btnOpt2)
        val labels = listOf("A", "B", "C")
        btns.forEachIndexed { idx, btn ->
            if (idx < q.options.size) {
                btn.visibility = View.VISIBLE
                btn.text = "${labels[idx]}. ${q.options[idx]}"
            } else {
                btn.visibility = View.GONE
            }
        }
        binding.btnAdvNextRound.visibility = View.GONE
        resetChargeClock()
    }

    /**
     * 后台异步悄悄请求 2 道 AI 新题注入本局后续关卡，不阻塞开局秒开手感。
     */
    private fun fetchAiBossQuestions() {
        if (!aiEnabled || aiBossFetchInFlight || isFinishing || isDestroyed) return
        aiBossFetchInFlight = true
        val reqDiff = currentDiff
        val payload = JSONObject().apply {
            put("age", childAge)
            put("difficulty", reqDiff)
            put("count", 2)
            put("excludeQuestions", JSONArray(seenQuestionTexts.toList().takeLast(12)))
        }
        api.request("POST", "/api/child/ai/quiz-generate", payload) { res ->
            aiBossFetchInFlight = false
            if (isFinishing || isDestroyed || !res.ok || res.json == null || reqDiff != currentDiff) return@request
            val arr = res.json.optJSONArray("questions") ?: return@request
            val existingTexts = questions.map { it.question }.toSet()
            val aiItems = mutableListOf<QuizItem>()
            for (i in 0 until arr.length()) {
                val o = arr.optJSONObject(i) ?: continue
                val optsArr = o.optJSONArray("options") ?: continue
                val opts = (0 until optsArr.length()).map { optsArr.optString(it, "") }.filter { it.isNotBlank() }
                val qt = o.optString("question", "").trim()
                if (opts.size >= 2 && qt.isNotBlank() && !existingTexts.contains(qt) && !seenQuestionTexts.contains(qt)) {
                    aiItems.add(
                        QuizItem(
                            category = o.optString("category", "AI趣题"),
                            question = qt,
                            options = opts,
                            answerIdx = o.optInt("answer_idx", 0),
                            difficulty = reqDiff,
                            id = o.optString("id", ""),
                            explain = o.optString("explain", ""),
                            isCustom = false,
                            isAiBoss = true
                        )
                    )
                }
            }
            if (aiItems.isNotEmpty() && monsterHp > 0) {
                val insertAt = minOf(qIndex + 1, questions.size)
                questions.addAll(insertAt, aiItems)
            }
        }
    }

    /**
     * 孩子答错后主动点击「听小老师讲讲」：调用 AI 错题讲解接口（若未开启 AI 则返回本地温和提示）并用语音朗读。
     */
    private fun requestAiQuizExplanation() {
        if (questions.isEmpty() || explainLoading) return
        val q = questions[qIndex % questions.size]
        explainLoading = true
        binding.btnQuizExplainAsk.visibility = View.GONE
        binding.llQuizExplainCard.visibility = View.VISIBLE
        binding.tvQuizExplainTitle.text = if (aiEnabled) "💡 AI 小老师正在思考怎么讲最容易懂..." else "💡 小老师来给你提示"
        binding.tvQuizExplainBody.text = "稍等片刻，马上就好~"

        val payload = JSONObject().apply {
            put("question", q.question)
            put("options", JSONArray(q.options))
            put("answerIdx", q.answerIdx)
            put("chosen", lastWrongChoice)
            put("age", childAge)
        }
        api.request("POST", "/api/child/ai/quiz-explain", payload) { res ->
            explainLoading = false
            if (isFinishing || isDestroyed) return@request
            val rightAns = q.options.getOrNull(q.answerIdx).orEmpty()
            val fallbackText = q.explain.ifBlank {
                "正确答案是「$rightAns」。再读一遍题干关键词就能找到线索啦，下题继续冲！"
            }
            val serverExplain = res.json?.optString("explain", "")?.trim().orEmpty()
            val isAi = res.ok && (res.json?.optBoolean("ai_generated", false) == true) && serverExplain.isNotEmpty()
            val finalExplain = if (serverExplain.isNotEmpty()) serverExplain else fallbackText
            binding.tvQuizExplainTitle.text = if (isAi) "💡 AI 小老师温柔讲解" else "💡 解题小贴士"
            binding.tvQuizExplainBody.text = finalExplain
            if (!sound.isMuted()) {
                sound.speakWithCloudFallback(finalExplain, allowPreset = false)
            }
        }
    }

    private fun submitAnswer(choiceIdx: Int) {
        if (busy || monsterHp <= 0 || petHp <= 0 || questions.isEmpty()) return
        val q = questions[qIndex % questions.size]
        val answerCostMs = (SystemClock.uptimeMillis() - questionShownAtMs).coerceAtLeast(0L)
        if (choiceIdx == q.answerIdx) {
            busy = true
            binding.btnQuizExplainAsk.visibility = View.GONE
            binding.llQuizExplainCard.visibility = View.GONE
            val dmg = if (q.isAiBoss) 2 else 1
            val nextMonsterHp = (monsterHp - dmg).coerceAtLeast(0)
            val isFatal = nextMonsterHp == 0
            val isFastCrit = answerCostMs <= fastCritThresholdMs()
            if (isFastCrit) fastCritCountInRound += 1
            binding.pbSlimeCharge.progress = 0
            binding.tvAdvStatus.text = when {
                q.isAiBoss -> "✨ AI Boss 题答对！${petDisplayName}打出双倍元气重击！"
                isFastCrit -> "⚡ 反应神速！${petDisplayName}发动「闪电暴击」！"
                else -> "⚡ 答对了！${petDisplayName}蓄力发动元气暴击！"
            }
            binding.advBattleStage.triggerAttack(
                isFinishingBlow = isFatal,
                isLightningCrit = isFastCrit || q.isAiBoss,
                onHit = {
                    sound.playFeed()
                    binding.advBattleStage.setMonsterHp(nextMonsterHp, maxHp)
                },
                onWin = {
                    monsterHp = nextMonsterHp
                    binding.advBattleStage.setMonsterHp(monsterHp, maxHp)
                    updateHpUi()
                    busy = false
                    if (monsterHp == 0) {
                        roundsCleared += 1
                        sound.playVictoryFanfare()
                        sound.speak("太棒了，拖延怪被击败啦！")
                        binding.tvAdvStatus.text = "🎉 太棒了！拖延史莱姆被彻底击败啦！"
                        binding.btnOpt0.visibility = View.GONE
                        binding.btnOpt1.visibility = View.GONE
                        binding.btnOpt2.visibility = View.GONE
                        binding.btnAdvNextRound.visibility = View.VISIBLE
                        showVictoryDialog()
                    } else {
                        sound.playPat()
                        advanceToNextUnseenQuestion()
                        binding.tvAdvStatus.text = when {
                            q.isAiBoss -> "✨ 双倍重击命中！史莱姆还剩 $monsterHp 滴血！"
                            isFastCrit -> "⚡ 闪电暴击命中！史莱姆还剩 $monsterHp 滴血！"
                            else -> "命中！史莱姆还剩 $monsterHp 滴血！"
                        }
                    }
                }
            )
        } else {
            wrongCountInRound += 1
            lastWrongChoice = q.options.getOrNull(choiceIdx).orEmpty()
            triggerSlimeCounterAttack(
                attackLabel = "反击泡泡!",
                advanceQuestion = false,
                reasonText = "🫧 答错啦，再想想看，或点下方「💡 听小老师讲一讲」哦~"
            )
        }
    }

    private fun triggerSlimeCounterAttack(attackLabel: String, advanceQuestion: Boolean, reasonText: String) {
        if (busy || monsterHp <= 0 || petHp <= 0) return
        busy = true
        binding.pbSlimeCharge.progress = 0
        val isKnockout = (petHp - 1) <= 0
        binding.tvAdvStatus.text = "⚠️ 史莱姆蓄力吐出泡泡反击过来啦！"
        binding.advBattleStage.triggerEnemyAttack(
            isKnockout = isKnockout,
            attackLabel = attackLabel,
            onHit = {
                sound.playError()
                val nextPetHp = (petHp - 1).coerceAtLeast(0)
                binding.advBattleStage.setPetHp(nextPetHp, maxPetHp)
            },
            onDone = {
                petHp = (petHp - 1).coerceAtLeast(0)
                binding.advBattleStage.setPetHp(petHp, maxPetHp)
                updateHpUi()
                busy = false
                if (petHp <= 0) {
                    binding.tvAdvStatus.text = "🫧 ${petDisplayName}被懒洋洋泡泡包住啦，休息一下满血再战！"
                    showDefeatDialog()
                } else {
                    if (advanceQuestion) {
                        advanceToNextUnseenQuestion()
                    } else {
                        resetChargeClock()
                        if (lastWrongChoice.isNotEmpty() && binding.llQuizExplainCard.visibility != View.VISIBLE) {
                            binding.btnQuizExplainAsk.visibility = View.VISIBLE
                        }
                    }
                    binding.tvAdvStatus.text = reasonText
                }
            }
        )
    }

    /**
     * 战斗胜利后弹出祝贺弹窗并展示本轮战绩。
     */
    private fun showVictoryDialog() {
        if (isFinishing || isDestroyed) return
        val dp = resources.displayMetrics.density
        val pad = (22 * dp).toInt()
        val card = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(pad, pad, pad, (16 * dp).toInt())
            background = GradientDrawable().apply {
                setColor(Color.parseColor("#FFFDF7"))
                cornerRadius = 20 * dp
                setStroke((2 * dp).toInt(), Color.parseColor("#E69A2B"))
            }
        }

        val iconTv = TextView(this).apply {
            text = "🏆"
            textSize = 46f
            gravity = Gravity.CENTER
        }
        val titleTv = TextView(this).apply {
            text = "🎉 战斗大获全胜！"
            textSize = 21f
            setTypeface(null, Typeface.BOLD)
            setTextColor(Color.parseColor("#233128"))
            gravity = Gravity.CENTER
            setPadding(0, (6 * dp).toInt(), 0, (4 * dp).toInt())
        }
        val accuracyHint = when {
            wrongCountInRound == 0 && fastCritCountInRound >= 2 -> "全对 + ${fastCritCountInRound}次闪电暴击，极速反应超神！"
            wrongCountInRound == 0 -> "全对通关，稳扎稳打真厉害！"
            else -> "坚持思考，成功逆袭击败史莱姆！"
        }
        val detailTv = TextView(this).apply {
            text = "第 $roundsCleared 关拖延史莱姆已被彻底打跑啦！\n$accuracyHint\n（适用题库：${childAge}岁 · ${diffLabel(currentDiff)}难度）"
            textSize = 14.5f
            setTextColor(Color.parseColor("#2F6B4F"))
            gravity = Gravity.CENTER
            setLineSpacing(6f, 1.15f)
            setPadding(0, (6 * dp).toInt(), 0, (4 * dp).toInt())
        }
        val rewardTv = TextView(this).apply {
            text = "⏳ 正在结算本场战斗成长值奖励..."
            textSize = 14f
            setTypeface(null, Typeface.BOLD)
            setTextColor(Color.parseColor("#B8621B"))
            gravity = Gravity.CENTER
            setPadding((10 * dp).toInt(), (8 * dp).toInt(), (10 * dp).toInt(), (8 * dp).toInt())
            background = GradientDrawable().apply {
                setColor(Color.parseColor("#FFF4D6"))
                cornerRadius = 12 * dp
            }
        }
        val rewardLp = LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            LinearLayout.LayoutParams.WRAP_CONTENT
        ).apply {
            topMargin = (8 * dp).toInt()
        }
        rewardTv.layoutParams = rewardLp

        card.addView(iconTv)
        card.addView(titleTv)
        card.addView(detailTv)
        card.addView(rewardTv)

        sessionTotalWins += 1
        sessionWinsByDiff[currentDiff] = (sessionWinsByDiff[currentDiff] ?: 0) + 1
        publishSessionResult(currentDiff)

        AlertDialog.Builder(this)
            .setView(card)
            .setCancelable(false)
            .setPositiveButton("⚔️ 再来一关") { _, _ ->
                sound.playPat()
                resetRound()
            }
            .setNegativeButton(if (linkedTaskId.isNotEmpty()) "✅ 返回主页领奖励" else "🏠 返回主页") { _, _ ->
                finish()
            }
            .show()

        claimAdventureWinReward(rewardTv)
    }

    private fun publishSessionResult(lastWinDiff: String) {
        val payload = JSONObject().apply {
            put("taskId", linkedTaskId)
            put("sessionTotalWins", sessionTotalWins)
            put("lastWinDifficulty", lastWinDiff)
            put("sessionWinsByDiff", JSONObject().apply {
                for (k in listOf("easy", "normal", "hard")) {
                    put(k, sessionWinsByDiff[k] ?: 0)
                }
            })
            serverWinsByDiff?.let { put("todayWinsByDiff", it) }
        }
        setResult(RESULT_OK, Intent().putExtra(EXTRA_ADVENTURE_RESULT_JSON, payload.toString()))
    }

    /**
     * 向后端结算本场冒险战斗胜利奖励（赢一场 +1 成长值，每日上限 10 点，并记录难度胜场）。
     */
    private fun claimAdventureWinReward(rewardTv: TextView) {
        val baseUrl = ServerPrefs.getServerUrl(this).trimEnd('/')
        val token = ServerPrefs.getChildToken(this)
        if (baseUrl.isBlank() || token.isBlank()) {
            rewardTv.text = "⚠️ 离线练习模式，暂未结算成长值"
            return
        }
        val winDiff = currentDiff
        val todayStr = SimpleDateFormat("yyyy-MM-dd", Locale.US).format(Date())
        io.execute {
            try {
                val url = "$baseUrl/api/child/adventure-win"
                val conn = (URL(url).openConnection() as HttpURLConnection).apply {
                    requestMethod = "POST"
                    doOutput = true
                    setRequestProperty("Authorization", "Bearer $token")
                    setRequestProperty("Content-Type", "application/json; charset=utf-8")
                    connectTimeout = 5000
                    readTimeout = 5000
                }
                val payload = JSONObject()
                    .put("date", todayStr)
                    .put("difficulty", winDiff)
                    .toString()
                conn.outputStream.use { it.write(payload.toByteArray(Charsets.UTF_8)) }
                val code = conn.responseCode
                val body = if (code in 200..299) {
                    conn.inputStream.bufferedReader().readText()
                } else {
                    conn.errorStream?.bufferedReader()?.readText().orEmpty()
                }
                conn.disconnect()

                if (code in 200..299) {
                    val obj = JSONObject(body)
                    val earned = obj.optInt("earned_xp", 0)
                    val todayXp = obj.optInt("today_adventure_xp", adventureXpToday)
                    val limit = obj.optInt("daily_limit", adventureXpLimit)
                    val remaining = obj.optInt("remaining", (limit - todayXp).coerceAtLeast(0))
                    val reachedLimit = obj.optBoolean("reached_limit", todayXp >= limit)
                    val winsObj = obj.optJSONObject("today_wins_by_diff")
                    runOnUiThread {
                        if (isFinishing || isDestroyed) return@runOnUiThread
                        adventureXpToday = todayXp
                        adventureXpLimit = limit
                        if (winsObj != null) {
                            serverWinsByDiff = winsObj
                        }
                        publishSessionResult(winDiff)
                        updateDifficultyChips()
                        val qualifiesTask = linkedTaskId.isNotEmpty() &&
                            GrowthMeta.adventureDiffRank(winDiff) >= GrowthMeta.adventureDiffRank(linkedMinDiff)
                        val taskSuffix = when {
                            linkedTaskId.isEmpty() -> ""
                            qualifiesTask -> "\n🎯 已记入任务「$linkedTaskLabel」胜场，返回主页即可自动打卡！"
                            else -> "\n⚠️ 当前难度低于任务要求，切换更高难度再赢一场即可计入任务哦~"
                        }
                        val baseReward = if (earned > 0) {
                            "🌟 成长值 +$earned！今日战斗已获 $todayXp/$limit 点（还可领 $remaining 点）"
                        } else if (reachedLimit) {
                            "🏅 今日战斗奖励已达上限（$todayXp/$limit 成长值），继续闯关胜场仍会计入任务！"
                        } else {
                            "🎉 挑战成功！今日战斗已获 $todayXp/$limit 成长值"
                        }
                        rewardTv.text = baseReward + taskSuffix
                    }
                } else {
                    runOnUiThread {
                        if (!isFinishing && !isDestroyed) {
                            rewardTv.text = "⚠️ 奖励结算失败，请检查网络连接"
                        }
                    }
                }
            } catch (_: Exception) {
                runOnUiThread {
                    if (!isFinishing && !isDestroyed) {
                        rewardTv.text = "⚠️ 网络波动，成长值奖励结算失败"
                    }
                }
            }
        }
    }

    /**
     * 宠物元气心耗尽时的温和鼓励弹窗，支持立即满血复活再战。
     */
    private fun showDefeatDialog() {
        if (isFinishing || isDestroyed) return
        val dp = resources.displayMetrics.density
        val pad = (22 * dp).toInt()
        val card = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(pad, pad, pad, (16 * dp).toInt())
            background = GradientDrawable().apply {
                setColor(Color.parseColor("#FAF5FF"))
                cornerRadius = 20 * dp
                setStroke((2 * dp).toInt(), Color.parseColor("#7B2CBF"))
            }
        }
        card.addView(TextView(this).apply {
            text = "👾"
            textSize = 44f
            gravity = Gravity.CENTER
        })
        card.addView(TextView(this).apply {
            text = "${petDisplayName}被拖延粘液困住啦~"
            textSize = 20f
            setTypeface(null, Typeface.BOLD)
            setTextColor(Color.parseColor("#4C1D95"))
            gravity = Gravity.CENTER
            setPadding(0, (6 * dp).toInt(), 0, (4 * dp).toInt())
        })
        card.addView(TextView(this).apply {
            text = "深呼吸放松 1 秒钟，给${petDisplayName}充满 ${maxPetHp} 颗元气心，咱们立刻继续打跑史莱姆！"
            textSize = 14f
            setTextColor(Color.parseColor("#2F6B4F"))
            gravity = Gravity.CENTER
            setLineSpacing(6f, 1.15f)
            setPadding(0, (6 * dp).toInt(), 0, (4 * dp).toInt())
        })

        AlertDialog.Builder(this)
            .setView(card)
            .setCancelable(false)
            .setPositiveButton("💖 元气满血再战") { _, _ ->
                sound.playPat()
                resetRound()
            }
            .setNegativeButton("🏠 返回主页") { _, _ ->
                finish()
            }
            .show()
    }

    private fun advanceToNextUnseenQuestion() {
        if (questions.isNotEmpty()) {
            var nextIdx = (qIndex + 1) % questions.size
            var checked = 0
            while (checked < questions.size && seenQuestionTexts.contains(questions[nextIdx].question)) {
                nextIdx = (nextIdx + 1) % questions.size
                checked++
            }
            qIndex = nextIdx
        }
        showCurrentQuestion()
        // 剩余未做题目不足 10 道时，静默续拉新一批去重后的在线+动态大题库追加到队尾
        val remaining = questions.count { !seenQuestionTexts.contains(it.question) }
        if (remaining < 10) {
            fetchOnlineQuestions(appendMode = true)
        }
    }

    private fun resetRound() {
        monsterHp = maxHp
        petHp = maxPetHp
        wrongCountInRound = 0
        fastCritCountInRound = 0
        binding.advBattleStage.setMonsterHp(maxHp, maxHp)
        binding.advBattleStage.setPetHp(maxPetHp, maxPetHp)
        updateHpUi()
        advanceToNextUnseenQuestion()
        if (aiEnabled && questions.count { it.isAiBoss && !seenQuestionTexts.contains(it.question) } < 2) {
            fetchAiBossQuestions()
        }
        binding.tvAdvStatus.text = "新的史莱姆拖延怪跳出来啦！双方各 $maxHp 滴血，答题充能击败它！"
    }

    override fun onDestroy() {
        mainHandler.removeCallbacks(chargeTicker)
        sound.release()
        api.shutdown()
        io.shutdownNow()
        super.onDestroy()
    }
}
