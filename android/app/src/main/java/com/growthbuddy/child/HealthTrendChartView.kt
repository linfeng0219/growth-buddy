package com.growthbuddy.child

import android.content.Context
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.DashPathEffect
import android.graphics.Paint
import android.graphics.Path
import android.util.AttributeSet
import android.view.View
import kotlin.math.ceil

/**
 * 原生 Canvas 折线图组件，用于渲染儿童端「健康记录」中的身高/体重/BMI/体温/视力/血压/血糖变化趋势。
 */
class HealthTrendChartView @JvmOverloads constructor(
    context: Context,
    attrs: AttributeSet? = null
) : View(context, attrs) {

    private var points: List<HealthTrendPoint> = emptyList()
    private var metricKey: String = "height"
    private var primaryColor: Int = Color.parseColor("#2F6B4F")
    private var secondaryColor: Int = Color.parseColor("#2563EB")

    private val density = resources.displayMetrics.density
    private fun dp(v: Float): Float = v * density

    private val gridPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = Color.parseColor("#E6DEC8")
        strokeWidth = dp(1f)
        pathEffect = DashPathEffect(floatArrayOf(dp(4f), dp(4f)), 0f)
    }
    private val refBandPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = Color.parseColor("#55BBF7D0")
        style = Paint.Style.FILL
    }
    private val axisTextPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = Color.parseColor("#8A7E6E")
        textSize = dp(10.5f)
    }
    private val linePaint1 = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = dp(2.4f)
        strokeCap = Paint.Cap.ROUND
        strokeJoin = Paint.Join.ROUND
    }
    private val linePaint2 = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = dp(2.1f)
        strokeCap = Paint.Cap.ROUND
        strokeJoin = Paint.Join.ROUND
        pathEffect = DashPathEffect(floatArrayOf(dp(6f), dp(4f)), 0f)
    }
    private val dotFillPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = Color.WHITE
        style = Paint.Style.FILL
    }
    private val dotStrokePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = dp(2.2f)
    }
    private val valueLabelPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        textSize = dp(10f)
        textAlign = Paint.Align.CENTER
        isFakeBoldText = true
    }
    private val emptyTextPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = Color.parseColor("#8A7E6E")
        textSize = dp(13f)
        textAlign = Paint.Align.CENTER
    }

    fun setData(metricKey: String, dataPoints: List<HealthTrendPoint>) {
        this.metricKey = metricKey
        this.points = dataPoints
        this.primaryColor = when (metricKey) {
            "weight" -> Color.parseColor("#0369A1")
            "bmi" -> Color.parseColor("#B45309")
            "temperature" -> Color.parseColor("#DC2626")
            "blood_pressure" -> Color.parseColor("#BE123C")
            "blood_sugar" -> Color.parseColor("#7C3AED")
            "vision" -> Color.parseColor("#0D9488")
            else -> Color.parseColor("#2F6B4F")
        }
        invalidate()
    }

    override fun onDraw(canvas: Canvas) {
        super.onDraw(canvas)
        val w = width.toFloat()
        val h = height.toFloat()
        if (w <= 0f || h <= 0f) return

        if (points.isEmpty()) {
            canvas.drawText("暂无该时段测量记录，点击上方「+ 记录」添一笔吧~", w / 2f, h / 2f + dp(4f), emptyTextPaint)
            return
        }

        val hasVal2 = metricKey == "blood_pressure" || metricKey == "vision"
        val vals = mutableListOf<Double>()
        for (pt in points) {
            vals.add(pt.val1)
            if (hasVal2 && pt.val2 != null) vals.add(pt.val2)
        }
        var minV = vals.minOrNull() ?: 0.0
        var maxV = vals.maxOrNull() ?: 1.0
        when (metricKey) {
            "temperature" -> {
                minV = minOf(minV, 35.8)
                maxV = maxOf(maxV, 37.6)
            }
            "blood_pressure" -> {
                minV = minOf(minV, 60.0)
                maxV = maxOf(maxV, 130.0)
            }
            "blood_sugar" -> {
                minV = minOf(minV, 3.6)
                maxV = maxOf(maxV, 7.5)
            }
        }
        var span = maxV - minV
        if (span < 0.5) {
            minV -= 1.0
            maxV += 1.0
            span = maxV - minV
        }
        minV -= span * 0.14
        maxV += span * 0.16
        span = maxV - minV

        val padL = dp(42f)
        val padR = dp(18f)
        val padT = dp(20f)
        val padB = dp(28f)
        val chartW = (w - padL - padR).coerceAtLeast(10f)
        val chartH = (h - padT - padB).coerceAtLeast(10f)

        fun xAt(idx: Int): Float =
            if (points.size == 1) padL + chartW / 2f
            else padL + (idx.toFloat() / (points.size - 1)) * chartW

        fun yAt(v: Double): Float =
            (padT + chartH - ((v - minV) / span) * chartH).toFloat()

        // 参考正常区间淡绿底带
        if (metricKey == "temperature") {
            val yTop = yAt(37.2).coerceAtLeast(padT)
            val yBot = yAt(36.0).coerceAtMost(padT + chartH)
            if (yBot > yTop) canvas.drawRect(padL, yTop, padL + chartW, yBot, refBandPaint)
        } else if (metricKey == "blood_sugar") {
            val yTop = yAt(6.1).coerceAtLeast(padT)
            val yBot = yAt(3.9).coerceAtMost(padT + chartH)
            if (yBot > yTop) canvas.drawRect(padL, yTop, padL + chartW, yBot, refBandPaint)
        }

        // 水平参考线与左侧刻度
        axisTextPaint.textAlign = Paint.Align.RIGHT
        for (i in 0..3) {
            val v = minV + span * (i / 3.0)
            val y = yAt(v)
            canvas.drawLine(padL, y, padL + chartW, y, gridPaint)
            canvas.drawText(HealthMeta.formatNum(v), padL - dp(6f), y + dp(3.5f), axisTextPaint)
        }

        // 折线绘制
        fun drawSeries(getter: (HealthTrendPoint) -> Double?, color: Int, isDashed: Boolean) {
            val paint = if (isDashed) linePaint2 else linePaint1
            paint.color = color
            dotStrokePaint.color = color
            valueLabelPaint.color = color

            val path = Path()
            val coords = mutableListOf<Triple<Float, Float, Double>>()
            points.forEachIndexed { idx, pt ->
                val v = getter(pt) ?: return@forEachIndexed
                val x = xAt(idx)
                val y = yAt(v)
                coords.add(Triple(x, y, v))
                if (coords.size == 1) path.moveTo(x, y) else path.lineTo(x, y)
            }
            if (coords.size > 1) {
                canvas.drawPath(path, paint)
            }
            val step = maxOf(1, ceil(coords.size / 6.0).toInt())
            coords.forEachIndexed { idx, (x, y, v) ->
                canvas.drawCircle(x, y, dp(4f), dotFillPaint)
                canvas.drawCircle(x, y, dp(4f), dotStrokePaint)
                if (coords.size <= 10 || idx == 0 || idx == coords.lastIndex || idx % step == 0) {
                    val labelY = if (isDashed) y + dp(14f) else y - dp(7f)
                    canvas.drawText(HealthMeta.formatNum(v), x, labelY.coerceIn(dp(11f), h - padB), valueLabelPaint)
                }
            }
        }

        drawSeries({ it.val1 }, primaryColor, false)
        if (hasVal2) {
            drawSeries({ it.val2 }, secondaryColor, true)
        }

        // 底部日期标签
        axisTextPaint.textAlign = Paint.Align.CENTER
        val xStep = maxOf(1, ceil(points.size / 5.0).toInt())
        points.forEachIndexed { idx, pt ->
            if (idx == 0 || idx == points.lastIndex || idx % xStep == 0) {
                val shortDate = if (pt.measuredDate.length >= 10) pt.measuredDate.substring(5) else pt.measuredDate
                canvas.drawText(shortDate, xAt(idx), h - dp(8f), axisTextPaint)
            }
        }
    }
}
