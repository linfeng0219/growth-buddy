package com.growthbuddy.child

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Calendar
import java.util.TimeZone

class ConversationTimeFormatterTest {

    private fun ts(tz: TimeZone, year: Int, monthZeroBased: Int, day: Int, hour: Int, minute: Int): Long {
        return Calendar.getInstance(tz).apply {
            set(year, monthZeroBased, day, hour, minute, 0)
            set(Calendar.MILLISECOND, 0)
        }.timeInMillis
    }

    @Test
    fun formatsTodayYesterdaySameYearAndPriorYearLikeFish() {
        val tz = TimeZone.getTimeZone("Asia/Shanghai")
        val now = ts(tz, 2026, Calendar.DECEMBER, 9, 17, 30)

        assertEquals("17:30", ConversationTimeFormatter.formatConversationTime(now, now, tz))
        assertEquals(
            "09:05",
            ConversationTimeFormatter.formatConversationTime(ts(tz, 2026, Calendar.DECEMBER, 9, 9, 5), now, tz)
        )
        assertEquals(
            "昨天 17:30",
            ConversationTimeFormatter.formatConversationTime(ts(tz, 2026, Calendar.DECEMBER, 8, 17, 30), now, tz)
        )
        assertEquals(
            "12-01 08:15",
            ConversationTimeFormatter.formatConversationTime(ts(tz, 2026, Calendar.DECEMBER, 1, 8, 15), now, tz)
        )
        assertEquals(
            "2025-12-31 23:59",
            ConversationTimeFormatter.formatConversationTime(ts(tz, 2025, Calendar.DECEMBER, 31, 23, 59), now, tz)
        )
        assertEquals("", ConversationTimeFormatter.formatConversationTime(0L, now, tz))
    }

    @Test
    fun groupsMessagesWithinThreeMinutesAndShowsSeparatorAtOrAboveThreeMinutes() {
        val t0 = 1_700_000_000_000L
        assertTrue(ConversationTimeFormatter.shouldShowConversationTimestamp(0L, t0, isFirst = true))
        assertFalse(ConversationTimeFormatter.shouldShowConversationTimestamp(t0, t0 + 120_000L, isFirst = false))
        assertFalse(ConversationTimeFormatter.shouldShowConversationTimestamp(t0, t0 + 179_999L, isFirst = false))
        assertTrue(ConversationTimeFormatter.shouldShowConversationTimestamp(t0, t0 + 180_000L, isFirst = false))
        assertFalse(ConversationTimeFormatter.shouldShowConversationTimestamp(t0, 0L, isFirst = false))
    }
}
