package net.guarnie.keesync.provider

import android.content.Context
import android.database.Cursor
import android.database.MatrixCursor
import android.net.Uri
import android.os.CancellationSignal
import android.os.Handler
import android.os.HandlerThread
import android.os.ParcelFileDescriptor
import android.provider.DocumentsContract
import android.provider.DocumentsContract.Document
import android.provider.DocumentsContract.Root
import android.provider.DocumentsProvider
import net.guarnie.keesync.data.CryptoPrefs
import net.guarnie.keesync.data.SyncLogger
import net.guarnie.keesync.data.VaultStore
import net.guarnie.keesync.net.LanDetector
import net.guarnie.keesync.sync.SyncEngine
import net.guarnie.keesync.sync.SyncOutcome
import net.guarnie.keesync.sync.SyncWorker
import java.io.FileNotFoundException
import kotlin.concurrent.withLock

/**
 * Custom SAF DocumentsProvider exposing all configured databases with permanent, immutable URIs:
 *   content://net.guarnie.keesync.documents/document/<dbId>.kdbx
 */
class KpDocumentsProvider : DocumentsProvider() {

    private lateinit var store: VaultStore
    private lateinit var prefs: CryptoPrefs

    // Started lazily only on the first write so read-only KeePassDX opens spawn zero background threads.
    private val ioHandler: Handler by lazy {
        val thread = HandlerThread("kp-saf-io").apply { start() }
        Handler(thread.looper)
    }

    override fun onCreate(): Boolean {
        val ctx = context ?: return false
        store = VaultStore(ctx)
        prefs = CryptoPrefs(ctx)
        return true
    }

    override fun queryRoots(projection: Array<out String>?): Cursor {
        val cols = projection ?: DEFAULT_ROOT_PROJECTION
        val cursor = MatrixCursor(cols)
        val cfg = prefs.loadConfig() ?: return cursor

        cursor.newRow().apply {
            add(Root.COLUMN_ROOT_ID, ROOT_ID)
            add(Root.COLUMN_DOCUMENT_ID, ROOT_DOC_ID)
            add(Root.COLUMN_TITLE, "KeeSync")
            add(Root.COLUMN_SUMMARY, "${cfg.databases.size} database(s)")
            add(Root.COLUMN_FLAGS, Root.FLAG_LOCAL_ONLY)
            add(Root.COLUMN_ICON, android.R.drawable.ic_lock_lock)
            add(Root.COLUMN_MIME_TYPES, "application/octet-stream\n*/*")
        }
        return cursor
    }

    override fun queryDocument(documentId: String, projection: Array<out String>?): Cursor {
        val cols = projection ?: DEFAULT_DOCUMENT_PROJECTION
        val cursor = MatrixCursor(cols)

        if (documentId == ROOT_DOC_ID) {
            cursor.newRow().apply {
                add(Document.COLUMN_DOCUMENT_ID, ROOT_DOC_ID)
                add(Document.COLUMN_DISPLAY_NAME, "KeeSync")
                add(Document.COLUMN_MIME_TYPE, Document.MIME_TYPE_DIR)
                add(Document.COLUMN_FLAGS, 0)
                add(Document.COLUMN_SIZE, 0L)
                add(Document.COLUMN_LAST_MODIFIED, System.currentTimeMillis())
            }
            return cursor
        }

        val dbId = parseVaultId(documentId)
        store.lockFor(dbId).withLock {
            includeVaultRow(cursor, dbId)
        }
        return cursor
    }

    override fun queryChildDocuments(
        parentDocumentId: String,
        projection: Array<out String>?,
        sortOrder: String?,
    ): Cursor {
        val cols = projection ?: DEFAULT_DOCUMENT_PROJECTION
        val cursor = MatrixCursor(cols)
        val cfg = prefs.loadConfig() ?: return cursor

        if (parentDocumentId == ROOT_DOC_ID) {
            for (dbId in cfg.databases) {
                store.lockFor(dbId).withLock {
                    if (store.vaultFile(dbId).exists()) {
                        includeVaultRow(cursor, dbId)
                    }
                }
            }
        }
        return cursor
    }

    override fun openDocument(
        documentId: String,
        mode: String,
        signal: CancellationSignal?,
    ): ParcelFileDescriptor {
        val ctx = context ?: throw FileNotFoundException("Context unavailable")
        val dbId = parseVaultId(documentId)
        val isWrite = mode.contains("w")

        if (!isWrite) {
            val cfg = prefs.loadConfig()
            if (cfg != null && LanDetector.isOnHomeLan(ctx, cfg.subnet) && signal?.isCanceled != true) {
                SyncEngine(ctx).syncOne(dbId, quickReadTimeoutMs = 1500L)
            }

            return store.lockFor(dbId).withLock {
                val file = store.vaultFile(dbId)
                if (!file.exists()) {
                    throw FileNotFoundException("Database $dbId not synced locally yet")
                }
                ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY)
            }
        }

        val stagingFile = store.createStagingFile(dbId)
        val pfdMode = ParcelFileDescriptor.parseMode(mode)

        return ParcelFileDescriptor.open(stagingFile, pfdMode, ioHandler) { err ->
            if (err != null) {
                stagingFile.delete()
                SyncLogger.log(ctx, "ERR", dbId, "Write stream error: ${err.message}")
                return@open
            }
            val commitRes = store.commitStagedWrite(dbId, stagingFile)
            if (commitRes.isSuccess) {
                notifyVaultChanged(ctx, dbId)
                val cfg = prefs.loadConfig()
                if (cfg != null && LanDetector.isOnHomeLan(ctx, cfg.subnet)) {
                    val report = SyncEngine(ctx).syncOne(dbId)
                    if (report.outcome == SyncOutcome.OUTSIDE_LAN || report.outcome == SyncOutcome.ERROR) {
                        SyncWorker.scheduleOnWifi(ctx)
                    }
                } else {
                    SyncLogger.log(ctx, "INFO", dbId, "Saved offline; queued Wi-Fi push")
                    SyncWorker.scheduleOnWifi(ctx)
                }
            } else {
                SyncLogger.log(ctx, "ERR", dbId, commitRes.exceptionOrNull()?.message ?: "Invalid write rejected")
            }
        }
    }

    private fun includeVaultRow(cursor: MatrixCursor, dbId: String) {
        val file = store.vaultFile(dbId)
        cursor.newRow().apply {
            add(Document.COLUMN_DOCUMENT_ID, documentIdFor(dbId))
            add(Document.COLUMN_DISPLAY_NAME, "$dbId.kdbx")
            add(Document.COLUMN_MIME_TYPE, "application/octet-stream")
            add(Document.COLUMN_FLAGS, Document.FLAG_SUPPORTS_WRITE)
            add(Document.COLUMN_SIZE, if (file.exists()) file.length() else 0L)
            add(Document.COLUMN_LAST_MODIFIED, if (file.exists()) file.lastModified() else 0L)
        }
    }

    private fun parseVaultId(documentId: String): String {
        if (!documentId.endsWith(DB_SUFFIX) || documentId.length <= DB_SUFFIX.length) {
            throw FileNotFoundException("Unknown documentId: $documentId")
        }
        return documentId.removeSuffix(DB_SUFFIX)
    }

    companion object {
        const val AUTHORITY = "net.guarnie.keesync.documents"
        private const val ROOT_ID = "keesync_root"
        private const val ROOT_DOC_ID = "root"
        private const val DB_SUFFIX = ".kdbx"

        fun documentIdFor(dbId: String): String = "$dbId$DB_SUFFIX"

        fun documentUriFor(dbId: String): Uri =
            DocumentsContract.buildDocumentUri(AUTHORITY, documentIdFor(dbId))

        fun notifyVaultChanged(context: Context, dbId: String) {
            context.contentResolver.notifyChange(documentUriFor(dbId), null)
            context.contentResolver.notifyChange(
                DocumentsContract.buildChildDocumentsUri(AUTHORITY, ROOT_DOC_ID),
                null,
            )
        }

        private val DEFAULT_ROOT_PROJECTION = arrayOf(
            Root.COLUMN_ROOT_ID,
            Root.COLUMN_DOCUMENT_ID,
            Root.COLUMN_TITLE,
            Root.COLUMN_SUMMARY,
            Root.COLUMN_FLAGS,
            Root.COLUMN_ICON,
            Root.COLUMN_MIME_TYPES,
        )

        private val DEFAULT_DOCUMENT_PROJECTION = arrayOf(
            Document.COLUMN_DOCUMENT_ID,
            Document.COLUMN_DISPLAY_NAME,
            Document.COLUMN_MIME_TYPE,
            Document.COLUMN_FLAGS,
            Document.COLUMN_SIZE,
            Document.COLUMN_LAST_MODIFIED,
        )
    }
}
