package com.growthbuddy.child

import android.content.Context
import android.content.Intent
import android.media.AudioAttributes
import android.media.AudioFocusRequest
import android.media.AudioManager
import android.media.MediaPlayer
import android.media.SoundPool
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.speech.tts.TextToSpeech
import android.speech.tts.UtteranceProgressListener
import java.io.File
import java.io.FileOutputStream
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.Locale
import java.util.concurrent.Executors
import kotlin.math.PI
import kotlin.math.exp
import kotlin.math.sin
import org.json.JSONObject

/**
 * 原生低延迟、高响度音效与语音引擎：
 * - 使用 SoundPool（USAGE_GAME）预加载内存中合成的 16-bit PCM WAV，播放延迟 <20ms，满幅归一化确保扬声器洪亮清晰。
 * - 语音朗读使用 STREAM_MUSIC 满音量与较利落语速，避免发声迟滞。
 */
class NativeSoundEngine(context: Context) {

    private val appContext = context.applicationContext
    private val audioManager = appContext.getSystemService(Context.AUDIO_SERVICE) as AudioManager
    private val mainHandler = Handler(Looper.getMainLooper())
    private val ioExecutor = Executors.newSingleThreadExecutor()

    private val soundPool: SoundPool
    @Volatile private var muted: Boolean = false
    @Volatile private var released: Boolean = false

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
    @Volatile private var ttsFailedAllEngines: Boolean = false
    @Volatile private var pendingTtsText: String? = null
    private var lastSpokenCleanText: String? = null
    private var retriedUtteranceError: Boolean = false
    private var rebindingAfterSpeakError: Boolean = false
    private var utteranceStartedForCurrent: Boolean = false
    private var coldInitRetryCount: Int = 0
    private var utteranceSeq: Long = 0L
    private var activeEnginePkg: String? = null
    private val triedEngines = LinkedHashSet<String>()
    private var audioFocusReq: AudioFocusRequest? = null
    private var voicePlayer: MediaPlayer? = null
    @Volatile private var lastInitStatus: Int? = null
    @Volatile private var lastDefaultEngine: String = ""
    @Volatile private var lastDiscoveredEngines: List<String> = emptyList()
    private var pendingFallbackOnFail: Boolean = false
    @Volatile var onDynamicTtsUnavailableListener: ((String) -> Unit)? = null
    @Volatile private var cloudTtsSeq: Long = 0L
    private var cloudApiRef: ApiClient? = null
    private var cloudUnavailableCallback: ((String) -> Unit)? = null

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
        initTtsEngine(enginePackage = null, allowEngineFallback = true)
    }

    private fun discoverInstalledEnginePackages(engine: TextToSpeech?): List<String> {
        val list = ArrayList<String>()
        runCatching {
            engine?.engines?.mapNotNull { it.name }?.let { list.addAll(it) }
        }
        runCatching {
            val intent = Intent(TextToSpeech.Engine.INTENT_ACTION_TTS_SERVICE)
            @Suppress("DEPRECATION")
            val resolved = appContext.packageManager.queryIntentServices(intent, 0)
            for (ri in resolved) {
                val pkg = ri.serviceInfo?.packageName
                if (!pkg.isNullOrBlank()) list.add(pkg)
            }
        }
        return list.distinct()
    }

    private fun scheduleTtsInit(enginePackage: String?, allowEngineFallback: Boolean, delayMs: Long) {
        if (released) return
        mainHandler.postDelayed({
            if (!released) {
                initTtsEngine(enginePackage, allowEngineFallback)
            }
        }, delayMs)
    }

    private fun initTtsEngine(enginePackage: String?, allowEngineFallback: Boolean) {
        if (released) return
        if (Looper.myLooper() != Looper.getMainLooper()) {
            mainHandler.post { initTtsEngine(enginePackage, allowEngineFallback) }
            return
        }
        val hadPrev = tts != null
        shutdownTtsInstanceOnly()
        ttsReady = false

        val createNow = {
            if (!released) {
                createTtsInstanceInternal(enginePackage, allowEngineFallback)
            }
        }
        // 给系统 TTS Service（如鸿蒙/华为容器桥接）留出解绑缓冲，避免 shutdown 后同帧重连返回 ERROR
        if (hadPrev) {
            mainHandler.postDelayed(createNow, 250L)
        } else {
            createNow()
        }
    }

    private fun createTtsInstanceInternal(enginePackage: String?, allowEngineFallback: Boolean) {
        if (released) return
        val holder = arrayOfNulls<TextToSpeech>(1)
        val listener = TextToSpeech.OnInitListener { status ->
            mainHandler.post {
                val engine = holder[0] ?: return@post
                if (released || tts !== engine) {
                    runCatching {
                        engine.stop()
                        engine.shutdown()
                    }
                    return@post
                }
                val installedPkgs = discoverInstalledEnginePackages(engine)
                val defaultPkg = runCatching { engine.defaultEngine.orEmpty() }.getOrDefault("")
                val curPkg = enginePackage?.takeIf { it.isNotBlank() } ?: defaultPkg
                lastInitStatus = status
                if (defaultPkg.isNotBlank()) lastDefaultEngine = defaultPkg
                if (installedPkgs.isNotEmpty()) lastDiscoveredEngines = installedPkgs

                if (status != TextToSpeech.SUCCESS) {
                    if (curPkg.isNotBlank()) triedEngines.add(curPkg)
                    val nextPkg = if (allowEngineFallback) {
                        TtsTextHelper.rankFallbackEngines(installedPkgs, triedEngines).firstOrNull()
                    } else null
                    if (nextPkg != null) {
                        initTtsEngine(nextPkg, allowEngineFallback = true)
                        return@post
                    }
                    // 鸿蒙/部分设备冷启动绑定 TTS 服务较慢，首次全部失败时自动延迟 1 秒重试一次默认引擎
                    if (coldInitRetryCount < 1) {
                        coldInitRetryCount++
                        triedEngines.clear()
                        scheduleTtsInit(enginePackage = null, allowEngineFallback = true, delayMs = 1000L)
                        return@post
                    }
                    ttsFailedAllEngines = true
                    ttsReady = false
                    val failedPending = pendingTtsText
                    val notifyFallback = pendingFallbackOnFail
                    pendingTtsText = null
                    pendingFallbackOnFail = false
                    if (notifyFallback && !failedPending.isNullOrBlank() && !muted) {
                        onDynamicTtsUnavailableListener?.invoke(failedPending)
                    }
                    return@post
                }

                // 只要系统默认 TTS 初始化返回 SUCCESS，就尽量尝试配置中文并立即保留可用；
                // 不再因为 setLanguage 返回 LANG_MISSING_DATA 而主动销毁默认引擎，避免切走或重绑失败。
                configureChineseLanguageAndVoice(engine)
                activeEnginePkg = curPkg.ifBlank { null }
                ttsFailedAllEngines = false
                ttsReady = true
                rebindingAfterSpeakError = false
                applySpeechSettings(engine)

                val pending = pendingTtsText
                val isFallbackDynamic = pendingFallbackOnFail
                pendingTtsText = null
                pendingFallbackOnFail = false
                if (!muted && !pending.isNullOrBlank()) {
                    if (!speakTtsNow(pending, flush = true) && isFallbackDynamic) {
                        onDynamicTtsUnavailableListener?.invoke(pending)
                    }
                }
            }
        }

        val created = runCatching {
            if (enginePackage.isNullOrBlank()) {
                TextToSpeech(appContext, listener)
            } else {
                TextToSpeech(appContext, listener, enginePackage)
            }
        }.getOrNull()

        if (created == null) {
            lastInitStatus = TextToSpeech.ERROR
            if (!enginePackage.isNullOrBlank()) triedEngines.add(enginePackage)
            val installedPkgs = discoverInstalledEnginePackages(null)
            if (installedPkgs.isNotEmpty()) lastDiscoveredEngines = installedPkgs
            val nextPkg = if (allowEngineFallback) {
                TtsTextHelper.rankFallbackEngines(installedPkgs, triedEngines).firstOrNull()
            } else null
            if (nextPkg != null) {
                scheduleTtsInit(nextPkg, allowEngineFallback = true, delayMs = 250L)
                return
            }
            ttsFailedAllEngines = true
            ttsReady = false
            val failedPending = pendingTtsText
            val notifyFallback = pendingFallbackOnFail
            pendingTtsText = null
            pendingFallbackOnFail = false
            if (notifyFallback && !failedPending.isNullOrBlank() && !muted) {
                mainHandler.post { onDynamicTtsUnavailableListener?.invoke(failedPending) }
            }
            return
        }
        holder[0] = created
        tts = created
    }

    private fun configureChineseLanguageAndVoice(engine: TextToSpeech): Boolean {
        val candidateLocales = listOf(
            Locale.SIMPLIFIED_CHINESE,
            Locale.forLanguageTag("zh-CN"),
            Locale.CHINESE,
            Locale.TRADITIONAL_CHINESE
        )
        for (loc in candidateLocales) {
            val res = runCatching { engine.setLanguage(loc) }.getOrDefault(TextToSpeech.LANG_NOT_SUPPORTED)
            if (res >= TextToSpeech.LANG_AVAILABLE) {
                return true
            }
        }
        val zhVoice = runCatching {
            engine.voices
                ?.filter { v ->
                    val lang = v.locale?.language.orEmpty()
                    lang.equals("zh", ignoreCase = true) || lang.equals("cmn", ignoreCase = true)
                }
                ?.sortedWith(
                    compareBy<android.speech.tts.Voice>(
                        { if (it.locale?.country.equals("CN", ignoreCase = true)) 0 else 1 },
                        { if (!it.isNetworkConnectionRequired) 0 else 1 },
                        { -it.quality }
                    )
                )
                ?.firstOrNull()
        }.getOrNull()
        if (zhVoice != null) {
            val setRes = runCatching { engine.setVoice(zhVoice) }.getOrDefault(TextToSpeech.ERROR)
            if (setRes == TextToSpeech.SUCCESS) {
                return true
            }
        }
        runCatching { engine.setLanguage(Locale.getDefault()) }
        return false
    }

    private fun applySpeechSettings(engine: TextToSpeech) {
        runCatching {
            engine.setAudioAttributes(
                AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                    .build()
            )
            engine.setPitch(1.10f)
            engine.setSpeechRate(1.10f)
            engine.setOnUtteranceProgressListener(object : UtteranceProgressListener() {
                override fun onStart(utteranceId: String?) {
                    utteranceStartedForCurrent = true
                }
                override fun onDone(utteranceId: String?) {}
                @Deprecated("Deprecated in Java")
                override fun onError(utteranceId: String?) {
                    handleUtteranceFailure()
                }
                override fun onError(utteranceId: String?, errorCode: Int) {
                    handleUtteranceFailure()
                }
            })
        }
    }

    private fun handleUtteranceFailure() {
        mainHandler.post {
            if (released || muted || retriedUtteranceError || utteranceStartedForCurrent) return@post
            val replay = lastSpokenCleanText ?: return@post
            retriedUtteranceError = true
            val cur = activeEnginePkg
            if (!cur.isNullOrBlank()) triedEngines.add(cur)
            val installedPkgs = discoverInstalledEnginePackages(tts)
            if (installedPkgs.isNotEmpty()) lastDiscoveredEngines = installedPkgs
            val nextPkg = TtsTextHelper.rankFallbackEngines(installedPkgs, triedEngines).firstOrNull()
            if (nextPkg == null) {
                ttsFailedAllEngines = true
                ttsReady = false
                onDynamicTtsUnavailableListener?.invoke(replay)
                return@post
            }
            pendingTtsText = replay
            pendingFallbackOnFail = true
            initTtsEngine(nextPkg, allowEngineFallback = true)
        }
    }

    private fun shutdownTtsInstanceOnly() {
        val old = tts
        tts = null
        if (old != null) {
            runCatching {
                old.stop()
                old.shutdown()
            }
        }
    }

    private fun requestSpeechAudioFocus() {
        runCatching {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                val req = audioFocusReq ?: AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN_TRANSIENT_MAY_DUCK)
                    .setAudioAttributes(
                        AudioAttributes.Builder()
                            .setUsage(AudioAttributes.USAGE_MEDIA)
                            .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                            .build()
                    )
                    .build()
                    .also { audioFocusReq = it }
                audioManager.requestAudioFocus(req)
            } else {
                @Suppress("DEPRECATION")
                audioManager.requestAudioFocus(
                    null,
                    AudioManager.STREAM_MUSIC,
                    AudioManager.AUDIOFOCUS_GAIN_TRANSIENT_MAY_DUCK
                )
            }
        }
    }

    fun isMediaVolumeZero(): Boolean =
        audioManager.getStreamVolume(AudioManager.STREAM_MUSIC) <= 0

    fun setMuted(isMuted: Boolean) {
        muted = isMuted
        if (isMuted) {
            cloudTtsSeq++
            pendingTtsText = null
            pendingFallbackOnFail = false
            tts?.stop()
            stopVoicePlayer()
        }
    }

    fun isMuted(): Boolean = muted

    fun isTtsAvailable(): Boolean = !ttsFailedAllEngines && ttsReady

    fun getTtsDiagnostics(): String {
        val def = lastDefaultEngine.ifBlank { "none" }
        val engs = if (lastDiscoveredEngines.isEmpty()) "[]" else lastDiscoveredEngines.joinToString(",")
        return "status=${lastInitStatus ?: -99},def=$def,engines=$engs"
    }

    /** 页面回到前台时若此前全引擎初始化失败，静默重新探测一次系统 TTS */
    fun retryTtsIfFailed() {
        if (released || !ttsFailedAllEngines) return
        triedEngines.clear()
        coldInitRetryCount = 0
        ttsFailedAllEngines = false
        pendingTtsText = null
        pendingFallbackOnFail = false
        initTtsEngine(enginePackage = null, allowEngineFallback = true)
    }

    /** 绑定服务端 /api/child/ai/tts 作为本地 TTS 不可用（如鸿蒙容器无语音包）时的自动云端语音兜底 */
    fun bindCloudTts(api: ApiClient, onUnavailable: ((String) -> Unit)? = null) {
        cloudApiRef = api
        cloudUnavailableCallback = onUnavailable
        onDynamicTtsUnavailableListener = { failedText ->
            requestCloudTtsAndPlay(failedText)
        }
    }

    /**
     * 优先走系统本地 TTS（以及可选的预录固定音频）；
     * 若本地引擎不可用或异步回调失败，自动无缝切换服务端云端语音合成并播放。
     */
    fun speakWithCloudFallback(
        text: String,
        allowPreset: Boolean = false,
        flush: Boolean = true
    ): Boolean {
        if (muted || released || text.isBlank()) return false
        if (speak(text, flush = flush, allowPreset = allowPreset)) {
            return true
        }
        val clean = TtsTextHelper.sanitizeForTts(text)
        if (clean.isBlank()) return false
        return requestCloudTtsAndPlay(clean)
    }

    private fun requestCloudTtsAndPlay(cleanText: String): Boolean {
        val api = cloudApiRef
        if (muted || released || cleanText.isBlank()) return false
        if (api == null) {
            cloudUnavailableCallback?.invoke(
                "未检测到可用系统中文语音引擎（${getTtsDiagnostics()}）"
            )
            return false
        }
        val seq = ++cloudTtsSeq
        val outFile = File(appContext.cacheDir, "gb_cloud_tts_${seq}.audio")
        api.postJsonForBinaryFile("/api/child/ai/tts", JSONObject().put("text", cleanText), outFile) { ok, errMsg ->
            if (seq != cloudTtsSeq || released || muted) {
                runCatching { outFile.delete() }
                return@postJsonForBinaryFile
            }
            if (ok) {
                playAudioFile(outFile) {
                    runCatching { outFile.delete() }
                    cloudUnavailableCallback?.invoke(
                        "未检测到可用系统中文语音引擎，且云端音频播放失败（${getTtsDiagnostics()}）"
                    )
                }
            } else {
                runCatching { outFile.delete() }
                val detail = errMsg?.takeIf { it.isNotBlank() } ?: "请检查后台 AI 模型配置"
                cloudUnavailableCallback?.invoke(
                    "未检测到可用系统中文语音引擎，且云端语音暂不可用（$detail | ${getTtsDiagnostics()}）"
                )
            }
        }
        return true
    }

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
        if (muted || text.isBlank() || released) return false
        cloudTtsSeq++
        retriedUtteranceError = false
        rebindingAfterSpeakError = false
        if (allowPreset) {
            val builtIn = resolveBuiltInVoice(text)
            if (builtIn != null && playBuiltInVoice(builtIn)) {
                return true
            }
        }
        val clean = TtsTextHelper.sanitizeForTts(text)
        if (clean.isBlank()) return false
        if (flush) {
            stopVoicePlayer()
        }
        if (ttsFailedAllEngines) {
            // 立即返回 false 让调用方走云端 TTS 兜底，同时后台静默重探系统引擎（不占位播报，避免与云端音频重叠）
            retryTtsIfFailed()
            return false
        }
        if (!ttsReady || tts == null) {
            // 冷启动或切换引擎初始化中：暂存最新一句，若随后系统引擎全失败则自动回调触发云端 TTS
            pendingTtsText = clean
            pendingFallbackOnFail = true
            return true
        }
        return speakTtsNow(clean, flush)
    }

    private fun speakTtsNow(cleanText: String, flush: Boolean): Boolean {
        if (released || muted) return false
        if (Looper.myLooper() != Looper.getMainLooper()) {
            mainHandler.post { speakTtsNow(cleanText, flush) }
            return true
        }
        val engine = tts
        if (engine == null) {
            pendingTtsText = cleanText
            initTtsEngine(enginePackage = null, allowEngineFallback = true)
            return true
        }
        if (flush) {
            stopVoicePlayer()
            runCatching { engine.stop() }
        }
        requestSpeechAudioFocus()
        lastSpokenCleanText = cleanText
        utteranceStartedForCurrent = false
        val chunks = TtsTextHelper.splitIntoChunks(cleanText, maxChunkLen = 120)
        if (chunks.isEmpty()) return false

        val params = Bundle().apply {
            putFloat(TextToSpeech.Engine.KEY_PARAM_VOLUME, 1.0f)
            putInt(TextToSpeech.Engine.KEY_PARAM_STREAM, AudioManager.STREAM_MUSIC)
        }
        for (i in chunks.indices) {
            val mode = if (flush && i == 0) TextToSpeech.QUEUE_FLUSH else TextToSpeech.QUEUE_ADD
            val res = runCatching {
                engine.speak(chunks[i], mode, params, "gb_${++utteranceSeq}")
            }.getOrDefault(TextToSpeech.ERROR)
            if (res != TextToSpeech.SUCCESS) {
                if (!rebindingAfterSpeakError) {
                    rebindingAfterSpeakError = true
                    pendingTtsText = cleanText
                    pendingFallbackOnFail = true
                    initTtsEngine(enginePackage = null, allowEngineFallback = true)
                    return true
                }
                return false
            }
        }
        return true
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

    /** 播放云端合成的本地临时音频文件（WAV / MP3） */
    fun playAudioFile(file: File, onError: (() -> Unit)? = null): Boolean {
        if (muted || released || !file.exists() || file.length() == 0L) {
            onError?.invoke()
            return false
        }
        return try {
            pendingTtsText = null
            pendingFallbackOnFail = false
            tts?.stop()
            stopVoicePlayer()
            requestSpeechAudioFocus()
            val mp = MediaPlayer().apply {
                setAudioAttributes(
                    AudioAttributes.Builder()
                        .setUsage(AudioAttributes.USAGE_MEDIA)
                        .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                        .build()
                )
                setDataSource(file.absolutePath)
                setVolume(1.0f, 1.0f)
                setOnCompletionListener {
                    it.release()
                    if (voicePlayer === it) voicePlayer = null
                }
                setOnErrorListener { player, _, _ ->
                    runCatching { player.release() }
                    if (voicePlayer === player) voicePlayer = null
                    mainHandler.post { onError?.invoke() }
                    true
                }
                prepare()
                start()
            }
            voicePlayer = mp
            true
        } catch (_: Exception) {
            onError?.invoke()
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
        released = true
        pendingTtsText = null
        mainHandler.removeCallbacksAndMessages(null)
        stopVoicePlayer()
        soundPool.release()
        shutdownTtsInstanceOnly()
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
