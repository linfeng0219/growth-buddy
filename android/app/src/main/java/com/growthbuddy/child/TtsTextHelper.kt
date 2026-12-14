package com.growthbuddy.child

/**
 * 儿童端 TTS 语音播报文本清洗、长句分段与中文引擎优先级排序辅助工具（纯 Kotlin，可做 JVM 单元测试）。
 */
object TtsTextHelper {

    private val PREFERRED_CHINESE_ENGINE_KEYWORDS = listOf(
        "iflytek",
        "xiaomi",
        "mibrain",
        "miui",
        "huawei",
        "hiai",
        "honor",
        "baidu",
        "duer",
        "heytap",
        "coloros",
        "oppo",
        "vivo",
        "samsung",
        "google"
    )

    fun sanitizeForTts(raw: String): String {
        if (raw.isBlank()) return ""
        val normalized = raw
            .replace("\r\n", "\n")
            .replace("℃", "摄氏度")
            .replace("℉", "华氏度")
            .replace("**", "")
            .replace("__", "")
            .replace("`", "")

        val sb = StringBuilder(normalized.length)
        var i = 0
        while (i < normalized.length) {
            val cp = normalized.codePointAt(i)
            val charCount = Character.charCount(cp)
            when (cp) {
                '\n'.code, '；'.code, ';'.code -> sb.append('。')
                '「'.code, '」'.code, '『'.code, '』'.code,
                '“'.code, '”'.code, '（'.code, '）'.code,
                '('.code, ')'.code, '【'.code, '】'.code,
                '['.code, ']'.code, '《'.code, '》'.code -> sb.append('，')
                else -> {
                    val keep = (cp in 0x4E00..0x9FFF) ||
                        (cp in 0x3400..0x4DBF) ||
                        (cp in 'a'.code..'z'.code) ||
                        (cp in 'A'.code..'Z'.code) ||
                        (cp in '0'.code..'9'.code) ||
                        cp == ' '.code ||
                        cp == '，'.code || cp == '。'.code || cp == '！'.code || cp == '？'.code ||
                        cp == '、'.code || cp == '：'.code || cp == '~'.code ||
                        cp == ','.code || cp == '.'.code || cp == '!'.code || cp == '?'.code ||
                        cp == ':'.code || cp == '-'.code || cp == '%'.code || cp == '/'.code
                    if (keep) {
                        sb.appendCodePoint(cp)
                    }
                }
            }
            i += charCount
        }

        return sb.toString()
            .replace(Regex("\\s+"), " ")
            .replace(Regex("([，。！？,!?])\\1+"), "$1")
            .replace(Regex("^[，。！？,!?:：、 ]+"), "")
            .trim()
    }

    /**
     * 将长回复（如“十万个为什么”多段详答）按句号/感叹号/问号/逗号拆分为 <= maxChunkLen 的短段，
     * 避免部分手机原生 TTS 引擎因单次输入过长静默丢弃或卡死。
     */
    fun splitIntoChunks(cleanText: String, maxChunkLen: Int = 120): List<String> {
        val text = cleanText.trim()
        if (text.isEmpty() || !containsSpeakableChar(text)) return emptyList()
        if (text.length <= maxChunkLen) return listOf(text)

        val chunks = mutableListOf<String>()
        var start = 0
        while (start < text.length) {
            val remaining = text.length - start
            if (remaining <= maxChunkLen) {
                val tail = text.substring(start).trim()
                if (tail.isNotEmpty() && containsSpeakableChar(tail)) chunks.add(tail)
                break
            }
            val limit = (start + maxChunkLen).coerceAtMost(text.length)
            var splitPos = -1
            for (idx in limit - 1 downTo start + (maxChunkLen / 3).coerceAtLeast(1)) {
                val ch = text[idx]
                if (ch == '。' || ch == '！' || ch == '？' || ch == '!' || ch == '?') {
                    splitPos = idx + 1
                    break
                }
            }
            if (splitPos <= start) {
                for (idx in limit - 1 downTo start + (maxChunkLen / 3).coerceAtLeast(1)) {
                    val ch = text[idx]
                    if (ch == '，' || ch == ',' || ch == '：' || ch == ':' || ch == ' ') {
                        splitPos = idx + 1
                        break
                    }
                }
            }
            if (splitPos <= start) {
                splitPos = limit
            }
            val part = text.substring(start, splitPos).trim()
            if (part.isNotEmpty() && containsSpeakableChar(part)) {
                chunks.add(part)
            }
            start = splitPos
        }
        return chunks
    }

    private fun containsSpeakableChar(s: String): Boolean {
        for (i in s.indices) {
            val ch = s[i]
            if (ch.isLetterOrDigit()) return true
        }
        return false
    }

    /**
     * 当默认系统 TTS 引擎失败或缺少中文时，对已安装的备选引擎包名按中文兼容性优先级排序。
     */
    fun rankFallbackEngines(
        installedEnginePackages: List<String>,
        excludedPackages: Set<String>
    ): List<String> {
        return installedEnginePackages
            .distinct()
            .filter { it.isNotBlank() && !excludedPackages.contains(it) }
            .sortedBy { pkg ->
                val lower = pkg.lowercase()
                val idx = PREFERRED_CHINESE_ENGINE_KEYWORDS.indexOfFirst { lower.contains(it) }
                if (idx >= 0) idx else PREFERRED_CHINESE_ENGINE_KEYWORDS.size
            }
    }
}
