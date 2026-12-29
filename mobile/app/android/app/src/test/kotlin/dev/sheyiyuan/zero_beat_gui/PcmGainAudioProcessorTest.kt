package dev.sheyiyuan.zero_beat_gui

import androidx.annotation.OptIn
import androidx.media3.common.C
import androidx.media3.common.audio.AudioProcessor
import androidx.media3.common.util.UnstableApi
import java.nio.ByteBuffer
import java.nio.ByteOrder
import kotlin.math.abs
import kotlin.math.pow
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

@OptIn(UnstableApi::class)
class PcmGainAudioProcessorTest {
    @Test
    fun unityGainPerformsBitExactBulkCopyWithoutDistortion() {
        val processor = PcmGainAudioProcessor()
        processor.configure(AudioProcessor.AudioFormat(48_000, 2, C.ENCODING_PCM_16BIT))
        processor.flush(AudioProcessor.StreamMetadata.DEFAULT)

        val samples = shortArrayOf(Short.MIN_VALUE, -16384, -1, 0, 1, 16384, Short.MAX_VALUE)
        val input = pcm16Buffer(samples)
        processor.queueInput(input)
        assertEquals(input.limit(), input.position())

        val output = readPcm16(processor.output)
        assertArrayEquals(samples, output)
    }

    @Test
    fun gainWithinUnityEpsilonBypassesProcessing() {
        val processor = PcmGainAudioProcessor()
        processor.configure(AudioProcessor.AudioFormat(44_100, 1, C.ENCODING_PCM_16BIT))
        processor.flush(AudioProcessor.StreamMetadata.DEFAULT)
        processor.setOutputGain(1.0, 0.0001)

        val samples = shortArrayOf(Short.MIN_VALUE, Short.MAX_VALUE)
        val input = pcm16Buffer(samples)
        processor.queueInput(input)

        assertArrayEquals(samples, readPcm16(processor.output))
    }

    @Test
    fun dbToGainMatchesFormulaAndClampsRange() {
        assertEquals(1.0, PcmGainAudioProcessor.dbToGain(0.0), 1e-12)
        assertEquals(10.0.pow(-6.0 / 20.0), PcmGainAudioProcessor.dbToGain(-6.0), 1e-12)
        assertEquals(10.0.pow(6.0 / 20.0), PcmGainAudioProcessor.dbToGain(6.0), 1e-12)
        assertEquals(10.0.pow(12.0 / 20.0), PcmGainAudioProcessor.dbToGain(12.0), 1e-12)
        assertEquals(
            PcmGainAudioProcessor.dbToGain(PcmGainAudioProcessor.MIN_COMP_DB),
            PcmGainAudioProcessor.dbToGain(-48.0),
            1e-12,
        )
        assertEquals(
            PcmGainAudioProcessor.dbToGain(PcmGainAudioProcessor.MAX_COMP_DB),
            PcmGainAudioProcessor.dbToGain(30.0),
            1e-12,
        )
    }

    @Test
    fun softClipNeverReachesFullScaleOrOverflowsInt16() {
        assertTrue(PcmGainAudioProcessor.CLIP_CEILING < 1.0f)
        val extremes = floatArrayOf(
            -1000f,
            -10f,
            -2f,
            2f,
            10f,
            1000f,
            Float.NEGATIVE_INFINITY,
            Float.POSITIVE_INFINITY,
        )
        for (sample in extremes) {
            val clipped = PcmGainAudioProcessor.softClip(sample)
            assertTrue("clipped=$clipped must be < 1.0", abs(clipped) < 1.0f)
            assertTrue(abs(clipped) <= PcmGainAudioProcessor.CLIP_CEILING)
            val scaledInt = (clipped * 32768.0f).toInt()
            assertTrue("int16 range violated: $scaledInt", scaledInt in -32767..32767)
        }
        assertEquals(0f, PcmGainAudioProcessor.softClip(Float.NaN), 0f)
    }

    @Test
    fun pcm16MatchesTuiGainAndSoftClipForNegativeAndPositiveDb() {
        val processor = PcmGainAudioProcessor()
        processor.configure(AudioProcessor.AudioFormat(48_000, 2, C.ENCODING_PCM_16BIT))
        processor.flush(AudioProcessor.StreamMetadata.DEFAULT)

        val testSamples = shortArrayOf(Short.MIN_VALUE, -24000, -8192, 0, 8192, 24000, Short.MAX_VALUE)
        for (db in doubleArrayOf(-6.0, 6.0, 12.0)) {
            processor.setOutputGain(1.0, db)
            val gain = PcmGainAudioProcessor.dbToGain(db)

            processor.queueInput(pcm16Buffer(testSamples))
            val actual = readPcm16(processor.output)

            assertEquals(testSamples.size, actual.size)
            for (i in testSamples.indices) {
                val expected = (
                    PcmGainAudioProcessor.softClip(((testSamples[i] / 32768.0) * gain).toFloat()) *
                        32768.0f
                    ).toInt().toShort()
                assertEquals("Mismatch at db=$db index=$i", expected, actual[i])
                assertTrue("Never wraps at db=$db index=$i", actual[i].toInt() in -32767..32767)
            }
        }
    }

    @Test
    fun combinedVolumeAndPositiveCompMatchesTuiWithoutPrematureSoftClip() {
        val processor = PcmGainAudioProcessor()
        processor.configure(AudioProcessor.AudioFormat(48_000, 1, C.ENCODING_PCM_16BIT))
        processor.flush(AudioProcessor.StreamMetadata.DEFAULT)

        // volume=0.5 with compDb=+6.0 -> combined gain ~ 0.9976 < 1.0.
        // If soft-clip happened before attenuation, 0.8 * 1.995 = 1.596 -> tanh(1.596) * 0.5 = 0.460.
        // Combined first gives 0.8 * 0.9976 = 0.798 -> tanh(0.798) = 0.663 (matching TUI).
        processor.setOutputGain(0.5, 6.0)
        val inputSample: Short = 26214 // ~0.8
        processor.queueInput(pcm16Buffer(shortArrayOf(inputSample)))
        val out = readPcm16(processor.output)[0]

        val combinedGain = 0.5 * PcmGainAudioProcessor.dbToGain(6.0)
        val expected = (
            PcmGainAudioProcessor.softClip(((inputSample / 32768.0) * combinedGain).toFloat()) *
                32768.0f
            ).toInt().toShort()
        assertEquals(expected, out)
        assertTrue("Expected non-prematurely-clipped level > 20000, got $out", out > 20000)
    }

    @Test
    fun pcmFloatAppliesGainAndSoftClip() {
        val processor = PcmGainAudioProcessor()
        processor.configure(AudioProcessor.AudioFormat(48_000, 2, C.ENCODING_PCM_FLOAT))
        processor.flush(AudioProcessor.StreamMetadata.DEFAULT)
        processor.setOutputGain(1.0, 12.0)

        val inputs = floatArrayOf(-1.0f, -0.25f, 0.0f, 0.25f, 1.0f)
        val buf = ByteBuffer.allocate(inputs.size * 4).order(ByteOrder.LITTLE_ENDIAN)
        for (v in inputs) buf.putFloat(v)
        buf.flip()

        processor.queueInput(buf)
        assertEquals(buf.limit(), buf.position())

        val outBuf = processor.output.order(ByteOrder.LITTLE_ENDIAN)
        val gain = PcmGainAudioProcessor.dbToGain(12.0)
        for (i in inputs.indices) {
            val expected = PcmGainAudioProcessor.softClip((inputs[i].toDouble() * gain).toFloat())
            val actual = outBuf.float
            assertEquals(expected, actual, 1e-6f)
            assertTrue(abs(actual) <= PcmGainAudioProcessor.CLIP_CEILING)
        }
    }

    @Test
    fun pcm24SignExtendsAndClampsTo24BitBounds() {
        val processor = PcmGainAudioProcessor()
        processor.configure(AudioProcessor.AudioFormat(96_000, 1, C.ENCODING_PCM_24BIT))
        processor.flush(AudioProcessor.StreamMetadata.DEFAULT)
        processor.setOutputGain(1.0, 12.0)

        val inputs = intArrayOf(-8_388_608, -2_097_152, 0, 2_097_152, 8_388_607)
        val buf = ByteBuffer.allocate(inputs.size * 3)
        for (v in inputs) {
            buf.put((v and 0xFF).toByte())
            buf.put(((v ushr 8) and 0xFF).toByte())
            buf.put(((v ushr 16) and 0xFF).toByte())
        }
        buf.flip()

        processor.queueInput(buf)
        assertEquals(buf.limit(), buf.position())

        val outBuf = processor.output
        val gain = PcmGainAudioProcessor.dbToGain(12.0)
        for (sample in inputs) {
            val b0 = outBuf.get().toInt() and 0xFF
            val b1 = outBuf.get().toInt() and 0xFF
            val b2 = outBuf.get().toInt()
            val actual = (b2 shl 16) or (b1 shl 8) or b0
            val expected = (
                PcmGainAudioProcessor.softClip(((sample / 8_388_608.0) * gain).toFloat()).toDouble() *
                    8_388_608.0
                ).toInt().coerceIn(-8_388_607, 8_388_607)
            assertEquals(expected, actual)
            assertTrue(actual in -8_388_607..8_388_607)
        }
    }

    @Test
    fun pcm32ProcessesAndClampsWithoutOverflow() {
        val processor = PcmGainAudioProcessor()
        processor.configure(AudioProcessor.AudioFormat(96_000, 1, C.ENCODING_PCM_32BIT))
        processor.flush(AudioProcessor.StreamMetadata.DEFAULT)
        processor.setOutputGain(1.0, 12.0)

        val inputs = intArrayOf(Int.MIN_VALUE, -536_870_912, 0, 536_870_912, Int.MAX_VALUE)
        val buf = ByteBuffer.allocate(inputs.size * 4).order(ByteOrder.LITTLE_ENDIAN)
        for (v in inputs) buf.putInt(v)
        buf.flip()

        processor.queueInput(buf)
        assertEquals(buf.limit(), buf.position())

        val outBuf = processor.output.order(ByteOrder.LITTLE_ENDIAN)
        val gain = PcmGainAudioProcessor.dbToGain(12.0)
        for (sample in inputs) {
            val actual = outBuf.int
            val expected = (
                PcmGainAudioProcessor.softClip(
                    ((sample.toDouble() / 2_147_483_648.0) * gain).toFloat(),
                ).toDouble() * 2_147_483_648.0
                ).toLong().coerceIn(-2_147_483_647L, 2_147_483_647L).toInt()
            assertEquals(expected, actual)
            assertTrue(actual in -2_147_483_647..2_147_483_647)
        }
    }

    @Test
    fun unsupportedEncodingThrowsUnhandledAudioFormatException() {
        val processor = PcmGainAudioProcessor()
        for (encoding in intArrayOf(C.ENCODING_PCM_8BIT, C.ENCODING_AC3)) {
            try {
                processor.configure(AudioProcessor.AudioFormat(48_000, 2, encoding))
                fail("Expected UnhandledAudioFormatException for encoding=$encoding")
            } catch (_: AudioProcessor.UnhandledAudioFormatException) {
                // expected
            }
        }
    }

    @Test
    fun liveGainUpdateMidStreamAndFlushResetBehavior() {
        val processor = PcmGainAudioProcessor()
        val format = AudioProcessor.AudioFormat(48_000, 1, C.ENCODING_PCM_16BIT)
        processor.configure(format)
        processor.flush(AudioProcessor.StreamMetadata.DEFAULT)
        assertTrue(processor.isActive)

        val samples = shortArrayOf(16384, -16384)

        // 1. Unity bypass
        processor.queueInput(pcm16Buffer(samples))
        assertArrayEquals(samples, readPcm16(processor.output))

        // 2. Live attenuate mid-stream without reconfigure
        processor.setOutputGain(0.5, 0.0)
        processor.queueInput(pcm16Buffer(samples))
        val attenuated = readPcm16(processor.output)
        assertTrue(attenuated[0] in 7500..8300)
        assertTrue(attenuated[1] in -8300..-7500)

        // 3. Live mute
        processor.setOutputGain(0.0, 12.0)
        processor.queueInput(pcm16Buffer(samples))
        assertArrayEquals(shortArrayOf(0, 0), readPcm16(processor.output))

        // 4. Flush keeps active state and gain
        processor.setOutputGain(1.0, 6.0)
        processor.flush(AudioProcessor.StreamMetadata.DEFAULT)
        assertTrue(processor.isActive)
        processor.queueInput(pcm16Buffer(shortArrayOf(16384)))
        val boosted = readPcm16(processor.output)[0]
        assertTrue("Expected boosted sample > 24000, got $boosted", boosted > 24000)

        // 5. Reset clears active format while preserving configured gain for next configure
        processor.reset()
        assertFalse(processor.isActive)
        assertEquals(PcmGainAudioProcessor.dbToGain(6.0), processor.currentGain(), 1e-12)

        processor.configure(format)
        processor.flush(AudioProcessor.StreamMetadata.DEFAULT)
        assertTrue(processor.isActive)
        processor.queueInput(pcm16Buffer(shortArrayOf(16384)))
        assertEquals(boosted, readPcm16(processor.output)[0])
    }

    private fun pcm16Buffer(samples: ShortArray): ByteBuffer {
        val buf = ByteBuffer.allocate(samples.size * 2).order(ByteOrder.LITTLE_ENDIAN)
        for (sample in samples) buf.putShort(sample)
        buf.flip()
        return buf
    }

    private fun readPcm16(buffer: ByteBuffer): ShortArray {
        val le = buffer.order(ByteOrder.LITTLE_ENDIAN)
        val count = le.remaining() / 2
        val out = ShortArray(count)
        for (i in 0 until count) {
            out[i] = le.short
        }
        return out
    }
}
