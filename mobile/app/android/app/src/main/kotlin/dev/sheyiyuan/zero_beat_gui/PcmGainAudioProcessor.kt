package dev.sheyiyuan.zero_beat_gui

import androidx.media3.common.C
import androidx.media3.common.audio.AudioProcessor
import androidx.media3.common.audio.BaseAudioProcessor
import androidx.media3.common.util.UnstableApi
import java.nio.ByteBuffer
import java.util.concurrent.atomic.AtomicLong
import kotlin.math.abs
import kotlin.math.pow
import kotlin.math.tanh

/**
 * Real-time PCM gain and tanh soft-limiter processor matching TUI's
 * `core/audio/dsp/dsp.go` and `core/audio/gain.go`.
 *
 * Applies `volume * dbToGain(compDb)` in a single pass before soft clipping so
 * positive dB compensation combined with `volume < 1.0` does not prematurely
 * soft-clip before attenuation.
 */
@UnstableApi
class PcmGainAudioProcessor : BaseAudioProcessor() {
    private val gainBits = AtomicLong(1.0.toRawBits())

    /**
     * Atomically updates the combined linear output gain from any thread
     * (typically Android's main looper) without locking the audio render thread.
     */
    fun setOutputGain(volume: Double, compDb: Double) {
        val safeVolume = if (volume.isNaN()) 0.0 else volume.coerceIn(0.0, 1.0)
        val gain = safeVolume * dbToGain(compDb)
        gainBits.set(gain.toRawBits())
    }

    fun currentGain(): Double = Double.fromBits(gainBits.get())

    @Throws(AudioProcessor.UnhandledAudioFormatException::class)
    override fun onConfigure(
        inputAudioFormat: AudioProcessor.AudioFormat,
    ): AudioProcessor.AudioFormat {
        return when (inputAudioFormat.encoding) {
            C.ENCODING_PCM_16BIT,
            C.ENCODING_PCM_FLOAT,
            C.ENCODING_PCM_24BIT,
            C.ENCODING_PCM_32BIT -> inputAudioFormat
            else -> throw AudioProcessor.UnhandledAudioFormatException(inputAudioFormat)
        }
    }

    override fun queueInput(inputBuffer: ByteBuffer) {
        val remaining = inputBuffer.remaining()
        if (remaining == 0) return

        val position = inputBuffer.position()
        val limit = inputBuffer.limit()
        val output = replaceOutputBuffer(remaining)
        val gain = currentGain()

        if (abs(gain - 1.0) < UNITY_EPSILON) {
            output.put(inputBuffer)
            output.flip()
            return
        }

        when (inputAudioFormat.encoding) {
            C.ENCODING_PCM_16BIT -> processPcm16(inputBuffer, position, limit, output, gain)
            C.ENCODING_PCM_FLOAT -> processPcmFloat(inputBuffer, position, limit, output, gain)
            C.ENCODING_PCM_24BIT -> processPcm24(inputBuffer, position, limit, output, gain)
            C.ENCODING_PCM_32BIT -> processPcm32(inputBuffer, position, limit, output, gain)
            else -> output.put(inputBuffer)
        }

        inputBuffer.position(limit)
        output.flip()
    }

    private fun processPcm16(
        input: ByteBuffer,
        start: Int,
        limit: Int,
        output: ByteBuffer,
        gain: Double,
    ) {
        var i = start
        while (i + 1 < limit) {
            val b0 = input.get(i).toInt() and 0xFF
            val b1 = input.get(i + 1).toInt()
            val sample = ((b1 shl 8) or b0).toShort().toInt()
            val scaled = (sample / 32768.0) * gain
            val clipped = softClip(scaled.toFloat())
            val out = (clipped * 32768.0f).toInt().toShort().toInt()
            output.put((out and 0xFF).toByte())
            output.put(((out ushr 8) and 0xFF).toByte())
            i += 2
        }
    }

    private fun processPcmFloat(
        input: ByteBuffer,
        start: Int,
        limit: Int,
        output: ByteBuffer,
        gain: Double,
    ) {
        var i = start
        while (i + 3 < limit) {
            val bits = (input.get(i).toInt() and 0xFF) or
                ((input.get(i + 1).toInt() and 0xFF) shl 8) or
                ((input.get(i + 2).toInt() and 0xFF) shl 16) or
                ((input.get(i + 3).toInt() and 0xFF) shl 24)
            val sample = Float.fromBits(bits)
            val scaled = (sample.toDouble() * gain).toFloat()
            val outBits = softClip(scaled).toRawBits()
            output.put((outBits and 0xFF).toByte())
            output.put(((outBits ushr 8) and 0xFF).toByte())
            output.put(((outBits ushr 16) and 0xFF).toByte())
            output.put(((outBits ushr 24) and 0xFF).toByte())
            i += 4
        }
    }

    private fun processPcm24(
        input: ByteBuffer,
        start: Int,
        limit: Int,
        output: ByteBuffer,
        gain: Double,
    ) {
        var i = start
        while (i + 2 < limit) {
            val b0 = input.get(i).toInt() and 0xFF
            val b1 = input.get(i + 1).toInt() and 0xFF
            val b2 = input.get(i + 2).toInt()
            val sample = (b2 shl 16) or (b1 shl 8) or b0
            val scaled = (sample / 8388608.0) * gain
            val clipped = softClip(scaled.toFloat())
            val out = (clipped.toDouble() * 8388608.0).toInt().coerceIn(-8388607, 8388607)
            output.put((out and 0xFF).toByte())
            output.put(((out ushr 8) and 0xFF).toByte())
            output.put(((out ushr 16) and 0xFF).toByte())
            i += 3
        }
    }

    private fun processPcm32(
        input: ByteBuffer,
        start: Int,
        limit: Int,
        output: ByteBuffer,
        gain: Double,
    ) {
        var i = start
        while (i + 3 < limit) {
            val sample = (input.get(i).toInt() and 0xFF) or
                ((input.get(i + 1).toInt() and 0xFF) shl 8) or
                ((input.get(i + 2).toInt() and 0xFF) shl 16) or
                ((input.get(i + 3).toInt() and 0xFF) shl 24)
            val scaled = (sample.toDouble() / 2147483648.0) * gain
            val clipped = softClip(scaled.toFloat())
            val out = (clipped.toDouble() * 2147483648.0)
                .toLong()
                .coerceIn(-2147483647L, 2147483647L)
                .toInt()
            output.put((out and 0xFF).toByte())
            output.put(((out ushr 8) and 0xFF).toByte())
            output.put(((out ushr 16) and 0xFF).toByte())
            output.put(((out ushr 24) and 0xFF).toByte())
            i += 4
        }
    }

    companion object {
        const val CLIP_CEILING: Float = 32767.0f / 32768.0f
        const val UNITY_EPSILON: Double = 1e-4
        const val MIN_COMP_DB: Double = -20.0
        const val MAX_COMP_DB: Double = 12.0

        fun dbToGain(db: Double): Double {
            if (db.isNaN()) return 1.0
            return 10.0.pow(db.coerceIn(MIN_COMP_DB, MAX_COMP_DB) / 20.0)
        }

        fun softClip(sample: Float): Float {
            if (sample.isNaN()) return 0f
            return tanh(sample.toDouble()).toFloat().coerceIn(-CLIP_CEILING, CLIP_CEILING)
        }
    }
}
