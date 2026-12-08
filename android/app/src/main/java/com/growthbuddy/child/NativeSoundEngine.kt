package com.growthbuddy.child

import android.content.Context
import android.media.AudioAttributes
import android.media.AudioManager
import android.media.MediaPlayer
import android.media.SoundPool
import android.os.Bundle
import android.os.SystemClock
import android.speech.tts.TextToSpeech
import java.io.File
import java.io.FileOutputStream
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.Locale
import java.util.concurrent.Executors
import kotlin.math.PI
import kotlin.math.exp
import kotlin.math.sin

/**
 * 原生低延迟、高响度音效与语音引擎：
 * - 使用 SoundPool（USAGE_GAME）预加载内存中合成的 16-bit PCM WAV，播放延迟 <20ms，满幅归一化确保扬声器洪亮清晰。
 * - 语音朗读使用 STREAM_MUSIC 满音量与较利落语速，避免发声迟滞。
 */
class NativeSoundEngine(context: Context) {

    private val appContext = context.applicationContext
    private val ioExecutor = Executors.newSingleThreadExecutor()

    private val soundPool: SoundPool
    @Volatile private var muted: Boolean = false

    @Volatile private var sfxJumpTick = 0
    @Volatile private var sfxCountdown = 0
    @Volatile private var sfxStart = 0
    @Volatile private var sfxFeed = 0
    @Volatile private var sfxPat = 0
    @Volatile private var sfxWin = 0
    @Volatile private var sfxVictoryFanfare = 0
    @Volatile private var sfxError = 0

    private var tts: TextToSpeech? = null
    @Volatile private var ttsReady: Boolean = false
    @Volatile private var ttsSupported: Boolean = false
    @Volatile private var pendingTtsText: String? = null
    private var voicePlayer: MediaPlayer? = null

    init {
        val attrs = AudioAttributes.Builder()
            .setUsage(AudioAttributes.USAGE_GAME)
            .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION)
            .build()
        soundPool = SoundPool.Builder()
            .setMaxStreams(6)
            .setAudioAttributes(attrs)
            .build()

        ioExecutor.execute { prepareAllWavEffects() }

        tts = TextToSpeech(appContext) { status ->
            if (status == TextToSpeech.SUCCESS) {
                var res = tts?.setLanguage(Locale.SIMPLIFIED_CHINESE)
                    ?: TextToSpeech.LANG_NOT_SUPPORTED
                if (res == TextToSpeech.LANG_MISSING_DATA || res == TextToSpeech.LANG_NOT_SUPPORTED) {
                    res = tts?.setLanguage(Locale.CHINESE) ?: TextToSpeech.LANG_NOT_SUPPORTED
                }
                if (res == TextToSpeech.LANG_MISSING_DATA || res == TextToSpeech.LANG_NOT_SUPPORTED) {
                    res = tts?.setLanguage(Locale.getDefault()) ?: TextToSpeech.LANG_NOT_SUPPORTED
                }
                ttsSupported = res != TextToSpeech.LANG_MISSING_DATA && res != TextToSpeech.LANG_NOT_SUPPORTED
                ttsReady = true
                tts?.setAudioAttributes(
                    AudioAttributes.Builder()
                        .setUsage(AudioAttributes.USAGE_MEDIA)
                        .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                        .build()
                )
                tts?.setPitch(1.12f)
                tts?.setSpeechRate(1.14f)
                val pending = pendingTtsText
                pendingTtsText = null
                if (!muted && !pending.isNullOrBlank()) {
                    speakTtsNow(pending, flush = true)
                }
            }
        }
    }

    fun setMuted(isMuted: Boolean) {
        muted = isMuted
        if (isMuted) {
            pendingTtsText = null
            tts?.stop()
            stopVoicePlayer()
        }
    }

    fun isMuted(): Boolean = muted

    fun isTtsAvailable(): Boolean = ttsReady && ttsSupported

    fun playJumpTick() = playId(sfxJumpTick, 1.0f)
    fun playCountdown() = playId(sfxCountdown, 1.0f)
    fun playStart() = playId(sfxStart, 1.0f)
    fun playFeed() = playId(sfxFeed, 1.0f)
    fun playPat() = playId(sfxPat, 0.95f)
    fun playWin() = playId(sfxWin, 1.0f)
    fun playVictoryFanfare() = playId(if (sfxVictoryFanfare != 0) sfxVictoryFanfare else sfxWin, 1.0f)
    fun playError() = playId(sfxError, 0.90f)

    /** 专门朗读 AI 动态回复/评语/讲解等非固定文本，绝不走内置点击音效/预录 MP3 匹配 */
    fun speakDynamic(text: String, flush: Boolean = true): Boolean =
        speak(text, flush = flush, allowPreset = false)

    fun speak(text: String, flush: Boolean = true, allowPreset: Boolean = true): Boolean {
        if (muted || text.isBlank()) return false
        if (allowPreset) {
            val builtIn = resolveBuiltInVoice(text)
            if (builtIn != null && playBuiltInVoice(builtIn)) {
                return true
            }
        }
        val clean = sanitizeTextForTts(text)
        if (clean.isBlank()) return false
        if (flush) {
            stopVoicePlayer()
        }
        if (!ttsReady) {
            // 冷启动 TTS 初始化中：暂存最新一句，初始化就绪后立刻自动播报
            pendingTtsText = clean
            return true
        }
        if (!ttsSupported) return false
        return speakTtsNow(clean, flush)
    }

    private fun speakTtsNow(cleanText: String, flush: Boolean): Boolean {
        if (flush) {
            stopVoicePlayer()
            tts?.stop()
        }
        val params = Bundle().apply {
            putFloat(TextToSpeech.Engine.KEY_PARAM_VOLUME, 1.0f)
            putInt(TextToSpeech.Engine.KEY_PARAM_STREAM, AudioManager.STREAM_MUSIC)
        }
        val mode = if (flush) TextToSpeech.QUEUE_FLUSH else TextToSpeech.QUEUE_ADD
        val res = tts?.speak(cleanText, mode, params, "gb_${SystemClock.elapsedRealtime()}")
        return res == TextToSpeech.SUCCESS
    }

    private fun sanitizeTextForTts(raw: String): String {
        val sb = StringBuilder()
        var i = 0
        while (i < raw.length) {
            val cp = raw.codePointAt(i)
            val charCount = Character.charCount(cp)
            if (cp == '℃'.code) {
                sb.append("摄氏度")
                i += charCount
                continue
            }
            val keep = (cp in 0x4E00..0x9FFF) ||
                (cp in 0x3400..0x4DBF) ||
                (cp in 'a'.code..'z'.code) ||
                (cp in 'A'.code..'Z'.code) ||
                (cp in '0'.code..'9'.code) ||
                cp == ' '.code || cp == '\n'.code ||
                cp == '，'.code || cp == '。'.code || cp == '！'.code || cp == '？'.code ||
                cp == '、'.code || cp == '：'.code || cp == '；'.code || cp == '~'.code ||
                cp == ','.code || cp == '.'.code || cp == '!'.code || cp == '?'.code ||
                cp == ':'.code || cp == '-'.code || cp == '%'.code || cp == '/'.code
            if (keep) {
                sb.appendCodePoint(cp)
            }
            i += charCount
        }
        return sb.toString().replace(Regex("\\s+"), " ").trim()
    }

    private fun resolveBuiltInVoice(text: String): String? {
        val t = text.trim()
        val numMatch = Regex("^(\\d+)$").matchEntire(t)
        if (numMatch != null) {
            val n = numMatch.groupValues[1].toIntOrNull()
            if (n != null && (n in 1..3 || (n in 10..150 && n % 10 == 0))) {
                return "num_${n}.mp3"
            }
        }
        // 仅精确/开头匹配已知系统固定提示语，避免 AI 对话中的普通词汇（如“元气满满”）误触点击音效语音
        return when {
            t == "嘿嘿，摸头好舒服呀！" -> "pat_0.mp3"
            t == "今天也要元气满满哦~" -> "pat_1.mp3"
            t == "你真棒，我会一直陪着你的！" -> "pat_2.mp3"
            t == "完成任务就能喂我吃零食啦！" -> "pat_3.mp3"
            t == "一起加油向下一阶进化吧！" -> "pat_4.mp3"
            t == GrowthMeta.LEVELS[0].talk -> "lv_0.mp3"
            t == GrowthMeta.LEVELS[1].talk -> "lv_1.mp3"
            t == GrowthMeta.LEVELS[2].talk -> "lv_2.mp3"
            t == GrowthMeta.LEVELS[3].talk -> "lv_3.mp3"
            t == GrowthMeta.LEVELS[4].talk -> "lv_4.mp3"
            t == GrowthMeta.LEVELS[5].talk -> "lv_5.mp3"
            t.startsWith("呼呼……") && t.contains("没见到你了") -> "sleep.mp3"
            t.endsWith("就能恢复活力！") && t.contains("有点虚弱了") -> "weak.mp3"
            t.endsWith("就能康复！") && t.contains("生病了") -> "sick.mp3"
            t == "开始专注，加油" -> "focus_start.mp3"
            t == "太棒了，专注挑战完成！" -> "focus_win.mp3"
            t == "太棒了，拖延怪被击败啦！" -> "adv_win.mp3"
            t.startsWith("太棒了，") && t.contains("进化成") -> "evolve.mp3"
            t.contains("领养了新伙伴") -> "adopt.mp3"
            t == "开始" -> "rope_start.mp3"
            t.contains("已达标") -> "rope_pass.mp3"
            t.contains("最后十秒") -> "rope_last10.mp3"
            t.contains("挑战成功") -> "rope_win.mp3"
            t.startsWith("时间到") -> "rope_timeout.mp3"
            else -> null
        }
    }

    private fun playBuiltInVoice(assetName: String): Boolean {
        return try {
            pendingTtsText = null
            tts?.stop()
            stopVoicePlayer()
            val afd = appContext.assets.openFd("voices/$assetName")
            val mp = MediaPlayer().apply {
                setAudioAttributes(
                    AudioAttributes.Builder()
                        .setUsage(AudioAttributes.USAGE_MEDIA)
                        .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                        .build()
                )
                setDataSource(afd.fileDescriptor, afd.startOffset, afd.length)
                afd.close()
                setVolume(1.0f, 1.0f)
                setOnCompletionListener {
                    it.release()
                    if (voicePlayer === it) voicePlayer = null
                }
                prepare()
                start()
            }
            voicePlayer = mp
            true
        } catch (_: Exception) {
            false
        }
    }

    private fun stopVoicePlayer() {
        try {
            voicePlayer?.let {
                if (it.isPlaying) it.stop()
                it.release()
            }
        } catch (_: Exception) {
        }
        voicePlayer = null
    }

    private fun playId(soundId: Int, volume: Float) {
        if (muted || soundId == 0) return
        soundPool.play(soundId, volume, volume, 1, 0, 1.0f)
    }

    private fun prepareAllWavEffects() {
        val dir = File(appContext.cacheDir, "gb_sfx_v2").apply { mkdirs() }

        fun loadOrGen(name: String, generator: () -> ShortArray): Int {
            val file = File(dir, "$name.wav")
            if (!file.exists() || file.length() < 64) {
                writeWav16Mono(file, generator(), SAMPLE_RATE)
            }
            return soundPool.load(file.absolutePath, 1)
        }

        // 1. 跳绳单次计数清脆击打叮咚（55ms，响亮利落无拖尾）
        sfxJumpTick = loadOrGen("jump_tick") {
            synthToneSequence(
                listOf(
                    ToneNote(1174.66, 0.025, 0.95, 1.0),
                    ToneNote(1760.00, 0.045, 0.85, 0.6)
                ),
                overlapSec = 0.015
            )
        }

        // 2. 倒计时 3-2-1 提示音
        sfxCountdown = loadOrGen("countdown") {
            synthToneSequence(listOf(ToneNote(987.77, 0.11, 0.95, 0.45)))
        }

        // 3. 开始号角（上扬三音）
        sfxStart = loadOrGen("start") {
            synthToneSequence(
                listOf(
                    ToneNote(783.99, 0.075, 0.90, 0.4),
                    ToneNote(1046.50, 0.075, 0.92, 0.4),
                    ToneNote(1567.98, 0.16, 0.96, 0.5)
                ),
                overlapSec = 0.01
            )
        }

        // 4. 喂食打卡成功双音
        sfxFeed = loadOrGen("feed") {
            synthToneSequence(
                listOf(
                    ToneNote(659.25, 0.085, 0.92, 0.45),
                    ToneNote(880.00, 0.095, 0.94, 0.45),
                    ToneNote(1318.51, 0.14, 0.90, 0.55)
                ),
                overlapSec = 0.015
            )
        }

        // 5. 摸头 Q 弹音
        sfxPat = loadOrGen("pat") {
            synthToneSequence(
                listOf(
                    ToneNote(587.33, 0.07, 0.88, 0.5),
                    ToneNote(880.00, 0.09, 0.90, 0.55)
                ),
                overlapSec = 0.015
            )
        }

        // 6. 达标 / 升级 / 开蛋欢呼和弦
        sfxWin = loadOrGen("win") {
            synthToneSequence(
                listOf(
                    ToneNote(523.25, 0.09, 0.90, 0.4),
                    ToneNote(659.25, 0.09, 0.92, 0.4),
                    ToneNote(783.99, 0.09, 0.94, 0.4),
                    ToneNote(1046.50, 0.24, 0.96, 0.5)
                ),
                overlapSec = 0.015
            )
        }

        // 6b. 冒险战斗凯旋号角（欢快六音祝贺旋律）
        sfxVictoryFanfare = loadOrGen("victory_fanfare") {
            synthToneSequence(
                listOf(
                    ToneNote(523.25, 0.085, 0.92, 0.38),
                    ToneNote(659.25, 0.085, 0.93, 0.38),
                    ToneNote(783.99, 0.085, 0.94, 0.38),
                    ToneNote(1046.50, 0.14, 0.98, 0.42),
                    ToneNote(783.99, 0.09, 0.92, 0.38),
                    ToneNote(1046.50, 0.34, 1.00, 0.50)
                ),
                overlapSec = 0.012
            )
        }

        // 7. 温和错误提示音
        sfxError = loadOrGen("error") {
            synthToneSequence(
                listOf(
                    ToneNote(311.13, 0.08, 0.80, 0.4),
                    ToneNote(233.08, 0.12, 0.80, 0.4)
                ),
                overlapSec = 0.01
            )
        }
    }

    fun release() {
        stopVoicePlayer()
        soundPool.release()
        tts?.stop()
        tts?.shutdown()
        ioExecutor.shutdownNow()
    }

    private data class ToneNote(
        val freqHz: Double,
        val durSec: Double,
        val gain: Double,
        val decayRate: Double
    )

    private fun synthToneSequence(notes: List<ToneNote>, overlapSec: Double = 0.0): ShortArray {
        val totalSec = notes.sumOf { it.durSec } - overlapSec * (notes.size - 1).coerceAtLeast(0)
        val totalSamples = (totalSec * SAMPLE_RATE).toInt().coerceAtLeast(1)
        val mix = DoubleArray(totalSamples)
        var cursorSec = 0.0

        for (note in notes) {
            val startIdx = (cursorSec * SAMPLE_RATE).toInt().coerceAtLeast(0)
            val len = (note.durSec * SAMPLE_RATE).toInt().coerceAtLeast(1)
            val attackSamples = (0.004 * SAMPLE_RATE).toInt().coerceAtLeast(1)
            for (i in 0 until len) {
                val idx = startIdx + i
                if (idx >= totalSamples) break
                val t = i.toDouble() / SAMPLE_RATE
                val progress = i.toDouble() / len
                val attack = if (i < attackSamples) i.toDouble() / attackSamples else 1.0
                val release = if (progress > 0.78) ((1.0 - progress) / 0.22).coerceAtLeast(0.0) else 1.0
                val env = attack * release * exp(-note.decayRate * 4.5 * progress)
                // 基频 + 2次/3次明亮谐波，手机平板外放更响亮透亮
                val wave = 0.68 * sin(2.0 * PI * note.freqHz * t) +
                    0.22 * sin(2.0 * PI * note.freqHz * 2.0 * t) +
                    0.10 * sin(2.0 * PI * note.freqHz * 3.0 * t)
                mix[idx] += wave * env * note.gain
            }
            cursorSec += (note.durSec - overlapSec).coerceAtLeast(0.01)
        }

        // 峰值归一化到 0.94，保证音量饱满无削波
        var peak = 0.0
        for (v in mix) {
            val a = kotlin.math.abs(v)
            if (a > peak) peak = a
        }
        val norm = if (peak > 1e-6) 0.94 / peak else 1.0
        return ShortArray(totalSamples) { i ->
            (mix[i] * norm * Short.MAX_VALUE).toInt().coerceIn(Short.MIN_VALUE.toInt(), Short.MAX_VALUE.toInt()).toShort()
        }
    }

    private fun writeWav16Mono(file: File, pcm: ShortArray, sampleRate: Int) {
        val dataBytes = pcm.size * 2
        val header = ByteBuffer.allocate(44).order(ByteOrder.LITTLE_ENDIAN).apply {
            put("RIFF".toByteArray(Charsets.US_ASCII))
            putInt(36 + dataBytes)
            put("WAVE".toByteArray(Charsets.US_ASCII))
            put("fmt ".toByteArray(Charsets.US_ASCII))
            putInt(16) // PCM chunk size
            putShort(1) // PCM format
            putShort(1) // Mono
            putInt(sampleRate)
            putInt(sampleRate * 2)
            putShort(2) // Block align
            putShort(16) // Bits per sample
            put("data".toByteArray(Charsets.US_ASCII))
            putInt(dataBytes)
        }
        val body = ByteBuffer.allocate(dataBytes).order(ByteOrder.LITTLE_ENDIAN)
        for (s in pcm) body.putShort(s)
        FileOutputStream(file).use { out ->
            out.write(header.array())
            out.write(body.array())
        }
    }

    companion object {
        private const val SAMPLE_RATE = 44100
    }
}
