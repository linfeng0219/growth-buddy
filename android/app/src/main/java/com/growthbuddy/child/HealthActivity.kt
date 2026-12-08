package com.growthbuddy.child

import android.app.DatePickerDialog
import android.app.TimePickerDialog
import android.content.res.Configuration
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Bundle
import android.text.InputType
import android.view.Gravity
import android.view.View
import android.widget.AdapterView
import android.widget.ArrayAdapter
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.Spinner
import android.widget.TextView
import android.widget.Toast
import androidx.appcompat.app.AlertDialog
import androidx.appcompat.app.AppCompatActivity
import com.growthbuddy.child.databinding.ActivityHealthBinding
import org.json.JSONObject
import java.net.URLEncoder
import java.text.SimpleDateFormat
import java.util.Calendar
import java.util.Date
import java.util.Locale

/**
 * 儿童端「❤️ 我的健康记录」二级页面（位于「🧭 发现」模块下）：
 * - 查看自己被开放的指标（默认身高、体重、体温、视力；血压/血糖可由家长在配置中按需开放）。
 * - 自动计算成长 BMI，展示多时段趋势折线图。
 * - 支持自助录入/补录并修改或删除自己录入的健康数据。
 */
class HealthActivity : AppCompatActivity() {

    private lateinit var binding: ActivityHealthBinding
    private lateinit var api: ApiClient
    private lateinit var sound: NativeSoundEngine

    private var overview: HealthOverviewData? = null
    private var activeRange: String = "30d"
    private var activeChartMetric: String = "height"
    private var showChartMode: Boolean = true

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        binding = ActivityHealthBinding.inflate(layoutInflater)
        setContentView(binding.root)

        api = ApiClient(this)
        sound = NativeSoundEngine(this)

        binding.btnHealthBack.setOnClickListener { finish() }
        binding.btnHealthRefresh.setOnClickListener { loadHealthOverview() }
        binding.btnHealthAdd.setOnClickListener { showRecordDialog(null) }
        binding.btnHealthViewChart.setOnClickListener {
            sound.playPat()
            showChartMode = true
            renderViewModeToggle()
        }
        binding.btnHealthViewRecords.setOnClickListener {
            sound.playPat()
            showChartMode = false
            renderViewModeToggle()
        }
        binding.healthSwipeRefresh.setColorSchemeColors(0xFF2F6B4F.toInt(), 0xFFE8913A.toInt())
        binding.healthSwipeRefresh.setOnRefreshListener { loadHealthOverview() }

        applyResponsiveLayout()
        loadHealthOverview()
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        applyResponsiveLayout()
    }

    private fun applyResponsiveLayout() {
        val m = ResponsiveUi.metrics(this)
        val maxDp = if (m.isTablet) 780 else 1200
        ResponsiveUi.applyCenteredMaxWidth(this, binding.healthContentWrap, maxDp)
        ResponsiveUi.applyCenteredMaxWidth(this, binding.healthTopBar, 1140)
    }

    private fun dp(v: Int): Int = ResponsiveUi.dp(this, v)

    private fun loadHealthOverview() {
        if (!binding.healthSwipeRefresh.isRefreshing) {
            binding.healthLoading.visibility = View.VISIBLE
        }
        val rEnc = URLEncoder.encode(activeRange, "UTF-8")
        api.request("GET", "/api/child/health?range=$rEnc") { res ->
            binding.healthLoading.visibility = View.GONE
            binding.healthSwipeRefresh.isRefreshing = false
            if (!res.ok || res.json == null) {
                Toast.makeText(this, res.error ?: "读取健康记录失败", Toast.LENGTH_SHORT).show()
                return@request
            }
            val parsed = HealthMeta.parseOverview(res.json)
            overview = parsed
            val chartKeys = parsed.allowedMetrics + "bmi"
            if (activeChartMetric !in chartKeys) {
                activeChartMetric = chartKeys.firstOrNull() ?: "height"
            }
            renderAll()
        }
    }

    private fun renderViewModeToggle() {
        val activeTint = android.content.res.ColorStateList.valueOf(0xFF2F6B4F.toInt())
        val idleTint = android.content.res.ColorStateList.valueOf(Color.TRANSPARENT)
        if (showChartMode) {
            binding.btnHealthViewChart.backgroundTintList = activeTint
            binding.btnHealthViewChart.setTextColor(Color.WHITE)
            binding.btnHealthViewRecords.backgroundTintList = idleTint
            binding.btnHealthViewRecords.setTextColor(0xFF5C5347.toInt())
            binding.healthChartSection.visibility = View.VISIBLE
            binding.healthRecordsSection.visibility = View.GONE
        } else {
            binding.btnHealthViewRecords.backgroundTintList = activeTint
            binding.btnHealthViewRecords.setTextColor(Color.WHITE)
            binding.btnHealthViewChart.backgroundTintList = idleTint
            binding.btnHealthViewChart.setTextColor(0xFF5C5347.toInt())
            binding.healthChartSection.visibility = View.GONE
            binding.healthRecordsSection.visibility = View.VISIBLE
        }
    }

    private fun renderAll() {
        val ov = overview ?: return
        renderSummary(ov)
        renderRangeChips()
        renderChartTabs(ov)
        val chartPts = if (activeChartMetric == "bmi") {
            ov.bmiSeries
        } else {
            ov.series[activeChartMetric].orEmpty()
        }
        binding.healthChartView.setData(activeChartMetric, chartPts)
        renderRecordsList(ov)
        renderViewModeToggle()
    }

    private fun renderSummary(ov: HealthOverviewData) {
        val box = binding.healthSummaryRows
        box.removeAllViews()
        val metrics = ov.allowedMetrics
        var i = 0
        while (i < metrics.size) {
            val row = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { bottomMargin = dp(8) }
            }
            row.addView(buildSummaryTile(ov, metrics[i], isLeft = true))
            if (i + 1 < metrics.size) {
                row.addView(buildSummaryTile(ov, metrics[i + 1], isLeft = false))
            } else {
                row.addView(View(this).apply {
                    layoutParams = LinearLayout.LayoutParams(0, 1, 1f).apply { marginStart = dp(4) }
                })
            }
            box.addView(row)
            i += 2
        }

        val bmi = ov.bmi
        binding.tvHealthBmiBanner.background = GradientDrawable().apply {
            cornerRadius = dp(10).toFloat()
            setColor(0xFFFFF8EB.toInt())
            setStroke(dp(1), 0xFFECD3A5.toInt())
        }
        binding.tvHealthBmiBanner.text = if (bmi != null) {
            "🧮 我的 BMI：${bmi.bmi}（${bmi.heightCm} cm / ${bmi.weightKg} kg）\n💡 ${bmi.referenceTip}"
        } else {
            "🧮 计算 BMI：记录一次「身高」和「体重」后会自动帮我算出成长 BMI 哦~"
        }
    }

    private fun buildSummaryTile(ov: HealthOverviewData, metricKey: String, isLeft: Boolean): LinearLayout {
        val spec = HealthMeta.specFor(metricKey)
        val sum = ov.summary[metricKey]
        val latest = sum?.latest
        val card = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(10), dp(9), dp(10), dp(9))
            background = GradientDrawable().apply {
                cornerRadius = dp(12).toFloat()
                setColor(0xFFFAF7F0.toInt())
                setStroke(dp(1), 0xFFE5DCCB.toInt())
            }
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
                if (isLeft) marginEnd = dp(4) else marginStart = dp(4)
            }
            setOnClickListener {
                sound.playPat()
                activeChartMetric = metricKey
                showChartMode = true
                renderAll()
            }
        }
        card.addView(TextView(this).apply {
            text = "${spec.icon} ${spec.label}"
            textSize = 12f
            setTextColor(0xFF7D7263.toInt())
        })
        card.addView(TextView(this).apply {
            text = if (latest != null) HealthMeta.formatValue(latest) else "—"
            textSize = 16f
            setTypeface(null, Typeface.BOLD)
            setTextColor(0xFF233128.toInt())
            setPadding(0, dp(2), 0, dp(2))
        })
        val deltaTxt = sum?.deltaVal1?.let { d ->
            if (d != 0.0) " · 较上次 ${if (d > 0) "+" else ""}${HealthMeta.formatNum(d)}${spec.unit}" else ""
        }.orEmpty()
        card.addView(TextView(this).apply {
            text = if (latest != null) "${latest.measuredDate}$deltaTxt" else "点击右上角记一笔"
            textSize = 11f
            setTextColor(0xFF8A7E6E.toInt())
        })
        return card
    }

    private fun renderRangeChips() {
        val box = binding.healthRangeChips
        box.removeAllViews()
        val items = listOf("30d" to "30天", "90d" to "90天", "all" to "全部")
        items.forEach { (key, label) ->
            val on = key == activeRange
            val tv = TextView(this).apply {
                text = label
                textSize = 11.5f
                setTypeface(null, Typeface.BOLD)
                setTextColor(if (on) Color.WHITE else 0xFF6B6052.toInt())
                setPadding(dp(9), dp(4), dp(9), dp(4))
                background = GradientDrawable().apply {
                    cornerRadius = dp(99).toFloat()
                    setColor(if (on) 0xFF2F6B4F.toInt() else 0xFFF3EFE6.toInt())
                }
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { marginStart = dp(4) }
                setOnClickListener {
                    sound.playPat()
                    activeRange = key
                    loadHealthOverview()
                }
            }
            box.addView(tv)
        }
    }

    private fun renderChartTabs(ov: HealthOverviewData) {
        val box = binding.healthChartTabs
        box.removeAllViews()
        val keys = ov.allowedMetrics + "bmi"
        keys.forEach { key ->
            val on = key == activeChartMetric
            val label = if (key == "bmi") "🧮 BMI" else {
                val spec = HealthMeta.specFor(key)
                "${spec.icon} ${spec.label}"
            }
            val tv = TextView(this).apply {
                text = label
                textSize = 12f
                setTypeface(null, Typeface.BOLD)
                setTextColor(if (on) Color.WHITE else 0xFF5C5347.toInt())
                setPadding(dp(11), dp(6), dp(11), dp(6))
                background = GradientDrawable().apply {
                    cornerRadius = dp(99).toFloat()
                    setColor(if (on) 0xFFE8913A.toInt() else 0xFFF3EFE6.toInt())
                }
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { marginEnd = dp(6) }
                setOnClickListener {
                    sound.playPat()
                    activeChartMetric = key
                    renderAll()
                }
            }
            box.addView(tv)
        }
    }

    private fun renderRecordsList(ov: HealthOverviewData) {
        val box = binding.healthRecordsContainer
        box.removeAllViews()
        if (ov.records.isEmpty()) {
            box.addView(TextView(this).apply {
                text = "还没有健康记录，点击右上角「+ 记一笔」记录今天的身高体重吧~"
                textSize = 13f
                gravity = Gravity.CENTER
                setTextColor(0xFF8A7E6E.toInt())
                setPadding(dp(14), dp(22), dp(14), dp(22))
                background = GradientDrawable().apply {
                    cornerRadius = dp(14).toFloat()
                    setColor(Color.WHITE)
                    setStroke(dp(1), 0xFFE5DCCB.toInt())
                }
            })
            return
        }
        ov.records.forEach { rec ->
            box.addView(buildRecordCard(rec))
        }
    }

    private fun buildRecordCard(rec: HealthRecordItem): LinearLayout {
        val spec = HealthMeta.specFor(rec.metricType)
        val card = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(14), dp(12), dp(14), dp(12))
            background = GradientDrawable().apply {
                cornerRadius = dp(14).toFloat()
                setColor(Color.WHITE)
                setStroke(dp(1), 0xFFE8DFCE.toInt())
            }
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(9) }
        }

        val topRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        topRow.addView(TextView(this).apply {
            text = "${spec.icon} ${spec.label}：${HealthMeta.formatValue(rec)}"
            textSize = 15f
            setTypeface(null, Typeface.BOLD)
            setTextColor(0xFF233128.toInt())
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
        })
        if (rec.contextTag.isNotEmpty()) {
            topRow.addView(TextView(this).apply {
                text = rec.contextTag
                textSize = 11f
                setTextColor(0xFF6B6052.toInt())
                setPadding(dp(8), dp(3), dp(8), dp(3))
                background = GradientDrawable().apply {
                    cornerRadius = dp(99).toFloat()
                    setColor(0xFFF3EFE6.toInt())
                }
            })
        }
        card.addView(topRow)

        val metaParts = mutableListOf("🕒 ${rec.measuredDate} ${rec.measuredTime}")
        if (rec.recordedByName.isNotEmpty()) metaParts.add("由 ${rec.recordedByName} 记录")
        if (rec.statusTag.isNotEmpty()) metaParts.add(rec.statusTag)
        card.addView(TextView(this).apply {
            text = metaParts.joinToString(" · ")
            textSize = 11.5f
            setTextColor(0xFF8A7E6E.toInt())
            setPadding(0, dp(3), 0, 0)
        })

        if (rec.refHint.isNotEmpty()) {
            val (bg, fg) = when (rec.refLevel) {
                "high" -> 0xFFFDEAEA.toInt() to 0xFFC0392B.toInt()
                "low" -> 0xFFE8F2FC.toInt() to 0xFF1D4ED8.toInt()
                "borderline" -> 0xFFFFF4E5.toInt() to 0xFFB8621B.toInt()
                else -> 0xFFEAF5EE.toInt() to 0xFF2F6B4F.toInt()
            }
            card.addView(TextView(this).apply {
                text = rec.refHint
                textSize = 11f
                setTextColor(fg)
                setPadding(dp(8), dp(3), dp(8), dp(3))
                background = GradientDrawable().apply {
                    cornerRadius = dp(8).toFloat()
                    setColor(bg)
                }
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { topMargin = dp(4) }
            })
        }

        if (rec.note.isNotEmpty()) {
            card.addView(TextView(this).apply {
                text = "📝 ${rec.note}"
                textSize = 12f
                setTextColor(0xFF5C5347.toInt())
                setPadding(0, dp(4), 0, 0)
            })
        }

        if (rec.canModify) {
            val actRow = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.END
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { topMargin = dp(6) }
            }
            actRow.addView(TextView(this).apply {
                text = "✏️ 修改"
                textSize = 12f
                setTextColor(0xFF2F6B4F.toInt())
                setPadding(dp(10), dp(4), dp(10), dp(4))
                background = GradientDrawable().apply {
                    cornerRadius = dp(8).toFloat()
                    setColor(0xFFEAF5EE.toInt())
                }
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { marginEnd = dp(8) }
                setOnClickListener { showRecordDialog(rec) }
            })
            actRow.addView(TextView(this).apply {
                text = "🗑️ 删除"
                textSize = 12f
                setTextColor(0xFFC0392B.toInt())
                setPadding(dp(10), dp(4), dp(10), dp(4))
                background = GradientDrawable().apply {
                    cornerRadius = dp(8).toFloat()
                    setColor(0xFFFDEAEA.toInt())
                }
                setOnClickListener { confirmDeleteRecord(rec) }
            })
            card.addView(actRow)
        }
        return card
    }

    private fun confirmDeleteRecord(rec: HealthRecordItem) {
        val spec = HealthMeta.specFor(rec.metricType)
        AlertDialog.Builder(this)
            .setTitle("删除健康记录？")
            .setMessage("确认删除「${spec.label} ${HealthMeta.formatValue(rec)}」（${rec.measuredDate}）吗？")
            .setPositiveButton("删除") { _, _ ->
                binding.healthLoading.visibility = View.VISIBLE
                api.request("DELETE", "/api/child/health/records/${rec.id}") { res ->
                    binding.healthLoading.visibility = View.GONE
                    if (!res.ok) {
                        Toast.makeText(this, res.error ?: "删除失败", Toast.LENGTH_SHORT).show()
                        return@request
                    }
                    sound.playPat()
                    Toast.makeText(this, "已删除", Toast.LENGTH_SHORT).show()
                    loadHealthOverview()
                }
            }
            .setNegativeButton("取消", null)
            .show()
    }

    private fun showRecordDialog(existing: HealthRecordItem?) {
        val ov = overview ?: return
        val allowed = ov.allowedMetrics.ifEmpty { HealthMeta.DEFAULT_CHILD_METRICS }
        val cal = Calendar.getInstance()
        var chosenDate = existing?.measuredDate?.ifBlank { null }
            ?: SimpleDateFormat("yyyy-MM-dd", Locale.US).format(Date())
        var chosenTime = existing?.measuredTime?.ifBlank { null }
            ?: SimpleDateFormat("HH:mm", Locale.US).format(Date())

        val container = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(18), dp(10), dp(18), dp(6))
        }

        val metricSpinner = Spinner(this)
        val metricLabels = allowed.map { k ->
            val sp = HealthMeta.specFor(k)
            "${sp.icon} ${sp.label}${if (sp.unit.isNotEmpty()) " (${sp.unit})" else ""}"
        }
        metricSpinner.adapter = ArrayAdapter(this, android.R.layout.simple_spinner_dropdown_item, metricLabels)
        val initIdx = if (existing != null) {
            allowed.indexOf(existing.metricType).coerceAtLeast(0)
        } else {
            allowed.indexOf(activeChartMetric).coerceAtLeast(0)
        }
        metricSpinner.setSelection(initIdx)
        metricSpinner.isEnabled = (existing == null)
        container.addView(TextView(this).apply { text = "选择指标"; textSize = 12f; setTextColor(0xFF7D7263.toInt()) })
        container.addView(metricSpinner)

        val lbl1 = TextView(this).apply { textSize = 12f; setTextColor(0xFF7D7263.toInt()); setPadding(0, dp(6), 0, 0) }
        val et1 = EditText(this).apply {
            inputType = InputType.TYPE_CLASS_NUMBER or InputType.TYPE_NUMBER_FLAG_DECIMAL or InputType.TYPE_NUMBER_FLAG_SIGNED
            if (existing != null) setText(HealthMeta.formatNum(existing.val1))
        }
        container.addView(lbl1)
        container.addView(et1)

        val lbl2 = TextView(this).apply { textSize = 12f; setTextColor(0xFF7D7263.toInt()); setPadding(0, dp(4), 0, 0) }
        val et2 = EditText(this).apply {
            inputType = InputType.TYPE_CLASS_NUMBER or InputType.TYPE_NUMBER_FLAG_DECIMAL or InputType.TYPE_NUMBER_FLAG_SIGNED
            if (existing?.val2 != null) setText(HealthMeta.formatNum(existing.val2))
        }
        container.addView(lbl2)
        container.addView(et2)

        val lbl3 = TextView(this).apply { text = "心率/脉搏 (次/分，选填)"; textSize = 12f; setTextColor(0xFF7D7263.toInt()); setPadding(0, dp(4), 0, 0) }
        val et3 = EditText(this).apply {
            inputType = InputType.TYPE_CLASS_NUMBER
            hint = "如 75"
            if (existing?.val3 != null) setText(HealthMeta.formatNum(existing.val3))
        }
        container.addView(lbl3)
        container.addView(et3)

        val lblCtx = TextView(this).apply { text = "测量场景/方式"; textSize = 12f; setTextColor(0xFF7D7263.toInt()); setPadding(0, dp(4), 0, 0) }
        val ctxSpinner = Spinner(this)
        container.addView(lblCtx)
        container.addView(ctxSpinner)

        val dtRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            layoutParams = LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT).apply {
                topMargin = dp(8)
            }
        }
        val tvDate = TextView(this).apply {
            text = "📅 $chosenDate"
            textSize = 13f
            setPadding(dp(10), dp(7), dp(10), dp(7))
            background = GradientDrawable().apply { cornerRadius = dp(8).toFloat(); setColor(0xFFF3EFE6.toInt()) }
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply { marginEnd = dp(6) }
            setOnClickListener {
                DatePickerDialog(this@HealthActivity, { _, y, m, d ->
                    chosenDate = String.format(Locale.US, "%04d-%02d-%02d", y, m + 1, d)
                    text = "📅 $chosenDate"
                }, cal.get(Calendar.YEAR), cal.get(Calendar.MONTH), cal.get(Calendar.DAY_OF_MONTH)).show()
            }
        }
        val tvTime = TextView(this).apply {
            text = "🕒 $chosenTime"
            textSize = 13f
            setPadding(dp(10), dp(7), dp(10), dp(7))
            background = GradientDrawable().apply { cornerRadius = dp(8).toFloat(); setColor(0xFFF3EFE6.toInt()) }
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
            setOnClickListener {
                TimePickerDialog(this@HealthActivity, { _, h, min ->
                    chosenTime = String.format(Locale.US, "%02d:%02d", h, min)
                    text = "🕒 $chosenTime"
                }, cal.get(Calendar.HOUR_OF_DAY), cal.get(Calendar.MINUTE), true).show()
            }
        }
        dtRow.addView(tvDate)
        dtRow.addView(tvTime)
        container.addView(dtRow)

        val etNote = EditText(this).apply {
            hint = "备注（选填，例如：晨起测量 / 刚运动完）"
            if (existing != null) setText(existing.note)
        }
        container.addView(etNote)

        fun syncMetricFields(pos: Int) {
            val key = allowed.getOrElse(pos) { "height" }
            val sp = HealthMeta.specFor(key)
            lbl1.text = sp.val1Label
            et1.hint = sp.val1Hint
            val v2Vis = if (sp.hasVal2) View.VISIBLE else View.GONE
            lbl2.visibility = v2Vis
            et2.visibility = v2Vis
            lbl2.text = sp.val2Label
            et2.hint = sp.val2Hint
            val v3Vis = if (sp.hasVal3) View.VISIBLE else View.GONE
            lbl3.visibility = v3Vis
            et3.visibility = v3Vis
            val ctxList = sp.contexts
            if (ctxList.isNotEmpty()) {
                lblCtx.visibility = View.VISIBLE
                ctxSpinner.visibility = View.VISIBLE
                ctxSpinner.adapter = ArrayAdapter(this, android.R.layout.simple_spinner_dropdown_item, ctxList)
                if (existing != null && existing.metricType == key) {
                    val ci = ctxList.indexOf(existing.contextTag)
                    if (ci >= 0) ctxSpinner.setSelection(ci)
                }
            } else {
                lblCtx.visibility = View.GONE
                ctxSpinner.visibility = View.GONE
            }
        }
        syncMetricFields(initIdx)
        metricSpinner.onItemSelectedListener = object : AdapterView.OnItemSelectedListener {
            override fun onItemSelected(parent: AdapterView<*>?, view: View?, position: Int, id: Long) {
                syncMetricFields(position)
            }
            override fun onNothingSelected(parent: AdapterView<*>?) {}
        }

        val dlg = AlertDialog.Builder(this)
            .setTitle(if (existing != null) "✏️ 修改健康记录" else "❤️ 记录我的健康数据")
            .setView(container)
            .setPositiveButton("保存", null)
            .setNegativeButton("取消", null)
            .create()

        dlg.setOnShowListener {
            dlg.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener {
                val key = allowed.getOrElse(metricSpinner.selectedItemPosition) { "height" }
                val sp = HealthMeta.specFor(key)
                val v1 = et1.text.toString().trim().toDoubleOrNull()
                if (v1 == null || v1 < sp.min1 || v1 > sp.max1) {
                    Toast.makeText(this, "请输入合理的${sp.label}数值（${sp.min1}~${sp.max1}）", Toast.LENGTH_SHORT).show()
                    return@setOnClickListener
                }
                val v2 = if (sp.hasVal2) et2.text.toString().trim().toDoubleOrNull() else null
                if (sp.hasVal2 && (v2 == null || v2 < sp.min2 || v2 > sp.max2)) {
                    Toast.makeText(this, "请完整填写第二项合理数值（${sp.min2}~${sp.max2}）", Toast.LENGTH_SHORT).show()
                    return@setOnClickListener
                }
                if (key == "blood_pressure" && v2 != null && v2 >= v1) {
                    Toast.makeText(this, "高压需要大于低压哦", Toast.LENGTH_SHORT).show()
                    return@setOnClickListener
                }
                val payload = JSONObject().apply {
                    put("member_type", "child")
                    put("metric_type", key)
                    put("val1", v1)
                    if (v2 != null) put("val2", v2)
                    if (sp.hasVal3) {
                        et3.text.toString().trim().toDoubleOrNull()?.takeIf { it in 30.0..240.0 }?.let {
                            put("val3", it)
                        }
                    }
                    if (sp.contexts.isNotEmpty() && ctxSpinner.selectedItem != null) {
                        put("context_tag", ctxSpinner.selectedItem.toString())
                    }
                    put("measured_date", chosenDate)
                    put("measured_time", chosenTime)
                    put("note", etNote.text.toString().trim())
                }

                binding.healthLoading.visibility = View.VISIBLE
                val method = if (existing != null) "PATCH" else "POST"
                val path = if (existing != null) "/api/child/health/records/${existing.id}" else "/api/child/health/records"
                api.request(method, path, payload) { res ->
                    binding.healthLoading.visibility = View.GONE
                    if (!res.ok) {
                        sound.playError()
                        Toast.makeText(this, res.error ?: "保存失败", Toast.LENGTH_SHORT).show()
                        return@request
                    }
                    dlg.dismiss()
                    sound.playWin()
                    val petMsg = res.json?.optString("pet_message", "").orEmpty()
                    if (petMsg.isNotEmpty()) {
                        Toast.makeText(this, petMsg, Toast.LENGTH_LONG).show()
                        sound.speak(petMsg)
                    } else {
                        Toast.makeText(this, "健康记录已保存！", Toast.LENGTH_SHORT).show()
                    }
                    activeChartMetric = key
                    loadHealthOverview()
                }
            }
        }
        dlg.show()
    }
}
