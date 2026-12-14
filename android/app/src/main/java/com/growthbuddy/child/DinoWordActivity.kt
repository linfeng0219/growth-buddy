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
import androidx.appcompat.app.AlertDialog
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
import java.io.InputStream
import java.io.RandomAccessFile
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest
import java.util.Locale
import java.util.concurrent.Executors
import java.util.zip.GZIPInputStream

/**
 * 恐龙岛救援队 · 识字大冒险（本地资源拆包极速秒开 + 沉浸真满屏 + 后台无感同步）：
 * - 首次下载解压后自动拆出内嵌 ~103MB Base64 媒体为 assets/ 独立文件，HTML 解析体积缩至 ~9MB；
 * - 已缓存启动时零阻塞秒开本地版，同时后台静默检查服务端更新；发现新版后无感拉取就绪并提供一键切换刷新。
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
    private lateinit var btnFloatBack: TextView
    private lateinit var btnManualSync: TextView
    private lateinit var btnUpdatePill: TextView

    @Volatile
    private var disposed = false

    @Volatile
    private var downloading = false

    private var activeWebLoaded = false

    private val gameDir: File by lazy { File(filesDir, "games/dino-word") }
    private val assetsDir: File by lazy { File(gameDir, "assets") }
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
            settings.useWideViewPort = false
            settings.loadWithOverviewMode = false
            settings.setSupportZoom(false)
            settings.builtInZoomControls = false
            settings.displayZoomControls = false
            settings.allowFileAccess = false
            settings.cacheMode = WebSettings.LOAD_DEFAULT
            addJavascriptInterface(DinoNavBridge(), "gbDinoBridge")
            webChromeClient = WebChromeClient()
            webViewClient = object : WebViewClient() {
                override fun onPageFinished(view: WebView?, url: String?) {
                    super.onPageFinished(view, url)
                    view?.let { injectHomeObserverAndSpacing(it) }
                }

                override fun shouldInterceptRequest(
                    view: WebView?,
                    request: WebResourceRequest?
                ): WebResourceResponse? {
                    val uri = request?.url ?: return null
                    if (uri.host != "appassets.local") return null
                    val reqPath = uri.path ?: return notFoundResponse()
                    if (reqPath == "/dino-word/index.html" || reqPath == "/dino-word/" || reqPath == "/dino-word") {
                        return if (indexFile.exists()) {
                            WebResourceResponse(
                                "text/html",
                                "utf-8",
                                BufferedInputStream(FileInputStream(indexFile), 131072)
                            )
                        } else {
                            notFoundResponse()
                        }
                    }
                    if (reqPath.startsWith("/dino-word/assets/")) {
                        val safeName = reqPath.removePrefix("/dino-word/assets/")
                        if (safeName.isNotEmpty() && safeName.matches(Regex("[a-zA-Z0-9_.-]+"))) {
                            val assetFile = File(assetsDir, safeName)
                            if (assetFile.exists() && assetFile.isFile) {
                                return buildAssetResponse(assetFile, safeName, request)
                            }
                        }
                    }
                    return notFoundResponse()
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
            text = "首次进入需要下载并拆包离线资源，完成后永久保存在本地，以后秒开无需等待。"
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
            text = "正在准备加速缓存..."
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
            setOnClickListener { startDownloadAndInstall(force = true) }
        }
        val btnOverlayBack = Button(this).apply {
            text = "返回发现页"
            textSize = 13f
            isAllCaps = false
            setOnClickListener { finish() }
        }
        btnRow.addView(btnRetry)
        btnRow.addView(btnOverlayBack)
        card.addView(tvTitle)
        card.addView(tvDesc)
        card.addView(progressBar)
        card.addView(tvStatus)
        card.addView(btnRow)
        loadingOverlay.addView(card)
        root.addView(loadingOverlay)

        btnFloatBack = TextView(this).apply {
            text = "← 返回"
            textSize = 12.5f
            setTypeface(null, Typeface.BOLD)
            setTextColor(Color.WHITE)
            setPadding(dp(12), dp(6), dp(12), dp(6))
            visibility = View.GONE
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

        btnManualSync = TextView(this).apply {
            text = "🔄 更新资源"
            textSize = 11.5f
            setTypeface(null, Typeface.BOLD)
            setTextColor(0xFF29473A.toInt())
            setPadding(dp(10), dp(5), dp(10), dp(5))
            visibility = View.GONE
            background = GradientDrawable().apply {
                cornerRadius = dp(99).toFloat()
                setColor(0xD8FFF8EB.toInt())
                setStroke(dp(1), 0xFFD9C7A3.toInt())
            }
            layoutParams = FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.WRAP_CONTENT,
                FrameLayout.LayoutParams.WRAP_CONTENT,
                Gravity.BOTTOM or Gravity.START
            ).apply {
                bottomMargin = dp(10)
                marginStart = dp(12)
            }
            setOnClickListener { confirmManualUpdate() }
        }
        root.addView(btnManualSync)

        btnUpdatePill = TextView(this).apply {
            text = "🔄 恐龙识字已自动更新 · 点此刷新"
            textSize = 12f
            setTypeface(null, Typeface.BOLD)
            setTextColor(0xFF29473A.toInt())
            setPadding(dp(12), dp(6), dp(12), dp(6))
            background = GradientDrawable().apply {
                cornerRadius = dp(99).toFloat()
                setColor(0xF0FFF8EB.toInt())
                setStroke(dp(1), 0xFFE5C48F.toInt())
            }
            visibility = View.GONE
            layoutParams = FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.WRAP_CONTENT,
                FrameLayout.LayoutParams.WRAP_CONTENT,
                Gravity.TOP or Gravity.END
            ).apply {
                topMargin = dp(10)
                marginEnd = dp(12)
            }
            setOnClickListener {
                visibility = View.GONE
                activeWebLoaded = false
                openLocalGame()
            }
        }
        root.addView(btnUpdatePill)

        setContentView(root)

        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                finish()
            }
        })

        if (hasValidLocalCache()) {
            launchCachedThenBackgroundSync()
        } else {
            startDownloadAndInstall(force = false)
        }
    }

    private inner class DinoNavBridge {
        @android.webkit.JavascriptInterface
        fun onRouteChanged(isHome: Boolean) {
            mainHandler.post {
                if (disposed) return@post
                val vis = if (isHome && loadingOverlay.visibility != View.VISIBLE) {
                    View.VISIBLE
                } else {
                    View.GONE
                }
                btnFloatBack.visibility = vis
                btnManualSync.visibility = vis
            }
        }
    }

    private fun confirmManualUpdate() {
        if (downloading) return
        AlertDialog.Builder(this)
            .setTitle("更新恐龙识字离线资源")
            .setMessage("可从服务端重新检查并下载最新恐龙识字资源包（已收集的恐龙图鉴与星星进度不会丢失）。")
            .setPositiveButton("重新下载更新") { _, _ ->
                btnFloatBack.visibility = View.GONE
                btnManualSync.visibility = View.GONE
                btnUpdatePill.visibility = View.GONE
                startDownloadAndInstall(force = true)
            }
            .setNegativeButton("取消", null)
            .show()
    }

    private fun buildAssetResponse(
        assetFile: File,
        safeName: String,
        request: WebResourceRequest?
    ): WebResourceResponse {
        val mime = when {
            safeName.endsWith(".webp") -> "image/webp"
            safeName.endsWith(".mp3") -> "audio/mpeg"
            safeName.endsWith(".woff") -> "font/woff"
            else -> "application/octet-stream"
        }
        val totalLen = assetFile.length()
        val baseHeaders = mutableMapOf(
            "Cache-Control" to "public, max-age=31536000, immutable",
            "Accept-Ranges" to "bytes",
            "Access-Control-Allow-Origin" to "*"
        )
        val rangeHeader = request?.requestHeaders?.entries
            ?.firstOrNull { it.key.equals("Range", ignoreCase = true) }
            ?.value
            ?.trim()
        if (totalLen > 0L && !rangeHeader.isNullOrEmpty() && rangeHeader.startsWith("bytes=")) {
            val spec = rangeHeader.removePrefix("bytes=").substringBefore(",").trim()
            val dash = spec.indexOf('-')
            if (dash >= 0) {
                val startStr = spec.substring(0, dash).trim()
                val endStr = spec.substring(dash + 1).trim()
                val start = if (startStr.isNotEmpty()) {
                    startStr.toLongOrNull() ?: 0L
                } else {
                    val suffix = endStr.toLongOrNull() ?: 0L
                    (totalLen - suffix).coerceAtLeast(0L)
                }
                val end = if (startStr.isNotEmpty() && endStr.isNotEmpty()) {
                    (endStr.toLongOrNull() ?: (totalLen - 1)).coerceAtMost(totalLen - 1)
                } else {
                    totalLen - 1
                }
                if (start in 0L..end && end < totalLen) {
                    val partLen = end - start + 1L
                    baseHeaders["Content-Length"] = partLen.toString()
                    baseHeaders["Content-Range"] = "bytes $start-$end/$totalLen"
                    return WebResourceResponse(
                        mime,
                        null,
                        206,
                        "Partial Content",
                        baseHeaders,
                        BoundedRandomAccessInputStream(assetFile, start, partLen)
                    )
                }
            }
        }
        baseHeaders["Content-Length"] = totalLen.toString()
        return WebResourceResponse(
            mime,
            null,
            200,
            "OK",
            baseHeaders,
            BufferedInputStream(FileInputStream(assetFile), 65536)
        )
    }

    private class BoundedRandomAccessInputStream(
        file: File,
        startOffset: Long,
        private var remaining: Long
    ) : InputStream() {
        private val raf = RandomAccessFile(file, "r").apply { seek(startOffset) }

        override fun read(): Int {
            if (remaining <= 0L) return -1
            val b = raf.read()
            if (b >= 0) remaining--
            return b
        }

        override fun read(b: ByteArray, off: Int, len: Int): Int {
            if (remaining <= 0L) return -1
            val toRead = minOf(len.toLong(), remaining).toInt()
            val n = raf.read(b, off, toRead)
            if (n > 0) remaining -= n
            return n
        }

        override fun close() {
            raf.close()
        }
    }

    private fun injectHomeObserverAndSpacing(view: WebView) {
        val js = """
            (function(){
              try{
                if(!document.getElementById('gb-dino-home-css')){
                  var st=document.createElement('style');
                  st.id='gb-dino-home-css';
                  st.textContent='#valleyApp .tw-world .vf-heading{margin-left:76px!important;white-space:nowrap!important}@media(max-width:650px) and (orientation:portrait){#valleyApp .tw-world>.vf-mapbar{flex-wrap:wrap!important;gap:6px!important}#valleyApp .tw-world .vf-heading h1{font-size:clamp(18px,4.5vw,24px)!important}}';
                  (document.head||document.documentElement).appendChild(st);
                }
                function check(){
                  var isHome=!!(
                    document.body &&
                    document.body.classList.contains('vf-mode') &&
                    document.querySelector('#valleyApp.screen.active .tw-world[data-map="world"]') &&
                    !document.querySelector('#lightbox.open, .lightbox.active')
                  );
                  if(window.__gbLastDinoHome!==isHome){
                    window.__gbLastDinoHome=isHome;
                    if(window.gbDinoBridge && typeof window.gbDinoBridge.onRouteChanged==='function'){
                      window.gbDinoBridge.onRouteChanged(isHome);
                    }
                  }
                }
                if(!window.__gbDinoRouteObserver){
                  window.__gbDinoRouteObserver=1;
                  var pending=false;
                  var schedule=function(){
                    if(pending)return;
                    pending=true;
                    requestAnimationFrame(function(){pending=false;check();});
                  };
                  var obs=new MutationObserver(schedule);
                  obs.observe(document.documentElement,{childList:true,subtree:true,attributes:true,attributeFilter:['class','data-map']});
                  window.addEventListener('pageshow',schedule);
                }
                window.__gbLastDinoHome=undefined;
                check();
              }catch(e){}
            })();
        """.trimIndent()
        view.evaluateJavascript(js, null)
    }

    private fun notFoundResponse(): WebResourceResponse =
        WebResourceResponse("text/plain", "utf-8", 404, "Not Found", emptyMap(), ByteArrayInputStream(ByteArray(0)))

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
        if (!indexFile.exists() || indexFile.length() <= 1_000_000L) return false
        // 若主 HTML 已完成拆包（不再包含内联脚本壳与 Base64 媒体），确认 assets 目录资源完整
        if (!DinoHtmlOptimizer.needsOptimization(indexFile)) {
            val assetCount = assetsDir.list()?.size ?: 0
            if (assetCount < 10) return false
        }
        return true
    }

    private fun readLocalRawSha(): String {
        if (!manifestFile.exists()) return ""
        return runCatching {
            JSONObject(manifestFile.readText(Charsets.UTF_8)).optString("raw_sha256", "")
        }.getOrDefault("")
    }

    private fun ensureLocalHtmlOptimizedBlocking(): Boolean {
        if (optMarkerFile.exists() && !DinoHtmlOptimizer.needsOptimization(indexFile)) {
            return false
        }
        if (!DinoHtmlOptimizer.needsOptimization(indexFile)) {
            runCatching { optMarkerFile.writeText("ok", Charsets.UTF_8) }
            return false
        }
        val optTmp = File(gameDir, "index.opt.tmp")
        val assetsTmp = File(gameDir, "assets.tmp")
        if (optTmp.exists()) optTmp.delete()
        if (assetsTmp.exists()) assetsTmp.deleteRecursively()
        assetsTmp.mkdirs()

        DinoHtmlOptimizer.optimizeFileStreaming(indexFile, optTmp, assetsTmp)
        if (optTmp.exists() && optTmp.length() > 1_000_000L) {
            swapOptimizedFiles(optTmp, assetsTmp)
            runCatching { optMarkerFile.writeText("ok", Charsets.UTF_8) }
            return true
        }
        optTmp.delete()
        assetsTmp.deleteRecursively()
        return false
    }

    private fun swapOptimizedFiles(optHtml: File, newAssetsDir: File) {
        if (newAssetsDir.listFiles()?.isNotEmpty() == true) {
            val backupAssets = File(gameDir, "assets.old")
            if (backupAssets.exists()) backupAssets.deleteRecursively()
            if (assetsDir.exists()) assetsDir.renameTo(backupAssets)
            if (!newAssetsDir.renameTo(assetsDir)) {
                newAssetsDir.copyRecursively(assetsDir, overwrite = true)
                newAssetsDir.deleteRecursively()
            }
            backupAssets.deleteRecursively()
        } else {
            newAssetsDir.deleteRecursively()
        }
        if (indexFile.exists()) indexFile.delete()
        if (!optHtml.renameTo(indexFile)) {
            optHtml.copyTo(indexFile, overwrite = true)
            optHtml.delete()
        }
    }

    private fun openLocalGame() {
        loadingOverlay.visibility = View.GONE
        if (!activeWebLoaded) {
            btnFloatBack.visibility = View.GONE
            activeWebLoaded = true
            webView.loadUrl("https://appassets.local/dino-word/index.html")
        } else {
            injectHomeObserverAndSpacing(webView)
        }
    }

    /**
     * 已有缓存时先确保本地已拆包优化（仅第一次从旧版升级耗时约 1~2 秒，以后 0ms），
     * 随即直接秒开 WebView（完全不被网络请求阻塞），并在后台静默检查并拉取新版。
     */
    private fun launchCachedThenBackgroundSync() {
        if (optMarkerFile.exists() && !DinoHtmlOptimizer.needsOptimization(indexFile)) {
            openLocalGame()
            mainHandler.postDelayed({ if (!disposed) runBackgroundAutoSync() }, 4000L)
            return
        }

        // 旧缓存首次本地拆包加速：显示短暂进度卡片，无需联网下载 75MB
        loadingOverlay.visibility = View.VISIBLE
        btnRetry.visibility = View.GONE
        progressBar.isIndeterminate = true
        tvDesc.text = "正在一次性优化恐龙识字本地资源（音频/画面加速），以后打开更快且语音清晰！"
        tvStatus.setTextColor(0xFF2D7A3E.toInt())
        tvStatus.text = "正在加速本地缓存..."

        ioExecutor.execute {
            runCatching { ensureLocalHtmlOptimizedBlocking() }
            mainHandler.post {
                if (!disposed) {
                    openLocalGame()
                    mainHandler.postDelayed({ if (!disposed) runBackgroundAutoSync() }, 4000L)
                }
            }
        }
    }

    private fun runBackgroundAutoSync() {
        ioExecutor.execute {
            if (disposed || downloading) return@execute
            val mf = fetchRemoteManifest(connectTimeoutMs = 3000, readTimeoutMs = 4000) ?: return@execute
            if (!mf.optBoolean("available", false)) return@execute
            val remoteSha = mf.optString("raw_sha256", "").trim().lowercase(Locale.US)
            val localSha = readLocalRawSha().trim().lowercase(Locale.US)
            if (remoteSha.isEmpty() || remoteSha == localSha) return@execute

            // 后台无感下载新版、校验并拆包替换，就绪后提示点击刷新
            val ok = downloadAndInstallWithManifest(mf, silentBackground = true)
            if (ok && !disposed) {
                mainHandler.post {
                    if (!disposed) btnUpdatePill.visibility = View.VISIBLE
                }
            }
        }
    }

    private fun startDownloadAndInstall(force: Boolean) {
        if (downloading) return
        downloading = true
        loadingOverlay.visibility = View.VISIBLE
        btnRetry.visibility = View.GONE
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
            downloadAndInstallWithManifest(mf, silentBackground = false)
        }
    }

    private fun downloadAndInstallWithManifest(mf: JSONObject, silentBackground: Boolean): Boolean {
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
            val assetsTmp = File(gameDir, "assets.tmp")
            if (gzTmp.exists()) gzTmp.delete()
            if (rawHtmlTmp.exists()) rawHtmlTmp.delete()
            if (optHtmlTmp.exists()) optHtmlTmp.delete()
            if (assetsTmp.exists()) assetsTmp.deleteRecursively()
            assetsTmp.mkdirs()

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
                            if (disposed) throw InterruptedException("已取消")
                            val n = input.read(buf)
                            if (n <= 0) break
                            out.write(buf, 0, n)
                            gzDigest.update(buf, 0, n)
                            downloaded += n
                            if (!silentBackground) {
                                val now = System.currentTimeMillis()
                                if (now - lastUiMs >= 120) {
                                    lastUiMs = now
                                    val dlMb = downloaded / (1024.0 * 1024.0)
                                    val totMb = if (totalBytes > 0) totalBytes / (1024.0 * 1024.0) else 0.0
                                    val pct = if (totalBytes > 0) ((downloaded * 75) / totalBytes).toInt().coerceIn(1, 75) else 0
                                    mainHandler.post {
                                        if (disposed) return@post
                                        progressBar.isIndeterminate = totalBytes <= 0
                                        if (totalBytes > 0) progressBar.progress = pct
                                        tvStatus.text = if (totalBytes > 0) {
                                            String.format(
                                                Locale.US,
                                                "正在下载离线资源包：%.1f / %.1f MB (%d%%)",
                                                dlMb,
                                                totMb,
                                                ((downloaded * 100) / totalBytes).toInt().coerceIn(0, 100)
                                            )
                                        } else {
                                            String.format(Locale.US, "正在下载离线资源包：%.1f MB", dlMb)
                                        }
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

                if (!silentBackground) {
                    mainHandler.post {
                        if (disposed) return@post
                        progressBar.isIndeterminate = false
                        progressBar.progress = 80
                        tvStatus.text = "下载完成，正在解压并拆包加速..."
                    }
                }

                val rawDigest = MessageDigest.getInstance("SHA-256")
                GZIPInputStream(BufferedInputStream(FileInputStream(gzTmp), 65536)).use { gzin ->
                    FileOutputStream(rawHtmlTmp).use { out ->
                        val buf = ByteArray(64 * 1024)
                        while (true) {
                            if (disposed) throw InterruptedException("已取消")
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

                DinoHtmlOptimizer.optimizeFileStreaming(rawHtmlTmp, optHtmlTmp, assetsTmp)
                rawHtmlTmp.delete()

                swapOptimizedFiles(optHtmlTmp, assetsTmp)
                optMarkerFile.writeText("ok", Charsets.UTF_8)
                manifestFile.writeText(mf.toString(), Charsets.UTF_8)

                downloading = false
                if (!silentBackground) {
                    mainHandler.post {
                        if (disposed) return@post
                        progressBar.progress = 100
                        activeWebLoaded = false
                        openLocalGame()
                    }
                }
                return true
            } finally {
                conn.disconnect()
            }
        } catch (_: InterruptedException) {
            downloading = false
            return false
        } catch (e: Exception) {
            downloading = false
            if (!silentBackground) {
                reportDownloadError(e.message ?: "加载恐龙识字失败")
            }
            return false
        }
    }

    private fun reportDownloadError(msg: String) {
        mainHandler.post {
            downloading = false
            if (disposed) return@post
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
        mainHandler.removeCallbacksAndMessages(null)
        ioExecutor.shutdownNow()
        webView.loadUrl("about:blank")
        webView.destroy()
        super.onDestroy()
    }
}
