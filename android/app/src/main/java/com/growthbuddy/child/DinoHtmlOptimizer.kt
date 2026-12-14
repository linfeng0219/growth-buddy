package com.growthbuddy.child

import java.io.BufferedInputStream
import java.io.BufferedOutputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.InputStream
import java.io.OutputStream
import java.io.RandomAccessFile

/**
 * 恐龙识字本地 HTML 性能与全屏优化器（流式单遍处理，内存峰值 < 4 MB）：
 * 1. 剥离外层仅用于竖屏旋转的 <iframe id="landscape"> + doc.write() 双重解析壳；
 * 2. 将内嵌 ~103 MB Base64 媒体（data:image/webp、data:audio/mpeg、data:font/woff 及裸 "UklGR..." 图集）
 *    流式解码拆分为 assets/ 下独立二进制文件，把同步 HTML 解析体积从 ~112 MB 降至 ~9 MB，实现 1~2 秒冷启；
 * 3. 在 <head> 注入 devicePixelRatio <= 1.25 上限及图片/fetch 资源路径桥接；
 * 4. 在 </body> 前注入真满屏样式并关闭高开销的持续 drop-shadow 滤镜动画。
 */
object DinoHtmlOptimizer {

    const val OPT_VERSION = 4

    private const val OPT_V4_MARKER = "data-gb-opt=\"4\""
    private const val OLD_OPT_CSS_MARKER = "id=\"gb-android-opt\""

    private const val HEAD_INJECT =
        "<meta name=\"gb-opt\" $OPT_V4_MARKER>\n" +
            "<script>(function(){if(window.__gbDinoOpt4)return;window.__gbDinoOpt4=1;" +
            "try{var sw=window.screen?Math.max(screen.width||0,screen.height||0):0;var cap=(sw>=900)?1.0:1.25;var d=window.devicePixelRatio||1;if(d>cap){Object.defineProperty(window,\"devicePixelRatio\",{configurable:true,get:function(){return cap;}});}}catch(e){}" +
            "function rw(v){if(typeof v===\"string\"){var i=v.indexOf(\"/dino-word/assets/\");if(i===0||(i>0&&v.indexOf(\"data:\")===0)){return \"https://appassets.local\"+v.slice(i);}}return v;}" +
            "try{var idesc=Object.getOwnPropertyDescriptor(HTMLImageElement.prototype,\"src\");" +
            "if(idesc&&idesc.set){Object.defineProperty(HTMLImageElement.prototype,\"src\",{configurable:true,get:function(){return idesc.get.call(this);},set:function(v){return idesc.set.call(this,rw(v));}});}" +
            "var mdesc=typeof HTMLMediaElement!==\"undefined\"&&Object.getOwnPropertyDescriptor(HTMLMediaElement.prototype,\"src\");" +
            "if(mdesc&&mdesc.set){Object.defineProperty(HTMLMediaElement.prototype,\"src\",{configurable:true,get:function(){return mdesc.get.call(this);},set:function(v){return mdesc.set.call(this,rw(v));}});}" +
            "if(typeof window.Audio===\"function\"){var OrigAudio=window.Audio;window.Audio=function(s){return arguments.length?new OrigAudio(rw(s)):new OrigAudio();};window.Audio.prototype=OrigAudio.prototype;}" +
            "if(typeof window.fetch===\"function\"){var origF=window.fetch;window.fetch=function(u,o){return origF.call(this,rw(u),o);};}" +
            "}catch(e){}})();</script>\n"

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

    private val DATA_WEBP = "data:image/webp;base64,".toByteArray(Charsets.US_ASCII)
    private val DATA_MP3 = "data:audio/mpeg;base64,".toByteArray(Charsets.US_ASCII)
    private val DATA_WOFF = "data:font/woff;base64,".toByteArray(Charsets.US_ASCII)
    private val BARE_WEBP_PREFIX = "UklGR".toByteArray(Charsets.US_ASCII)

    private val B64_TABLE = IntArray(256) { -1 }.apply {
        for (c in 'A'..'Z') this[c.code] = c - 'A'
        for (c in 'a'..'z') this[c.code] = c - 'a' + 26
        for (c in '0'..'9') this[c.code] = c - '0' + 52
        this['+'.code] = 62
        this['/'.code] = 63
        this['='.code] = -2
    }

    fun needsOptimization(file: File): Boolean {
        if (!file.exists() || file.length() < 64) return false
        val headLen = minOf(8192L, file.length()).toInt()
        val headBytes = ByteArray(headLen)
        RandomAccessFile(file, "r").use { raf ->
            raf.readFully(headBytes)
        }
        val headStr = String(headBytes, Charsets.UTF_8)
        return !headStr.contains(OPT_V4_MARKER)
    }

    fun optimizeFileStreaming(rawFile: File, outFile: File, assetsDir: File) {
        val len = rawFile.length()
        require(len > 0L) { "empty html file" }
        if (!assetsDir.exists()) assetsDir.mkdirs()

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

        val alreadyV4 = headStr.contains(OPT_V4_MARKER)
        val hasOldCss = tailStr.contains(OLD_OPT_CSS_MARKER)
        val startCharInHead = headStr.toByteArray(Charsets.UTF_8).let {
            String(it, 0, minOf(docStartByte.toInt(), it.size), Charsets.UTF_8).length
        }
        val headOpenRel = if (!alreadyV4) headStr.indexOf("<head>", startCharInHead, ignoreCase = true) else -1
        var headInjectByte = -1L
        if (headOpenRel >= 0) {
            val afterHeadChar = headOpenRel + "<head>".length
            val bOff = headStr.substring(0, afterHeadChar).toByteArray(Charsets.UTF_8).size.toLong()
            if (bOff in docStartByte until docEndByte) {
                headInjectByte = bOff
            }
        }

        var bodyCssByte = -1L
        if (!alreadyV4 && !hasOldCss) {
            val tailWindowStart = len - tailSize
            val endLimitInTail = (docEndByte - tailWindowStart).toInt().coerceIn(0, tailSize)
            val usableTail = String(tailBytes, 0, endLimitInTail, Charsets.UTF_8)
            val bodyCloseChar = usableTail.lastIndexOf("</body>", ignoreCase = true)
                .takeIf { it >= 0 } ?: usableTail.lastIndexOf("</html>", ignoreCase = true)
            bodyCssByte = if (bodyCloseChar >= 0) {
                val bOff = tailWindowStart + usableTail.substring(0, bodyCloseChar).toByteArray(Charsets.UTF_8).size.toLong()
                if (bOff in docStartByte..docEndByte) bOff else docEndByte
            } else {
                docEndByte
            }
        }

        val headPatchBytes = HEAD_INJECT.toByteArray(Charsets.UTF_8)
        val tailPatchBytes = BODY_TAIL_CSS.toByteArray(Charsets.UTF_8)

        var assetSeq = 0
        var headInjected = false
        var tailInjected = false

        BufferedOutputStream(FileOutputStream(outFile), 131072).use { out ->
            BufferedInputStream(FileInputStream(rawFile), 131072).use { rawIn ->
                val reader = ByteWindowReader(rawIn, docEndByte)
                reader.skipTo(docStartByte)

                while (reader.pos < docEndByte) {
                    if (!headInjected && headInjectByte >= 0 && reader.pos == headInjectByte) {
                        out.write(headPatchBytes)
                        headInjected = true
                    }
                    if (!tailInjected && bodyCssByte >= 0 && reader.pos == bodyCssByte) {
                        out.write(tailPatchBytes)
                        tailInjected = true
                    }

                    // 不可越过注入锚点连续读取块
                    var maxRunLimit = docEndByte
                    if (!headInjected && headInjectByte > reader.pos) {
                        maxRunLimit = minOf(maxRunLimit, headInjectByte)
                    }
                    if (!tailInjected && bodyCssByte > reader.pos) {
                        maxRunLimit = minOf(maxRunLimit, bodyCssByte)
                    }

                    val b = reader.peek(0)
                    if (b < 0) break

                    // 1) 匹配 data:(image/webp|audio/mpeg|font/woff);base64,
                    if (b == 'd'.code && (maxRunLimit - reader.pos) >= 24L) {
                        val ext = when {
                            reader.matchesAt(DATA_WEBP) -> "webp"
                            reader.matchesAt(DATA_MP3) -> "mp3"
                            reader.matchesAt(DATA_WOFF) -> "woff"
                            else -> null
                        }
                        if (ext != null) {
                            val prefixLen = if (ext == "woff") DATA_WOFF.size else DATA_WEBP.size
                            val fileName = "a_${++assetSeq}.$ext"
                            val assetFile = File(assetsDir, fileName)
                            val saved = extractBase64UntilNonB64(reader, prefixLen, maxRunLimit, assetFile)
                            if (saved) {
                                out.write("https://appassets.local/dino-word/assets/$fileName".toByteArray(Charsets.US_ASCII))
                                continue
                            }
                        }
                    }

                    // 2) 匹配引用的裸 WebP Base64："UklGR..." / 'UklGR...'（>= 512 字节）
                    if ((b == '"'.code || b == '\''.code) && (maxRunLimit - reader.pos) >= 520L) {
                        if (reader.matchesAt(BARE_WEBP_PREFIX, offset = 1)) {
                            val fileName = "w_${++assetSeq}.webp"
                            val assetFile = File(assetsDir, fileName)
                            val handled = tryExtractQuotedWebP(reader, b, maxRunLimit, assetFile, out)
                            if (handled) {
                                continue
                            }
                        }
                    }

                    // 普通字节输出（快速批量扫描直到下一个 'd' / '"' / '\'' / maxRunLimit）
                    val chunk = reader.readPlainChunkUntilInteresting(maxRunLimit)
                    if (chunk.len > 0) {
                        out.write(chunk.buf, chunk.off, chunk.len)
                    } else {
                        val single = reader.readByte()
                        if (single < 0) break
                        out.write(single)
                    }
                }

                if (!tailInjected && bodyCssByte >= 0) {
                    out.write(tailPatchBytes)
                }
            }
        }
    }

    private fun extractBase64UntilNonB64(
        reader: ByteWindowReader,
        prefixLen: Int,
        maxLimit: Long,
        assetFile: File
    ): Boolean {
        val dec = B64Decoder()
        val rawBuf = ByteArrayOutputStream(1024)
        reader.skipBytes(prefixLen)
        BufferedOutputStream(FileOutputStream(assetFile), 32768).use { fOut ->
            while (reader.pos < maxLimit) {
                val c = reader.peek(0)
                if (c < 0) break
                val v = B64_TABLE[c and 0xFF]
                if (v == -1) break // 非 base64 字符（如引号、括号、空格）结束
                reader.readByte()
                rawBuf.write(c)
                if (v >= 0) dec.feedValue(v, fOut)
                else if (v == -2) dec.feedPad()
            }
        }
        return if (rawBuf.size() >= 16) {
            true
        } else {
            assetFile.delete()
            false
        }
    }

    private fun tryExtractQuotedWebP(
        reader: ByteWindowReader,
        quoteByte: Int,
        maxLimit: Long,
        assetFile: File,
        htmlOut: OutputStream
    ): Boolean {
        reader.readByte() // 消耗开引号
        val tmpFile = File(assetFile.parentFile, assetFile.name + ".tmp")
        val dec = B64Decoder()
        var charCount = 0
        var closedCleanly = false
        var invalidChar = false
        // 仅在异常短文本时保留前缀原文，正常 UklGR WebP 都在 25KB+
        val headPreview = ByteArrayOutputStream(1024)

        BufferedOutputStream(FileOutputStream(tmpFile), 32768).use { fOut ->
            while (reader.pos < maxLimit) {
                val c = reader.peek(0)
                if (c < 0) break
                if (c == quoteByte) {
                    reader.readByte() // 消耗闭引号
                    closedCleanly = true
                    break
                }
                val v = B64_TABLE[c and 0xFF]
                if (v == -1) {
                    invalidChar = true
                    break
                }
                reader.readByte()
                if (charCount < 1024) headPreview.write(c)
                charCount++
                if (v >= 0) dec.feedValue(v, fOut)
                else if (v == -2) dec.feedPad()
            }
        }

        if (closedCleanly && !invalidChar && charCount >= 512) {
            if (assetFile.exists()) assetFile.delete()
            if (!tmpFile.renameTo(assetFile)) {
                tmpFile.copyTo(assetFile, overwrite = true)
                tmpFile.delete()
            }
            htmlOut.write(quoteByte)
            htmlOut.write("/dino-word/assets/${assetFile.name}".toByteArray(Charsets.US_ASCII))
            htmlOut.write(quoteByte)
            return true
        }

        // 回退原样输出（实际数据流中只可能出现在短非图片文本，charCount < 1024）
        tmpFile.delete()
        htmlOut.write(quoteByte)
        htmlOut.write(headPreview.toByteArray())
        if (closedCleanly) {
            htmlOut.write(quoteByte)
        }
        return true
    }

    private class B64Decoder {
        private var acc = 0
        private var bits = 0

        fun feedValue(v: Int, out: OutputStream) {
            acc = (acc shl 6) or v
            bits += 6
            if (bits >= 8) {
                bits -= 8
                out.write((acc ushr bits) and 0xFF)
            }
        }

        fun feedPad() {
            // '=' 填充停止累积额外低位字节
            bits = 0
            acc = 0
        }
    }

    private class PlainSlice(val buf: ByteArray, val off: Int, val len: Int)

    private class ByteWindowReader(
        private val input: InputStream,
        private val maxByte: Long
    ) {
        private val buf = ByteArray(262144)
        private var head = 0
        private var tail = 0
        private var streamEof = false
        var pos: Long = 0L
            private set

        private fun fill(minNeed: Int) {
            if (streamEof) return
            while (tail - head < minNeed) {
                if (head > 0) {
                    val rem = tail - head
                    if (rem > 0) System.arraycopy(buf, head, buf, 0, rem)
                    head = 0
                    tail = rem
                }
                val canRead = minOf(buf.size - tail, (maxByte - (pos + (tail - head))).toInt().coerceAtLeast(0))
                if (canRead <= 0) {
                    streamEof = true
                    return
                }
                val n = input.read(buf, tail, canRead)
                if (n <= 0) {
                    streamEof = true
                    return
                }
                tail += n
            }
        }

        fun skipTo(targetPos: Long) {
            while (pos < targetPos) {
                fill(1)
                val avail = tail - head
                if (avail <= 0) break
                val step = minOf(avail.toLong(), targetPos - pos).toInt()
                head += step
                pos += step
            }
        }

        fun skipBytes(count: Int) {
            skipTo(pos + count)
        }

        fun peek(offset: Int): Int {
            fill(offset + 1)
            return if (head + offset < tail) buf[head + offset].toInt() and 0xFF else -1
        }

        fun matchesAt(pattern: ByteArray, offset: Int = 0): Boolean {
            fill(offset + pattern.size)
            if (head + offset + pattern.size > tail) return false
            for (i in pattern.indices) {
                if (buf[head + offset + i] != pattern[i]) return false
            }
            return true
        }

        fun readByte(): Int {
            fill(1)
            if (head >= tail) return -1
            pos++
            return buf[head++].toInt() and 0xFF
        }

        fun readPlainChunkUntilInteresting(limitPos: Long): PlainSlice {
            fill(1)
            val avail = tail - head
            if (avail <= 0) return PlainSlice(buf, 0, 0)
            val maxScan = minOf(avail.toLong(), limitPos - pos).toInt().coerceAtLeast(0)
            var idx = 0
            while (idx < maxScan) {
                val v = buf[head + idx].toInt() and 0xFF
                if (v == 'd'.code || v == '"'.code || v == '\''.code) {
                    break
                }
                idx++
            }
            val start = head
            head += idx
            pos += idx
            return PlainSlice(buf, start, idx)
        }
    }
}
