package dev.sheyiyuan.zero_beat_gui

import android.content.Context
import android.net.Uri
import android.os.Handler
import android.os.Looper
import androidx.annotation.OptIn
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DefaultDataSource
import androidx.media3.datasource.DefaultHttpDataSource
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.DefaultRenderersFactory
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.audio.AudioSink
import androidx.media3.exoplayer.audio.DefaultAudioSink
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import io.flutter.plugin.common.BinaryMessenger
import io.flutter.plugin.common.EventChannel
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel
import java.io.File

/**
 * Process-scoped Media3 ExoPlayer bridge for Dart's [Media3EnginePlayer].
 *
 * Uses [Context.getApplicationContext] so background playback survives
 * [MainActivity] recreation cleanly. All ExoPlayer mutations and reads execute
 * on Android's main looper.
 */
@OptIn(UnstableApi::class)
object Media3PlayerChannel {
    private const val METHOD_CHANNEL = "zero_beat/media3_player"
    private const val EVENT_CHANNEL = "zero_beat/media3_events"
    private const val POSITION_TICK_MS = 200L
    private const val HTTP_TIMEOUT_MS = 15_000
    private const val MIN_SPEED = 0.5
    private const val MAX_SPEED = 2.0

    private val mainHandler = Handler(Looper.getMainLooper())
    private val players = LinkedHashMap<Int, ManagedPlayer>()

    private var appContext: Context? = null
    private var methodChannel: MethodChannel? = null
    private var eventChannel: EventChannel? = null
    private var eventSink: EventChannel.EventSink? = null
    private var nextPlayerId = 1

    private class ManagedPlayer(
        val id: Int,
        val player: ExoPlayer,
        val gainProcessor: PcmGainAudioProcessor,
    ) {
        var listener: Player.Listener? = null
        var lastBuffering: Boolean? = null
        var tickerRunning = false
        var disposed = false
        var volume: Double = 1.0
        var compDb: Double = 0.0
        var speed: Double = 1.0
        var currentUrl: String = ""

        val ticker: Runnable = object : Runnable {
            override fun run() {
                if (disposed) {
                    tickerRunning = false
                    return
                }
                val active = player.isPlaying || player.playbackState == Player.STATE_BUFFERING
                if (!active) {
                    tickerRunning = false
                    return
                }
                emitPosition(this@ManagedPlayer)
                mainHandler.postDelayed(this, POSITION_TICK_MS)
            }
        }
    }

    fun register(messenger: BinaryMessenger, context: Context) {
        runOnMain {
            appContext = context.applicationContext

            methodChannel?.setMethodCallHandler(null)
            methodChannel = MethodChannel(messenger, METHOD_CHANNEL).also { channel ->
                channel.setMethodCallHandler { call, result ->
                    runOnMain { handleMethodCall(call, result) }
                }
            }

            eventChannel?.setStreamHandler(null)
            eventChannel = EventChannel(messenger, EVENT_CHANNEL).also { channel ->
                channel.setStreamHandler(object : EventChannel.StreamHandler {
                    private var boundSink: EventChannel.EventSink? = null

                    override fun onListen(arguments: Any?, events: EventChannel.EventSink?) {
                        runOnMain {
                            boundSink = events
                            eventSink = events
                        }
                    }

                    override fun onCancel(arguments: Any?) {
                        runOnMain {
                            if (eventSink === boundSink) {
                                eventSink = null
                            }
                            boundSink = null
                        }
                    }
                })
            }
        }
    }

    private fun handleMethodCall(call: MethodCall, result: MethodChannel.Result) {
        try {
            when (call.method) {
                "create" -> {
                    val context = appContext
                    if (context == null) {
                        result.error("not_ready", "Media3 播放器尚未初始化", null)
                        return
                    }
                    val id = createPlayer(context)
                    result.success(id)
                }
                "open" -> {
                    val managed = requirePlayer(call, result) ?: return
                    val url = call.argument<String>("url")?.trim().orEmpty()
                    if (url.isEmpty()) {
                        result.error("bad_args", "缺少播放地址", null)
                        return
                    }
                    val headers = call.argument<Map<*, *>>("headers")
                    val startMs = (call.argument<Number>("startMs"))?.toLong()
                    val play = call.argument<Boolean>("play") ?: false
                    openMedia(managed, url, headers, startMs, play)
                    result.success(null)
                }
                "play" -> {
                    val managed = lookupPlayer(call, result) ?: return
                    managed.player.play()
                    updateTicker(managed)
                    result.success(null)
                }
                "pause" -> {
                    val managed = lookupPlayer(call, result) ?: return
                    managed.player.pause()
                    updateTicker(managed)
                    result.success(null)
                }
                "stop" -> {
                    val managed = lookupPlayer(call, result) ?: return
                    stopTicker(managed)
                    managed.player.stop()
                    result.success(null)
                }
                "seek" -> {
                    val managed = lookupPlayer(call, result) ?: return
                    val positionMs = (call.argument<Number>("positionMs"))?.toLong()
                    if (positionMs == null) {
                        result.error("bad_args", "缺少跳转位置", null)
                        return
                    }
                    managed.player.seekTo(positionMs.coerceAtLeast(0L))
                    emitPosition(managed)
                    result.success(null)
                }
                "setVolume" -> {
                    val managed = lookupPlayer(call, result) ?: return
                    val volume = (call.argument<Number>("volume"))?.toDouble()
                    if (volume == null) {
                        result.error("bad_args", "缺少音量值", null)
                        return
                    }
                    managed.volume = volume.coerceIn(0.0, 1.0)
                    applyOutputGain(managed)
                    result.success(null)
                }
                "setCompensation" -> {
                    val managed = lookupPlayer(call, result) ?: return
                    val compDb = (call.argument<Number>("compDb"))?.toDouble()
                    if (compDb == null) {
                        result.error("bad_args", "缺少音量补偿值", null)
                        return
                    }
                    managed.compDb = compDb.coerceIn(
                        PcmGainAudioProcessor.MIN_COMP_DB,
                        PcmGainAudioProcessor.MAX_COMP_DB,
                    )
                    applyOutputGain(managed)
                    result.success(null)
                }
                "setSpeed" -> {
                    val managed = lookupPlayer(call, result) ?: return
                    val speed = (call.argument<Number>("speed"))?.toDouble()
                    if (speed == null) {
                        result.error("bad_args", "缺少播放倍速", null)
                        return
                    }
                    managed.speed = if (speed.isNaN()) 1.0 else speed.coerceIn(MIN_SPEED, MAX_SPEED)
                    managed.player.setPlaybackSpeed(managed.speed.toFloat())
                    result.success(null)
                }
                "dispose" -> {
                    val playerId = (call.argument<Number>("playerId"))?.toInt()
                    if (playerId == null) {
                        result.error("bad_args", "缺少播放器编号", null)
                        return
                    }
                    disposePlayer(playerId)
                    result.success(null)
                }
                else -> result.notImplemented()
            }
        } catch (error: Exception) {
            result.error("media3", error.message ?: error.javaClass.simpleName, null)
        }
    }

    private fun createPlayer(context: Context): Int {
        val audioAttributes = AudioAttributes.Builder()
            .setUsage(C.USAGE_MEDIA)
            .setContentType(C.AUDIO_CONTENT_TYPE_MUSIC)
            .build()
        val loadControl = DefaultLoadControl.Builder()
            .setBufferDurationsMs(15_000, 50_000, 1_500, 3_000)
            .build()
        val gainProcessor = PcmGainAudioProcessor()
        val renderersFactory = object : DefaultRenderersFactory(context) {
            override fun buildAudioSink(
                context: Context,
                enableFloatOutput: Boolean,
                enableAudioTrackPlaybackParams: Boolean,
            ): AudioSink {
                return DefaultAudioSink.Builder(context)
                    .setEnableFloatOutput(enableFloatOutput)
                    .setEnableAudioOutputPlaybackParameters(enableAudioTrackPlaybackParams)
                    .setAudioProcessors(arrayOf(gainProcessor))
                    .build()
            }
        }
        val player = ExoPlayer.Builder(context, renderersFactory)
            .setAudioAttributes(audioAttributes, /* handleAudioFocus = */ false)
            .setWakeMode(C.WAKE_MODE_NETWORK)
            .setLoadControl(loadControl)
            .build()

        val id = nextPlayerId++
        val managed = ManagedPlayer(id, player, gainProcessor)
        val listener = object : Player.Listener {
            override fun onPlaybackStateChanged(playbackState: Int) {
                if (managed.disposed) return
                updateTicker(managed)
                val buffering = playbackState == Player.STATE_BUFFERING
                if (managed.lastBuffering != buffering) {
                    managed.lastBuffering = buffering
                    emitEvent(
                        mapOf(
                            "playerId" to id,
                            "type" to "buffering",
                            "buffering" to buffering,
                        ),
                    )
                }
                when (playbackState) {
                    Player.STATE_READY -> emitPosition(managed)
                    Player.STATE_ENDED -> {
                        emitPosition(managed)
                        emitEvent(
                            mapOf(
                                "playerId" to id,
                                "type" to "completed",
                            ),
                        )
                    }
                }
            }

            override fun onIsPlayingChanged(isPlaying: Boolean) {
                if (managed.disposed) return
                updateTicker(managed)
                emitEvent(
                    mapOf(
                        "playerId" to id,
                        "type" to "playing",
                        "playing" to isPlaying,
                    ),
                )
            }

            override fun onPositionDiscontinuity(
                oldPosition: Player.PositionInfo,
                newPosition: Player.PositionInfo,
                reason: Int,
            ) {
                if (managed.disposed) return
                emitPosition(managed)
            }

            override fun onPlayerError(error: PlaybackException) {
                if (managed.disposed) return
                stopTicker(managed)
                emitEvent(
                    mapOf(
                        "playerId" to id,
                        "type" to "error",
                        "message" to PlaybackErrorFormatter.format(error, managed.currentUrl),
                    ),
                )
            }
        }
        managed.listener = listener
        player.addListener(listener)
        players[id] = managed
        return id
    }

    private fun openMedia(
        managed: ManagedPlayer,
        url: String,
        headers: Map<*, *>?,
        startMs: Long?,
        play: Boolean,
    ) {
        val context = appContext ?: error("Media3 播放器尚未初始化")
        val uri = parseUri(url)

        val httpFactory = DefaultHttpDataSource.Factory()
            .setAllowCrossProtocolRedirects(true)
            .setConnectTimeoutMs(HTTP_TIMEOUT_MS)
            .setReadTimeoutMs(HTTP_TIMEOUT_MS)

        val requestProperties = LinkedHashMap<String, String>()
        if (headers != null) {
            for ((rawKey, rawValue) in headers) {
                val key = rawKey?.toString()?.trim().orEmpty()
                val value = rawValue?.toString() ?: continue
                if (key.isEmpty()) continue
                if (key.equals("User-Agent", ignoreCase = true)) {
                    httpFactory.setUserAgent(value)
                } else {
                    requestProperties[key] = value
                }
            }
        }
        if (requestProperties.isNotEmpty()) {
            httpFactory.setDefaultRequestProperties(requestProperties)
        }

        val dataSourceFactory = DefaultDataSource.Factory(context, httpFactory)
        val mediaSourceFactory = DefaultMediaSourceFactory(dataSourceFactory)
        // Do not attach ClippingConfiguration: PlaybackHost checks clipEndMs on
        // original-timeline positions.
        val mediaSource = mediaSourceFactory.createMediaSource(MediaItem.fromUri(uri))
        val startPositionMs = if (startMs != null && startMs > 0L) startMs else C.TIME_UNSET

        managed.currentUrl = url
        managed.lastBuffering = null
        managed.player.setMediaSource(mediaSource, startPositionMs)
        managed.player.playWhenReady = play
        managed.player.prepare()
        updateTicker(managed)
    }

    private fun disposePlayer(playerId: Int) {
        val managed = players.remove(playerId) ?: return
        managed.disposed = true
        stopTicker(managed)
        managed.listener?.let { managed.player.removeListener(it) }
        managed.listener = null
        managed.player.release()
    }

    private fun requirePlayer(call: MethodCall, result: MethodChannel.Result): ManagedPlayer? {
        val playerId = (call.argument<Number>("playerId"))?.toInt()
        if (playerId == null) {
            result.error("bad_args", "缺少播放器编号", null)
            return null
        }
        val managed = players[playerId]
        if (managed == null || managed.disposed) {
            result.error("not_found", "播放器实例不存在 ($playerId)", null)
            return null
        }
        return managed
    }

    /**
     * Looks up a player for idempotent control calls (`play`, `pause`, `stop`,
     * `seek`, `setVolume`, `setCompensation`, `setSpeed`). If already disposed,
     * completes with `null` so late in-flight commands do not surface spurious errors.
     */
    private fun lookupPlayer(call: MethodCall, result: MethodChannel.Result): ManagedPlayer? {
        val playerId = (call.argument<Number>("playerId"))?.toInt()
        if (playerId == null) {
            result.error("bad_args", "缺少播放器编号", null)
            return null
        }
        val managed = players[playerId]
        if (managed == null || managed.disposed) {
            result.success(null)
            return null
        }
        return managed
    }

    private fun parseUri(url: String): Uri {
        return when {
            url.startsWith("/") -> Uri.fromFile(File(url))
            url.startsWith("content://") ||
                url.startsWith("http://") ||
                url.startsWith("https://") ||
                url.startsWith("file://") -> Uri.parse(url)
            url.contains("://") -> Uri.parse(url)
            else -> Uri.fromFile(File(url))
        }
    }

    private fun updateTicker(managed: ManagedPlayer) {
        if (managed.disposed) {
            stopTicker(managed)
            return
        }
        val shouldTick =
            managed.player.isPlaying || managed.player.playbackState == Player.STATE_BUFFERING
        if (shouldTick) {
            if (!managed.tickerRunning) {
                managed.tickerRunning = true
                mainHandler.postDelayed(managed.ticker, POSITION_TICK_MS)
            }
        } else {
            stopTicker(managed)
        }
    }

    private fun stopTicker(managed: ManagedPlayer) {
        managed.tickerRunning = false
        mainHandler.removeCallbacks(managed.ticker)
    }

    private fun emitPosition(managed: ManagedPlayer) {
        if (managed.disposed) return
        val positionMs = managed.player.currentPosition.coerceAtLeast(0L)
        val rawDuration = managed.player.duration
        val durationMs = if (rawDuration == C.TIME_UNSET || rawDuration < 0L) 0L else rawDuration
        emitEvent(
            mapOf(
                "playerId" to managed.id,
                "type" to "position",
                "positionMs" to positionMs,
                "durationMs" to durationMs,
            ),
        )
    }

    private fun emitEvent(payload: Map<String, Any>) {
        val sink = eventSink ?: return
        runOnMain {
            if (eventSink === sink) {
                sink.success(payload)
            }
        }
    }

    private fun applyOutputGain(managed: ManagedPlayer) {
        managed.gainProcessor.setOutputGain(managed.volume, managed.compDb)
        managed.player.volume = if (managed.volume <= 0.0) 0f else 1f
    }

    private fun runOnMain(action: () -> Unit) {
        if (Looper.myLooper() == Looper.getMainLooper()) {
            action()
        } else {
            mainHandler.post(action)
        }
    }
}
