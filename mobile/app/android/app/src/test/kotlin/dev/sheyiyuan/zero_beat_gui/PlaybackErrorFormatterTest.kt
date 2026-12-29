package dev.sheyiyuan.zero_beat_gui

import android.net.Uri
import androidx.annotation.OptIn
import androidx.media3.common.PlaybackException
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.ContentDataSource
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.HttpDataSource
import androidx.media3.exoplayer.source.UnrecognizedInputFormatException
import java.io.FileNotFoundException
import java.io.IOException
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

@OptIn(UnstableApi::class)
class PlaybackErrorFormatterTest {
    @Test
    fun unsupportedApeContainerIncludesFormatGuidanceAndRawCode() {
        val formatted = PlaybackErrorFormatter.format(
            errorCode = PlaybackException.ERROR_CODE_PARSING_CONTAINER_UNSUPPORTED,
            cause = IllegalStateException("None of the available extractors could read the stream."),
            mediaUrl = "content://com.android.externalstorage.documents/tree/primary%3AMusic/document/primary%3AMusic%2Ftrack.ape",
        )

        assertTrue(formatted.startsWith("当前设备暂不支持该音频格式（APE），建议转换为 FLAC/MP3/M4A 后播放（"))
        assertTrue(formatted.contains("ERROR_CODE_PARSING_CONTAINER_UNSUPPORTED"))
        assertTrue(formatted.contains("None of the available extractors"))
    }

    @Test
    fun unsupportedWmaAndWvContainersDetectExtensionsWithQueryParams() {
        val wma = PlaybackErrorFormatter.format(
            errorCode = PlaybackException.ERROR_CODE_DECODING_FORMAT_UNSUPPORTED,
            cause = IOException("unsupported wma stream"),
            mediaUrl = "https://cdn.example.test/music/demo.wma?token=xyz#part1",
        )
        assertTrue(wma.startsWith("当前设备暂不支持该音频格式（WMA），建议转换为 FLAC/MP3/M4A 后播放（"))
        assertTrue(wma.contains("ERROR_CODE_DECODING_FORMAT_UNSUPPORTED"))

        val wv = PlaybackErrorFormatter.format(
            errorCode = PlaybackException.ERROR_CODE_PARSING_CONTAINER_UNSUPPORTED,
            cause = IOException("wavpack not supported"),
            mediaUrl = "/storage/emulated/0/Music/album/sample.WV",
        )
        assertTrue(wv.startsWith("当前设备暂不支持该音频格式（WV），建议转换为 FLAC/MP3/M4A 后播放（"))
    }

    @Test
    fun unrecognizedInputFormatExceptionTriggersUnsupportedFormatGuidance() {
        val cause = UnrecognizedInputFormatException("No extractor matched", Uri.EMPTY, emptyList())
        val formatted = PlaybackErrorFormatter.format(
            errorCode = PlaybackException.ERROR_CODE_UNSPECIFIED,
            cause = cause,
            mediaUrl = "file:///storage/emulated/0/Music/hi-res.dsf",
        )
        assertTrue(formatted.startsWith("当前设备暂不支持该音频格式（DSF），建议转换为 FLAC/MP3/M4A 后播放（"))
        assertTrue(formatted.contains("UnrecognizedInputFormatException"))
    }

    @Test
    fun alacDecoderInitFailureDetectsAlacExtensionAndM4aAlacCodec() {
        val alacUrl = PlaybackErrorFormatter.format(
            errorCode = PlaybackException.ERROR_CODE_DECODER_INIT_FAILED,
            cause = RuntimeException("Decoder init failed: audio/alac"),
            mediaUrl = "file:///storage/emulated/0/Music/track.alac",
        )
        assertTrue(alacUrl.startsWith("当前设备暂不支持该音频格式（ALAC），建议转换为 FLAC/MP3/M4A 后播放（"))
        assertTrue(alacUrl.contains("ERROR_CODE_DECODER_INIT_FAILED"))

        val m4aAlac = PlaybackErrorFormatter.format(
            errorCode = PlaybackException.ERROR_CODE_DECODER_INIT_FAILED,
            cause = RuntimeException("Decoder init failed for mime=audio/alac"),
            mediaUrl = "file:///storage/emulated/0/Music/lossless.m4a",
        )
        assertTrue(m4aAlac.startsWith("当前设备暂不支持该音频格式（ALAC），建议转换为 FLAC/MP3/M4A 后播放（"))
    }

    @Test
    fun safRevokedPermissionAndMissingContentUriEmitRegrantGuidance() {
        val securityErr = PlaybackErrorFormatter.format(
            errorCode = PlaybackException.ERROR_CODE_IO_UNSPECIFIED,
            cause = IOException("open failed", SecurityException("Permission Denial: reading provider")),
            mediaUrl = "content://com.android.externalstorage.documents/document/primary%3AMusic%2Fsong.flac",
        )
        assertTrue(securityErr.startsWith("本地文件授权已失效或文件不可访问，请在曲库中重新授权目录（"))
        assertTrue(securityErr.contains("SecurityException: Permission Denial"))

        val noPermErr = PlaybackErrorFormatter.format(
            errorCode = PlaybackException.ERROR_CODE_IO_NO_PERMISSION,
            message = "No read permission",
            mediaUrl = "content://com.android.externalstorage.documents/document/1",
        )
        assertTrue(noPermErr.startsWith("本地文件授权已失效或文件不可访问，请在曲库中重新授权目录（"))
        assertTrue(noPermErr.contains("ERROR_CODE_IO_NO_PERMISSION"))

        val missingContent = PlaybackErrorFormatter.format(
            errorCode = PlaybackException.ERROR_CODE_IO_FILE_NOT_FOUND,
            cause = ContentDataSource.ContentDataSourceException(
                FileNotFoundException("Missing document"),
                PlaybackException.ERROR_CODE_IO_FILE_NOT_FOUND,
            ),
            mediaUrl = "content://com.android.externalstorage.documents/document/primary%3AMusic%2Fgone.mp3",
        )
        assertTrue(missingContent.startsWith("本地文件授权已失效或文件不可访问，请在曲库中重新授权目录（"))
        assertTrue(missingContent.contains("FileNotFoundException: Missing document"))

        // Non-content:// FileNotFoundException must not falsely show SAF re-grant guidance.
        val plainFileMissing = PlaybackErrorFormatter.format(
            errorCode = PlaybackException.ERROR_CODE_IO_FILE_NOT_FOUND,
            cause = FileNotFoundException("/tmp/missing.mp3"),
            mediaUrl = "file:///tmp/missing.mp3",
        )
        assertFalse(plainFileMissing.contains("重新授权目录"))
        assertTrue(plainFileMissing.contains("ERROR_CODE_IO_FILE_NOT_FOUND"))
    }

    @Test
    fun httpInvalidResponseCodePreservesStatusFormatting() {
        val httpError = createHttpInvalidResponse(403, "Forbidden")
        val formatted = PlaybackErrorFormatter.format(
            errorCode = PlaybackException.ERROR_CODE_IO_BAD_HTTP_STATUS,
            cause = httpError,
            mediaUrl = "https://example.test/song.mp3",
        )
        assertEquals("ERROR_CODE_IO_BAD_HTTP_STATUS: HTTP 403 Forbidden", formatted)

        val noMessage = createHttpInvalidResponse(404, null)
        assertEquals(
            "ERROR_CODE_IO_BAD_HTTP_STATUS: HTTP 404",
            PlaybackErrorFormatter.format(
                errorCode = PlaybackException.ERROR_CODE_IO_BAD_HTTP_STATUS,
                cause = noMessage,
                mediaUrl = "https://example.test/missing.mp3",
            ),
        )
    }

    private fun createHttpInvalidResponse(
        code: Int,
        responseMessage: String?,
    ): HttpDataSource.InvalidResponseCodeException {
        val ctor = HttpDataSource.InvalidResponseCodeException::class.java.getConstructor(
            Int::class.javaPrimitiveType,
            String::class.java,
            IOException::class.java,
            Map::class.java,
            DataSpec::class.java,
            ByteArray::class.java,
        )
        return ctor.newInstance(
            code,
            responseMessage,
            null,
            emptyMap<String, List<String>>(),
            null,
            ByteArray(0),
        )
    }
}
