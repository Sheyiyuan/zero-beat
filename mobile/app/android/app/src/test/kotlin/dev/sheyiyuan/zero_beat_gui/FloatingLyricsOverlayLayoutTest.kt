package dev.sheyiyuan.zero_beat_gui

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class FloatingLyricsOverlayLayoutTest {
    @Test
    fun normalizeLyricLineCollapsesNewlinesTabsAndWhitespaceRuns() {
        assertEquals("", FloatingLyricsOverlayViews.normalizeLyricLine(null))
        assertEquals("", FloatingLyricsOverlayViews.normalizeLyricLine(""))
        assertEquals("", FloatingLyricsOverlayViews.normalizeLyricLine("  \r\n\t \n "))
        assertEquals(
            "Hello world from zero beat",
            FloatingLyricsOverlayViews.normalizeLyricLine("  Hello\r\n  world\t\tfrom\nzero   beat  "),
        )
        assertEquals(
            "夜空中最亮的星 能否听清",
            FloatingLyricsOverlayViews.normalizeLyricLine("夜空中最亮的星\r\n能否听清\r"),
        )
        assertEquals(
            "Single clean line",
            FloatingLyricsOverlayViews.normalizeLyricLine("Single clean line"),
        )
    }

    @Test
    fun computeMaxTextWidthAccountsForOuterMarginPillPaddingAndMinFloor() {
        // 1080px @ 3x: outer margin 24dp (72px) + pill horizontal padding 28dp (84px) = 156px
        val portraitWidth = FloatingLyricsOverlayViews.computeMaxTextWidthPx(
            screenWidthPx = 1080,
            density = 3.0f,
        )
        assertEquals(924, portraitWidth)
        assertTrue(
            "Max text width plus 28dp pill padding must leave at least 24dp outer safety margin",
            portraitWidth + FloatingLyricsOverlayViews.dpPx(28, 3.0f) <= 1080 - FloatingLyricsOverlayViews.dpPx(24, 3.0f),
        )

        // Landscape rotation: 2400px @ 3x -> 2400 - 72 - 84 = 2244px
        val landscapeWidth = FloatingLyricsOverlayViews.computeMaxTextWidthPx(
            screenWidthPx = 2400,
            density = 3.0f,
        )
        assertEquals(2244, landscapeWidth)
        assertTrue(landscapeWidth > portraitWidth)

        // Narrow split-screen window: coerced to at least 160dp (480px @ 3x)
        val narrowWidth = FloatingLyricsOverlayViews.computeMaxTextWidthPx(
            screenWidthPx = 400,
            density = 3.0f,
        )
        assertEquals(480, narrowWidth)
    }

    @Test
    fun clampXReclampsOffCenterOverlayWhenShortLineExpandsToWideTwoLineLyric() {
        val screenWidth = 1080
        val density = 3.0f // edge margin 8dp = 24px

        // Short 1-line overlay (300px wide): maxOffset = (1080 - 300) / 2 - 24 = 366px
        val shortClampedRight = FloatingLyricsOverlayViews.clampXPx(
            xPx = 320,
            viewWidthPx = 300,
            screenWidthPx = screenWidth,
            density = density,
        )
        assertEquals(320, shortClampedRight)

        // Wide 2-line lyric arrives (960px wide): maxOffset = (1080 - 960) / 2 - 24 = 36px
        val wideClampedRight = FloatingLyricsOverlayViews.clampXPx(
            xPx = shortClampedRight,
            viewWidthPx = 960,
            screenWidthPx = screenWidth,
            density = density,
        )
        assertEquals(36, wideClampedRight)

        // Symmetric check for negative (left-shifted) offset
        val wideClampedLeft = FloatingLyricsOverlayViews.clampXPx(
            xPx = -320,
            viewWidthPx = 960,
            screenWidthPx = screenWidth,
            density = density,
        )
        assertEquals(-36, wideClampedLeft)

        // Full-width or oversized view clamps cleanly to center (0)
        assertEquals(
            0,
            FloatingLyricsOverlayViews.clampXPx(
                xPx = 200,
                viewWidthPx = 1060,
                screenWidthPx = screenWidth,
                density = density,
            ),
        )

        // Unmeasured width (0) falls back to 160dp (480px @ 3x): maxOffset = (1080 - 480)/2 - 24 = 276
        assertEquals(
            276,
            FloatingLyricsOverlayViews.clampXPx(
                xPx = 500,
                viewWidthPx = 0,
                screenWidthPx = screenWidth,
                density = density,
            ),
        )

        // Idempotency guarantees OnLayoutChangeListener never oscillates
        assertEquals(
            wideClampedRight,
            FloatingLyricsOverlayViews.clampXPx(
                xPx = wideClampedRight,
                viewWidthPx = 960,
                screenWidthPx = screenWidth,
                density = density,
            ),
        )
    }

    @Test
    fun clampYPushesBottomPositionedOverlayUpWhenTwoLineLyricArrives() {
        val screenHeight = 2400
        val statusBarHeight = 108
        val density = 3.0f // bottom margin 24dp = 72px, min top 12dp = 36px

        // Short 1-line overlay (100px tall): maxY = 2400 - 100 - 72 = 2228
        val shortBottomY = FloatingLyricsOverlayViews.clampYPx(
            yPx = 2200,
            viewHeightPx = 100,
            screenHeightPx = screenHeight,
            statusBarHeightPx = statusBarHeight,
            density = density,
        )
        assertEquals(2200, shortBottomY)

        // Tall 2-line lyric + translation (260px tall): maxY = 2400 - 260 - 72 = 2068
        val tallBottomY = FloatingLyricsOverlayViews.clampYPx(
            yPx = shortBottomY,
            viewHeightPx = 260,
            screenHeightPx = screenHeight,
            statusBarHeightPx = statusBarHeight,
            density = density,
        )
        assertEquals(2068, tallBottomY)

        // Top bound respects statusBarHeight vs 12dp floor
        assertEquals(
            statusBarHeight,
            FloatingLyricsOverlayViews.clampYPx(
                yPx = 0,
                viewHeightPx = 260,
                screenHeightPx = screenHeight,
                statusBarHeightPx = statusBarHeight,
                density = density,
            ),
        )
        assertEquals(
            36,
            FloatingLyricsOverlayViews.clampYPx(
                yPx = 0,
                viewHeightPx = 260,
                screenHeightPx = screenHeight,
                statusBarHeightPx = 0,
                density = density,
            ),
        )

        // Idempotency guarantees OnLayoutChangeListener never oscillates
        assertEquals(
            tallBottomY,
            FloatingLyricsOverlayViews.clampYPx(
                yPx = tallBottomY,
                viewHeightPx = 260,
                screenHeightPx = screenHeight,
                statusBarHeightPx = statusBarHeight,
                density = density,
            ),
        )
    }
}
