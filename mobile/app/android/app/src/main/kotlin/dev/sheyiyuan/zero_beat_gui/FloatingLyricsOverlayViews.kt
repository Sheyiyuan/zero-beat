package dev.sheyiyuan.zero_beat_gui

import android.content.Context
import android.graphics.Color
import android.graphics.PixelFormat
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Build
import android.text.Layout
import android.text.TextUtils
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.WindowManager
import android.widget.LinearLayout
import android.widget.TextView
import kotlin.math.ceil
import kotlin.math.roundToInt

/**
 * [TextView] that shrinks its measured width to the widest wrapped line when
 * multi-line wrapping occurs, preventing 2-line pills from stretching to the
 * full screen width with empty horizontal margins.
 */
internal class TightWrapTextView(context: Context) : TextView(context) {
    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        super.onMeasure(widthMeasureSpec, heightMeasureSpec)
        if (MeasureSpec.getMode(widthMeasureSpec) == MeasureSpec.EXACTLY) return
        val textLayout = layout ?: return
        if (textLayout.lineCount <= 1) return

        var maxLineWidth = 0f
        for (i in 0 until textLayout.lineCount) {
            val lineWidth = textLayout.getLineWidth(i)
            if (lineWidth > maxLineWidth) {
                maxLineWidth = lineWidth
            }
        }

        val desiredWidth = (ceil(maxLineWidth).toInt() + compoundPaddingLeft + compoundPaddingRight)
            .coerceAtLeast(suggestedMinimumWidth)
            .coerceAtMost(measuredWidth)
        if (desiredWidth >= measuredWidth) return

        val originalLineCount = textLayout.lineCount
        val originalEllipsisCount = textLayout.getEllipsisCount(originalLineCount - 1)
        val exactWidthSpec = MeasureSpec.makeMeasureSpec(desiredWidth, MeasureSpec.EXACTLY)
        super.onMeasure(exactWidthSpec, heightMeasureSpec)

        val tightenedLayout = layout
        if (tightenedLayout != null &&
            (tightenedLayout.lineCount > originalLineCount ||
                (originalEllipsisCount == 0 &&
                    tightenedLayout.getEllipsisCount(tightenedLayout.lineCount - 1) > 0))
        ) {
            super.onMeasure(widthMeasureSpec, heightMeasureSpec)
        }
    }
}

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
    ): Boolean {
        val normalizedText = normalizeLyricLine(currentText)
        val normalizedTranslation = normalizeLyricLine(currentTranslation)
        val maxTextWidth = computeMaxTextWidth(context)

        val maxWidthChanged = primaryTextView.maxWidth != maxTextWidth ||
            translationTextView.maxWidth != maxTextWidth
        if (primaryTextView.maxWidth != maxTextWidth) {
            primaryTextView.maxWidth = maxTextWidth
        }
        if (translationTextView.maxWidth != maxTextWidth) {
            translationTextView.maxWidth = maxTextWidth
        }

        pillView.background = pillBackground(context, locked)

        val textChanged = primaryTextView.text?.toString() != normalizedText
        if (textChanged) {
            primaryTextView.text = normalizedText
        }

        val showTransLine = showTranslation && normalizedTranslation.isNotEmpty()
        val desiredTransVisibility = if (showTransLine) View.VISIBLE else View.GONE
        val desiredTransText = if (showTransLine) normalizedTranslation else ""
        val transChanged = translationTextView.visibility != desiredTransVisibility ||
            translationTextView.text?.toString() != desiredTransText
        translationTextView.apply {
            if (text?.toString() != desiredTransText) {
                text = desiredTransText
            }
            if (visibility != desiredTransVisibility) {
                visibility = desiredTransVisibility
            }
        }
        translationButton.apply {
            background = actionButtonBackground(context, highlighted = showTranslation)
            setTextColor(if (showTranslation) Color.WHITE else 0xCCFFFFFF.toInt())
        }
        return maxWidthChanged || textChanged || transChanged
    }

    companion object {
        private const val PREFS_NAME = "zero_beat_floating_lyrics"
        private const val KEY_X_PX = "overlay_x_px"
        private const val KEY_Y_PX = "overlay_y_px"
        private const val OUTER_HORIZONTAL_MARGIN_DP = 24
        private const val PILL_HORIZONTAL_PADDING_DP = 14
        private const val MIN_TEXT_WIDTH_DP = 160
        private const val DEFAULT_OVERLAY_WIDTH_DP = 160
        private const val DEFAULT_OVERLAY_HEIGHT_DP = 72
        private const val EDGE_MARGIN_X_DP = 8
        private const val MIN_TOP_MARGIN_DP = 12
        private const val BOTTOM_MARGIN_DP = 24
        private val WHITESPACE_RUN_REGEX = Regex("\\s+")

        fun normalizeLyricLine(raw: String?): String {
            if (raw.isNullOrBlank()) return ""
            return raw.trim().replace(WHITESPACE_RUN_REGEX, " ")
        }

        fun computeMaxTextWidth(context: Context): Int {
            val metrics = context.resources.displayMetrics
            return computeMaxTextWidthPx(metrics.widthPixels, metrics.density)
        }

        internal fun computeMaxTextWidthPx(screenWidthPx: Int, density: Float): Int {
            val outerMarginPx = dpPx(OUTER_HORIZONTAL_MARGIN_DP, density)
            val pillHorizontalPaddingPx = dpPx(PILL_HORIZONTAL_PADDING_DP * 2, density)
            val minWidthPx = dpPx(MIN_TEXT_WIDTH_DP, density)
            return (screenWidthPx - outerMarginPx - pillHorizontalPaddingPx).coerceAtLeast(minWidthPx)
        }

        fun create(
            context: Context,
            onLock: (View) -> Unit,
            onToggleTranslation: () -> Unit,
            onResetPosition: () -> Unit,
            onClose: () -> Unit,
        ): FloatingLyricsOverlayViews {
            val density = context.resources.displayMetrics.density
            val maxTextWidth = computeMaxTextWidth(context)

            val root = LinearLayout(context).apply {
                orientation = LinearLayout.VERTICAL
                gravity = Gravity.CENTER_HORIZONTAL
                clipChildren = false
                clipToPadding = false
            }

            val pill = LinearLayout(context).apply {
                orientation = LinearLayout.VERTICAL
                gravity = Gravity.CENTER_HORIZONTAL
                clipChildren = false
                clipToPadding = false
                setPadding(
                    dp(context, PILL_HORIZONTAL_PADDING_DP),
                    dp(context, 8),
                    dp(context, PILL_HORIZONTAL_PADDING_DP),
                    dp(context, 8),
                )
                elevation = 4f * density
            }

            val primary = TightWrapTextView(context).apply {
                setTextColor(Color.WHITE)
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 16f)
                typeface = Typeface.DEFAULT_BOLD
                gravity = Gravity.CENTER_HORIZONTAL
                maxLines = 2
                ellipsize = TextUtils.TruncateAt.END
                maxWidth = maxTextWidth
                includeFontPadding = false
                setLineSpacing(dp(context, 2).toFloat(), 1f)
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
                    breakStrategy = Layout.BREAK_STRATEGY_BALANCED
                    hyphenationFrequency = Layout.HYPHENATION_FREQUENCY_NONE
                }
                setShadowLayer(4f, 0f, 1.5f, 0xCC000000.toInt())
            }

            val translation = TightWrapTextView(context).apply {
                setTextColor(0xCCFFFFFF.toInt())
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                gravity = Gravity.CENTER_HORIZONTAL
                maxLines = 2
                ellipsize = TextUtils.TruncateAt.END
                maxWidth = maxTextWidth
                includeFontPadding = false
                setLineSpacing(dp(context, 2).toFloat(), 1f)
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
                    breakStrategy = Layout.BREAK_STRATEGY_BALANCED
                    hyphenationFrequency = Layout.HYPHENATION_FREQUENCY_NONE
                }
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
            return clampXPx(
                xPx = xPx,
                viewWidthPx = viewWidth,
                screenWidthPx = metrics.widthPixels,
                density = metrics.density,
            )
        }

        internal fun clampXPx(
            xPx: Int,
            viewWidthPx: Int,
            screenWidthPx: Int,
            density: Float,
        ): Int {
            val width = if (viewWidthPx > 0) viewWidthPx else dpPx(DEFAULT_OVERLAY_WIDTH_DP, density)
            val maxOffset = ((screenWidthPx - width) / 2 - dpPx(EDGE_MARGIN_X_DP, density)).coerceAtLeast(0)
            return xPx.coerceIn(-maxOffset, maxOffset)
        }

        fun clampY(context: Context, yPx: Int, viewHeight: Int): Int {
            val metrics = context.resources.displayMetrics
            return clampYPx(
                yPx = yPx,
                viewHeightPx = viewHeight,
                screenHeightPx = metrics.heightPixels,
                statusBarHeightPx = statusBarHeight(context),
                density = metrics.density,
            )
        }

        internal fun clampYPx(
            yPx: Int,
            viewHeightPx: Int,
            screenHeightPx: Int,
            statusBarHeightPx: Int,
            density: Float,
        ): Int {
            val minY = statusBarHeightPx.coerceAtLeast(dpPx(MIN_TOP_MARGIN_DP, density))
            val estimatedHeight = if (viewHeightPx > 0) viewHeightPx else dpPx(DEFAULT_OVERLAY_HEIGHT_DP, density)
            val maxY = (screenHeightPx - estimatedHeight - dpPx(BOTTOM_MARGIN_DP, density)).coerceAtLeast(minY)
            return yPx.coerceIn(minY, maxY)
        }

        private fun statusBarHeight(context: Context): Int {
            val resId = context.resources.getIdentifier("status_bar_height", "dimen", "android")
            return if (resId > 0) context.resources.getDimensionPixelSize(resId) else dp(context, 24)
        }

        fun dp(context: Context, value: Int): Int {
            return dpPx(value, context.resources.displayMetrics.density)
        }

        internal fun dpPx(value: Int, density: Float): Int {
            return (value * density).roundToInt()
        }
    }
}
