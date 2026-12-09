package com.growthbuddy.child

import java.text.SimpleDateFormat
import java.util.Calendar
import java.util.Date
import java.util.Locale
import java.util.TimeZone

/**
 * 聊天时间格式化与对话分组判定（与 Fish 桌面端 `formatConversationTime` / `shouldShowConversationTimestamp` 保持一致）：
 * - 当天：`HH:mm`
 * - 昨天：`昨天 HH:mm`
 * - 同年：`MM-dd HH:mm`
 * - 跨年：`yyyy-MM-dd HH:mm`
 * - 相邻消息间隔小于 3 分钟归为同一次对话，仅首条或间隔 ≥ 3 分钟时展示时间分隔标签。
 */
object ConversationTimeFormatter {

    const val CONVERSATION_GAP_MS = 3L * 60L * 1000L

    fun shouldShowConversationTimestamp(
        prevCreatedAt: Long,
        curCreatedAt: Long,
        isFirst: Boolean
    ): Boolean {
        if (curCreatedAt <= 0L) return false
        if (isFirst || prevCreatedAt <= 0L) return true
        return curCreatedAt - prevCreatedAt >= CONVERSATION_GAP_MS
    }

    fun formatConversationTime(
        createdAtMs: Long,
        nowMs: Long = System.currentTimeMillis(),
        timeZone: TimeZone = TimeZone.getDefault()
    ): String {
        if (createdAtMs <= 0L) return ""
        val msgCal = Calendar.getInstance(timeZone).apply { timeInMillis = createdAtMs }
        val nowCal = Calendar.getInstance(timeZone).apply { timeInMillis = nowMs }
        val yestCal = (nowCal.clone() as Calendar).apply { add(Calendar.DAY_OF_YEAR, -1) }

        val hmFmt = SimpleDateFormat("HH:mm", Locale.US).apply { this.timeZone = timeZone }
        val dt = Date(createdAtMs)
        val hhmm = hmFmt.format(dt)

        val msgY = msgCal.get(Calendar.YEAR)
        val msgD = msgCal.get(Calendar.DAY_OF_YEAR)
        if (msgY == nowCal.get(Calendar.YEAR) && msgD == nowCal.get(Calendar.DAY_OF_YEAR)) {
            return hhmm
        }
        if (msgY == yestCal.get(Calendar.YEAR) && msgD == yestCal.get(Calendar.DAY_OF_YEAR)) {
            return "昨天 $hhmm"
        }
        if (msgY == nowCal.get(Calendar.YEAR)) {
            val mdFmt = SimpleDateFormat("MM-dd HH:mm", Locale.US).apply { this.timeZone = timeZone }
            return mdFmt.format(dt)
        }
        val fullFmt = SimpleDateFormat("yyyy-MM-dd HH:mm", Locale.US).apply { this.timeZone = timeZone }
        return fullFmt.format(dt)
    }
}
