package com.growthbuddy.child

import android.content.res.Configuration
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Bundle
import android.view.Gravity
import android.view.View
import android.widget.Button
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.TextView
import android.widget.Toast
import androidx.appcompat.app.AlertDialog
import androidx.appcompat.app.AppCompatActivity
import com.growthbuddy.child.databinding.ActivityChallengesBinding
import org.json.JSONObject
import java.net.URLEncoder
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/**
 * 儿童端「🏅 打卡挑战与徽章墙」二级页面（位于「🧭 发现」模块下）：
 * - 孩子自主领取家长发布的连续打卡挑战。
 * - 查看当前连签进度，达标后在「🏆 我的徽章墙」收藏并挑选一枚佩戴到小屋名字旁。
 */
class ChallengesActivity : AppCompatActivity() {

    companion object {
        const val EXTRA_INITIAL_TAB = "extra_initial_tab"
    }

    private lateinit var binding: ActivityChallengesBinding
    private lateinit var api: ApiClient
    private lateinit var sound: NativeSoundEngine

    private var activeTab: String = "board" // board | badges
    private var boardData = ChallengesBoardData(emptyList(), emptyList(), emptyList(), "")

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        binding = ActivityChallengesBinding.inflate(layoutInflater)
        setContentView(binding.root)

        api = ApiClient(this)
        sound = NativeSoundEngine(this)

        if (intent.getStringExtra(EXTRA_INITIAL_TAB) == "badges") {
            activeTab = "badges"
        }

        binding.btnChallengesBack.setOnClickListener { finish() }
        binding.btnChallengesRefresh.setOnClickListener { loadChallenges() }
        binding.btnTabChallengeBoard.setOnClickListener {
            sound.playPat()
            activeTab = "board"
            renderContent()
        }
        binding.btnTabBadgeWall.setOnClickListener {
            sound.playPat()
            activeTab = "badges"
            renderContent()
        }
        binding.challengesSwipeRefresh.setColorSchemeColors(0xFF2F6B4F.toInt(), 0xFFE8913A.toInt())
        binding.challengesSwipeRefresh.setOnRefreshListener { loadChallenges() }

        applyResponsiveLayout()
        syncTabButtons()
        loadChallenges()
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        applyResponsiveLayout()
    }

    private fun applyResponsiveLayout() {
        val m = ResponsiveUi.metrics(this)
        val maxDp = if (m.isTablet) 760 else 1200
        ResponsiveUi.applyCenteredMaxWidth(this, binding.challengesContentWrap, maxDp)
        ResponsiveUi.applyCenteredMaxWidth(this, binding.challengesTopBar, 1140)
    }

    private fun todayStr(): String = SimpleDateFormat("yyyy-MM-dd", Locale.US).format(Date())

    private fun loadChallenges() {
        if (!binding.challengesSwipeRefresh.isRefreshing) {
            binding.challengesLoading.visibility = View.VISIBLE
        }
        val dEnc = URLEncoder.encode(todayStr(), "UTF-8")
        api.request("GET", "/api/child/challenges?date=$dEnc") { res ->
            binding.challengesLoading.visibility = View.GONE
            binding.challengesSwipeRefresh.isRefreshing = false
            if (!res.ok || res.json == null) {
                Toast.makeText(this, res.error ?: "读取打卡挑战失败", Toast.LENGTH_SHORT).show()
                return@request
            }
            boardData = ChallengeMeta.parseChallengesBoard(res.json)
            renderContent()
        }
    }

    private fun syncTabButtons() {
        val boardOn = activeTab == "board"
        styleTabBtn(binding.btnTabChallengeBoard, boardOn)
        styleTabBtn(binding.btnTabBadgeWall, !boardOn)
        val challengeCount = boardData.active.size + boardData.available.size
        binding.btnTabChallengeBoard.text = if (challengeCount > 0) "🔥 挑战中心 ($challengeCount)" else "🔥 挑战中心"
        binding.btnTabBadgeWall.text = "🏆 我的徽章墙 (${boardData.badges.size})"
        binding.tvChallengesTip.text = if (boardOn) {
            "从接下挑战当天起连续打卡关联任务即可解锁专属徽章；若中断一天连签会归零重计哦！"
        } else {
            "点选任意已获徽章「佩戴到小屋」，它就会闪耀在你的小屋名字旁边！"
        }
    }

    private fun styleTabBtn(btn: Button, selected: Boolean) {
        btn.background = GradientDrawable().apply {
            cornerRadius = dp(10).toFloat()
            if (selected) {
                setColor(0xFF2F6B4F.toInt())
            } else {
                setColor(0xFFF3EFE6.toInt())
            }
        }
        btn.setTextColor(if (selected) Color.WHITE else 0xFF6B6052.toInt())
    }

    private fun renderContent() {
        syncTabButtons()
        val box = binding.challengesListContainer
        box.removeAllViews()
        if (activeTab == "badges") {
            renderBadgesWall(box)
        } else {
            renderChallengeBoard(box)
        }
    }

    private fun renderChallengeBoard(box: LinearLayout) {
        if (boardData.active.isEmpty() && boardData.available.isEmpty()) {
            addEmptyCard(box, "🏅 暂时还没有新的打卡挑战", "可以让爸妈在家长端「任务 → 打卡挑战」为你发布连续打卡新挑战哦~")
            return
        }

        if (boardData.active.isNotEmpty()) {
            addSectionHeader(box, "🔥 正在冲刺中（${boardData.active.size}）")
            boardData.active.forEach { ch ->
                box.addView(buildActiveChallengeCard(ch))
            }
        }

        if (boardData.available.isNotEmpty()) {
            addSectionHeader(box, "✨ 可领取新挑战（${boardData.available.size}）")
            boardData.available.forEach { ch ->
                box.addView(buildAvailableChallengeCard(ch))
            }
        }
    }

    private fun buildActiveChallengeCard(ch: ChildChallengeItem): LinearLayout {
        val card = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(14), dp(12), dp(14), dp(12))
            background = GradientDrawable().apply {
                cornerRadius = dp(15).toFloat()
                setColor(Color.WHITE)
                setStroke(dp(1), if (ch.todayChecked) 0xFFB8D4C3.toInt() else 0xFFEDC68C.toInt())
            }
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(10) }
        }

        val tier = ChallengeMeta.tierStyle(ch.badgeTier)
        val topRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        topRow.addView(TextView(this).apply {
            text = ch.badgeEmoji
            textSize = 26f
            setPadding(0, 0, dp(10), 0)
        })
        val titleCol = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
        }
        titleCol.addView(TextView(this).apply {
            text = ch.title
            textSize = 15.5f
            setTypeface(null, Typeface.BOLD)
            setTextColor(0xFF233128.toInt())
        })
        titleCol.addView(TextView(this).apply {
            text = "${tier.emoji} ${tier.label}「${ch.badgeName}」 · 任务「${ch.taskLabel}」"
            textSize = 12f
            setTextColor(tier.accentHex)
            setPadding(0, dp(2), 0, 0)
        })
        topRow.addView(titleCol)

        topRow.addView(TextView(this).apply {
            text = if (ch.todayChecked) "✅ 今日已续签" else "⏳ 今日待打卡"
            textSize = 11.5f
            setTypeface(null, Typeface.BOLD)
            setTextColor(if (ch.todayChecked) 0xFF2F6B4F.toInt() else 0xFFC56C14.toInt())
            setPadding(dp(9), dp(4), dp(9), dp(4))
            background = GradientDrawable().apply {
                cornerRadius = dp(99).toFloat()
                setColor(if (ch.todayChecked) 0xFFEAF5EE.toInt() else 0xFFFFF4E5.toInt())
            }
        })
        card.addView(topRow)

        val progressRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { topMargin = dp(10) }
        }
        val pb = ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal).apply {
            max = ch.targetDays.coerceAtLeast(1)
            progress = ch.currentStreak.coerceIn(0, ch.targetDays)
            layoutParams = LinearLayout.LayoutParams(0, dp(10), 1f).apply { marginEnd = dp(10) }
        }
        progressRow.addView(pb)
        progressRow.addView(TextView(this).apply {
            text = "🔥 连续 ${ch.currentStreak}/${ch.targetDays} 天"
            textSize = 12.5f
            setTypeface(null, Typeface.BOLD)
            setTextColor(0xFFC56C14.toInt())
        })
        card.addView(progressRow)

        val reward = ChallengeMeta.rewardSummary(ch.bonusXp, ch.bonusCoupons)
        if (reward.isNotEmpty()) {
            card.addView(TextView(this).apply {
                text = "🎁 达成奖励：${ch.badgeEmoji} ${ch.badgeName} · $reward"
                textSize = 11.5f
                setTextColor(0xFF2F6B4F.toInt())
                setPadding(0, dp(6), 0, 0)
            })
        }
        return card
    }

    private fun buildAvailableChallengeCard(ch: ChildChallengeItem): LinearLayout {
        val tier = ChallengeMeta.tierStyle(ch.badgeTier)
        val card = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(14), dp(12), dp(14), dp(12))
            background = GradientDrawable().apply {
                cornerRadius = dp(15).toFloat()
                setColor(tier.cardBgHex)
                setStroke(dp(1), tier.borderHex)
            }
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(10) }
        }

        val topRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        topRow.addView(TextView(this).apply {
            text = ch.badgeEmoji
            textSize = 28f
            setPadding(0, 0, dp(12), 0)
        })
        val col = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
        }
        col.addView(TextView(this).apply {
            text = "${ch.title}  ·  ${tier.emoji} ${tier.label}"
            textSize = 15.5f
            setTypeface(null, Typeface.BOLD)
            setTextColor(0xFF233128.toInt())
        })
        val reward = ChallengeMeta.rewardSummary(ch.bonusXp, ch.bonusCoupons)
        val rewardPart = if (reward.isNotEmpty()) " + $reward" else ""
        col.addView(TextView(this).apply {
            text = "连续 ${ch.targetDays} 天完成「${ch.taskLabel}」可得${tier.label}「${ch.badgeName}」$rewardPart"
            textSize = 12f
            setTextColor(tier.accentHex)
            setPadding(0, dp(3), 0, 0)
        })
        if (ch.todayChecked) {
            col.addView(TextView(this).apply {
                text = "💡 你今天已经打过这个任务了，现在领取可直接记为第 1 天！"
                textSize = 11.5f
                setTextColor(0xFF2F6B4F.toInt())
                setPadding(0, dp(3), 0, 0)
            })
        }
        topRow.addView(col)
        card.addView(topRow)

        card.addView(Button(this).apply {
            text = "✋ 接下这个挑战"
            textSize = 13.5f
            setAllCaps(false)
            setTextColor(Color.WHITE)
            background = GradientDrawable().apply {
                cornerRadius = dp(12).toFloat()
                setColor(0xFFE8913A.toInt())
            }
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                dp(42)
            ).apply { topMargin = dp(10) }
            setOnClickListener {
                claimChallenge(ch)
            }
        })
        return card
    }

    private fun renderBadgesWall(box: LinearLayout) {
        if (boardData.badges.isEmpty()) {
            addEmptyCard(box, "🏆 徽章墙还空着呢", "先去「🔥 挑战中心」领一个挑战，坚持连续打卡赢取属于你的第一枚荣誉徽章吧！")
            return
        }
        boardData.badges.forEach { badge ->
            val tier = ChallengeMeta.tierStyle(badge.badgeTier)
            val card = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                setPadding(dp(14), dp(14), dp(14), dp(12))
                background = GradientDrawable().apply {
                    cornerRadius = dp(16).toFloat()
                    setColor(if (badge.equipped) tier.cardBgHex else Color.WHITE)
                    setStroke(dp(if (badge.equipped) 2 else 1), if (badge.equipped) tier.borderHex else 0xFFE5DCCB.toInt())
                }
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { bottomMargin = dp(10) }
            }

            val topRow = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
            }
            val emblem = TextView(this).apply {
                text = badge.badgeEmoji
                textSize = 30f
                gravity = Gravity.CENTER
                background = GradientDrawable().apply {
                    shape = GradientDrawable.OVAL
                    setColor(tier.pillBgHex)
                    setStroke(dp(1), tier.borderHex)
                }
                layoutParams = LinearLayout.LayoutParams(dp(56), dp(56)).apply { marginEnd = dp(12) }
            }
            topRow.addView(emblem)

            val col = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
            }
            col.addView(TextView(this).apply {
                text = "${badge.badgeName}  ${tier.emoji} ${tier.label}"
                textSize = 16.5f
                setTypeface(null, Typeface.BOLD)
                setTextColor(tier.accentHex)
            })
            col.addView(TextView(this).apply {
                text = "完成挑战：连续 ${badge.targetDays} 天「${badge.taskLabel}」"
                textSize = 12.5f
                setTextColor(0xFF5C5347.toInt())
                setPadding(0, dp(2), 0, 0)
            })
            if (badge.completedDate.isNotEmpty()) {
                col.addView(TextView(this).apply {
                    text = "🗓️ 获得于 ${badge.completedDate}"
                    textSize = 11.5f
                    setTextColor(0xFF8A7E6E.toInt())
                    setPadding(0, dp(2), 0, 0)
                })
            }
            topRow.addView(col)
            card.addView(topRow)

            card.addView(Button(this).apply {
                text = if (badge.equipped) "✅ 正在小屋佩戴（点击卸下）" else "✨ 佩戴到小屋名字旁"
                textSize = 13f
                setAllCaps(false)
                setTextColor(if (badge.equipped) 0xFF2F6B4F.toInt() else Color.WHITE)
                background = GradientDrawable().apply {
                    cornerRadius = dp(12).toFloat()
                    if (badge.equipped) {
                        setColor(0xFFEAF5EE.toInt())
                        setStroke(dp(1), 0xFFB8D4C3.toInt())
                    } else {
                        setColor(0xFF2F6B4F.toInt())
                    }
                }
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    dp(40)
                ).apply { topMargin = dp(10) }
                setOnClickListener {
                    equipBadge(if (badge.equipped) "" else badge.id, badge)
                }
            })
            box.addView(card)
        }
    }

    private fun claimChallenge(ch: ChildChallengeItem) {
        binding.challengesLoading.visibility = View.VISIBLE
        val payload = JSONObject().apply {
            put("challengeId", ch.challengeId)
            put("date", todayStr())
        }
        api.request("POST", "/api/child/challenges/claim", payload) { res ->
            binding.challengesLoading.visibility = View.GONE
            if (!res.ok || res.json == null) {
                sound.playError()
                Toast.makeText(this, res.error ?: "领取挑战失败", Toast.LENGTH_SHORT).show()
                return@request
            }
            sound.playWin()
            setResult(RESULT_OK)
            val cObj = res.json.optJSONObject("challenge")
            val status = cObj?.optString("status", "active") ?: "active"
            if (status == "completed") {
                AlertDialog.Builder(this)
                    .setTitle("${ch.badgeEmoji} 太棒了！解锁徽章「${ch.badgeName}」")
                    .setMessage("你已经完成该挑战条件，徽章已收入你的徽章墙！")
                    .setPositiveButton("去徽章墙看看") { _, _ ->
                        activeTab = "badges"
                        loadChallenges()
                    }
                    .show()
            } else {
                val initStreak = cObj?.optInt("current_streak", 0) ?: 0
                val msg = if (initStreak > 0) {
                    "🎉 已领取挑战！今天已完成第 1 天，继续加油！"
                } else {
                    "🎉 已领取「${ch.title}」，记得每天来小屋打卡哦！"
                }
                Toast.makeText(this, msg, Toast.LENGTH_SHORT).show()
                loadChallenges()
            }
        }
    }

    private fun equipBadge(badgeId: String, badge: ChildChallengeItem) {
        binding.challengesLoading.visibility = View.VISIBLE
        val payload = JSONObject().apply {
            put("badgeId", badgeId)
            put("date", todayStr())
        }
        api.request("POST", "/api/child/badge/equip", payload) { res ->
            binding.challengesLoading.visibility = View.GONE
            if (!res.ok) {
                sound.playError()
                Toast.makeText(this, res.error ?: "操作失败", Toast.LENGTH_SHORT).show()
                return@request
            }
            sound.playPat()
            setResult(RESULT_OK)
            val tip = if (badgeId.isEmpty()) "已卸下小屋佩戴徽章" else "✨ 已把「${badge.badgeEmoji} ${badge.badgeName}」佩戴到小屋名字旁！"
            Toast.makeText(this, tip, Toast.LENGTH_SHORT).show()
            loadChallenges()
        }
    }

    private fun addSectionHeader(box: LinearLayout, title: String) {
        box.addView(TextView(this).apply {
            text = title
            textSize = 13.5f
            setTypeface(null, Typeface.BOLD)
            setTextColor(0xFF233128.toInt())
            setPadding(dp(2), dp(6), dp(2), dp(6))
        })
    }

    private fun addEmptyCard(box: LinearLayout, title: String, sub: String) {
        val card = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(dp(18), dp(28), dp(18), dp(24))
            background = GradientDrawable().apply {
                cornerRadius = dp(16).toFloat()
                setColor(Color.WHITE)
                setStroke(dp(1), 0xFFE5DCCB.toInt())
            }
        }
        card.addView(TextView(this).apply {
            text = title
            textSize = 15.5f
            setTypeface(null, Typeface.BOLD)
            setTextColor(0xFF233128.toInt())
        })
        card.addView(TextView(this).apply {
            text = sub
            textSize = 12.5f
            gravity = Gravity.CENTER
            setTextColor(0xFF7D7263.toInt())
            setPadding(0, dp(6), 0, 0)
        })
        box.addView(card)
    }

    private fun dp(v: Int): Int = (v * resources.displayMetrics.density).toInt()

    override fun onDestroy() {
        sound.release()
        api.shutdown()
        super.onDestroy()
    }
}
