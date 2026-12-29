package net.guarnie.keesync.data

import android.content.Context
import java.io.File
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

/**
 * Lightweight persistent ring-buffer log (last 100 entries) stored in app-private filesDir.
 * Displayed only on user demand via the Logs button.
 */
object SyncLogger {
    private const val FILE_NAME = "sync.log"
    private const val MAX_LINES = 100
    private val lock = Any()
    private val formatter = DateTimeFormatter.ofPattern("MM-dd HH:mm:ss")
        .withZone(ZoneId.systemDefault())

    fun log(context: Context, level: String, tag: String, message: String) {
        val ts = formatter.format(Instant.now())
        val entry = "$ts [$level] $tag: $message"
        synchronized(lock) {
            try {
                val file = File(context.filesDir, FILE_NAME)
                val existing = if (file.exists()) file.readLines() else emptyList()
                val updated = (existing + entry).takeLast(MAX_LINES)
                file.writeText(updated.joinToString("\n") + "\n")
            } catch (_: Exception) {
            }
        }
    }

    fun readLines(context: Context): List<String> = synchronized(lock) {
        val file = File(context.filesDir, FILE_NAME)
        if (!file.exists()) emptyList() else runCatching { file.readLines() }.getOrDefault(emptyList())
    }

    fun clear(context: Context) {
        synchronized(lock) {
            try {
                File(context.filesDir, FILE_NAME).delete()
            } catch (_: Exception) {
            }
        }
    }
}
