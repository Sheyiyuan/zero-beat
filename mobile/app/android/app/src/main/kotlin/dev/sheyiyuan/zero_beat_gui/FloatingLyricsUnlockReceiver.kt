package dev.sheyiyuan.zero_beat_gui

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent

/**
 * Handles silent desktop-lyrics notification taps/dismissals so the user can
 * unlock or quickly re-enable the floating lyrics overlay without bringing
 * MainActivity to the foreground.
 */
class FloatingLyricsUnlockReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        when (intent?.action) {
            FloatingLyricsOverlay.ACTION_UNLOCK_OVERLAY -> {
                FloatingLyricsOverlay.unlockFromNotification(context)
            }
            FloatingLyricsOverlay.ACTION_ENABLE_OVERLAY -> {
                FloatingLyricsOverlay.enableFromNotification(context)
            }
            FloatingLyricsOverlay.ACTION_DISMISS_REOPEN -> {
                FloatingLyricsOverlay.dismissReopenNotification(context)
            }
        }
    }
}
