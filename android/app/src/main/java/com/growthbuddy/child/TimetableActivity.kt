package com.growthbuddy.child

import android.content.res.Configuration
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Bundle
import android.view.Gravity
import android.view.View
import android.widget.Button
import android.widget.EditText
import android.widget.HorizontalScrollView
import android.widget.LinearLayout
import android.widget.TextView
import android.widget.Toast
import androidx.appcompat.app.AlertDialog
import androidx.appcompat.app.AppCompatActivity
import com.growthbuddy.child.databinding.ActivityTimetableBinding

/**
 * 儿童端「📅 我的课程表」二级页面（位于「🧭 发现」模块下）：
 * - 默认打开当天星期几的课程卡片列表，支持周一~周日切换、点击编辑/调整节次、快速添加课程。
 * - 支持一键切换「📆 整周总览」课表矩阵视图与「✨ 示例课表」快速填入。
 */
class TimetableActivity : AppCompatActivity() {

    private lateinit var binding: ActivityTimetableBinding
    private lateinit var api: ApiClient
    private lateinit var sound: NativeSoundEngine

    private val todayWeekday: Int = TimetableMeta.todayWeekdayIso()
    private var selectedWeekday: Int = todayWeekday
    private var showWeekGrid: Boolean = false
    private var allEntries: MutableList<TimetableEntry> = mutableListOf()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        binding = ActivityTimetableBinding.inflate(layoutInflater)
        setContentView(binding.root)

        api = ApiClient(this)
        sound = NativeSoundEngine(this)

        binding.btnTimetableBack.setOnClickListener { finish() }
        binding.btnTimetableViewMode.setOnClickListener {
            sound.playPat()
            showWeekGrid = !showWeekGrid
            renderTimetable()
        }
        binding.btnTimetableAdd.setOnClickListener {
            sound.playPat()
            openEditCourseDialog(null, selectedWeekday)
        }
        binding.btnFillSample.setOnClickListener {
            sound.playPat()
            confirmFillSample()
        }
        binding.timetableSwipeRefresh.setColorSchemeColors(0xFF2F6B4F.toInt(), 0xFFE8913A.toInt())
        binding.timetableSwipeRefresh.setOnRefreshListener { loadTimetable() }

        applyResponsiveLayout()
        renderTimetable()
        loadTimetable()
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        applyResponsiveLayout()
        renderTimetable()
    }

    private fun applyResponsiveLayout() {
        val m = ResponsiveUi.metrics(this)
        val maxDp = if (showWeekGrid && m.isTablet) 1080 else if (m.isTablet) 760 else 1200
        ResponsiveUi.applyCenteredMaxWidth(this, binding.timetableContentWrap, maxDp)
        ResponsiveUi.applyCenteredMaxWidth(this, binding.timetableTopBar, 1140)
    }

    private fun loadTimetable() {
        if (!binding.timetableSwipeRefresh.isRefreshing) {
            binding.timetableLoading.visibility = View.VISIBLE
        }
        api.request("GET", "/api/child/timetable") { res ->
            binding.timetableLoading.visibility = View.GONE
            binding.timetableSwipeRefresh.isRefreshing = false
            if (!res.ok || res.json == null) {
                Toast.makeText(this, res.error ?: "读取课程表失败", Toast.LENGTH_SHORT).show()
                return@request
            }
            allEntries = TimetableMeta.parseEntries(res.json.optJSONArray("entries")).toMutableList()
            renderTimetable()
        }
    }

    private fun saveEntries(weekdayFilter: Int, entriesToSave: List<TimetableEntry>, successTip: String) {
        binding.timetableLoading.visibility = View.VISIBLE
        val payload = TimetableMeta.toPutPayload(weekdayFilter, entriesToSave)
        api.request("PUT", "/api/child/timetable", payload) { res ->
            binding.timetableLoading.visibility = View.GONE
            if (!res.ok || res.json == null) {
                sound.playError()
                Toast.makeText(this, res.error ?: "保存课程表失败", Toast.LENGTH_SHORT).show()
                return@request
            }
            sound.playWin()
            allEntries = TimetableMeta.parseEntries(res.json.optJSONArray("entries")).toMutableList()
            renderTimetable()
            Toast.makeText(this, successTip, Toast.LENGTH_SHORT).show()
        }
    }

    private fun renderTimetable() {
        applyResponsiveLayout()
        binding.btnTimetableViewMode.text = if (showWeekGrid) "📋 按天查看" else "📆 整周总览"
        renderWeekdayTabs()

        val dayEntries = allEntries.filter { it.weekday == selectedWeekday }
        val isToday = selectedWeekday == todayWeekday
        val dayName = TimetableMeta.DAY_FULL_NAMES.getOrElse(selectedWeekday) { "星期一" }
        binding.tvDayHeaderTitle.text = if (isToday) "$dayName（今天）" else dayName
        binding.tvDayHeaderSub.text = if (showWeekGrid) {
            "整周共 ${allEntries.size} 节课 · 点击任意天数切换到当天详情"
        } else {
            "今日共 ${dayEntries.size} 节课 · 点击卡片可修改、调整顺序或删除"
        }

        if (showWeekGrid) {
            binding.timetableDayContainer.visibility = View.GONE
            binding.timetableWeekScroll.visibility = View.VISIBLE
            renderWeekGrid()
        } else {
            binding.timetableWeekScroll.visibility = View.GONE
            binding.timetableDayContainer.visibility = View.VISIBLE
            renderDayList(dayEntries)
        }
    }

    private fun renderWeekdayTabs() {
        val row = binding.weekdayTabsRow
        row.removeAllViews()
        for (wd in 1..7) {
            val active = wd == selectedWeekday && !showWeekGrid
            val isToday = wd == todayWeekday
            val count = allEntries.count { it.weekday == wd }
            val pill = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                gravity = Gravity.CENTER
                setPadding(dp(4), dp(7), dp(4), dp(7))
                background = GradientDrawable().apply {
                    cornerRadius = dp(10).toFloat()
                    when {
                        active -> {
                            setColor(0xFF2F6B4F.toInt())
                        }
                        isToday -> {
                            setColor(0xFFFFF7EA.toInt())
                            setStroke(dp(1), 0xFFE8913A.toInt())
                        }
                        else -> {
                            setColor(0xFFF5F1E8.toInt())
                        }
                    }
                }
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
                    if (wd < 7) marginEnd = dp(4)
                }
                setOnClickListener {
                    sound.playPat()
                    selectedWeekday = wd
                    showWeekGrid = false
                    renderTimetable()
                }
            }
            pill.addView(TextView(this).apply {
                text = TimetableMeta.DAY_SHORT_NAMES[wd]
                textSize = 13.5f
                setTypeface(null, Typeface.BOLD)
                setTextColor(
                    when {
                        active -> Color.WHITE
                        isToday -> 0xFFC56C14.toInt()
                        else -> 0xFF2B2620.toInt()
                    }
                )
            })
            pill.addView(TextView(this).apply {
                text = when {
                    isToday -> "今"
                    count > 0 -> "${count}节"
                    else -> "·"
                }
                textSize = 10f
                setTextColor(
                    when {
                        active -> 0xFFD9E8DE.toInt()
                        isToday -> 0xFFC56C14.toInt()
                        else -> 0xFF8A7E6E.toInt()
                    }
                )
            })
            row.addView(pill)
        }
    }

    private fun renderDayList(dayEntries: List<TimetableEntry>) {
        val box = binding.timetableDayContainer
        box.removeAllViews()

        if (dayEntries.isEmpty()) {
            val emptyCard = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                gravity = Gravity.CENTER_HORIZONTAL
                setPadding(dp(18), dp(24), dp(18), dp(22))
                background = GradientDrawable().apply {
                    cornerRadius = dp(16).toFloat()
                    setColor(Color.WHITE)
                    setStroke(dp(1), 0xFFE5DCCB.toInt())
                }
            }
            emptyCard.addView(TextView(this).apply {
                text = "📚"
                textSize = 36f
            })
            emptyCard.addView(TextView(this).apply {
                text = "${TimetableMeta.DAY_FULL_NAMES[selectedWeekday]}还没有课程"
                textSize = 15.5f
                setTypeface(null, Typeface.BOLD)
                setTextColor(0xFF233128.toInt())
                setPadding(0, dp(8), 0, dp(4))
            })
            emptyCard.addView(TextView(this).apply {
                text = "可以自己添加课程，或者让爸妈在家长端「家庭与设备 → 课程表」同步过来~"
                textSize = 12.5f
                gravity = Gravity.CENTER
                setTextColor(0xFF7D7263.toInt())
            })
            val btnRow = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { topMargin = dp(14) }
            }
            btnRow.addView(Button(this).apply {
                text = "➕ 添加一节课"
                textSize = 13f
                setAllCaps(false)
                setTextColor(Color.WHITE)
                background = GradientDrawable().apply {
                    cornerRadius = dp(12).toFloat()
                    setColor(0xFFE8913A.toInt())
                }
                layoutParams = LinearLayout.LayoutParams(0, dp(42), 1f).apply { marginEnd = dp(6) }
                setOnClickListener { openEditCourseDialog(null, selectedWeekday) }
            })
            if (allEntries.isEmpty()) {
                btnRow.addView(Button(this).apply {
                    text = "✨ 填入示例课表"
                    textSize = 13f
                    setAllCaps(false)
                    setTextColor(0xFF2F6B4F.toInt())
                    background = GradientDrawable().apply {
                        cornerRadius = dp(12).toFloat()
                        setColor(0xFFEAF5EE.toInt())
                        setStroke(dp(1), 0xFFB8D4C3.toInt())
                    }
                    layoutParams = LinearLayout.LayoutParams(0, dp(42), 1f).apply { marginStart = dp(6) }
                    setOnClickListener { confirmFillSample() }
                })
            }
            emptyCard.addView(btnRow)
            box.addView(emptyCard)
            return
        }

        dayEntries.forEachIndexed { idx, entry ->
            val style = TimetableMeta.subjectStyle(entry.subject)
            val card = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                setPadding(dp(14), dp(12), dp(14), dp(12))
                background = GradientDrawable().apply {
                    cornerRadius = dp(15).toFloat()
                    setColor(Color.WHITE)
                    setStroke(dp(1), style.strokeHex)
                }
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { bottomMargin = dp(9) }
                setOnClickListener {
                    sound.playPat()
                    openEditCourseDialog(entry, selectedWeekday)
                }
            }

            // 左侧节次与时间徽章
            val slotBadge = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                gravity = Gravity.CENTER
                setPadding(dp(10), dp(8), dp(10), dp(8))
                background = GradientDrawable().apply {
                    cornerRadius = dp(12).toFloat()
                    setColor(style.bgHex)
                }
                layoutParams = LinearLayout.LayoutParams(
                    dp(86),
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { marginEnd = dp(12) }
            }
            slotBadge.addView(TextView(this).apply {
                text = "第 ${idx + 1} 节"
                textSize = 12.5f
                setTypeface(null, Typeface.BOLD)
                setTextColor(style.accentHex)
            })
            if (entry.timeRange.isNotEmpty()) {
                slotBadge.addView(TextView(this).apply {
                    text = entry.timeRange
                    textSize = 10.5f
                    setTextColor(0xFF6B6052.toInt())
                    setPadding(0, dp(2), 0, 0)
                })
            }
            card.addView(slotBadge)

            // 中间科目名 + 提醒备注
            val infoCol = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
            }
            infoCol.addView(TextView(this).apply {
                text = "${style.emoji} ${entry.subject}"
                textSize = 16f
                setTypeface(null, Typeface.BOLD)
                setTextColor(0xFF233128.toInt())
            })
            if (entry.note.isNotEmpty()) {
                infoCol.addView(TextView(this).apply {
                    text = "🎒 ${entry.note}"
                    textSize = 12f
                    setTextColor(0xFF7D7263.toInt())
                    setPadding(0, dp(3), 0, 0)
                })
            }
            card.addView(infoCol)

            card.addView(TextView(this).apply {
                text = "编辑 ✏️"
                textSize = 12f
                setTypeface(null, Typeface.BOLD)
                setTextColor(style.accentHex)
                setPadding(dp(8), dp(4), dp(2), dp(4))
            })

            box.addView(card)
        }

        // 底部添加一节按钮
        box.addView(Button(this).apply {
            text = "➕ 为${TimetableMeta.DAY_FULL_NAMES[selectedWeekday]}再加一节课"
            textSize = 13.5f
            setAllCaps(false)
            setTextColor(0xFF2F6B4F.toInt())
            background = GradientDrawable().apply {
                cornerRadius = dp(14).toFloat()
                setColor(0xFFEAF5EE.toInt())
                setStroke(dp(1), 0xFFB8D4C3.toInt())
            }
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                dp(44)
            ).apply { topMargin = dp(4) }
            setOnClickListener { openEditCourseDialog(null, selectedWeekday) }
        })
    }

    private fun renderWeekGrid() {
        val grid = binding.timetableWeekGrid
        grid.removeAllViews()

        val hasWeekend = allEntries.any { it.weekday > 5 }
        val maxDay = if (hasWeekend) 7 else 5
        val dayBuckets = (1..maxDay).associateWith { wd -> allEntries.filter { it.weekday == wd } }
        val maxPeriods = (dayBuckets.values.maxOfOrNull { it.size } ?: 0).coerceAtLeast(1)

        val colW = dp(104)
        val labelW = dp(58)

        // 表头行
        val headerRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.WRAP_CONTENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(6) }
        }
        headerRow.addView(TextView(this).apply {
            text = "节次"
            textSize = 12f
            gravity = Gravity.CENTER
            setTypeface(null, Typeface.BOLD)
            setTextColor(0xFF7D7263.toInt())
            layoutParams = LinearLayout.LayoutParams(labelW, dp(36)).apply { marginEnd = dp(4) }
        })
        for (wd in 1..maxDay) {
            val isToday = wd == todayWeekday
            headerRow.addView(TextView(this).apply {
                text = "周${TimetableMeta.DAY_SHORT_NAMES[wd]}" + if (isToday) " · 今" else ""
                textSize = 12.5f
                gravity = Gravity.CENTER
                setTypeface(null, Typeface.BOLD)
                setTextColor(if (isToday) Color.WHITE else 0xFF233128.toInt())
                background = GradientDrawable().apply {
                    cornerRadius = dp(10).toFloat()
                    setColor(if (isToday) 0xFF2F6B4F.toInt() else 0xFFEBE4D6.toInt())
                }
                layoutParams = LinearLayout.LayoutParams(colW, dp(36)).apply { marginEnd = dp(4) }
                setOnClickListener {
                    selectedWeekday = wd
                    showWeekGrid = false
                    renderTimetable()
                }
            })
        }
        grid.addView(headerRow)

        if (allEntries.isEmpty()) {
            grid.addView(TextView(this).apply {
                text = "整周课程表还是空的，点击右上角「➕ 添课」或「✨ 示例课表」开始创建吧！"
                textSize = 13f
                setTextColor(0xFF7D7263.toInt())
                setPadding(dp(10), dp(16), dp(10), dp(16))
            })
            return
        }

        // 每节次行
        for (rowIdx in 0 until maxPeriods) {
            val row = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { bottomMargin = dp(5) }
            }
            row.addView(TextView(this).apply {
                text = "第${rowIdx + 1}节"
                textSize = 11.5f
                gravity = Gravity.CENTER
                setTypeface(null, Typeface.BOLD)
                setTextColor(0xFF7D7263.toInt())
                background = GradientDrawable().apply {
                    cornerRadius = dp(10).toFloat()
                    setColor(0xFFF4EFE4.toInt())
                }
                layoutParams = LinearLayout.LayoutParams(labelW, dp(62)).apply { marginEnd = dp(4) }
            })
            for (wd in 1..maxDay) {
                val entry = dayBuckets[wd]?.getOrNull(rowIdx)
                val isToday = wd == todayWeekday
                val cell = LinearLayout(this).apply {
                    orientation = LinearLayout.VERTICAL
                    gravity = Gravity.CENTER
                    setPadding(dp(6), dp(6), dp(6), dp(6))
                    layoutParams = LinearLayout.LayoutParams(colW, dp(62)).apply { marginEnd = dp(4) }
                }
                if (entry != null) {
                    val st = TimetableMeta.subjectStyle(entry.subject)
                    cell.background = GradientDrawable().apply {
                        cornerRadius = dp(10).toFloat()
                        setColor(st.bgHex)
                        setStroke(dp(if (isToday) 2 else 1), if (isToday) 0xFF2F6B4F.toInt() else st.strokeHex)
                    }
                    cell.addView(TextView(this).apply {
                        text = "${st.emoji} ${entry.subject}"
                        textSize = 12.5f
                        maxLines = 1
                        gravity = Gravity.CENTER
                        setTypeface(null, Typeface.BOLD)
                        setTextColor(st.accentHex)
                    })
                    if (entry.timeRange.isNotEmpty() || entry.note.isNotEmpty()) {
                        cell.addView(TextView(this).apply {
                            text = entry.note.ifEmpty { entry.timeRange }
                            textSize = 10f
                            maxLines = 1
                            gravity = Gravity.CENTER
                            setTextColor(0xFF6B6052.toInt())
                        })
                    }
                    cell.setOnClickListener {
                        selectedWeekday = wd
                        openEditCourseDialog(entry, wd)
                    }
                } else {
                    cell.background = GradientDrawable().apply {
                        cornerRadius = dp(10).toFloat()
                        setColor(if (isToday) 0xFFF7FBF8.toInt() else Color.WHITE)
                        setStroke(dp(1), 0xFFEAE2D3.toInt())
                    }
                    cell.addView(TextView(this).apply {
                        text = "+"
                        textSize = 16f
                        setTextColor(0xFFC5BBAE.toInt())
                    })
                    cell.setOnClickListener {
                        selectedWeekday = wd
                        openEditCourseDialog(null, wd)
                    }
                }
                row.addView(cell)
            }
            grid.addView(row)
        }
    }

    private fun openEditCourseDialog(existing: TimetableEntry?, weekday: Int) {
        val dayList = allEntries.filter { it.weekday == weekday }.toMutableList()
        val existingIdx = if (existing != null) dayList.indexOfFirst { it.id == existing.id && it.slotOrder == existing.slotOrder } else -1

        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(18), dp(12), dp(18), dp(4))
        }

        root.addView(TextView(this).apply {
            text = "快速选择科目："
            textSize = 12f
            setTextColor(0xFF7D7263.toInt())
            setPadding(0, 0, 0, dp(6))
        })

        val subjectEt = EditText(this).apply {
            hint = "科目名称（例如：语文 / 数学 / 钢琴）"
            setText(existing?.subject ?: "")
            textSize = 14.5f
        }

        // 横向可滚动快捷科目芯片
        val chipRow = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        TimetableMeta.QUICK_SUBJECTS.forEach { subj ->
            val st = TimetableMeta.subjectStyle(subj)
            chipRow.addView(TextView(this).apply {
                text = "${st.emoji} $subj"
                textSize = 12f
                setTextColor(st.accentHex)
                setPadding(dp(10), dp(5), dp(10), dp(5))
                background = GradientDrawable().apply {
                    cornerRadius = dp(99).toFloat()
                    setColor(st.bgHex)
                    setStroke(dp(1), st.strokeHex)
                }
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { marginEnd = dp(6) }
                setOnClickListener {
                    sound.playPat()
                    subjectEt.setText(subj)
                    subjectEt.setSelection(subj.length)
                }
            })
        }
        root.addView(HorizontalScrollView(this).apply {
            isHorizontalScrollBarEnabled = false
            addView(chipRow)
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(8) }
        })
        root.addView(subjectEt)

        val defaultTime = TimetableMeta.DEFAULT_PERIOD_TIMES.getOrElse(dayList.size) { "" }
        val timeEt = EditText(this).apply {
            hint = "上课时间（选填，如 08:00-08:40）"
            setText(existing?.timeRange ?: defaultTime)
            textSize = 13.5f
        }
        root.addView(timeEt)

        val noteEt = EditText(this).apply {
            hint = "提醒备注（选填，如：带跳绳、美术盒）"
            setText(existing?.note ?: "")
            textSize = 13.5f
        }
        root.addView(noteEt)

        var dialogRef: AlertDialog? = null

        // 若是编辑已有课程，提供上移/下移按钮
        if (existing != null && existingIdx >= 0 && dayList.size > 1) {
            val moveRow = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { topMargin = dp(8) }
            }
            val btnUp = Button(this).apply {
                text = "⬆️ 前移一节"
                textSize = 12f
                setAllCaps(false)
                isEnabled = existingIdx > 0
                layoutParams = LinearLayout.LayoutParams(0, dp(36), 1f).apply { marginEnd = dp(6) }
            }
            val btnDown = Button(this).apply {
                text = "⬇️ 后移一节"
                textSize = 12f
                setAllCaps(false)
                isEnabled = existingIdx < dayList.size - 1
                layoutParams = LinearLayout.LayoutParams(0, dp(36), 1f).apply { marginStart = dp(6) }
            }
            moveRow.addView(btnUp)
            moveRow.addView(btnDown)
            root.addView(moveRow)

            btnUp.setOnClickListener {
                if (existingIdx > 0) {
                    val item = dayList.removeAt(existingIdx)
                    dayList.add(existingIdx - 1, item)
                    dialogRef?.dismiss()
                    saveEntries(weekday, dayList, "已调整课节顺序")
                }
            }
            btnDown.setOnClickListener {
                if (existingIdx < dayList.size - 1) {
                    val item = dayList.removeAt(existingIdx)
                    dayList.add(existingIdx + 1, item)
                    dialogRef?.dismiss()
                    saveEntries(weekday, dayList, "已调整课节顺序")
                }
            }
        }

        val dayTitle = TimetableMeta.DAY_FULL_NAMES.getOrElse(weekday) { "星期一" }
        val builder = AlertDialog.Builder(this)
            .setTitle(if (existing == null) "➕ 为 $dayTitle 添加课程" else "✏️ 编辑 $dayTitle 第${existingIdx + 1}节")
            .setView(root)
            .setPositiveButton("✓ 保存") { _, _ ->
                val subj = subjectEt.text.toString().trim()
                if (subj.isEmpty()) {
                    Toast.makeText(this, "请输入科目名称哦", Toast.LENGTH_SHORT).show()
                    return@setPositiveButton
                }
                val updated = TimetableEntry(
                    id = existing?.id ?: "",
                    weekday = weekday,
                    slotOrder = existing?.slotOrder ?: (dayList.size + 1),
                    timeRange = timeEt.text.toString().trim(),
                    subject = subj,
                    note = noteEt.text.toString().trim()
                )
                if (existingIdx >= 0) {
                    dayList[existingIdx] = updated
                } else {
                    dayList.add(updated)
                }
                saveEntries(weekday, dayList, "📅 课程已保存！")
            }
            .setNegativeButton("取消", null)

        if (existing != null && existingIdx >= 0) {
            builder.setNeutralButton("🗑️ 删除这节") { _, _ ->
                dayList.removeAt(existingIdx)
                saveEntries(weekday, dayList, "已删除该节课程")
            }
        }
        dialogRef = builder.show()
    }

    private fun confirmFillSample() {
        if (allEntries.isEmpty()) {
            saveEntries(0, TimetableMeta.sampleWeekEntries(), "✨ 已填入周一至周五示例课表！")
            return
        }
        AlertDialog.Builder(this)
            .setTitle("✨ 填入小学示例课表？")
            .setMessage("会把周一至周五替换为示例课表（周六周日保留），之后还可以逐节修改。确认继续吗？")
            .setPositiveButton("确定填入") { _, _ ->
                val weekend = allEntries.filter { it.weekday > 5 }
                saveEntries(0, TimetableMeta.sampleWeekEntries() + weekend, "✨ 已填入示例课表！")
            }
            .setNegativeButton("取消", null)
            .show()
    }

    private fun dp(v: Int): Int = (v * resources.displayMetrics.density).toInt()

    override fun onDestroy() {
        sound.release()
        api.shutdown()
        super.onDestroy()
    }
}
