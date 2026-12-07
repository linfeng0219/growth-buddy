package com.growthbuddy.child

import android.graphics.Paint
import android.graphics.RectF
import kotlin.math.roundToInt

/**
 * 跳绳结算页自适应布局计算器：
 * - 竖屏：保持顶部细条 + 底部汇总卡片
 * - 横屏（平板/手机桌面支架）：切换为「边侧悬浮卡」，左上角展示任务与时间徽章、
 *   右下/右侧展示成绩与确认按钮，完全让出画面中央人体站位区。
 */
object RopeSettlementLayout {

    data class BoxF(
        val left: Float,
        val top: Float,
        val right: Float,
        val bottom: Float
    ) {
        val width: Float get() = right - left
        val height: Float get() = bottom - top
        fun toRectF(): RectF = RectF(left, top, right, bottom)
    }

    data class UiSpec(
        val isSideFloating: Boolean,
        val topPillMaxWidthDp: Int,
        val sideCardWidthDp: Int,
        val countTextSizeSp: Float,
        val buttonTextSizeSp: Float
    )

    data class PhotoOverlaySpec(
        val isSideFloating: Boolean,
        val targetWidth: Int,
        val targetHeight: Int,
        val scale: Float,
        val pad: Float,
        val topPillBox: BoxF,
        val sideCardLeft: Float,
        val sideCardRight: Float,
        val sideCardWidth: Float
    )

    fun computeUiSpec(metrics: ResponsiveUi.Metrics): UiSpec {
        if (!metrics.isLandscape) {
            return UiSpec(
                isSideFloating = false,
                topPillMaxWidthDp = if (metrics.isTablet) 720 else 1200,
                sideCardWidthDp = if (metrics.isTablet) 680 else 1200,
                countTextSizeSp = 32f,
                buttonTextSizeSp = 14.5f
            )
        }
        // 横屏引导站位框位于水平 24%~76%，侧边卡宽度严格限制在约 24%~27% 以内，避免遮挡中央人物
        val pillMaxDp = (metrics.widthDp * 0.27f).roundToInt()
            .coerceIn(if (metrics.isTablet) 220 else 185, if (metrics.isTablet) 300 else 235)
        val cardWidthDp = (metrics.widthDp * 0.25f).roundToInt()
            .coerceIn(if (metrics.isTablet) 225 else 200, if (metrics.isTablet) 305 else 245)
        return UiSpec(
            isSideFloating = true,
            topPillMaxWidthDp = pillMaxDp,
            sideCardWidthDp = cardWidthDp,
            countTextSizeSp = if (metrics.isTablet) 30f else 25f,
            buttonTextSizeSp = if (cardWidthDp >= 240) 14f else 13f
        )
    }

    fun computePhotoTargetSize(srcWidth: Int, srcHeight: Int): Pair<Int, Int> {
        val w = srcWidth.coerceAtLeast(1)
        val h = srcHeight.coerceAtLeast(1)
        return if (w > h) {
            val maxLongEdge = 960
            if (w > maxLongEdge) {
                val outH = (h.toFloat() * maxLongEdge / w).roundToInt().coerceAtLeast(320)
                maxLongEdge to outH
            } else {
                w to h
            }
        } else {
            val maxW = 720
            if (w > maxW) {
                val outH = (h.toFloat() * maxW / w).roundToInt().coerceAtLeast(320)
                maxW to outH
            } else {
                w to h
            }
        }
    }

    fun computePhotoOverlaySpec(targetWidth: Int, targetHeight: Int): PhotoOverlaySpec {
        val w = targetWidth.toFloat().coerceAtLeast(320f)
        val h = targetHeight.toFloat().coerceAtLeast(240f)
        val isLand = targetWidth > targetHeight
        if (!isLand) {
            val s = w / 720f
            val pad = 20f * s
            val topBox = BoxF(pad, pad, w - pad, pad + 62f * s)
            return PhotoOverlaySpec(
                isSideFloating = false,
                targetWidth = targetWidth,
                targetHeight = targetHeight,
                scale = s,
                pad = pad,
                topPillBox = topBox,
                sideCardLeft = pad,
                sideCardRight = w - pad,
                sideCardWidth = (w - 2f * pad).coerceAtLeast(120f)
            )
        }

        val s = (minOf(w, h) / 540f).coerceIn(0.65f, 1.5f)
        val pad = 16f * s
        val pillW = (w * 0.27f).coerceIn(170f * s, 280f * s).coerceAtMost(w * 0.30f)
        val pillH = 60f * s
        val topBox = BoxF(pad, pad, pad + pillW, pad + pillH)
        val cardW = (w * 0.25f).coerceIn(175f * s, 270f * s).coerceAtMost(w * 0.29f)
        val cardRight = w - pad
        val cardLeft = (cardRight - cardW).coerceAtLeast(topBox.right + pad)
        return PhotoOverlaySpec(
            isSideFloating = true,
            targetWidth = targetWidth,
            targetHeight = targetHeight,
            scale = s,
            pad = pad,
            topPillBox = topBox,
            sideCardLeft = cardLeft,
            sideCardRight = cardRight,
            sideCardWidth = (cardRight - cardLeft).coerceAtLeast(120f)
        )
    }

    fun ellipsizeText(text: String, paint: Paint, maxWidth: Float): String {
        if (text.isEmpty() || maxWidth <= 0f || paint.measureText(text) <= maxWidth) return text
        val suffix = "…"
        val suffixW = paint.measureText(suffix)
        if (suffixW >= maxWidth) return ""
        var end = text.length
        while (end > 0 && paint.measureText(text, 0, end) + suffixW > maxWidth) {
            end--
        }
        return if (end <= 0) suffix else text.substring(0, end) + suffix
    }

    fun wrapTextLines(text: String, paint: Paint, maxWidth: Float, maxLines: Int): List<String> {
        if (text.isEmpty() || maxWidth <= 0f || maxLines <= 0) return emptyList()
        if (paint.measureText(text) <= maxWidth) return listOf(text)
        val lines = mutableListOf<String>()
        var start = 0
        while (start < text.length && lines.size < maxLines) {
            val isLast = lines.size == maxLines - 1
            if (isLast) {
                lines.add(ellipsizeText(text.substring(start), paint, maxWidth))
                break
            }
            var end = start + 1
            while (end <= text.length && paint.measureText(text, start, end) <= maxWidth) {
                end++
            }
            val cut = (end - 1).coerceAtLeast(start + 1)
            lines.add(text.substring(start, cut))
            start = cut
        }
        return lines
    }
}
