package com.growthbuddy.child

import android.content.res.Configuration
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Bundle
import android.view.Gravity
import android.view.View
import android.widget.Button
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import android.widget.Toast
import androidx.appcompat.app.AlertDialog
import androidx.appcompat.app.AppCompatActivity
import com.growthbuddy.child.databinding.ActivityCheckinHistoryBinding
import org.json.JSONArray
import org.json.JSONObject
import java.net.URLEncoder
import java.text.SimpleDateFormat
import java.util.Calendar
import java.util.Date
import java.util.Locale

/**
 * 儿童端「📋 打卡记录」二级页面：
 * - 参照家长端：支持按天（默认今天）/ 按周 / 按月筛选及上一周期、下一周期、回到当前导航。
 * - 支持切换「📋 打卡明细」「🖼️ 实拍照片墙」「📈 按任务汇总」视图。
 */
class CheckinHistoryActivity : AppCompatActivity() {

    private lateinit var binding: ActivityCheckinHistoryBinding
    private lateinit var api: ApiClient
    private lateinit var sound: NativeSoundEngine

    private var period: String = "day" // day | week | month
    private var offset: Int = 0
    private var viewMode: String = "details" // details | photos | summary

    private var startDate: String = ""
    private var endDate: String = ""
    private var cachedLogs: List<CheckinLog> = emptyList()
    private var cachedSummary: List<SummaryRow> = emptyList()

    private data class SummaryRow(
        val taskLabel: String,
        val count: Int,
        val totalPts: Int,
        val totalDuration: Int,
        val totalCount: Int
    )

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        binding = ActivityCheckinHistoryBinding.inflate(layoutInflater)
        setContentView(binding.root)

        api = ApiClient(this)
        sound = NativeSoundEngine(this)

        binding.btnHistoryBack.setOnClickListener {
            sound.playPat()
            finish()
        }
        binding.btnHistoryRefresh.setOnClickListener {
            sound.playPat()
            loadLogs()
        }
        binding.historySwipeRefresh.setColorSchemeColors(0xFF2F6B4F.toInt(), 0xFFE8913A.toInt())
        binding.historySwipeRefresh.setOnRefreshListener {
            sound.playPat()
            loadLogs()
        }

        binding.btnPeriodDay.setOnClickListener { selectPeriod("day") }
        binding.btnPeriodWeek.setOnClickListener { selectPeriod("week") }
        binding.btnPeriodMonth.setOnClickListener { selectPeriod("month") }

        binding.btnPrevPeriod.setOnClickListener {
            sound.playPat()
            offset++
            loadLogs()
        }
        binding.btnNextPeriod.setOnClickListener {
            if (offset > 0) {
                sound.playPat()
                offset--
                loadLogs()
            }
        }
        binding.btnCurPeriod.setOnClickListener {
            sound.playPat()
            offset = 0
            loadLogs()
        }

        binding.btnViewDetails.setOnClickListener { selectViewMode("details") }
        binding.btnViewPhotos.setOnClickListener { selectViewMode("photos") }
        binding.btnViewSummary.setOnClickListener { selectViewMode("summary") }

        applyResponsiveLayout()
        syncFilterButtons()
        loadLogs()
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        applyResponsiveLayout()
        renderContent()
    }

    private fun applyResponsiveLayout() {
        val m = ResponsiveUi.metrics(this)
        val maxW = if (m.isDesktopSplit) 980 else if (m.isTablet) 720 else 1200
        ResponsiveUi.applyCenteredMaxWidth(this, binding.historyTopBar, maxW, horizontalReserveDp = 28)
        ResponsiveUi.applyCenteredMaxWidth(this, binding.historyContentWrap, maxW, horizontalReserveDp = 28)
    }

    private fun dp(v: Int): Int = ResponsiveUi.dp(this, v)

    private fun selectPeriod(newPeriod: String) {
        if (period == newPeriod) return
        sound.playPat()
        period = newPeriod
        offset = 0
        syncFilterButtons()
        loadLogs()
    }

    private fun selectViewMode(mode: String) {
        if (viewMode == mode) return
        sound.playPat()
        viewMode = mode
        syncFilterButtons()
        renderContent()
    }

    private fun stylePillTab(btn: Button, active: Boolean) {
        btn.setTextColor(if (active) Color.WHITE else Color.parseColor("#5C5347"))
        btn.background = GradientDrawable().apply {
            cornerRadius = dp(10).toFloat()
            setColor(if (active) Color.parseColor("#2F6B4F") else Color.parseColor("#F3EDE1"))
        }
    }

    private fun periodDisplayName(): String = when (period) {
        "week" -> when (offset) {
            0 -> "本周"
            1 -> "上周"
            2 -> "上上周"
            else -> "$offset 周前"
        }
        "month" -> when (offset) {
            0 -> "本月"
            1 -> "上个月"
            2 -> "上上个月"
            else -> "$offset 个月前"
        }
        else -> when (offset) {
            0 -> "今天"
            1 -> "昨天"
            2 -> "前天"
            else -> "$offset 天前"
        }
    }

    private fun calcTargetDate(): String {
        val cal = Calendar.getInstance()
        when (period) {
            "week" -> cal.add(Calendar.DAY_OF_YEAR, -offset * 7)
            "month" -> {
                cal.add(Calendar.MONTH, -offset)
                cal.set(Calendar.DAY_OF_MONTH, 1)
            }
            else -> cal.add(Calendar.DAY_OF_YEAR, -offset)
        }
        return SimpleDateFormat("yyyy-MM-dd", Locale.US).format(cal.time)
    }

    private fun syncFilterButtons() {
        stylePillTab(binding.btnPeriodDay, period == "day")
        stylePillTab(binding.btnPeriodWeek, period == "week")
        stylePillTab(binding.btnPeriodMonth, period == "month")

        val unit = when (period) {
            "week" -> "周"
            "month" -> "月"
            else -> "天"
        }
        binding.btnPrevPeriod.text = "‹ 上一$unit"
        binding.btnNextPeriod.text = "下一$unit ›"
        binding.btnNextPeriod.isEnabled = offset > 0
        binding.btnNextPeriod.alpha = if (offset > 0) 1f else 0.45f
        binding.btnCurPeriod.visibility = if (offset > 0) View.VISIBLE else View.GONE
        binding.tvPeriodTitle.text = periodDisplayName()
        binding.tvPeriodSpan.text = when {
            startDate.isEmpty() -> calcTargetDate()
            startDate == endDate -> startDate
            else -> "$startDate ~ $endDate"
        }

        stylePillTab(binding.btnViewDetails, viewMode == "details")
        stylePillTab(binding.btnViewPhotos, viewMode == "photos")
        stylePillTab(binding.btnViewSummary, viewMode == "summary")
        val photoCount = cachedLogs.count { it.hasPhoto && it.photoUrl.isNotEmpty() }
        binding.btnViewPhotos.text = "🖼️ 照片墙 $photoCount"
    }

    private fun loadLogs() {
        if (!binding.historySwipeRefresh.isRefreshing) {
            binding.historyLoading.visibility = View.VISIBLE
        }
        syncFilterButtons()
        val pEnc = URLEncoder.encode(period, "UTF-8")
        val dEnc = URLEncoder.encode(calcTargetDate(), "UTF-8")
        api.request("GET", "/api/child/checkin-logs?period=$pEnc&date=$dEnc") { res ->
            binding.historyLoading.visibility = View.GONE
            binding.historySwipeRefresh.isRefreshing = false
            if (!res.ok || res.json == null) {
                Toast.makeText(this, res.error ?: "读取打卡记录失败", Toast.LENGTH_SHORT).show()
                return@request
            }
            val obj = res.json
            startDate = obj.optString("start_date", calcTargetDate())
            endDate = obj.optString("end_date", startDate)

            val parsedLogs = mutableListOf<CheckinLog>()
            val lArr = obj.optJSONArray("logs") ?: JSONArray()
            for (i in 0 until lArr.length()) {
                val l = lArr.getJSONObject(i)
                parsedLogs.add(
                    CheckinLog(
                        id = l.optString("id", ""),
                        taskId = l.optString("task_id", ""),
                        taskLabel = l.optString("task_label", ""),
                        pts = l.optInt("pts", 0),
                        actualCount = if (l.isNull("actual_count")) null else l.optInt("actual_count"),
                        actualDuration = if (l.isNull("actual_duration")) null else l.optInt("actual_duration"),
                        hasPhoto = l.optBoolean("has_photo", false),
                        photoUrl = l.optString("photo_url", ""),
                        checkinDate = l.optString("checkin_date", ""),
                        aiReviewComment = l.optJSONObject("ai_review")?.optString("comment", "") ?: "",
                        createdAt = l.optLong("created_at", 0L),
                        logType = l.optString("log_type", "checkin").ifBlank { "checkin" }
                    )
                )
            }
            cachedLogs = parsedLogs

            val parsedSum = mutableListOf<SummaryRow>()
            val sArr = obj.optJSONArray("summary") ?: JSONArray()
            for (i in 0 until sArr.length()) {
                val s = sArr.getJSONObject(i)
                parsedSum.add(
                    SummaryRow(
                        taskLabel = s.optString("task_label", ""),
                        count = s.optInt("count", 0),
                        totalPts = s.optInt("total_pts", 0),
                        totalDuration = s.optInt("total_duration", 0),
                        totalCount = s.optInt("total_count", 0)
                    )
                )
            }
            cachedSummary = parsedSum

            syncFilterButtons()
            renderContent()
        }
    }

    private fun renderContent() {
        val box = binding.historyListContainer
        box.removeAllViews()
        when (viewMode) {
            "photos" -> renderPhotosView(box)
            "summary" -> renderSummaryView(box)
            else -> renderDetailsView(box)
        }
    }

    private fun addEmptyHint(box: LinearLayout, text: String) {
        box.addView(TextView(this).apply {
            this.text = text
            textSize = 13.5f
            setTextColor(Color.parseColor("#8A7E6E"))
            gravity = Gravity.CENTER
            background = GradientDrawable().apply {
                cornerRadius = dp(14).toFloat()
                setColor(Color.WHITE)
                setStroke(dp(1), Color.parseColor("#EAE2D3"))
            }
            setPadding(dp(16), dp(28), dp(16), dp(28))
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            )
        })
    }

    private fun renderDetailsView(box: LinearLayout) {
        if (cachedLogs.isEmpty()) {
            addEmptyHint(box, "该时间段内暂无打卡记录，去「🐾 小屋」完成任务吧~")
            return
        }
        val timeFmt = SimpleDateFormat("HH:mm", Locale.getDefault())
        cachedLogs.forEach { log ->
            val card = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                setPadding(dp(13), dp(11), dp(13), dp(11))
                background = GradientDrawable().apply {
                    cornerRadius = dp(14).toFloat()
                    setColor(Color.WHITE)
                    setStroke(dp(1), Color.parseColor("#E5DCCB"))
                }
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { bottomMargin = dp(8) }
            }

            val topRow = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
            }
            val tmStr = if (log.createdAt > 0) " " + timeFmt.format(Date(log.createdAt)) else ""
            topRow.addView(TextView(this).apply {
                text = "${log.taskLabel}"
                textSize = 15f
                setTypeface(null, Typeface.BOLD)
                setTextColor(Color.parseColor("#233128"))
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
            })
            topRow.addView(TextView(this).apply {
                val isPhotoOnly = log.logType == "photo" || log.pts <= 0
                text = if (isPhotoOnly) "📷 分享瞬间" else "+${log.pts} 成长值"
                textSize = 12.5f
                setTypeface(null, Typeface.BOLD)
                setTextColor(Color.parseColor(if (isPhotoOnly) "#2F6B4F" else "#E8913A"))
            })
            card.addView(topRow)

            val metaParts = mutableListOf<String>()
            metaParts.add("${log.checkinDate}$tmStr")
            if (log.actualCount != null && log.actualCount > 0) metaParts.add("🪢 ${log.actualCount} 个")
            if (log.actualDuration != null && log.actualDuration > 0) {
                val m = log.actualDuration / 60
                val s = log.actualDuration % 60
                metaParts.add(if (m > 0) "⏱️ ${m}分${s}秒" else "⏱️ ${s}秒")
            }

            val subRow = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                setPadding(0, dp(4), 0, 0)
            }
            subRow.addView(TextView(this).apply {
                text = metaParts.joinToString(" · ")
                textSize = 12f
                setTextColor(Color.parseColor("#7D7263"))
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
            })
            if (log.hasPhoto && log.photoUrl.isNotEmpty()) {
                subRow.addView(Button(this).apply {
                    text = "📷 查看照片"
                    textSize = 11.5f
                    isAllCaps = false
                    setTextColor(Color.parseColor("#2F6B4F"))
                    background = GradientDrawable().apply {
                        cornerRadius = dp(99).toFloat()
                        setColor(Color.parseColor("#E3F2E8"))
                    }
                    setPadding(dp(10), 0, dp(10), 0)
                    minWidth = 0
                    minimumWidth = 0
                    minHeight = 0
                    layoutParams = LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, dp(28))
                    setOnClickListener { showPhotoPreviewDialog(log) }
                })
            }
            card.addView(subRow)

            if (log.aiReviewComment.isNotEmpty()) {
                card.addView(TextView(this).apply {
                    text = "💡 小伙伴评语：${log.aiReviewComment}"
                    textSize = 12f
                    setTextColor(Color.parseColor("#2F6B4F"))
                    setPadding(dp(10), dp(6), dp(10), dp(6))
                    background = GradientDrawable().apply {
                        cornerRadius = dp(8).toFloat()
                        setColor(Color.parseColor("#F2F9F4"))
                        setStroke(dp(1), Color.parseColor("#D5EADC"))
                    }
                    layoutParams = LinearLayout.LayoutParams(
                        LinearLayout.LayoutParams.MATCH_PARENT,
                        LinearLayout.LayoutParams.WRAP_CONTENT
                    ).apply { topMargin = dp(6) }
                })
            }

            box.addView(card)
        }
    }

    private fun renderPhotosView(box: LinearLayout) {
        val photos = cachedLogs.filter { it.hasPhoto && it.photoUrl.isNotEmpty() }
        if (photos.isEmpty()) {
            addEmptyHint(box, "该时间段内暂无打卡实拍照片~")
            return
        }
        val cols = if (ResponsiveUi.metrics(this).isTablet) 3 else 2
        val timeFmt = SimpleDateFormat("HH:mm", Locale.getDefault())
        var idx = 0
        while (idx < photos.size) {
            val row = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { bottomMargin = dp(8) }
            }
            for (c in 0 until cols) {
                val pIdx = idx + c
                if (pIdx >= photos.size) {
                    val spacer = View(this).apply {
                        layoutParams = LinearLayout.LayoutParams(0, 1, 1f).apply {
                            if (c < cols - 1) marginEnd = dp(8)
                        }
                    }
                    row.addView(spacer)
                    continue
                }
                val log = photos[pIdx]
                val card = LinearLayout(this).apply {
                    orientation = LinearLayout.VERTICAL
                    setPadding(dp(8), dp(8), dp(8), dp(8))
                    background = GradientDrawable().apply {
                        cornerRadius = dp(12).toFloat()
                        setColor(Color.WHITE)
                        setStroke(dp(1), Color.parseColor("#E5DCCB"))
                    }
                    layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
                        if (c < cols - 1) marginEnd = dp(8)
                    }
                }
                val iv = ImageView(this).apply {
                    scaleType = ImageView.ScaleType.CENTER_CROP
                    background = GradientDrawable().apply {
                        cornerRadius = dp(8).toFloat()
                        setColor(Color.parseColor("#F5EFE4"))
                    }
                    layoutParams = LinearLayout.LayoutParams(
                        LinearLayout.LayoutParams.MATCH_PARENT,
                        dp(136)
                    )
                    tag = log.photoUrl
                }
                api.fetchBitmap(log.photoUrl) { bmp ->
                    if (bmp != null && iv.tag == log.photoUrl) {
                        iv.setImageBitmap(bmp)
                    }
                }
                card.addView(iv)
                card.addView(TextView(this).apply {
                    text = "${log.taskLabel} +${log.pts}"
                    textSize = 13f
                    setTypeface(null, Typeface.BOLD)
                    setTextColor(Color.parseColor("#233128"))
                    setPadding(0, dp(6), 0, 0)
                    maxLines = 1
                })
                val tmStr = if (log.createdAt > 0) " " + timeFmt.format(Date(log.createdAt)) else ""
                card.addView(TextView(this).apply {
                    text = "${log.checkinDate}$tmStr"
                    textSize = 11.5f
                    setTextColor(Color.parseColor("#8A7E6E"))
                })
                card.setOnClickListener { showPhotoPreviewDialog(log) }
                row.addView(card)
            }
            box.addView(row)
            idx += cols
        }
    }

    private fun renderSummaryView(box: LinearLayout) {
        if (cachedSummary.isEmpty()) {
            addEmptyHint(box, "该时间段暂无可汇总的数据~")
            return
        }
        cachedSummary.forEach { s ->
            val card = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                setPadding(dp(14), dp(12), dp(14), dp(12))
                background = GradientDrawable().apply {
                    cornerRadius = dp(14).toFloat()
                    setColor(Color.WHITE)
                    setStroke(dp(1), Color.parseColor("#E5DCCB"))
                }
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { bottomMargin = dp(8) }
            }
            val leftCol = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
            }
            leftCol.addView(TextView(this).apply {
                text = s.taskLabel
                textSize = 15f
                setTypeface(null, Typeface.BOLD)
                setTextColor(Color.parseColor("#233128"))
            })
            val metrics = mutableListOf<String>()
            if (s.totalDuration > 0) {
                metrics.add(if (s.totalDuration >= 60) "累计时长 ${s.totalDuration / 60} 分钟" else "累计时长 ${s.totalDuration} 秒")
            }
            if (s.totalCount > 0) metrics.add("累计数量 ${s.totalCount} 个")
            if (metrics.isNotEmpty()) {
                leftCol.addView(TextView(this).apply {
                    text = metrics.joinToString(" · ")
                    textSize = 12f
                    setTextColor(Color.parseColor("#7D7263"))
                    setPadding(0, dp(3), 0, 0)
                })
            }

            val badge = TextView(this).apply {
                text = "完成 ${s.count} 次"
                textSize = 12f
                setTextColor(Color.parseColor("#2F6B4F"))
                setPadding(dp(8), dp(3), dp(8), dp(3))
                background = GradientDrawable().apply {
                    cornerRadius = dp(99).toFloat()
                    setColor(Color.parseColor("#E3F2E8"))
                }
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { marginEnd = dp(8) }
            }
            val ptsTv = TextView(this).apply {
                text = "+${s.totalPts} XP"
                textSize = 13.5f
                setTypeface(null, Typeface.BOLD)
                setTextColor(Color.parseColor("#E8913A"))
            }

            card.addView(leftCol)
            card.addView(badge)
            card.addView(ptsTv)
            box.addView(card)
        }
    }

    private fun showPhotoPreviewDialog(log: CheckinLog) {
        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(dp(16), dp(14), dp(16), dp(8))
        }
        val statusTv = TextView(this).apply {
            text = "正在加载打卡照片..."
            textSize = 13f
            setTextColor(Color.parseColor("#8A7E6E"))
        }
        val iv = ImageView(this).apply {
            visibility = View.GONE
            scaleType = ImageView.ScaleType.FIT_CENTER
            adjustViewBounds = true
            maxHeight = dp(340)
        }
        root.addView(statusTv)
        root.addView(iv)
        if (log.aiReviewComment.isNotEmpty()) {
            root.addView(TextView(this).apply {
                text = "💡 小伙伴评语：${log.aiReviewComment}"
                textSize = 12.5f
                setTextColor(Color.parseColor("#2F6B4F"))
                setPadding(dp(10), dp(8), dp(10), dp(8))
                background = GradientDrawable().apply {
                    cornerRadius = dp(10).toFloat()
                    setColor(Color.parseColor("#F2F9F4"))
                }
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { topMargin = dp(10) }
            })
        }

        val timeFmt = SimpleDateFormat("HH:mm", Locale.getDefault())
        val tmStr = if (log.createdAt > 0) " " + timeFmt.format(Date(log.createdAt)) else ""
        AlertDialog.Builder(this)
            .setTitle("📷 ${log.taskLabel} · ${log.checkinDate}$tmStr")
            .setView(root)
            .setPositiveButton("关闭", null)
            .show()

        api.fetchBitmap(log.photoUrl) { bmp ->
            if (bmp != null) {
                statusTv.visibility = View.GONE
                iv.setImageBitmap(bmp)
                iv.visibility = View.VISIBLE
            } else {
                statusTv.text = "加载照片失败，请稍后重试"
            }
        }
    }

    override fun onDestroy() {
        sound.release()
        api.shutdown()
        super.onDestroy()
    }
}
