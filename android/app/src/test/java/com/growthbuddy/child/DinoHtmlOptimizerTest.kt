package com.growthbuddy.child

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import java.nio.file.Files

class DinoHtmlOptimizerTest {

    @Test
    fun `unwraps landscape iframe and injects performance and fullscreen patches`() {
        val dir = Files.createTempDirectory("dino-opt-test").toFile()
        try {
            val raw = File(dir, "raw.html")
            val opt = File(dir, "opt.html")
            raw.writeText(
                """<!DOCTYPE html>
<html><head><title>Outer</title></head><body>
<iframe id="landscape" width="1280" height="720">
<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8">
<title>恐龙岛救援队 · 识字大冒险</title>
</head>
<body>
<div class="app"><section id="valleyApp">中文内容 🦕</section></div>
</body>
</html>
</iframe>
<script>const source=game.textContent;doc.write(source);</script>
</body></html>""",
                Charsets.UTF_8
            )

            assertTrue(DinoHtmlOptimizer.needsOptimization(raw))
            DinoHtmlOptimizer.optimizeFileStreaming(raw, opt)
            assertFalse(DinoHtmlOptimizer.needsOptimization(opt))

            val res = opt.readText(Charsets.UTF_8)
            assertFalse("outer iframe wrapper should be removed", res.contains("id=\"landscape\""))
            assertFalse("doc.write double parse should be removed", res.contains("doc.write(source)"))
            assertTrue("inner content should remain intact", res.contains("中文内容 🦕"))
            assertTrue("DPR clamp script should be injected in head", res.contains("devicePixelRatio"))
            assertTrue("fullscreen opt css should be injected before body end", res.contains("id=\"gb-android-opt\""))
            assertTrue(res.indexOf("devicePixelRatio") < res.indexOf("<div class=\"app\">"))
            assertTrue(res.indexOf("id=\"gb-android-opt\"") < res.lastIndexOf("</body>"))
        } finally {
            dir.deleteRecursively()
        }
    }
}
