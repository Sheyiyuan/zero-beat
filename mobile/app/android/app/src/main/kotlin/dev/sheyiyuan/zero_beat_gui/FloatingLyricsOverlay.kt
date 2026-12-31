package dev.sheyiyuan.zero_beat_gui

import android.Manifest
import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.view.HapticFeedbackConstants
import android.view.View
import android.view.WindowManager
import androidx.core.app.ActivityCompat
import androidx.core.content.ContextCompat
import io.flutter.plugin.common.BinaryMessenger
import io.flutter.plugin.common.MethodChannel
import java.lang.ref.WeakReference

/**
 * Pure native Android floating desktop lyrics overlay.
 *
 * Uses a single [WindowManager] view attached via [Context.getApplicationContext]
 * so it survives [MainActivity] backgrounding and recreation without spawning a
 * second Flutter engine or duplicating overlay windows.
 */
internal object FloatingLyricsOverlay {
    private const val CHANNEL_NAME = "zero_beat/floating_lyrics"
    private const val STRIP_AUTO_HIDE_MS = 4000L
    private const val REQUEST_POST_NOTIFICATIONS = 7403
    const val ACTION_UNLOCK_OVERLAY =
        "dev.sheyiyuan.zero_beat_gui.action.UNLOCK_FLOATING_LYRICS"
    const val ACTION_ENABLE_OVERLAY =
        "dev.sheyiyuan.zero_beat_gui.action.ENABLE_FLOATING_LYRICS"
    const val ACTION_DISMISS_REOPEN =
        "dev.sheyiyuan.zero_beat_gui.action.DISMISS_REOPEN_FLOATING_LYRICS"

    private val mainHandler = Handler(Looper.getMainLooper())
    private val notifications = FloatingLyricsNotificationController()

    private var appContext: Context? = null
    private var activityRef: WeakReference<Activity>? = null
    private var channel: MethodChannel? = null

    private var enabled = false
    private var showTranslation = false
    private var locked = false
    private var appInForeground = true
    private var active = false
    private var playbackActive = false
    private var reopenNotificationDismissed = false
    private var currentText = ""
    private var currentTranslation = ""

    private var overlayViews: FloatingLyricsOverlayViews? = null
    private var touchController: FloatingLyricsTouchController? = null
    private var layoutParams: WindowManager.LayoutParams? = null
    private var attached = false
    private var stripVisible = false

    private val hideStripRunnable = Runnable {
        setStripVisible(false)
    }
    private val reclampRunnable = Runnable {
        reclampAttachedWindow()
    }

    fun unlockFromNotification(context: Context) {
        val ctx = context.applicationContext
        appContext = ctx
        runOnMain {
            if (!locked) {
                syncControlNotification(ctx)
                return@runOnMain
            }
            locked = false
            setStripVisible(false)
            syncWindow()
            val feedback = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                HapticFeedbackConstants.CONFIRM
            } else {
                HapticFeedbackConstants.VIRTUAL_KEY
            }
            overlayViews?.pillView?.performHapticFeedback(feedback)
            emitToDart("lockedChanged", mapOf("locked" to false))
        }
    }

    fun enableFromNotification(context: Context) {
        val ctx = context.applicationContext
        appContext = ctx
        runOnMain {
            if (!canDrawOverlays(ctx)) {
                notifications.cancel(ctx)
                return@runOnMain
            }
            reopenNotificationDismissed = false
            val wasLocked = locked
            enabled = true
            locked = false
            setStripVisible(false)
            syncWindow()
            if (wasLocked) {
                emitToDart("lockedChanged", mapOf("locked" to false))
            }
            emitToDart("enabledChanged", mapOf("enabled" to true))
        }
    }

    fun dismissReopenNotification(context: Context) {
        appContext = context.applicationContext
        runOnMain {
            reopenNotificationDismissed = true
            notifications.markReopenDismissed()
        }
    }

    fun register(messenger: BinaryMessenger, context: Context, activity: Activity? = null) {
        appContext = context.applicationContext
        if (activity != null) {
            activityRef = WeakReference(activity)
        }
        channel?.setMethodCallHandler(null)
        val methodChannel = MethodChannel(messenger, CHANNEL_NAME)
        channel = methodChannel
        methodChannel.setMethodCallHandler { call, result ->
            when (call.method) {
                "canDrawOverlays" -> {
                    val ctx = appContext
                    result.success(ctx != null && canDrawOverlays(ctx))
                }
                "requestOverlayPermission" -> {
                    val ctx = appContext
                    result.success(ctx != null && requestOverlayPermission(ctx))
                }
                "ensureNotificationPermission" -> {
                    val ctx = appContext
                    result.success(ctx != null && ensureNotificationPermission(ctx))
                }
                "configure" -> {
                    val nextEnabled = call.argument<Boolean>("enabled") ?: enabled
                    val nextShowTranslation = call.argument<Boolean>("showTranslation") ?: showTranslation
                    val nextLocked = call.argument<Boolean>("locked") ?: locked
                    val nextInForeground = call.argument<Boolean>("appInForeground") ?: appInForeground
                    runOnMain {
                        if (nextEnabled != enabled) {
                            reopenNotificationDismissed = false
                        }
                        enabled = nextEnabled
                        showTranslation = nextShowTranslation
                        locked = nextLocked
                        appInForeground = nextInForeground
                        if (locked) {
                            setStripVisible(false)
                        }
                        syncWindow()
                    }
                    result.success(null)
                }
                "updateLine" -> {
                    val nextText = FloatingLyricsOverlayViews.normalizeLyricLine(call.argument<String>("text"))
                    val nextTranslation = FloatingLyricsOverlayViews.normalizeLyricLine(call.argument<String>("translation"))
                    val nextActive = call.argument<Boolean>("active") ?: false
                    val nextPlaying = call.argument<Boolean>("playing") ?: nextActive
                    runOnMain {
                        currentText = nextText
                        currentTranslation = nextTranslation
                        active = nextActive
                        playbackActive = nextPlaying
                        syncWindow()
                    }
                    result.success(null)
                }
                "resetPosition" -> {
                    runOnMain {
                        val ctx = appContext ?: return@runOnMain
                        resetPosition(ctx)
                    }
                    result.success(null)
                }
                else -> result.notImplemented()
            }
        }
    }

    private fun runOnMain(block: () -> Unit) {
        if (Looper.myLooper() == Looper.getMainLooper()) {
            block()
        } else {
            mainHandler.post(block)
        }
    }

    private fun canDrawOverlays(context: Context): Boolean {
        return Build.VERSION.SDK_INT < Build.VERSION_CODES.M || Settings.canDrawOverlays(context)
    }

    private fun ensureNotificationPermission(context: Context): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return true
        val granted = ContextCompat.checkSelfPermission(
            context,
            Manifest.permission.POST_NOTIFICATIONS,
        ) == PackageManager.PERMISSION_GRANTED
        if (granted) return true
        val activity = activityRef?.get() ?: return false
        if (activity.isFinishing || activity.isDestroyed) return false
        runOnMain {
            try {
                ActivityCompat.requestPermissions(
                    activity,
                    arrayOf(Manifest.permission.POST_NOTIFICATIONS),
                    REQUEST_POST_NOTIFICATIONS,
                )
            } catch (_: Exception) {
            }
        }
        return false
    }

    private fun requestOverlayPermission(context: Context): Boolean {
        val packageUri = Uri.parse("package:${context.packageName}")
        val specific = Intent(Settings.ACTION_MANAGE_OVERLAY_PERMISSION, packageUri)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        return try {
            context.startActivity(specific)
            true
        } catch (_: ActivityNotFoundException) {
            try {
                val fallback = Intent(Settings.ACTION_MANAGE_OVERLAY_PERMISSION)
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                context.startActivity(fallback)
                true
            } catch (_: Exception) {
                false
            }
        } catch (_: Exception) {
            false
        }
    }

    private fun shouldShow(context: Context): Boolean {
        return enabled &&
            canDrawOverlays(context) &&
            !appInForeground &&
            active &&
            currentText.isNotEmpty()
    }

    private fun syncWindow() {
        val ctx = appContext ?: return
        if (!shouldShow(ctx)) {
            detachWindow(ctx)
            syncControlNotification(ctx)
            return
        }
        val wm = ctx.getSystemService(Context.WINDOW_SERVICE) as? WindowManager ?: return
        ensureViews(ctx)
        val contentChanged = bindContent(ctx)
        val root = overlayViews?.rootView ?: return
        val params = layoutParams ?: return
        val desiredFlags = computeWindowFlags()
        val flagsChanged = params.flags != desiredFlags
        params.flags = desiredFlags
        if (!attached) {
            params.x = FloatingLyricsOverlayViews.clampX(
                ctx,
                FloatingLyricsOverlayViews.loadSavedX(ctx),
                root.width,
            )
            params.y = FloatingLyricsOverlayViews.clampY(
                ctx,
                FloatingLyricsOverlayViews.loadSavedY(ctx),
                root.height,
            )
            try {
                wm.addView(root, params)
                attached = true
            } catch (_: Exception) {
                attached = false
            }
        } else if (flagsChanged || contentChanged) {
            if (contentChanged) {
                root.requestLayout()
            }
            val clampedX = FloatingLyricsOverlayViews.clampX(ctx, params.x, root.width)
            val clampedY = FloatingLyricsOverlayViews.clampY(ctx, params.y, root.height)
            params.x = clampedX
            params.y = clampedY
            try {
                wm.updateViewLayout(root, params)
            } catch (_: Exception) {
            }
        }
        syncControlNotification(ctx)
    }

    private fun detachWindow(context: Context) {
        touchController?.cancelPendingSingleTap()
        mainHandler.removeCallbacks(hideStripRunnable)
        mainHandler.removeCallbacks(reclampRunnable)
        stripVisible = false
        overlayViews?.actionStripView?.visibility = View.GONE
        val root = overlayViews?.rootView
        if (attached && root != null) {
            val wm = context.getSystemService(Context.WINDOW_SERVICE) as? WindowManager
            try {
                wm?.removeViewImmediate(root)
            } catch (_: Exception) {
                try {
                    wm?.removeView(root)
                } catch (_: Exception) {
                }
            }
        }
        attached = false
    }

    private fun computeWindowFlags(): Int {
        var flags = WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
            WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN
        if (locked) {
            flags = flags or WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE
        }
        return flags
    }

    private fun ensureViews(context: Context) {
        if (overlayViews != null && layoutParams != null) return

        val views = FloatingLyricsOverlayViews.create(
            context = context,
            onLock = { pill -> lockOverlay(pill) },
            onToggleTranslation = {
                showTranslation = !showTranslation
                val contentChanged = bindContent(context)
                if (attached && contentChanged) {
                    requestOverlayRelayout(context)
                }
                scheduleStripAutoHide()
                emitToDart("translationChanged", mapOf("showTranslation" to showTranslation))
            },
            onResetPosition = {
                resetPosition(context)
                scheduleStripAutoHide()
            },
            onClose = {
                enabled = false
                reopenNotificationDismissed = false
                detachWindow(context)
                syncControlNotification(context)
                emitToDart("closed", null)
            },
        )

        val controller = FloatingLyricsTouchController(
            context = context,
            mainHandler = mainHandler,
            isLocked = { locked },
            isAttached = { attached },
            getRootView = { overlayViews?.rootView },
            getLayoutParams = { layoutParams },
            onToggleStrip = { setStripVisible(!stripVisible) },
            onTripleTapLock = { target -> lockOverlay(target) },
        )
        controller.install(views.pillView)
        views.rootView.addOnLayoutChangeListener { _, left, top, right, bottom, _, _, _, _ ->
            if (!attached) return@addOnLayoutChangeListener
            val newWidth = right - left
            val newHeight = bottom - top
            if (newWidth <= 0 || newHeight <= 0) return@addOnLayoutChangeListener
            val ctx = appContext ?: return@addOnLayoutChangeListener
            val params = layoutParams ?: return@addOnLayoutChangeListener
            val clampedX = FloatingLyricsOverlayViews.clampX(ctx, params.x, newWidth)
            val clampedY = FloatingLyricsOverlayViews.clampY(ctx, params.y, newHeight)
            if (clampedX != params.x || clampedY != params.y) {
                scheduleReclamp()
            }
        }

        overlayViews = views
        touchController = controller
        layoutParams = FloatingLyricsOverlayViews.createLayoutParams(context, computeWindowFlags())
    }

    private fun bindContent(context: Context): Boolean {
        val contentChanged = overlayViews?.bindContent(
            context = context,
            currentText = currentText,
            currentTranslation = currentTranslation,
            showTranslation = showTranslation,
            locked = locked,
        ) ?: false
        if (locked && stripVisible) {
            setStripVisible(false)
        }
        return contentChanged
    }

    private fun requestOverlayRelayout(context: Context) {
        if (!attached) return
        val root = overlayViews?.rootView ?: return
        val params = layoutParams ?: return
        root.requestLayout()
        val wm = context.getSystemService(Context.WINDOW_SERVICE) as? WindowManager ?: return
        try {
            wm.updateViewLayout(root, params)
        } catch (_: Exception) {
        }
    }

    private fun scheduleReclamp() {
        mainHandler.removeCallbacks(reclampRunnable)
        mainHandler.post(reclampRunnable)
    }

    private fun reclampAttachedWindow() {
        if (!attached) return
        val ctx = appContext ?: return
        val root = overlayViews?.rootView ?: return
        val params = layoutParams ?: return
        val width = root.width
        val height = root.height
        if (width <= 0 || height <= 0) return
        val clampedX = FloatingLyricsOverlayViews.clampX(ctx, params.x, width)
        val clampedY = FloatingLyricsOverlayViews.clampY(ctx, params.y, height)
        if (clampedX == params.x && clampedY == params.y) return
        params.x = clampedX
        params.y = clampedY
        val wm = ctx.getSystemService(Context.WINDOW_SERVICE) as? WindowManager ?: return
        try {
            wm.updateViewLayout(root, params)
        } catch (_: Exception) {
        }
    }

    private fun lockOverlay(hapticTarget: View?) {
        touchController?.cancelPendingSingleTap()
        val feedback = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            HapticFeedbackConstants.CONFIRM
        } else {
            HapticFeedbackConstants.LONG_PRESS
        }
        hapticTarget?.performHapticFeedback(feedback)
        locked = true
        setStripVisible(false)
        syncWindow()
        emitToDart("lockedChanged", mapOf("locked" to true))
    }

    private fun syncControlNotification(context: Context) {
        notifications.sync(
            context = context,
            attached = attached,
            locked = locked,
            enabled = enabled,
            playbackActive = playbackActive,
            appInForeground = appInForeground,
            canDrawOverlays = canDrawOverlays(context),
            reopenNotificationDismissed = reopenNotificationDismissed,
        )
    }

    private fun resetPosition(context: Context) {
        val defaultY = FloatingLyricsOverlayViews.defaultY(context)
        FloatingLyricsOverlayViews.savePosition(context, 0, defaultY)
        val params = layoutParams ?: return
        val root = overlayViews?.rootView ?: return
        params.x = 0
        params.y = FloatingLyricsOverlayViews.clampY(context, defaultY, root.height)
        if (attached) {
            val wm = context.getSystemService(Context.WINDOW_SERVICE) as? WindowManager
            try {
                wm?.updateViewLayout(root, params)
            } catch (_: Exception) {
            }
        }
    }

    private fun setStripVisible(visible: Boolean) {
        mainHandler.removeCallbacks(hideStripRunnable)
        stripVisible = visible && !locked
        val strip = overlayViews?.actionStripView
        val desiredVisibility = if (stripVisible) View.VISIBLE else View.GONE
        val visibilityChanged = strip != null && strip.visibility != desiredVisibility
        strip?.visibility = desiredVisibility
        if (visibilityChanged && attached) {
            appContext?.let { requestOverlayRelayout(it) }
        }
        if (stripVisible) {
            scheduleStripAutoHide()
        }
    }

    private fun scheduleStripAutoHide() {
        mainHandler.removeCallbacks(hideStripRunnable)
        mainHandler.postDelayed(hideStripRunnable, STRIP_AUTO_HIDE_MS)
    }

    private fun emitToDart(method: String, arguments: Any?) {
        runOnMain {
            try {
                channel?.invokeMethod(method, arguments)
            } catch (_: Exception) {
            }
        }
    }
}
