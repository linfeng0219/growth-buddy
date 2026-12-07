package com.growthbuddy.child

import org.json.JSONArray
import org.json.JSONObject
import java.util.Calendar

data class TimetableEntry(
    val id: String = "",
    val weekday: Int,
    val slotOrder: Int = 1,
    val timeRange: String = "",
    val subject: String,
    val note: String = ""
)

data class SubjectStyle(
    val emoji: String,
    val bgHex: Int,
    val strokeHex: Int,
    val accentHex: Int
)

object TimetableMeta {
    val DAY_SHORT_NAMES = listOf("", "一", "二", "三", "四", "五", "六", "日")
    val DAY_FULL_NAMES = listOf("", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六", "星期日")

    val QUICK_SUBJECTS = listOf(
        "语文", "数学", "英语", "体育", "科学",
        "美术", "音乐", "道德与法治", "阅读", "编程", "兴趣班"
    )

    val DEFAULT_PERIOD_TIMES = listOf(
        "08:00-08:40",
        "08:50-09:30",
        "10:00-10:40",
        "10:50-11:30",
        "14:00-14:40",
        "14:50-15:30"
    )

    fun todayWeekdayIso(calDayOfWeek: Int = Calendar.getInstance().get(Calendar.DAY_OF_WEEK)): Int {
        return when (calDayOfWeek) {
            Calendar.MONDAY -> 1
            Calendar.TUESDAY -> 2
            Calendar.WEDNESDAY -> 3
            Calendar.THURSDAY -> 4
            Calendar.FRIDAY -> 5
            Calendar.SATURDAY -> 6
            Calendar.SUNDAY -> 7
            else -> 1
        }
    }

    fun subjectStyle(subject: String): SubjectStyle {
        val s = subject.trim()
        return when {
            s.contains("语文") || s.contains("阅读") || s.contains("写字") ->
                SubjectStyle("📖", 0xFFFFF7EA.toInt(), 0xFFF3D5A5.toInt(), 0xFFB8621B.toInt())
            s.contains("数学") || s.contains("奥数") || s.contains("计算") ->
                SubjectStyle("🔢", 0xFFEFF6FF.toInt(), 0xFFBFDBFE.toInt(), 0xFF1D4ED8.toInt())
            s.contains("英语") || s.contains("英文") ->
                SubjectStyle("🔤", 0xFFFAF5FF.toInt(), 0xFFD8B4FE.toInt(), 0xFF6D28D9.toInt())
            s.contains("体育") || s.contains("跳绳") || s.contains("游泳") || s.contains("篮球") ->
                SubjectStyle("🏃", 0xFFEAF5EE.toInt(), 0xFFB8D4C3.toInt(), 0xFF2F6B4F.toInt())
            s.contains("科学") || s.contains("物理") || s.contains("编程") || s.contains("信息") ->
                SubjectStyle("🔬", 0xFFECFEFF.toInt(), 0xFFA5F3FC.toInt(), 0xFF0E7490.toInt())
            s.contains("美术") || s.contains("画") || s.contains("书法") ->
                SubjectStyle("🎨", 0xFFFFF1F2.toInt(), 0xFFFECDD3.toInt(), 0xFFBE123C.toInt())
            s.contains("音乐") || s.contains("钢琴") || s.contains("合唱") ->
                SubjectStyle("🎵", 0xFFFEFCE8.toInt(), 0xFFFEF08A.toInt(), 0xFFA16207.toInt())
            else ->
                SubjectStyle("📚", 0xFFF7F4EE.toInt(), 0xFFE5DCCB.toInt(), 0xFF5C5347.toInt())
        }
    }

    fun sampleWeekEntries(): List<TimetableEntry> {
        val plan = listOf(
            listOf("语文", "数学", "英语", "体育", "美术"),
            listOf("数学", "语文", "科学", "英语", "音乐"),
            listOf("语文", "数学", "体育", "阅读", "道德与法治"),
            listOf("英语", "语文", "数学", "科学", "美术"),
            listOf("语文", "数学", "音乐", "英语", "班会")
        )
        val times = listOf("08:00-08:40", "08:50-09:30", "10:00-10:40", "14:00-14:40", "14:50-15:30")
        val out = mutableListOf<TimetableEntry>()
        for (wd in 1..5) {
            val daySubjects = plan[wd - 1]
            daySubjects.forEachIndexed { idx, subj ->
                out.add(
                    TimetableEntry(
                        weekday = wd,
                        slotOrder = idx + 1,
                        timeRange = times.getOrElse(idx) { "" },
                        subject = subj,
                        note = ""
                    )
                )
            }
        }
        return out
    }

    fun parseEntries(arr: JSONArray?): List<TimetableEntry> {
        if (arr == null) return emptyList()
        val list = mutableListOf<TimetableEntry>()
        for (i in 0 until arr.length()) {
            val obj = arr.optJSONObject(i) ?: continue
            val wd = obj.optInt("weekday", 0)
            val subj = obj.optString("subject", "").trim()
            if (wd !in 1..7 || subj.isEmpty()) continue
            list.add(
                TimetableEntry(
                    id = obj.optString("id", ""),
                    weekday = wd,
                    slotOrder = obj.optInt("slot_order", list.size + 1),
                    timeRange = obj.optString("time_range", "").trim(),
                    subject = subj,
                    note = obj.optString("note", "").trim()
                )
            )
        }
        return list.sortedWith(compareBy<TimetableEntry> { it.weekday }.thenBy { it.slotOrder })
    }

    fun toPutPayload(weekdayFilter: Int, entries: List<TimetableEntry>): JSONObject {
        val arr = JSONArray()
        entries.forEach { e ->
            if (e.subject.trim().isNotEmpty() && e.weekday in 1..7) {
                arr.put(
                    JSONObject().apply {
                        put("weekday", e.weekday)
                        put("slot_order", e.slotOrder)
                        put("time_range", e.timeRange.trim())
                        put("subject", e.subject.trim())
                        put("note", e.note.trim())
                    }
                )
            }
        }
        return JSONObject().apply {
            if (weekdayFilter in 1..7) put("weekday", weekdayFilter)
            put("entries", arr)
        }
    }
}
