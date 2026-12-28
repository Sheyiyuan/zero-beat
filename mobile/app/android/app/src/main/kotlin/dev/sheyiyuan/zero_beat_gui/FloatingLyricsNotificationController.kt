package dev.sheyiyuan.zero_beat_gui

import android.Manifest
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat

/**
 * Manages the silent status-bar control notification used to unlock or quickly
 * re-enable [FloatingLyricsOverlay].
 */
internal class FloatingLyricsNotificationController {
    private var postedNotificationMode = NOTIF_MODE_NONE

    fun markReopenDismissed() {
        if (postedNotificationMode == NOTIF_MODE_CLOSED) {
            postedNotificationMode = NOTIF_MODE_NONE
        }
    }

    fun sync(
        context: Context,
        attached: Boolean,
        locked: Boolean,
        enabled: Boolean,
        playbackActive: Boolean,
        appInForeground: Boolean,
        canDrawOverlays: Boolean,
        reopenNotificationDismissed: Boolean,
    ) {
        val desiredMode = when {
            attached && locked && enabled -> NOTIF_MODE_LOCKED
            !enabled &&
                playbackActive &&
                !appInForeground &&
                canDrawOverlays &&
                !reopenNotificationDismissed -> NOTIF_MODE_CLOSED
            else -> NOTIF_MODE_NONE
        }
        if (desiredMode == NOTIF_MODE_NONE) {
            cancel(context)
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
                action = FloatingLyricsOverlay.ACTION_UNLOCK_OVERLAY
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
                action = FloatingLyricsOverlay.ACTION_ENABLE_OVERLAY
            }
            val enablePending = PendingIntent.getBroadcast(
                context,
                UNLOCK_NOTIFICATION_ID + 1,
                enableIntent,
                pendingFlags,
            )
            val dismissIntent = Intent(context, FloatingLyricsUnlockReceiver::class.java).apply {
                action = FloatingLyricsOverlay.ACTION_DISMISS_REOPEN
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

    fun cancel(context: Context) {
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

    companion object {
        private const val LEGACY_UNLOCK_NOTIFICATION_CHANNEL_ID =
            "dev.sheyiyuan.zero_beat_gui.floating_lyrics_unlock"
        private const val UNLOCK_NOTIFICATION_CHANNEL_ID =
            "dev.sheyiyuan.zero_beat_gui.floating_lyrics_unlock_v2"
        private const val UNLOCK_NOTIFICATION_ID = 2048

        private const val NOTIF_MODE_NONE = 0
        private const val NOTIF_MODE_LOCKED = 1
        private const val NOTIF_MODE_CLOSED = 2
    }
}
