package dev.sheyiyuan.zero_beat_gui

import androidx.annotation.OptIn
import androidx.media3.common.PlaybackException
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.ContentDataSource
import androidx.media3.datasource.HttpDataSource
import androidx.media3.exoplayer.source.UnrecognizedInputFormatException
import java.io.FileNotFoundException
import java.net.URLDecoder
import java.util.Locale

/**
 * Formats Media3 [PlaybackException] failures into user-facing Chinese guidance
 * while preserving the raw error code and root cause for diagnostics.
 */
@OptIn(UnstableApi::class)
object PlaybackErrorFormatter {
    private const val MAX_CAUSE_DEPTH = 12

    private val KNOWN_FORMAT_LABELS = mapOf(
        "ape" to "APE",
        "wma" to "WMA",
        "wv" to "WV",
        "alac" to "ALAC",
        "dsf" to "DSF",
        "dff" to "DFF",
        "m4a" to "M4A",
    )

    fun format(error: PlaybackException, mediaUrl: String = ""): String {
        return format(
            errorCode = error.errorCode,
            errorCodeName = error.errorCodeName,
            message = error.message,
            cause = error.cause,
            mediaUrl = mediaUrl,
        )
    }

    fun format(
        errorCode: Int,
        errorCodeName: String = PlaybackException.getErrorCodeName(errorCode),
        message: String? = null,
        cause: Throwable? = null,
        mediaUrl: String = "",
    ): String {
        val detail = extractRootCause(message, cause)
        val raw = if (detail.isNotEmpty()) "$errorCodeName: $detail" else errorCodeName

        val analysis = analyzeCauseChain(cause)
        val isContentUri = mediaUrl.trim().startsWith("content://", ignoreCase = true)

        if (
            analysis.hasSecurityException ||
            errorCode == PlaybackException.ERROR_CODE_IO_NO_PERMISSION ||
            (isContentUri && (analysis.hasFileNotFound || analysis.hasContentDataSourceException))
        ) {
            return "本地文件授权已失效或文件不可访问，请在曲库中重新授权目录（$raw）"
        }

        if (
            errorCode == PlaybackException.ERROR_CODE_PARSING_CONTAINER_UNSUPPORTED ||
            errorCode == PlaybackException.ERROR_CODE_DECODING_FORMAT_UNSUPPORTED ||
            errorCode == PlaybackException.ERROR_CODE_DECODER_INIT_FAILED ||
            analysis.hasUnrecognizedInputFormat
        ) {
            val formatLabel = detectFormatLabel(mediaUrl, message, analysis.messages)
            return if (formatLabel != null) {
                "当前设备暂不支持该音频格式（$formatLabel），建议转换为 FLAC/MP3/M4A 后播放（$raw）"
            } else {
                "当前设备暂不支持该音频格式，建议转换为 FLAC/MP3/M4A 后播放（$raw）"
            }
        }

        return raw
    }

    private data class CauseAnalysis(
        val hasUnrecognizedInputFormat: Boolean,
        val hasSecurityException: Boolean,
        val hasFileNotFound: Boolean,
        val hasContentDataSourceException: Boolean,
        val messages: List<String>,
    )

    private fun analyzeCauseChain(cause: Throwable?): CauseAnalysis {
        var current = cause
        var depth = 0
        var hasUnrecognizedInputFormat = false
        var hasSecurityException = false
        var hasFileNotFound = false
        var hasContentDataSourceException = false
        val messages = ArrayList<String>(4)

        while (current != null && depth < MAX_CAUSE_DEPTH) {
            if (current is UnrecognizedInputFormatException) {
                hasUnrecognizedInputFormat = true
            }
            if (current is SecurityException) {
                hasSecurityException = true
            }
            if (current is FileNotFoundException) {
                hasFileNotFound = true
            }
            if (current is ContentDataSource.ContentDataSourceException) {
                hasContentDataSourceException = true
            }
            current.message?.trim()?.takeIf { it.isNotEmpty() }?.let { messages.add(it) }
            current = current.cause
            depth++
        }

        return CauseAnalysis(
            hasUnrecognizedInputFormat = hasUnrecognizedInputFormat,
            hasSecurityException = hasSecurityException,
            hasFileNotFound = hasFileNotFound,
            hasContentDataSourceException = hasContentDataSourceException,
            messages = messages,
        )
    }

    private fun extractRootCause(fallbackMessage: String?, cause: Throwable?): String {
        var current = cause
        var lastUseful: Throwable? = null
        var depth = 0
        while (current != null && depth < MAX_CAUSE_DEPTH) {
            if (current is HttpDataSource.InvalidResponseCodeException) {
                val statusMsg = current.responseMessage?.trim().orEmpty()
                return if (statusMsg.isNotEmpty()) {
                    "HTTP ${current.responseCode} $statusMsg"
                } else {
                    "HTTP ${current.responseCode}"
                }
            }
            lastUseful = current
            current = current.cause
            depth++
        }
        val root = lastUseful ?: return fallbackMessage?.trim().orEmpty()
        val name = root.javaClass.simpleName
        val message = root.message?.trim().orEmpty()
        return when {
            message.isNotEmpty() && name.isNotEmpty() -> "$name: $message"
            message.isNotEmpty() -> message
            name.isNotEmpty() -> name
            else -> fallbackMessage?.trim().orEmpty()
        }
    }

    private fun detectFormatLabel(
        mediaUrl: String,
        errorMessage: String?,
        causeMessages: List<String>,
    ): String? {
        val ext = extractExtension(mediaUrl)
        val mentionsAlac = mentionsToken(errorMessage, causeMessages, "alac")
        if (ext == "m4a" && mentionsAlac) {
            return "ALAC"
        }
        if (ext != null) {
            KNOWN_FORMAT_LABELS[ext]?.let { return it }
        }
        if (mentionsAlac) {
            return "ALAC"
        }
        return null
    }

    private fun extractExtension(mediaUrl: String): String? {
        val trimmed = mediaUrl.trim()
        if (trimmed.isEmpty()) return null
        val withoutFragment = trimmed.substringBefore('#')
        val withoutQuery = withoutFragment.substringBefore('?')
        val decoded = runCatching { URLDecoder.decode(withoutQuery, "UTF-8") }
            .getOrDefault(withoutQuery)
        val lastSegment = decoded.substringAfterLast('/').substringAfterLast('\\')
        val dot = lastSegment.lastIndexOf('.')
        if (dot < 0 || dot == lastSegment.length - 1) return null
        return lastSegment.substring(dot + 1).lowercase(Locale.ROOT)
    }

    private fun mentionsToken(
        errorMessage: String?,
        causeMessages: List<String>,
        token: String,
    ): Boolean {
        if (errorMessage != null && errorMessage.contains(token, ignoreCase = true)) {
            return true
        }
        return causeMessages.any { it.contains(token, ignoreCase = true) }
    }
}
