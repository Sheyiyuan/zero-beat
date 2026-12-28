package dev.sheyiyuan.zero_beat_gui

import android.content.Context
import android.os.Handler
import android.os.SystemClock
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.view.WindowManager
import kotlin.math.abs
import kotlin.math.roundToInt

/**
 * Handles dragging, center-snapping, single-tap strip toggling, and triple-tap
 * locking for the floating lyrics pill.
 */
internal class FloatingLyricsTouchController(
    private val context: Context,
    private val mainHandler: Handler,
    private val isLocked: () -> Boolean,
    private val isAttached: () -> Boolean,
    private val getRootView: () -> View?,
    private val getLayoutParams: () -> WindowManager.LayoutParams?,
    private val onToggleStrip: () -> Unit,
    private val onTripleTapLock: (View) -> Unit,
) {
    private var pendingSingleTap: Runnable? = null

    fun cancelPendingSingleTap() {
        pendingSingleTap?.let { mainHandler.removeCallbacks(it) }
        pendingSingleTap = null
    }

    fun install(target: View) {
        val touchSlop = ViewConfiguration.get(context).scaledTouchSlop
        val multiTapSlop = FloatingLyricsOverlayViews.dp(context, 48)
        val centerSnapPx = FloatingLyricsOverlayViews.dp(context, 14)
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
            if (isLocked()) return@setOnTouchListener false
            val params = getLayoutParams() ?: return@setOnTouchListener false
            val root = getRootView() ?: return@setOnTouchListener false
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
                        var nextX = FloatingLyricsOverlayViews.clampX(context, startX + dx, root.width)
                        if (abs(nextX) <= centerSnapPx) nextX = 0
                        val nextY = FloatingLyricsOverlayViews.clampY(context, startY + dy, root.height)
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
                        FloatingLyricsOverlayViews.savePosition(context, params.x, params.y)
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
                                    if (!isLocked() && isAttached()) {
                                        onToggleStrip()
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
                                onTripleTapLock(target)
                            }
                        }
                    }
                    dragging = false
                    true
                }
                MotionEvent.ACTION_CANCEL -> {
                    if (dragging) {
                        FloatingLyricsOverlayViews.savePosition(context, params.x, params.y)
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

    companion object {
        private const val SINGLE_TAP_DELAY_MS = 240L
        private const val MULTI_TAP_INTERVAL_MS = 500L
    }
}
