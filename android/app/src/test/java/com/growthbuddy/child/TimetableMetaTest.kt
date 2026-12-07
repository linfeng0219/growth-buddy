package com.growthbuddy.child

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Calendar

class TimetableMetaTest {

    @Test
    fun mapsCalendarDayOfWeekToIsoWeekday() {
        assertEquals(1, TimetableMeta.todayWeekdayIso(Calendar.MONDAY))
        assertEquals(3, TimetableMeta.todayWeekdayIso(Calendar.WEDNESDAY))
        assertEquals(5, TimetableMeta.todayWeekdayIso(Calendar.FRIDAY))
        assertEquals(6, TimetableMeta.todayWeekdayIso(Calendar.SATURDAY))
        assertEquals(7, TimetableMeta.todayWeekdayIso(Calendar.SUNDAY))
    }

    @Test
    fun resolvesDistinctSubjectEmojisAndColors() {
        assertEquals("📖", TimetableMeta.subjectStyle("语文").emoji)
        assertEquals("🔢", TimetableMeta.subjectStyle("数学").emoji)
        assertEquals("🔤", TimetableMeta.subjectStyle("英语").emoji)
        assertEquals("🏃", TimetableMeta.subjectStyle("体育").emoji)
        assertEquals("🔬", TimetableMeta.subjectStyle("科学").emoji)
        assertEquals("🎨", TimetableMeta.subjectStyle("美术").emoji)
        assertEquals("🎵", TimetableMeta.subjectStyle("音乐").emoji)
        assertEquals("📚", TimetableMeta.subjectStyle("班会").emoji)
    }

    @Test
    fun sampleWeekCoversMondayToFriday() {
        val sample = TimetableMeta.sampleWeekEntries()
        assertEquals(25, sample.size)
        for (wd in 1..5) {
            assertEquals(5, sample.count { it.weekday == wd })
        }
        assertTrue(GrowthMeta.DEFAULT_DISCOVER_MODULES.contains("timetable"))
    }
}
