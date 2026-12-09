package com.growthbuddy.child

import android.annotation.SuppressLint
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.Gravity
import android.view.View
import android.view.WindowManager
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.TextView
import androidx.activity.OnBackPressedCallback
import androidx.appcompat.app.AppCompatActivity
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.ByteArrayInputStream
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest
import java.util.Locale
import java.util.concurrent.Executors
import java.util.zip.GZIPInputStream

/**
 * 恐龙岛救援队 · 识字大冒险（沉浸真满屏 + 流畅化本地离线包 + 启动自动同步）：
 * - 无本地缓存时：首次流式下载 gzip 包，校验 SHA-256 后直接解包剥离双层 iframe 并注入低 DPR/渲染优化补丁；
 * - 已有本地缓存时：启动 1.5s 快速比对服务端版本并支持一键跳过；旧缓存若尚未优化会在本地毫秒级原地升级。
 */
class DinoWordActivity : AppCompatActivity() {

    private val mainHandler = Handler(Looper.getMainLooper())
    private val ioExecutor = Executors.newSingleThreadExecutor()

    private lateinit var webView: WebView
    private lateinit var loadingOverlay: FrameLayout
    private lateinit var tvTitle: TextView
    private lateinit var tvDesc: TextView
    private lateinit var progressBar: ProgressBar
    private lateinit var tvStatus: TextView
    private lateinit var btnRetry: Button
    private lateinit var btnSkipSync: Button

    @Volatile
    private var disposed = false

    @Volatile
    private var downloading = false

    @Volatile
    private var userSkippedSync = false

    private var activeWebLoaded = false

    private val gameDir: File by lazy { File(filesDir, "games/dino-word") }
    private val indexFile: File by lazy { File(gameDir, "index.html") }
    private val manifestFile: File by lazy { File(gameDir, "manifest.json") }
    private val optMarkerFile: File by lazy { File(gameDir, "opt_v${DinoHtmlOptimizer.OPT_VERSION}.ok") }

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableImmersiveFullscreen()
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)

        val root = FrameLayout(this).apply {
            setBackgroundColor(0xFFEAF0DE.toInt())
        }

        webView = WebView(this).apply {
            layoutParams = FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT,
                FrameLayout.LayoutParams.MATCH_PARENT
            )
            setBackgroundColor(0xFFEAF0DE.toInt())
            setLayerType(View.LAYER_TYPE_HARDWARE, null)
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = true
            settings.mediaPlaybackRequiresUserGesture = false
            // 配合页面 width=device-width,initial-scale=1 做 1:1 真满屏铺满，禁用 Overview 缩小导致的四周留白
            settings.useWideViewPort = false
            settings.loadWithOverviewMode = false
            settings.setSupportZoom(false)
            settings.builtInZoomControls = false
            settings.displayZoomControls = false
            settings.allowFileAccess = false
            settings.cacheMode = WebSettings.LOAD_DEFAULT
            webChromeClient = WebChromeClient()
            webViewClient = object : WebViewClient() {
                override fun shouldInterceptRequest(
                    view: WebView?,
                    request: WebResourceRequest?
                ): WebResourceResponse? {
                    val uri = request?.url ?: return null
                    if (uri.host != "appassets.local") return null
                    return when (uri.path) {
                        "/dino-word/index.html", "/dino-word/", "/dino-word" -> {
                            if (indexFile.exists()) {
                                WebResourceResponse(
                                    "text/html",
                                    "utf-8",
                                    BufferedInputStream(FileInputStream(indexFile), 131072)
                                )
                            } else {
                                WebResourceResponse(
                                    "text/plain",
                                    "utf-8",
                                    404,
                                    "Not Found",
                                    emptyMap(),
                                    ByteArrayInputStream(ByteArray(0))
                                )
                            }
                        }
                        else -> WebResourceResponse(
                            "text/plain",
                            "utf-8",
                            404,
                            "Not Found",
                            emptyMap(),
                            ByteArrayInputStream(ByteArray(0))
                        )
                    }
                }
            }
        }
        root.addView(webView)

        loadingOverlay = FrameLayout(this).apply {
            setBackgroundColor(0xFFF5EFDF.toInt())
            setPadding(dp(20), dp(20), dp(20), dp(20))
        }
        val card = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(dp(24), dp(22), dp(24), dp(20))
            background = GradientDrawable().apply {
                cornerRadius = dp(20).toFloat()
                setColor(0xFFFFFDF7.toInt())
                setStroke(dp(1), 0xFFE5DFCF.toInt())
            }
            layoutParams = FrameLayout.LayoutParams(
                dp(460),
                FrameLayout.LayoutParams.WRAP_CONTENT,
                Gravity.CENTER
            )
        }
        tvTitle = TextView(this).apply {
            text = "🦕 恐龙岛救援队 · 识字大冒险"
            textSize = 18f
            setTypeface(null, Typeface.BOLD)
            setTextColor(0xFF29473A.toInt())
            gravity = Gravity.CENTER
        }
        tvDesc = TextView(this).apply {
            text = "首次进入需要下载离线资源包，完成后将永久保存在本地，以后秒开并自动检查同步更新。"
            textSize = 13f
            setTextColor(0xFF64756A.toInt())
            gravity = Gravity.CENTER
            setPadding(0, dp(8), 0, dp(16))
        }
        progressBar = ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal).apply {
            max = 100
            progress = 0
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                dp(10)
            )
        }
        tvStatus = TextView(this).apply {
            text = "正在检查资源版本..."
            textSize = 12.5f
            setTextColor(0xFF2D7A3E.toInt())
            gravity = Gravity.CENTER
            setPadding(0, dp(10), 0, dp(14))
        }
        val btnRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER
        }
        btnRetry = Button(this).apply {
            text = "重试下载"
            textSize = 13f
            isAllCaps = false
            visibility = View.GONE
            setOnClickListener {
                userSkippedSync = false
                startDownloadAndInstall(force = true)
            }
        }
        btnSkipSync = Button(this).apply {
            text = "跳过检查，直接进入"
            textSize = 13f
            isAllCaps = false
            visibility = View.GONE
            setOnClickListener {
                userSkippedSync = true
                if (hasValidLocalCache()) {
                    ensureOptimizedAndOpen()
                }
            }
        }
        val btnOverlayBack = Button(this).apply {
            text = "返回发现页"
            textSize = 13f
            isAllCaps = false
            setOnClickListener { finish() }
        }
        btnRow.addView(btnRetry)
        btnRow.addView(btnSkipSync)
        btnRow.addView(btnOverlayBack)
        card.addView(tvTitle)
        card.addView(tvDesc)
        card.addView(progressBar)
        card.addView(tvStatus)
        card.addView(btnRow)
        loadingOverlay.addView(card)
        root.addView(loadingOverlay)

        val btnFloatBack = TextView(this).apply {
            text = "← 返回"
            textSize = 12.5f
            setTypeface(null, Typeface.BOLD)
            setTextColor(Color.WHITE)
            setPadding(dp(12), dp(6), dp(12), dp(6))
            background = GradientDrawable().apply {
                cornerRadius = dp(99).toFloat()
                setColor(0xB829473A.toInt())
            }
            layoutParams = FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.WRAP_CONTENT,
                FrameLayout.LayoutParams.WRAP_CONTENT,
                Gravity.TOP or Gravity.START
            ).apply {
                topMargin = dp(10)
                marginStart = dp(12)
            }
            setOnClickListener { finish() }
        }
        root.addView(btnFloatBack)

        setContentView(root)

        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                finish()
            }
        })

        if (hasValidLocalCache()) {
            checkAndAutoSyncStartup()
        } else {
            startDownloadAndInstall(force = false)
        }
    }

    private fun enableImmersiveFullscreen() {
        WindowCompat.setDecorFitsSystemWindows(window, false)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            window.attributes = window.attributes.apply {
                layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES
            }
        }
        val controller = WindowCompat.getInsetsController(window, window.decorView)
        controller.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
        controller.hide(WindowInsetsCompat.Type.systemBars())
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus) enableImmersiveFullscreen()
    }

    private fun hasValidLocalCache(): Boolean {
        return indexFile.exists() && indexFile.length() > 1_000_000L
    }

    private fun readLocalRawSha(): String {
        if (!manifestFile.exists()) return ""
        return runCatching {
            JSONObject(manifestFile.readText(Charsets.UTF_8)).optString("raw_sha256", "")
        }.getOrDefault("")
    }

    private fun ensureLocalHtmlOptimizedBlocking() {
        if (optMarkerFile.exists() && !DinoHtmlOptimizer.needsOptimization(indexFile)) return
        if (!DinoHtmlOptimizer.needsOptimization(indexFile)) {
            runCatching { optMarkerFile.writeText("ok", Charsets.UTF_8) }
            return
        }
        val optTmp = File(gameDir, "index.opt.tmp")
        if (optTmp.exists()) optTmp.delete()
        DinoHtmlOptimizer.optimizeFileStreaming(indexFile, optTmp)
        if (optTmp.exists() && optTmp.length() > 1_000_000L) {
            if (indexFile.exists()) indexFile.delete()
            if (!optTmp.renameTo(indexFile)) {
                optTmp.copyTo(indexFile, overwrite = true)
                optTmp.delete()
            }
            runCatching { optMarkerFile.writeText("ok", Charsets.UTF_8) }
        }
    }

    private fun ensureOptimizedAndOpen() {
        if (!DinoHtmlOptimizer.needsOptimization(indexFile)) {
            openLocalGame()
            return
        }
        ioExecutor.execute {
            runCatching { ensureLocalHtmlOptimizedBlocking() }
            mainHandler.post {
                if (!disposed) openLocalGame()
            }
        }
    }

    private fun openLocalGame() {
        loadingOverlay.visibility = View.GONE
        if (!activeWebLoaded) {
            activeWebLoaded = true
            webView.loadUrl("https://appassets.local/dino-word/index.html")
        }
    }

    private fun checkAndAutoSyncStartup() {
        userSkippedSync = false
        loadingOverlay.visibility = View.VISIBLE
        btnRetry.visibility = View.GONE
        btnSkipSync.visibility = View.VISIBLE
        btnSkipSync.text = "跳过检查，直接进入"
        progressBar.isIndeterminate = true
        tvDesc.text = "正在核对服务端恐龙识字是否有最新修改（离线或一致将直接秒开）"
        tvStatus.setTextColor(0xFF2D7A3E.toInt())
        tvStatus.text = "正在检查版本同步..."

        ioExecutor.execute {
            val mf = fetchRemoteManifest(connectTimeoutMs = 1500, readTimeoutMs = 2000)
            if (disposed || userSkippedSync) return@execute
            if (mf == null || !mf.optBoolean("available", false)) {
                runCatching { ensureLocalHtmlOptimizedBlocking() }
                mainHandler.post {
                    if (!disposed) openLocalGame()
                }
                return@execute
            }
            val remoteSha = mf.optString("raw_sha256", "").trim().lowercase(Locale.US)
            val localSha = readLocalRawSha().trim().lowercase(Locale.US)
            if (remoteSha.isEmpty() || remoteSha == localSha) {
                runCatching { ensureLocalHtmlOptimizedBlocking() }
                mainHandler.post {
                    if (!disposed) openLocalGame()
                }
                return@execute
            }

            mainHandler.post {
                if (disposed || userSkippedSync) return@post
                tvDesc.text = "检测到服务端已更新恐龙识字内容，正在自动同步新版（原有星星与恐龙图鉴会完整保留）..."
                btnSkipSync.text = "先玩旧版"
            }
            downloadAndInstallWithManifest(mf, allowFallbackToLocal = true)
        }
    }

    private fun startDownloadAndInstall(force: Boolean) {
        if (downloading) return
        downloading = true
        loadingOverlay.visibility = View.VISIBLE
        btnRetry.visibility = View.GONE
        btnSkipSync.visibility = if (hasValidLocalCache()) View.VISIBLE else View.GONE
        progressBar.isIndeterminate = true
        tvStatus.setTextColor(0xFF2D7A3E.toInt())
        tvStatus.text = "正在检查服务端资源清单..."

        ioExecutor.execute {
            if (!force && hasValidLocalCache()) {
                runCatching { ensureLocalHtmlOptimizedBlocking() }
                mainHandler.post {
                    downloading = false
                    openLocalGame()
                }
                return@execute
            }
            val mf = fetchRemoteManifest(connectTimeoutMs = 8000, readTimeoutMs = 8000)
            if (mf == null) {
                reportDownloadError("无法连接服务器获取恐龙识字资源清单")
                return@execute
            }
            if (!mf.optBoolean("available", false)) {
                reportDownloadError("服务端暂未部署恐龙识字资源包，请先更新并部署服务端")
                return@execute
            }
            downloadAndInstallWithManifest(mf, allowFallbackToLocal = hasValidLocalCache())
        }
    }

    private fun downloadAndInstallWithManifest(mf: JSONObject, allowFallbackToLocal: Boolean) {
        downloading = true
        try {
            val baseUrl = ServerPrefs.getServerUrl(this).trimEnd('/')
            val bundlePath = mf.optString("bundle_url", "/games/dino-word/bundle.gz")
            val fullUrl = if (bundlePath.startsWith("http")) bundlePath else "$baseUrl$bundlePath"
            val expectedGzSize = mf.optLong("gz_bytes", 0L)
            val expectedGzSha = mf.optString("gz_sha256", "").trim().lowercase(Locale.US)
            val expectedRawSha = mf.optString("raw_sha256", "").trim().lowercase(Locale.US)

            if (!gameDir.exists()) gameDir.mkdirs()
            val gzTmp = File(gameDir, "bundle.gz.tmp")
            val rawHtmlTmp = File(gameDir, "index.raw.tmp")
            val optHtmlTmp = File(gameDir, "index.opt.tmp")
            if (gzTmp.exists()) gzTmp.delete()
            if (rawHtmlTmp.exists()) rawHtmlTmp.delete()
            if (optHtmlTmp.exists()) optHtmlTmp.delete()

            val conn = (URL(fullUrl).openConnection() as HttpURLConnection).apply {
                connectTimeout = 20_000
                readTimeout = 60_000
                requestMethod = "GET"
            }
            try {
                val code = conn.responseCode
                if (code !in 200..299) {
                    throw IllegalStateException("下载资源失败（HTTP $code）")
                }
                val totalBytes = if (conn.contentLengthLong > 0) conn.contentLengthLong else expectedGzSize
                val gzDigest = MessageDigest.getInstance("SHA-256")
                var downloaded = 0L
                var lastUiMs = 0L

                conn.inputStream.use { input ->
                    FileOutputStream(gzTmp).use { out ->
                        val buf = ByteArray(32 * 1024)
                        while (true) {
                            if (disposed || userSkippedSync) throw InterruptedException("已跳过")
                            val n = input.read(buf)
                            if (n <= 0) break
                            out.write(buf, 0, n)
                            gzDigest.update(buf, 0, n)
                            downloaded += n
                            val now = System.currentTimeMillis()
                            if (now - lastUiMs >= 120) {
                                lastUiMs = now
                                val dlMb = downloaded / (1024.0 * 1024.0)
                                val totMb = if (totalBytes > 0) totalBytes / (1024.0 * 1024.0) else 0.0
                                val pct = if (totalBytes > 0) ((downloaded * 80) / totalBytes).toInt().coerceIn(1, 80) else 0
                                mainHandler.post {
                                    if (disposed || userSkippedSync) return@post
                                    progressBar.isIndeterminate = totalBytes <= 0
                                    if (totalBytes > 0) progressBar.progress = pct
                                    tvStatus.text = if (totalBytes > 0) {
                                        String.format(
                                            Locale.US,
                                            "正在同步离线资源包：%.1f / %.1f MB (%d%%)",
                                            dlMb,
                                            totMb,
                                            ((downloaded * 100) / totalBytes).toInt().coerceIn(0, 100)
                                        )
                                    } else {
                                        String.format(Locale.US, "正在同步离线资源包：%.1f MB", dlMb)
                                    }
                                }
                            }
                        }
                    }
                }

                val actualGzSha = gzDigest.digest().joinToString("") { "%02x".format(it) }
                if (expectedGzSha.isNotEmpty() && actualGzSha != expectedGzSha) {
                    throw IllegalStateException("资源包校验失败，请重试下载")
                }

                mainHandler.post {
                    if (disposed || userSkippedSync) return@post
                    progressBar.isIndeterminate = false
                    progressBar.progress = 85
                    tvStatus.text = "下载完成，正在解压并做全屏流畅化处理..."
                }

                val rawDigest = MessageDigest.getInstance("SHA-256")
                GZIPInputStream(BufferedInputStream(FileInputStream(gzTmp), 65536)).use { gzin ->
                    FileOutputStream(rawHtmlTmp).use { out ->
                        val buf = ByteArray(64 * 1024)
                        while (true) {
                            if (disposed || userSkippedSync) throw InterruptedException("已跳过")
                            val n = gzin.read(buf)
                            if (n <= 0) break
                            out.write(buf, 0, n)
                            rawDigest.update(buf, 0, n)
                        }
                    }
                }
                gzTmp.delete()

                val actualRawSha = rawDigest.digest().joinToString("") { "%02x".format(it) }
                if (expectedRawSha.isNotEmpty() && actualRawSha != expectedRawSha) {
                    rawHtmlTmp.delete()
                    throw IllegalStateException("解压后文件校验不一致，请重试")
                }
                if (userSkippedSync) {
                    rawHtmlTmp.delete()
                    return
                }

                // 剥离外层 iframe 并注入低 DPR + 真满屏渲染优化
                DinoHtmlOptimizer.optimizeFileStreaming(rawHtmlTmp, optHtmlTmp)
                rawHtmlTmp.delete()

                if (indexFile.exists()) indexFile.delete()
                if (!optHtmlTmp.renameTo(indexFile)) {
                    optHtmlTmp.copyTo(indexFile, overwrite = true)
                    optHtmlTmp.delete()
                }
                optMarkerFile.writeText("ok", Charsets.UTF_8)
                manifestFile.writeText(mf.toString(), Charsets.UTF_8)

                mainHandler.post {
                    downloading = false
                    if (disposed || userSkippedSync) return@post
                    progressBar.progress = 100
                    activeWebLoaded = false
                    openLocalGame()
                }
            } finally {
                conn.disconnect()
            }
        } catch (_: InterruptedException) {
            downloading = false
        } catch (e: Exception) {
            if (allowFallbackToLocal && hasValidLocalCache() && !userSkippedSync) {
                runCatching { ensureLocalHtmlOptimizedBlocking() }
                mainHandler.post {
                    downloading = false
                    if (!disposed) openLocalGame()
                }
            } else {
                reportDownloadError(e.message ?: "加载恐龙识字失败")
            }
        }
    }

    private fun reportDownloadError(msg: String) {
        mainHandler.post {
            downloading = false
            if (disposed || userSkippedSync) return@post
            progressBar.isIndeterminate = false
            tvStatus.setTextColor(0xFFC0392B.toInt())
            tvStatus.text = msg
            btnRetry.visibility = View.VISIBLE
        }
    }

    private fun fetchRemoteManifest(connectTimeoutMs: Int, readTimeoutMs: Int): JSONObject? {
        return runCatching {
            val baseUrl = ServerPrefs.getServerUrl(this).trimEnd('/')
            val conn = (URL("$baseUrl/api/games/dino-word/manifest").openConnection() as HttpURLConnection).apply {
                connectTimeout = connectTimeoutMs
                readTimeout = readTimeoutMs
                requestMethod = "GET"
            }
            try {
                if (conn.responseCode !in 200..299) return@runCatching null
                val body = conn.inputStream.bufferedReader(Charsets.UTF_8).readText()
                JSONObject(body)
            } finally {
                conn.disconnect()
            }
        }.getOrNull()
    }

    private fun dp(v: Int): Int = (v * resources.displayMetrics.density).toInt()

    override fun onPause() {
        webView.onPause()
        super.onPause()
    }

    override fun onResume() {
        super.onResume()
        enableImmersiveFullscreen()
        webView.onResume()
    }

    override fun onDestroy() {
        disposed = true
        ioExecutor.shutdownNow()
        webView.loadUrl("about:blank")
        webView.destroy()
        super.onDestroy()
    }
}
