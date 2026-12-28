package net.guarnie.keesync.sync

import android.Manifest
import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Context
import android.content.pm.PackageManager
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat

object ConflictNotifier {
    private const val CHANNEL_ID = "keesync_conflicts"
    private const val NOTIFICATION_ID = 409

    fun notifyConflict(context: Context, conflictName: String) {
        val nm = context.getSystemService(NotificationManager::class.java) ?: return
        val channel = NotificationChannel(
            CHANNEL_ID,
            "Database conflicts",
            NotificationManager.IMPORTANCE_HIGH,
        ).apply {
            description = "Alerts when concurrent database edits require a merge"
        }
        nm.createNotificationChannel(channel)

        if (ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS)
            != PackageManager.PERMISSION_GRANTED
        ) {
            return
        }

        val notif = NotificationCompat.Builder(context, CHANNEL_ID)
            .setSmallIcon(android.R.drawable.stat_notify_error)
            .setContentTitle("KeePass database conflict")
            .setContentText("Conflict copy saved on server ($conflictName). Run 'keesync resolve' on desktop.")
            .setStyle(
                NotificationCompat.BigTextStyle().bigText(
                    "Concurrent edits were detected on this device and the server. " +
                        "Your local copy was safely uploaded as $conflictName. " +
                        "Run 'keesync resolve' on your desktop (or use KeePassXC Merge) to combine changes."
                )
            )
            .setAutoCancel(true)
            .build()

        NotificationManagerCompat.from(context).notify(NOTIFICATION_ID, notif)
    }
}
