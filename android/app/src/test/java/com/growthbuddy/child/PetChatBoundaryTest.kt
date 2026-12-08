package com.growthbuddy.child

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class PetChatBoundaryTest {

    @Test
    fun parsesPetChatBoundaryFieldsAndChecksSleepCurfew() {
        assertFalse(PetChatBoundary.isNightCurfewHourMinute(20, 59, "21:00"))
        assertTrue(PetChatBoundary.isNightCurfewHourMinute(21, 0, "21:00"))
        assertTrue(PetChatBoundary.isNightCurfewHourMinute(23, 45, "21:00"))
        assertTrue(PetChatBoundary.isNightCurfewHourMinute(0, 15, "21:00"))
        assertTrue(PetChatBoundary.isNightCurfewHourMinute(6, 29, "21:00"))
        assertFalse(PetChatBoundary.isNightCurfewHourMinute(6, 30, "21:00"))
        assertFalse(PetChatBoundary.isNightCurfewHourMinute(14, 0, "21:00"))

        assertFalse(PetChatBoundary.isNightCurfewHourMinute(21, 15, "21:30"))
        assertTrue(PetChatBoundary.isNightCurfewHourMinute(21, 30, "21:30"))
        assertFalse(PetChatBoundary.isNightCurfewHourMinute(23, 50, "off"))

        val sleepMsg = PetChatBoundary.sleepReminderMessage("小元气", "21:00")
        assertTrue(sleepMsg.contains("21:00") && sleepMsg.contains("睡觉"))

        val raw = JSONObject(
            """
            {
              "today": "2026-12-08",
              "family": { "id": "fam_1", "name": "快乐家" },
              "child_count": 1,
              "child": {
                "id": "kid_1",
                "name": "乐乐",
                "xp": 30,
                "coupons": 1,
                "pet_chat_enabled": false,
                "pet_chat_nudge_after": 6,
                "pet_chat_sleep_start": "21:30",
                "pet_chat_streak": 3
              },
              "tasks": [],
              "today_done_ids": []
            }
            """.trimIndent()
        )
        val parsed = GrowthMeta.parseChildState(raw)
        assertFalse(parsed.child.petChatEnabled)
        assertEquals(6, parsed.child.petChatNudgeAfter)
        assertEquals("21:30", parsed.child.petChatSleepStart)
        assertEquals(3, parsed.child.petChatStreak)
    }
}
