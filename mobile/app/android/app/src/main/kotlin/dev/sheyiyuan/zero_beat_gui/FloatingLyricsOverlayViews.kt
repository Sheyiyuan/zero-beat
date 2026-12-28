package dev.sheyiyuan.zero_beat_gui

import android.content.Context
import android.graphics.Color
import android.graphics.PixelFormat
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Build
import android.text.TextUtils
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.WindowManager
import android.widget.LinearLayout
import android.widget.TextView
import kotlin.math.roundToInt

/**
 * View hierarchy, styling, and persisted screen position helpers for
 * [FloatingLyricsOverlay].
 */
internal class FloatingLyricsOverlayViews(
    val rootView: LinearLayout,
    val pillView: LinearLayout,
    val primaryTextView: TextView,
    val translationTextView: TextView,
    val actionStripView: LinearLayout,
    val translationButton: TextView,
) {
    fun bindContent(
        context: Context,
        currentText: String,
        currentTranslation: String,
        showTranslation: Boolean,
        locked: Boolean,
    ) {
        pillView.background = pillBackground(context, locked)
        primaryTextView.text = currentText
        val showTransLine = showTranslation && currentTranslation.isNotEmpty()
        translationTextView.apply {
            if (showTransLine) {
                text = currentTranslation
                visibility = View.VISIBLE
            } else {
                text = ""
                visibility = View.GONE
            }
        }
        translationButton.apply {
            background = actionButtonBackground(context, highlighted = showTranslation)
            setTextColor(if (showTranslation) Color.WHITE else 0xCCFFFFFF.toInt())
        }
    }

    companion object {
        private const val PREFS_NAME = "zero_beat_floating_lyrics"
        private const val KEY_X_PX = "overlay_x_px"
        private const val KEY_Y_PX = "overlay_y_px"

        fun create(
            context: Context,
            onLock: (View) -> Unit,
            onToggleTranslation: () -> Unit,
            onResetPosition: () -> Unit,
            onClose: () -> Unit,
        ): FloatingLyricsOverlayViews {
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

            val lockBtn = createActionButton(context, "锁定") { onLock(pill) }
            val transBtn = createActionButton(context, "译", onToggleTranslation)
            val resetBtn = createActionButton(context, "复位", onResetPosition)
            val closeBtn = createActionButton(context, "关闭", onClose)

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

            return FloatingLyricsOverlayViews(
                rootView = root,
                pillView = pill,
                primaryTextView = primary,
                translationTextView = translation,
                actionStripView = strip,
                translationButton = transBtn,
            )
        }

        fun createLayoutParams(context: Context, windowFlags: Int): WindowManager.LayoutParams {
            @Suppress("DEPRECATION")
            val windowType = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY
            } else {
                WindowManager.LayoutParams.TYPE_PHONE
            }

            return WindowManager.LayoutParams(
                WindowManager.LayoutParams.WRAP_CONTENT,
                WindowManager.LayoutParams.WRAP_CONTENT,
                windowType,
                windowFlags,
                PixelFormat.TRANSLUCENT,
            ).apply {
                gravity = Gravity.TOP or Gravity.CENTER_HORIZONTAL
                x = clampX(context, loadSavedX(context), 0)
                y = clampY(context, loadSavedY(context), 0)
            }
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

        private fun actionButtonBackground(
            context: Context,
            highlighted: Boolean,
        ): GradientDrawable {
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

        fun loadSavedX(context: Context): Int {
            val prefs = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            return prefs.getInt(KEY_X_PX, 0)
        }

        fun loadSavedY(context: Context): Int {
            val prefs = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            return prefs.getInt(KEY_Y_PX, defaultY(context))
        }

        fun defaultY(context: Context): Int = dp(context, 120)

        fun savePosition(context: Context, xPx: Int, yPx: Int) {
            context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                .edit()
                .putInt(KEY_X_PX, xPx)
                .putInt(KEY_Y_PX, yPx)
                .apply()
        }

        fun clampX(context: Context, xPx: Int, viewWidth: Int): Int {
            val metrics = context.resources.displayMetrics
            val width = if (viewWidth > 0) viewWidth else dp(context, 160)
            val maxOffset = ((metrics.widthPixels - width) / 2 - dp(context, 8)).coerceAtLeast(0)
            return xPx.coerceIn(-maxOffset, maxOffset)
        }

        fun clampY(context: Context, yPx: Int, viewHeight: Int): Int {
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

        fun dp(context: Context, value: Int): Int {
            return (value * context.resources.displayMetrics.density).roundToInt()
        }
    }
}
