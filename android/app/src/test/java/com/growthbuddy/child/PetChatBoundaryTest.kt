package com.growthbuddy.child

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class PetChatBoundaryTest {

    @Test
    fun parsesPetChatBoundaryFieldsAndChecksNightCurfew() {
        assertFalse(PetChatBoundary.isNightCurfewHourMinute(21, 29))
        assertTrue(PetChatBoundary.isNightCurfewHourMinute(21, 30))
        assertTrue(PetChatBoundary.isNightCurfewHourMinute(23, 45))
        assertTrue(PetChatBoundary.isNightCurfewHourMinute(0, 15))
        assertTrue(PetChatBoundary.isNightCurfewHourMinute(6, 29))
        assertFalse(PetChatBoundary.isNightCurfewHourMinute(6, 30))
        assertFalse(PetChatBoundary.isNightCurfewHourMinute(14, 0))

        val curfBanner = PetChatBoundary.bannerText(enabled = true, usedToday = 2, dailyLimit = 15, curfew = true)
        assertTrue(curfBanner.contains("21:30–06:30"))

        val offBanner = PetChatBoundary.bannerText(enabled = false, usedToday = 0, dailyLimit = 15, curfew = false)
        assertTrue(offBanner.contains("面对面"))

        val capBanner = PetChatBoundary.bannerText(enabled = true, usedToday = 15, dailyLimit = 15, curfew = false)
        assertTrue(capBanner.contains("15/15"))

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
                "pet_chat_daily_limit": 8,
                "pet_chat_used_today": 5
              },
              "tasks": [],
              "today_done_ids": []
            }
            """.trimIndent()
        )
        val parsed = GrowthMeta.parseChildState(raw)
        assertFalse(parsed.child.petChatEnabled)
        assertEquals(8, parsed.child.petChatDailyLimit)
        assertEquals(5, parsed.child.petChatUsedToday)
    }
}
