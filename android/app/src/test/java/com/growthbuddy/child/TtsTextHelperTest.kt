package com.growthbuddy.child

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class TtsTextHelperTest {

    @Test
    fun sanitizeForTtsPreservesNaturalPausesAndConvertsUnits() {
        val raw = "🎉 乐乐说：**太阳为什么东升西落？**\n因为地球在自转！体感约 36.5℃（「科学小知识」）"
        val clean = TtsTextHelper.sanitizeForTts(raw)
        assertTrue(clean.contains("36.5摄氏度"))
        assertTrue(clean.contains("太阳为什么东升西落？"))
        assertFalse(clean.contains("*"))
        assertFalse(clean.contains("🎉"))
    }

    @Test
    fun splitIntoChunksBreaksLongAnswersAtSentenceBoundaries() {
        val text = "天空之所以是蓝色的，是因为阳光里藏着七种颜色。蓝光的波长比较短，更容易被空气分子散射到四面八方！" +
            "所以我们抬头看天空时，就会看到一片漂亮的蔚蓝色啦。另外傍晚太阳斜射时，红光穿过大气层更多，晚霞就会红彤彤的。"
        val chunks = TtsTextHelper.splitIntoChunks(text, maxChunkLen = 60)
        assertTrue(chunks.size >= 2)
        assertTrue(chunks.all { it.length <= 60 })
        assertEquals(text, chunks.joinToString(""))

        val trailingPunct = TtsTextHelper.splitIntoChunks("你好呀。。。", maxChunkLen = 4)
        assertEquals(listOf("你好呀。"), trailingPunct)
    }

    @Test
    fun rankFallbackEnginesPrioritizesChineseEnginesAndExcludesFailedOnes() {
        val ranked = TtsTextHelper.rankFallbackEngines(
            installedEnginePackages = listOf(
                "com.svox.pico",
                "com.google.android.tts",
                "com.iflytek.speechcloud",
                "com.xiaomi.mibrain.speech"
            ),
            excludedPackages = setOf("com.google.android.tts")
        )
        assertEquals(
            listOf("com.iflytek.speechcloud", "com.xiaomi.mibrain.speech", "com.svox.pico"),
            ranked
        )
    }
}
