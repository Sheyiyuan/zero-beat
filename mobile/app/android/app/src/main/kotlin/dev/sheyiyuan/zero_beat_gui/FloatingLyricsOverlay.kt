package dev.sheyiyuan.zero_beat_gui

import android.Manifest
import android.app.Activity
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.graphics.PixelFormat
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.provider.Settings
import android.text.TextUtils
import android.util.TypedValue
import android.view.Gravity
import android.view.HapticFeedbackConstants
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.view.WindowManager
import android.widget.LinearLayout
import android.widget.TextView
import androidx.core.app.ActivityCompat
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import io.flutter.plugin.common.BinaryMessenger
import io.flutter.plugin.common.MethodChannel
import java.lang.ref.WeakReference
import kotlin.math.abs
import kotlin.math.roundToInt

/**
 * Pure native Android floating desktop lyrics overlay.
 *
 * Uses a single [WindowManager] view attached via [Context.getApplicationContext]
 * so it survives [MainActivity] backgrounding and recreation without spawning a
 * second Flutter engine or duplicating overlay windows.
 */
internal object FloatingLyricsOverlay {
    private const val CHANNEL_NAME = "zero_beat/floating_lyrics"
    private const val PREFS_NAME = "zero_beat_floating_lyrics"
    private const val KEY_X_PX = "overlay_x_px"
    private const val KEY_Y_PX = "overlay_y_px"
    private const val STRIP_AUTO_HIDE_MS = 4000L
    private const val SINGLE_TAP_DELAY_MS = 240L
    private const val MULTI_TAP_INTERVAL_MS = 500L
    private const val LEGACY_UNLOCK_NOTIFICATION_CHANNEL_ID =
        "dev.sheyiyuan.zero_beat_gui.floating_lyrics_unlock"
    private const val UNLOCK_NOTIFICATION_CHANNEL_ID =
        "dev.sheyiyuan.zero_beat_gui.floating_lyrics_unlock_v2"
    private const val UNLOCK_NOTIFICATION_ID = 2048
    private const val REQUEST_POST_NOTIFICATIONS = 7403
    const val ACTION_UNLOCK_OVERLAY =
        "dev.sheyiyuan.zero_beat_gui.action.UNLOCK_FLOATING_LYRICS"
    const val ACTION_ENABLE_OVERLAY =
        "dev.sheyiyuan.zero_beat_gui.action.ENABLE_FLOATING_LYRICS"
    const val ACTION_DISMISS_REOPEN =
        "dev.sheyiyuan.zero_beat_gui.action.DISMISS_REOPEN_FLOATING_LYRICS"

    private const val NOTIF_MODE_NONE = 0
    private const val NOTIF_MODE_LOCKED = 1
    private const val NOTIF_MODE_CLOSED = 2

    private val mainHandler = Handler(Looper.getMainLooper())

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

    private var rootView: LinearLayout? = null
    private var pillView: LinearLayout? = null
    private var primaryTextView: TextView? = null
    private var translationTextView: TextView? = null
    private var actionStripView: LinearLayout? = null
    private var translationButton: TextView? = null
    private var layoutParams: WindowManager.LayoutParams? = null
    private var attached = false
    private var stripVisible = false
    private var postedNotificationMode = NOTIF_MODE_NONE

    private val hideStripRunnable = Runnable {
        setStripVisible(false)
    }

    private var pendingSingleTap: Runnable? = null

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
            pillView?.performHapticFeedback(feedback)
            emitToDart("lockedChanged", mapOf("locked" to false))
        }
    }

    fun enableFromNotification(context: Context) {
        val ctx = context.applicationContext
        appContext = ctx
        runOnMain {
            if (!canDrawOverlays(ctx)) {
                cancelControlNotification(ctx)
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
            if (postedNotificationMode == NOTIF_MODE_CLOSED) {
                postedNotificationMode = NOTIF_MODE_NONE
            }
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
                    val nextText = call.argument<String>("text")?.trim().orEmpty()
                    val nextTranslation = call.argument<String>("translation")?.trim().orEmpty()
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
        bindContent(ctx)
        val root = rootView ?: return
        val params = layoutParams ?: return
        val desiredFlags = computeWindowFlags()
        val flagsChanged = params.flags != desiredFlags
        params.flags = desiredFlags
        if (!attached) {
            params.x = clampX(ctx, loadSavedX(ctx), root.width)
            params.y = clampY(ctx, loadSavedY(ctx), root.height)
            try {
                wm.addView(root, params)
                attached = true
            } catch (_: Exception) {
                attached = false
            }
        } else if (flagsChanged) {
            try {
                wm.updateViewLayout(root, params)
            } catch (_: Exception) {
            }
        }
        syncControlNotification(ctx)
    }

    private fun detachWindow(context: Context) {
        cancelPendingSingleTap()
        mainHandler.removeCallbacks(hideStripRunnable)
        stripVisible = false
        actionStripView?.visibility = View.GONE
        val root = rootView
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
        if (rootView != null && layoutParams != null) return

        val density = context.resources.displayMetrics.density
        val screenWidth = context.resources.displayMetrics.widthPixels
        val maxTextWidth = (screenWidth - dp(context, 56)).coerceAtLeast(dp(context, 180))

        val root = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            clipChildren = false
            clipToPadding = false
        }

        val pill = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(dp(context, 14), dp(context, 8), dp(context, 14), dp(context, 8))
            elevation = 4f * density
        }

        val primary = TextView(context).apply {
            setTextColor(Color.WHITE)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 16f)
            typeface = Typeface.DEFAULT_BOLD
            gravity = Gravity.CENTER_HORIZONTAL
            maxLines = 2
            ellipsize = TextUtils.TruncateAt.END
            maxWidth = maxTextWidth
            setShadowLayer(4f, 0f, 1.5f, 0xCC000000.toInt())
        }

        val translation = TextView(context).apply {
            setTextColor(0xCCFFFFFF.toInt())
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
            gravity = Gravity.CENTER_HORIZONTAL
            maxLines = 1
            ellipsize = TextUtils.TruncateAt.END
            maxWidth = maxTextWidth
            setShadowLayer(3f, 0f, 1f, 0xBB000000.toInt())
            visibility = View.GONE
        }
        val translationLp = LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.WRAP_CONTENT,
            LinearLayout.LayoutParams.WRAP_CONTENT,
        ).apply {
            topMargin = dp(context, 2)
        }
        pill.addView(primary)
        pill.addView(translation, translationLp)

        val strip = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(dp(context, 6), dp(context, 4), dp(context, 6), dp(context, 4))
            background = GradientDrawable().apply {
                shape = GradientDrawable.RECTANGLE
                cornerRadius = dp(context, 14).toFloat()
                setColor(0xE0141418.toInt())
                setStroke(dp(context, 1).coerceAtLeast(1), 0x33FFFFFF)
            }
            visibility = View.GONE
        }

        val lockBtn = createActionButton(context, "锁定") {
            lockOverlay(context, pill)
        }
        val transBtn = createActionButton(context, "译") {
            showTranslation = !showTranslation
            bindContent(context)
            scheduleStripAutoHide()
            emitToDart("translationChanged", mapOf("showTranslation" to showTranslation))
        }
        val resetBtn = createActionButton(context, "复位") {
            resetPosition(context)
            scheduleStripAutoHide()
        }
        val closeBtn = createActionButton(context, "关闭") {
            enabled = false
            reopenNotificationDismissed = false
            detachWindow(context)
            syncControlNotification(context)
            emitToDart("closed", null)
        }

        strip.addView(lockBtn)
        strip.addView(
            transBtn,
            LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.WRAP_CONTENT,
                LinearLayout.LayoutParams.WRAP_CONTENT,
            ).apply { marginStart = dp(context, 6) },
        )
        strip.addView(
            resetBtn,
            LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.WRAP_CONTENT,
                LinearLayout.LayoutParams.WRAP_CONTENT,
            ).apply { marginStart = dp(context, 6) },
        )
        strip.addView(
            closeBtn,
            LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.WRAP_CONTENT,
                LinearLayout.LayoutParams.WRAP_CONTENT,
            ).apply { marginStart = dp(context, 6) },
        )

        root.addView(pill)
        root.addView(
            strip,
            LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.WRAP_CONTENT,
                LinearLayout.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dp(context, 6) },
        )

        installDragAndTapHandler(context, pill)

        @Suppress("DEPRECATION")
        val windowType = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY
        } else {
            WindowManager.LayoutParams.TYPE_PHONE
        }

        val params = WindowManager.LayoutParams(
            WindowManager.LayoutParams.WRAP_CONTENT,
            WindowManager.LayoutParams.WRAP_CONTENT,
            windowType,
            computeWindowFlags(),
            PixelFormat.TRANSLUCENT,
        ).apply {
            gravity = Gravity.TOP or Gravity.CENTER_HORIZONTAL
            x = clampX(context, loadSavedX(context), 0)
            y = clampY(context, loadSavedY(context), 0)
        }

        rootView = root
        pillView = pill
        primaryTextView = primary
        translationTextView = translation
        actionStripView = strip
        translationButton = transBtn
        layoutParams = params
    }

    private fun createActionButton(
        context: Context,
        label: String,
        onClick: () -> Unit,
    ): TextView {
        return TextView(context).apply {
            text = label
            setTextColor(Color.WHITE)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            typeface = Typeface.DEFAULT_BOLD
            gravity = Gravity.CENTER
            setPadding(dp(context, 12), dp(context, 6), dp(context, 12), dp(context, 6))
            background = actionButtonBackground(context, highlighted = false)
            isClickable = true
            isFocusable = false
            setOnClickListener { onClick() }
        }
    }

    private fun actionButtonBackground(context: Context, highlighted: Boolean): GradientDrawable {
        return GradientDrawable().apply {
            shape = GradientDrawable.RECTANGLE
            cornerRadius = dp(context, 10).toFloat()
            setColor(if (highlighted) 0x4DFFFFFF else 0x1AFFFFFF)
        }
    }

    private fun pillBackground(context: Context, isLocked: Boolean): GradientDrawable {
        return GradientDrawable().apply {
            shape = GradientDrawable.RECTANGLE
            cornerRadius = dp(context, 16).toFloat()
            // Slightly more minimal/translucent in locked pass-through mode.
            setColor(if (isLocked) 0x8C141418.toInt() else 0xCC141418.toInt())
            setStroke(
                dp(context, 1).coerceAtLeast(1),
                if (isLocked) 0x1FFFFFFF else 0x33FFFFFF,
            )
        }
    }

    private fun bindContent(context: Context) {
        pillView?.background = pillBackground(context, locked)
        primaryTextView?.text = currentText
        val showTransLine = showTranslation && currentTranslation.isNotEmpty()
        translationTextView?.apply {
            if (showTransLine) {
                text = currentTranslation
                visibility = View.VISIBLE
            } else {
                text = ""
                visibility = View.GONE
            }
        }
        translationButton?.apply {
            background = actionButtonBackground(context, highlighted = showTranslation)
            setTextColor(if (showTranslation) Color.WHITE else 0xCCFFFFFF.toInt())
        }
        if (locked && stripVisible) {
            setStripVisible(false)
        }
    }

    private fun lockOverlay(context: Context, hapticTarget: View?) {
        cancelPendingSingleTap()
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

    private fun cancelPendingSingleTap() {
        pendingSingleTap?.let { mainHandler.removeCallbacks(it) }
        pendingSingleTap = null
    }

    private fun syncControlNotification(context: Context) {
        val desiredMode = when {
            attached && locked && enabled -> NOTIF_MODE_LOCKED
            !enabled &&
                playbackActive &&
                !appInForeground &&
                canDrawOverlays(context) &&
                !reopenNotificationDismissed -> NOTIF_MODE_CLOSED
            else -> NOTIF_MODE_NONE
        }
        if (desiredMode == NOTIF_MODE_NONE) {
            cancelControlNotification(context)
            return
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            ContextCompat.checkSelfPermission(
                context,
                Manifest.permission.POST_NOTIFICATIONS,
            ) != PackageManager.PERMISSION_GRANTED
        ) {
            postedNotificationMode = NOTIF_MODE_NONE
            return
        }
        if (postedNotificationMode == desiredMode) return
        ensureUnlockNotificationChannel(context)
        val pendingFlags = PendingIntent.FLAG_UPDATE_CURRENT or
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) PendingIntent.FLAG_IMMUTABLE else 0
        val builder = NotificationCompat.Builder(context, UNLOCK_NOTIFICATION_CHANNEL_ID)
            .setSmallIcon(R.mipmap.ic_launcher)
            .setSilent(true)
            .setOnlyAlertOnce(true)
            .setShowWhen(false)
            .setCategory(NotificationCompat.CATEGORY_STATUS)
            .setPriority(NotificationCompat.PRIORITY_DEFAULT)
            .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)

        if (desiredMode == NOTIF_MODE_LOCKED) {
            val unlockIntent = Intent(context, FloatingLyricsUnlockReceiver::class.java).apply {
                action = ACTION_UNLOCK_OVERLAY
            }
            val unlockPending = PendingIntent.getBroadcast(
                context,
                UNLOCK_NOTIFICATION_ID,
                unlockIntent,
                pendingFlags,
            )
            builder
                .setContentTitle("悬浮歌词已锁定")
                .setContentText("轻点此处解锁并拖动位置")
                .setOngoing(true)
                .setContentIntent(unlockPending)
        } else {
            val enableIntent = Intent(context, FloatingLyricsUnlockReceiver::class.java).apply {
                action = ACTION_ENABLE_OVERLAY
            }
            val enablePending = PendingIntent.getBroadcast(
                context,
                UNLOCK_NOTIFICATION_ID + 1,
                enableIntent,
                pendingFlags,
            )
            val dismissIntent = Intent(context, FloatingLyricsUnlockReceiver::class.java).apply {
                action = ACTION_DISMISS_REOPEN
            }
            val dismissPending = PendingIntent.getBroadcast(
                context,
                UNLOCK_NOTIFICATION_ID + 2,
                dismissIntent,
                pendingFlags,
            )
            builder
                .setContentTitle("悬浮歌词已关闭")
                .setContentText("轻点此处快速开启桌面歌词")
                .setOngoing(false)
                .setAutoCancel(true)
                .setContentIntent(enablePending)
                .setDeleteIntent(dismissPending)
        }

        try {
            NotificationManagerCompat.from(context).notify(UNLOCK_NOTIFICATION_ID, builder.build())
            postedNotificationMode = desiredMode
        } catch (_: SecurityException) {
            postedNotificationMode = NOTIF_MODE_NONE
            // POST_NOTIFICATIONS denied on Android 13+; Settings switch still works.
        }
    }

    private fun cancelControlNotification(context: Context) {
        if (postedNotificationMode == NOTIF_MODE_NONE) return
        postedNotificationMode = NOTIF_MODE_NONE
        try {
            NotificationManagerCompat.from(context).cancel(UNLOCK_NOTIFICATION_ID)
        } catch (_: Exception) {
        }
    }

    private fun ensureUnlockNotificationChannel(context: Context) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
        val nm = context.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager
            ?: return
        if (nm.getNotificationChannel(LEGACY_UNLOCK_NOTIFICATION_CHANNEL_ID) != null) {
            try {
                nm.deleteNotificationChannel(LEGACY_UNLOCK_NOTIFICATION_CHANNEL_ID)
            } catch (_: Exception) {
            }
        }
        if (nm.getNotificationChannel(UNLOCK_NOTIFICATION_CHANNEL_ID) != null) return
        // IMPORTANCE_DEFAULT with null sound & no vibration stays silent while
        // avoiding HyperOS/MIUI folding IMPORTANCE_LOW into "Unimportant notifications".
        val channel = NotificationChannel(
            UNLOCK_NOTIFICATION_CHANNEL_ID,
            "桌面歌词解锁",
            NotificationManager.IMPORTANCE_DEFAULT,
        ).apply {
            description = "桌面歌词锁定时提供通知栏一键解锁入口"
            setShowBadge(false)
            enableLights(false)
            enableVibration(false)
            setSound(null, null)
        }
        nm.createNotificationChannel(channel)
    }

    private fun installDragAndTapHandler(context: Context, target: View) {
        val touchSlop = ViewConfiguration.get(context).scaledTouchSlop
        val multiTapSlop = dp(context, 48)
        val centerSnapPx = dp(context, 14)
        var downRawX = 0f
        var downRawY = 0f
        var startX = 0
        var startY = 0
        var dragging = false
        var tapCount = 0
        var lastTapUpMs = 0L
        var lastTapX = 0f
        var lastTapY = 0f

        target.setOnTouchListener { _, event ->
            if (locked) return@setOnTouchListener false
            val params = layoutParams ?: return@setOnTouchListener false
            val root = rootView ?: return@setOnTouchListener false
            val wm = context.getSystemService(Context.WINDOW_SERVICE) as? WindowManager
                ?: return@setOnTouchListener false

            when (event.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    downRawX = event.rawX
                    downRawY = event.rawY
                    startX = params.x
                    startY = params.y
                    dragging = false
                    true
                }
                MotionEvent.ACTION_MOVE -> {
                    val dx = (event.rawX - downRawX).roundToInt()
                    val dy = (event.rawY - downRawY).roundToInt()
                    if (!dragging && (abs(dx) > touchSlop || abs(dy) > touchSlop)) {
                        dragging = true
                        tapCount = 0
                        cancelPendingSingleTap()
                    }
                    if (dragging) {
                        var nextX = clampX(context, startX + dx, root.width)
                        if (abs(nextX) <= centerSnapPx) nextX = 0
                        val nextY = clampY(context, startY + dy, root.height)
                        if (nextX != params.x || nextY != params.y) {
                            params.x = nextX
                            params.y = nextY
                            try {
                                wm.updateViewLayout(root, params)
                            } catch (_: Exception) {
                            }
                        }
                    }
                    true
                }
                MotionEvent.ACTION_UP -> {
                    if (dragging) {
                        savePosition(context, params.x, params.y)
                        tapCount = 0
                    } else {
                        val now = SystemClock.uptimeMillis()
                        val withinWindow = tapCount > 0 &&
                            (now - lastTapUpMs) <= MULTI_TAP_INTERVAL_MS &&
                            abs(event.rawX - lastTapX) <= multiTapSlop &&
                            abs(event.rawY - lastTapY) <= multiTapSlop
                        tapCount = if (withinWindow) tapCount + 1 else 1
                        lastTapUpMs = now
                        lastTapX = event.rawX
                        lastTapY = event.rawY
                        cancelPendingSingleTap()
                        when (tapCount) {
                            1 -> {
                                val runnable = Runnable {
                                    pendingSingleTap = null
                                    if (!locked && attached) {
                                        setStripVisible(!stripVisible)
                                    }
                                }
                                pendingSingleTap = runnable
                                mainHandler.postDelayed(runnable, SINGLE_TAP_DELAY_MS)
                            }
                            2 -> {
                                // Wait for a potential 3rd tap to lock without flashing the strip.
                            }
                            else -> {
                                tapCount = 0
                                lockOverlay(context, target)
                            }
                        }
                    }
                    dragging = false
                    true
                }
                MotionEvent.ACTION_CANCEL -> {
                    if (dragging) {
                        savePosition(context, params.x, params.y)
                    }
                    tapCount = 0
                    cancelPendingSingleTap()
                    dragging = false
                    true
                }
                else -> false
            }
        }
    }

    private fun resetPosition(context: Context) {
        val defaultY = dp(context, 120)
        savePosition(context, 0, defaultY)
        val params = layoutParams ?: return
        val root = rootView ?: return
        params.x = 0
        params.y = clampY(context, defaultY, root.height)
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
        actionStripView?.visibility = if (stripVisible) View.VISIBLE else View.GONE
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

    private fun loadSavedX(context: Context): Int {
        val prefs = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        return prefs.getInt(KEY_X_PX, 0)
    }

    private fun loadSavedY(context: Context): Int {
        val prefs = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        val defaultY = dp(context, 120)
        return prefs.getInt(KEY_Y_PX, defaultY)
    }

    private fun savePosition(context: Context, xPx: Int, yPx: Int) {
        context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            .edit()
            .putInt(KEY_X_PX, xPx)
            .putInt(KEY_Y_PX, yPx)
            .apply()
    }

    private fun clampX(context: Context, xPx: Int, viewWidth: Int): Int {
        val metrics = context.resources.displayMetrics
        val width = if (viewWidth > 0) viewWidth else dp(context, 160)
        val maxOffset = ((metrics.widthPixels - width) / 2 - dp(context, 8)).coerceAtLeast(0)
        return xPx.coerceIn(-maxOffset, maxOffset)
    }

    private fun clampY(context: Context, yPx: Int, viewHeight: Int): Int {
        val metrics = context.resources.displayMetrics
        val minY = statusBarHeight(context).coerceAtLeast(dp(context, 12))
        val estimatedHeight = if (viewHeight > 0) viewHeight else dp(context, 72)
        val maxY = (metrics.heightPixels - estimatedHeight - dp(context, 24)).coerceAtLeast(minY)
        return yPx.coerceIn(minY, maxY)
    }

    private fun statusBarHeight(context: Context): Int {
        val resId = context.resources.getIdentifier("status_bar_height", "dimen", "android")
        return if (resId > 0) context.resources.getDimensionPixelSize(resId) else dp(context, 24)
    }

    private fun dp(context: Context, value: Int): Int {
        return (value * context.resources.displayMetrics.density).roundToInt()
    }
}
