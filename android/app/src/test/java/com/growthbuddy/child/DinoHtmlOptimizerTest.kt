package com.growthbuddy.child

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import java.nio.file.Files
import java.util.Base64

class DinoHtmlOptimizerTest {

    @Test
    fun `unwraps iframe extracts base64 assets and injects fullscreen patches`() {
        val dir = Files.createTempDirectory("dino-opt-test").toFile()
        try {
            val raw = File(dir, "raw.html")
            val opt = File(dir, "opt.html")
            val assetsDir = File(dir, "assets")

            val fakeWebpBytes = "RIFF\u0012\u0000\u0000\u0000WEBPVP8 ".toByteArray(Charsets.ISO_8859_1) + ByteArray(600) { (it % 251).toByte() }
            val fakeWebpB64 = Base64.getEncoder().encodeToString(fakeWebpBytes)
            assertTrue(fakeWebpB64.startsWith("UklGR"))

            val fakeMp3Bytes = ByteArray(128) { (it * 3 % 256).toByte() }
            val fakeMp3B64 = Base64.getEncoder().encodeToString(fakeMp3Bytes)

            val fakeWoffBytes = ByteArray(64) { (it + 10).toByte() }
            val fakeWoffB64 = Base64.getEncoder().encodeToString(fakeWoffBytes)

            raw.writeText(
                """<!DOCTYPE html>
<html><head><title>Outer</title></head><body>
<iframe id="landscape" width="1280" height="720">
<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8">
<title>恐龙岛救援队 · 识字大冒险</title>
<style>@font-face{src:url(data:font/woff;base64,$fakeWoffB64)}</style>
</head>
<body>
<script>
const imgA="data:image/webp;base64,$fakeWebpB64";
const sndA='data:audio/mpeg;base64,$fakeMp3B64';
const atlas=["$fakeWebpB64"];
</script>
<div class="app"><section id="valleyApp">中文内容 🦕</section></div>
</body>
</html>
</iframe>
<script>const source=game.textContent;doc.write(source);</script>
</body></html>""",
                Charsets.UTF_8
            )

            assertTrue(DinoHtmlOptimizer.needsOptimization(raw))
            DinoHtmlOptimizer.optimizeFileStreaming(raw, opt, assetsDir)
            assertFalse(DinoHtmlOptimizer.needsOptimization(opt))

            val res = opt.readText(Charsets.UTF_8)
            assertFalse("outer iframe wrapper should be removed", res.contains("id=\"landscape\""))
            assertFalse("doc.write double parse should be removed", res.contains("doc.write(source)"))
            assertFalse("inline base64 image should be extracted", res.contains("data:image/webp;base64,"))
            assertFalse("inline base64 audio should be extracted", res.contains("data:audio/mpeg;base64,"))
            assertFalse("inline base64 woff should be extracted", res.contains("data:font/woff;base64,"))
            assertFalse("bare UklGR atlas should be extracted", res.contains(fakeWebpB64))
            assertTrue("inner content should remain intact", res.contains("中文内容 🦕"))
            assertTrue("DPR clamp and img/media src shims should be injected", res.contains("__gbDinoOpt4"))
            assertTrue("fullscreen opt css should be injected before body end", res.contains("id=\"gb-android-opt\""))
            assertTrue(res.contains("url(https://appassets.local/dino-word/assets/a_1.woff)"))
            assertTrue(res.contains("\"https://appassets.local/dino-word/assets/a_2.webp\""))
            assertTrue(res.contains("'https://appassets.local/dino-word/assets/a_3.mp3'"))
            assertTrue(res.contains("[\"/dino-word/assets/w_4.webp\"]"))

            assertArrayEquals(fakeWoffBytes, File(assetsDir, "a_1.woff").readBytes())
            assertArrayEquals(fakeWebpBytes, File(assetsDir, "a_2.webp").readBytes())
            assertArrayEquals(fakeMp3Bytes, File(assetsDir, "a_3.mp3").readBytes())
            assertArrayEquals(fakeWebpBytes, File(assetsDir, "w_4.webp").readBytes())
        } finally {
            dir.deleteRecursively()
        }
    }
}
