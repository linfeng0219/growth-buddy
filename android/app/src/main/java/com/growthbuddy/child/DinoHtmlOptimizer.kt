package com.growthbuddy.child

import java.io.BufferedOutputStream
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.RandomAccessFile

/**
 * 恐龙识字本地 HTML 性能与全屏优化器（流式处理，内存占用仅 ~128KB）：
 * 1. 剥离外层仅用于竖屏旋转的 <iframe id="landscape"> + doc.write() 双重解析壳，
 *    将内存峰值与首屏解析耗时减半，并消除 CSS transform:scale 导致的触控与合成卡顿；
 * 2. 在 <head> 注入 devicePixelRatio <= 1.25 上限，大幅降低移动端 WebGL / Canvas 像素填充负载；
 * 3. 在 </body> 前注入真满屏样式并关闭高开销的持续 drop-shadow 滤镜动画。
 */
object DinoHtmlOptimizer {

    const val OPT_VERSION = 2

    private const val OPT_MARKER = "id=\"gb-android-opt\""

    private const val HEAD_INJECT =
        "<script>(function(){try{var d=window.devicePixelRatio||1;if(d>1.25){Object.defineProperty(window,\"devicePixelRatio\",{configurable:true,get:function(){return 1.25;}});}}catch(e){}})();</script>\n"

    private const val BODY_TAIL_CSS = """
<style id="gb-android-opt">
html,body{margin:0!important;padding:0!important;width:100vw!important;min-height:100vh!important;min-height:100dvh!important}
body.vf-mode{height:100vh!important;height:100dvh!important;overflow:hidden!important}
body:not(.vf-mode){overflow-x:hidden!important;overflow-y:auto!important}
body .wrap,body.vf-mode .wrap{max-width:none!important;width:100%!important;margin:0!important;padding:0!important}
body.vf-mode .wrap{height:100%!important}
body.vf-mode .app{min-height:100dvh!important;height:100dvh!important;width:100vw!important}
#valleyApp,#valleyApp .vf-pane,#valleyApp .vf-board,#valleyApp .vf-lesson,#valleyApp .vr-page,#valleyApp .tw-world{
  width:100vw!important;max-width:none!important;height:100vh!important;height:100dvh!important;max-height:none!important;min-height:0!important;margin:0!important;border:0!important;border-radius:0!important;box-shadow:none!important
}
#valleyApp .vf-stage,#valleyApp .vf-lesson :is(.ff-stage,.lesson-intro,.wa-stage,.wa-reading,.wa-writing,.vf-stage,.vf-write-board,.wa-find,.wa-activity,.wa-theatre){
  height:100vh!important;height:100dvh!important;max-height:none!important
}
#valleyApp .object-edge,#valleyApp .ff-seal,.limb-rim,.peak-guide path,.tw-coast-light,#valleyApp .vf-water-glints,#valleyApp .vf-stone.vf-current .vf-stone-face,.mu-bridge[data-bridge=material] :is(.bridge-plank,.bridge-material) img,.mu-bridge .bridge-cards button:enabled{
  animation:none!important;filter:none!important
}
</style>
"""

    fun needsOptimization(file: File): Boolean {
        if (!file.exists() || file.length() < 64) return false
        val headLen = minOf(8192L, file.length()).toInt()
        val headBytes = ByteArray(headLen)
        RandomAccessFile(file, "r").use { raf ->
            raf.readFully(headBytes)
        }
        val headStr = String(headBytes, Charsets.UTF_8)
        return !headStr.contains(OPT_MARKER)
    }

    /**
     * 从 rawFile 流式剥离 <iframe id="landscape"> 外壳并注入性能优化补丁后写入 outFile。
     */
    fun optimizeFileStreaming(rawFile: File, outFile: File) {
        val len = rawFile.length()
        require(len > 0L) { "empty html file" }

        val headSize = minOf(16384L, len).toInt()
        val tailSize = minOf(16384L, len).toInt()
        val headBytes = ByteArray(headSize)
        val tailBytes = ByteArray(tailSize)

        RandomAccessFile(rawFile, "r").use { raf ->
            raf.seek(0L)
            raf.readFully(headBytes)
            raf.seek(len - tailSize)
            raf.readFully(tailBytes)
        }

        val headStr = String(headBytes, Charsets.UTF_8)
        val tailStr = String(tailBytes, Charsets.UTF_8)

        // 1. 定位有效 HTML 起点与终点（若有 <iframe id="landscape"> 则直接解包内部文档）
        var docStartByte = 0L
        var docEndByte = len

        val iframeIdx = headStr.indexOf("<iframe id=\"landscape\"")
        if (iframeIdx >= 0) {
            val innerDocChar = headStr.indexOf("<!DOCTYPE", iframeIdx, ignoreCase = true)
                .takeIf { it >= 0 } ?: headStr.indexOf("<html", iframeIdx, ignoreCase = true)
            val tailIframeChar = tailStr.lastIndexOf("</iframe>")
            if (innerDocChar >= 0 && tailIframeChar >= 0) {
                docStartByte = headStr.substring(0, innerDocChar).toByteArray(Charsets.UTF_8).size.toLong()
                val tailPrefixBytes = tailStr.substring(0, tailIframeChar).toByteArray(Charsets.UTF_8).size.toLong()
                val tailEnd = (len - tailSize) + tailPrefixBytes
                if (tailEnd > docStartByte) {
                    docEndByte = tailEnd
                }
            }
        }

        // 2. 在 docStartByte 之后的头部寻找 <head> 注入脚本位置（如果尚未注入）
        val alreadyOpt = headStr.contains(OPT_MARKER)
        val startCharInHead = headStr.toByteArray(Charsets.UTF_8).let {
            String(it, 0, minOf(docStartByte.toInt(), it.size), Charsets.UTF_8).length
        }
        val headOpenRel = if (!alreadyOpt) headStr.indexOf("<head>", startCharInHead, ignoreCase = true) else -1
        var headInjectByte = -1L
        if (headOpenRel >= 0) {
            val afterHeadChar = headOpenRel + "<head>".length
            val bOff = headStr.substring(0, afterHeadChar).toByteArray(Charsets.UTF_8).size.toLong()
            if (bOff in docStartByte until docEndByte) {
                headInjectByte = bOff
            }
        }

        // 3. 在 docEndByte 之前寻找 </body>（或 </html>）注入样式位置
        var bodyCssByte = -1L
        if (!alreadyOpt) {
            val tailWindowStart = len - tailSize
            val endLimitInTail = (docEndByte - tailWindowStart).toInt().coerceIn(0, tailSize)
            val usableTail = String(tailBytes, 0, endLimitInTail, Charsets.UTF_8)
            val bodyCloseChar = usableTail.lastIndexOf("</body>", ignoreCase = true)
                .takeIf { it >= 0 } ?: usableTail.lastIndexOf("</html>", ignoreCase = true)
            if (bodyCloseChar >= 0) {
                val bOff = tailWindowStart + usableTail.substring(0, bodyCloseChar).toByteArray(Charsets.UTF_8).size.toLong()
                if (bOff in docStartByte..docEndByte) {
                    bodyCssByte = bOff
                }
            } else {
                bodyCssByte = docEndByte
            }
        }

        val headPatchBytes = (HEAD_INJECT + "<meta name=\"gb-opt\" $OPT_MARKER content=\"$OPT_VERSION\">\n").toByteArray(Charsets.UTF_8)
        val tailPatchBytes = BODY_TAIL_CSS.toByteArray(Charsets.UTF_8)

        BufferedOutputStream(FileOutputStream(outFile), 65536).use { out ->
            FileInputStream(rawFile).use { input ->
                val buf = ByteArray(65536)
                var pos = 0L

                // 跳过 outer <iframe ...> 头部
                while (pos < docStartByte) {
                    val toSkip = minOf(buf.size.toLong(), docStartByte - pos).toInt()
                    val n = input.read(buf, 0, toSkip)
                    if (n <= 0) break
                    pos += n
                }

                // 若找到了 <head>，复制到 headInjectByte 后写入 headPatchBytes
                if (headInjectByte >= docStartByte) {
                    copyExactBytes(input, out, buf, headInjectByte - pos)
                    pos = headInjectByte
                    out.write(headPatchBytes)
                }

                // 复制主体到 bodyCssByte
                val stopAt = if (bodyCssByte >= pos) bodyCssByte else docEndByte
                copyExactBytes(input, out, buf, stopAt - pos)
                pos = stopAt

                if (!alreadyOpt && bodyCssByte >= 0) {
                    out.write(tailPatchBytes)
                }

                if (pos < docEndByte) {
                    copyExactBytes(input, out, buf, docEndByte - pos)
                }
            }
        }
    }

    private fun copyExactBytes(
        input: FileInputStream,
        out: BufferedOutputStream,
        buf: ByteArray,
        count: Long
    ) {
        var remaining = count
        while (remaining > 0) {
            val chunk = minOf(buf.size.toLong(), remaining).toInt()
            val n = input.read(buf, 0, chunk)
            if (n <= 0) break
            out.write(buf, 0, n)
            remaining -= n
        }
    }
}
