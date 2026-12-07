package com.growthbuddy.child

import org.json.JSONArray
import org.json.JSONObject
import kotlin.math.roundToInt

data class HealthMetricSpec(
    val key: String,
    val label: String,
    val icon: String,
    val unit: String,
    val val1Label: String,
    val val1Hint: String,
    val min1: Double,
    val max1: Double,
    val hasVal2: Boolean = false,
    val val2Label: String = "",
    val val2Hint: String = "",
    val min2: Double = 0.0,
    val max2: Double = 0.0,
    val hasVal3: Boolean = false,
    val contexts: List<String> = emptyList()
)

data class HealthRecordItem(
    val id: String,
    val memberType: String,
    val memberId: String,
    val metricType: String,
    val val1: Double,
    val val2: Double?,
    val val3: Double?,
    val unit: String,
    val contextTag: String,
    val statusTag: String = "",
    val measuredDate: String,
    val measuredTime: String,
    val measuredAt: Long,
    val note: String = "",
    val hasPhoto: Boolean = false,
    val photoUrl: String = "",
    val recordedByType: String = "",
    val recordedByName: String = "",
    val refLevel: String = "normal",
    val refHint: String = "",
    val canModify: Boolean = false
)

data class HealthMetricLatest(
    val metricType: String,
    val latest: HealthRecordItem?,
    val deltaVal1: Double?
)

data class HealthBmiInfo(
    val bmi: Double,
    val heightCm: Double,
    val weightKg: Double,
    val heightDate: String,
    val weightDate: String,
    val category: String,
    val referenceTip: String
)

data class HealthTrendPoint(
    val measuredDate: String,
    val measuredTime: String,
    val measuredAt: Long,
    val val1: Double,
    val val2: Double? = null,
    val contextTag: String = ""
)

data class HealthOverviewData(
    val allowedMetrics: List<String>,
    val rangeKey: String,
    val records: List<HealthRecordItem>,
    val summary: Map<String, HealthMetricLatest>,
    val bmi: HealthBmiInfo?,
    val series: Map<String, List<HealthTrendPoint>>,
    val bmiSeries: List<HealthTrendPoint>
)

object HealthMeta {
    val DEFAULT_CHILD_METRICS = listOf("height", "weight", "temperature", "vision")
    val ALL_METRIC_KEYS = listOf("height", "weight", "temperature", "blood_pressure", "blood_sugar", "vision")

    private val specs = mapOf(
        "height" to HealthMetricSpec(
            key = "height", label = "身高", icon = "📏", unit = "cm",
            val1Label = "身高 (cm)", val1Hint = "如 132.5", min1 = 30.0, max1 = 250.0,
            contexts = listOf("晨起净高", "日常测量", "儿保/体检")
        ),
        "weight" to HealthMetricSpec(
            key = "weight", label = "体重", icon = "⚖️", unit = "kg",
            val1Label = "体重 (kg)", val1Hint = "如 28.4", min1 = 2.0, max1 = 300.0,
            contexts = listOf("晨起空腹", "日常测量", "睡前测量")
        ),
        "temperature" to HealthMetricSpec(
            key = "temperature", label = "体温", icon = "🌡️", unit = "°C",
            val1Label = "体温 (°C)", val1Hint = "如 36.6", min1 = 34.0, max1 = 43.0,
            contexts = listOf("腋温", "耳温", "额温", "口温")
        ),
        "blood_pressure" to HealthMetricSpec(
            key = "blood_pressure", label = "血压", icon = "💓", unit = "mmHg",
            val1Label = "收缩压/高压", val1Hint = "如 108", min1 = 40.0, max1 = 280.0,
            hasVal2 = true, val2Label = "舒张压/低压", val2Hint = "如 70", min2 = 25.0, max2 = 200.0,
            hasVal3 = true,
            contexts = listOf("静息", "晨起", "睡前", "运动后")
        ),
        "blood_sugar" to HealthMetricSpec(
            key = "blood_sugar", label = "血糖", icon = "🩸", unit = "mmol/L",
            val1Label = "血糖 (mmol/L)", val1Hint = "如 5.2", min1 = 0.5, max1 = 40.0,
            contexts = listOf("空腹", "餐前", "餐后1小时", "餐后2小时", "睡前")
        ),
        "vision" to HealthMetricSpec(
            key = "vision", label = "视力", icon = "👀", unit = "",
            val1Label = "左眼视力", val1Hint = "如 5.0", min1 = -20.0, max1 = 20.0,
            hasVal2 = true, val2Label = "右眼视力", val2Hint = "如 5.0", min2 = -20.0, max2 = 20.0,
            contexts = listOf("5分制", "小数视力", "验光度数(D)")
        )
    )

    fun specFor(metricType: String): HealthMetricSpec =
        specs[metricType] ?: specs.getValue("height")

    fun normalizeAllowedMetrics(raw: List<String>): List<String> {
        val seen = linkedSetOf<String>()
        for (m in raw) {
            val clean = m.trim().lowercase()
            if (clean in ALL_METRIC_KEYS) seen.add(clean)
        }
        return ALL_METRIC_KEYS.filter { seen.contains(it) }
    }

    fun parseMetricsArray(arr: JSONArray?): List<String> {
        if (arr == null) return DEFAULT_CHILD_METRICS
        val out = mutableListOf<String>()
        for (i in 0 until arr.length()) {
            out.add(arr.optString(i, ""))
        }
        return normalizeAllowedMetrics(out)
    }

    fun computeBmi(weightKg: Double, heightCm: Double): Double? {
        if (weightKg <= 0.0 || heightCm <= 0.0) return null
        val hM = heightCm / 100.0
        val raw = weightKg / (hM * hM)
        return (raw * 10.0).roundToInt() / 10.0
    }

    fun formatValue(rec: HealthRecordItem): String {
        return when (rec.metricType) {
            "blood_pressure" -> {
                val base = "${formatNum(rec.val1)}/${rec.val2?.let { formatNum(it) } ?: "-"} ${rec.unit}".trim()
                if (rec.val3 != null && rec.val3 > 0) "$base · 心率 ${formatNum(rec.val3)}" else base
            }
            "vision" -> "左 ${formatNum(rec.val1)} / 右 ${rec.val2?.let { formatNum(it) } ?: "-"}"
            else -> if (rec.unit.isNotEmpty()) "${formatNum(rec.val1)} ${rec.unit}" else formatNum(rec.val1)
        }
    }

    fun formatNum(v: Double): String {
        val rounded = (v * 100.0).roundToInt() / 100.0
        return if (rounded % 1.0 == 0.0) rounded.toInt().toString()
        else rounded.toString().trimEnd('0').trimEnd('.')
    }

    fun parseRecord(o: JSONObject): HealthRecordItem = HealthRecordItem(
        id = o.optString("id", ""),
        memberType = o.optString("member_type", "child"),
        memberId = o.optString("member_id", ""),
        metricType = o.optString("metric_type", "height"),
        val1 = o.optDouble("val1", 0.0),
        val2 = if (o.isNull("val2")) null else o.optDouble("val2"),
        val3 = if (o.isNull("val3")) null else o.optDouble("val3"),
        unit = o.optString("unit", ""),
        contextTag = o.optString("context_tag", ""),
        statusTag = o.optString("status_tag", ""),
        measuredDate = o.optString("measured_date", ""),
        measuredTime = o.optString("measured_time", ""),
        measuredAt = o.optLong("measured_at", 0L),
        note = o.optString("note", ""),
        hasPhoto = o.optBoolean("has_photo", false),
        photoUrl = o.optString("photo_url", ""),
        recordedByType = o.optString("recorded_by_type", ""),
        recordedByName = o.optString("recorded_by_name", ""),
        refLevel = o.optString("ref_level", "normal"),
        refHint = o.optString("ref_hint", ""),
        canModify = o.optBoolean("can_modify", false)
    )

    private fun parseTrendArray(arr: JSONArray?): List<HealthTrendPoint> {
        if (arr == null) return emptyList()
        val out = mutableListOf<HealthTrendPoint>()
        for (i in 0 until arr.length()) {
            val o = arr.optJSONObject(i) ?: continue
            out.add(
                HealthTrendPoint(
                    measuredDate = o.optString("measured_date", ""),
                    measuredTime = o.optString("measured_time", ""),
                    measuredAt = o.optLong("measured_at", 0L),
                    val1 = o.optDouble("val1", 0.0),
                    val2 = if (o.isNull("val2")) null else o.optDouble("val2"),
                    contextTag = o.optString("context_tag", "")
                )
            )
        }
        return out
    }

    fun parseOverview(obj: JSONObject?): HealthOverviewData {
        if (obj == null) {
            return HealthOverviewData(
                allowedMetrics = DEFAULT_CHILD_METRICS,
                rangeKey = "30d",
                records = emptyList(),
                summary = emptyMap(),
                bmi = null,
                series = emptyMap(),
                bmiSeries = emptyList()
            )
        }
        val sel = obj.optJSONObject("selected_member")
        val allowed = if (sel != null && sel.has("allowed_metrics")) {
            parseMetricsArray(sel.optJSONArray("allowed_metrics"))
        } else {
            DEFAULT_CHILD_METRICS
        }

        val records = mutableListOf<HealthRecordItem>()
        val recArr = obj.optJSONArray("records") ?: JSONArray()
        for (i in 0 until recArr.length()) {
            val r = recArr.optJSONObject(i) ?: continue
            if (r.optString("id", "").isNotEmpty()) {
                records.add(parseRecord(r))
            }
        }

        val summary = mutableMapOf<String, HealthMetricLatest>()
        val sumObj = obj.optJSONObject("summary")
        if (sumObj != null) {
            val keys = sumObj.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                val itemObj = sumObj.optJSONObject(k) ?: continue
                val latestObj = itemObj.optJSONObject("latest")
                summary[k] = HealthMetricLatest(
                    metricType = k,
                    latest = latestObj?.let { parseRecord(it) },
                    deltaVal1 = if (itemObj.isNull("delta_val1")) null else itemObj.optDouble("delta_val1")
                )
            }
        }

        val bmi = obj.optJSONObject("bmi")?.let { b ->
            val v = b.optDouble("bmi", 0.0)
            if (v > 0.0) {
                HealthBmiInfo(
                    bmi = v,
                    heightCm = b.optDouble("height_cm", 0.0),
                    weightKg = b.optDouble("weight_kg", 0.0),
                    heightDate = b.optString("height_date", ""),
                    weightDate = b.optString("weight_date", ""),
                    category = b.optString("category", ""),
                    referenceTip = b.optString("reference_tip", "")
                )
            } else null
        }

        val seriesMap = mutableMapOf<String, List<HealthTrendPoint>>()
        val serObj = obj.optJSONObject("series")
        if (serObj != null) {
            val keys = serObj.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                seriesMap[k] = parseTrendArray(serObj.optJSONArray(k))
            }
        }

        val bmiSeries = parseTrendArray(obj.optJSONArray("bmi_series"))

        return HealthOverviewData(
            allowedMetrics = allowed,
            rangeKey = obj.optString("range", "30d"),
            records = records,
            summary = summary,
            bmi = bmi,
            series = seriesMap,
            bmiSeries = bmiSeries
        )
    }
}
