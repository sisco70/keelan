package net.guarnie.keesync.sync

import android.content.Context
import net.guarnie.keesync.data.CryptoPrefs
import net.guarnie.keesync.data.SyncLogger
import net.guarnie.keesync.data.VaultStore
import net.guarnie.keesync.net.LanDetector
import net.guarnie.keesync.net.PutResult
import net.guarnie.keesync.net.VaultApiClient
import net.guarnie.keesync.provider.KpDocumentsProvider
import java.io.IOException

/** Result status of an Android database synchronization attempt. */
enum class SyncOutcome {
    NOT_CONFIGURED,
    OUTSIDE_LAN,
    UP_TO_DATE,
    PULLED,
    PUSHED,
    CONFLICT,
    ERROR,
}

/** Per-database outcome returned by [SyncEngine] to callers and UI snackbars. */
data class SyncReport(
    val databaseId: String = "",
    val outcome: SyncOutcome,
    val message: String = "",
)

/**
 * Coordinates zero-battery LAN-only compare-and-swap (CAS) synchronization between
 * the local [VaultStore] and `keesync-server`.
 */
class SyncEngine(private val context: Context) {

    private val prefs = CryptoPrefs(context)
    private val store = VaultStore(context)

    /**
     * Syncs all configured databases in one pass without an extra /v1/health round-trip.
     * Immediately returns OUTSIDE_LAN with zero packets and zero flash I/O if not on local Wi-Fi.
     */
    fun syncAll(quickReadTimeoutMs: Long = 4000L, silentOutsideLan: Boolean = false): List<SyncReport> {
        val cfg = prefs.loadConfig()
            ?: return listOf(SyncReport(outcome = SyncOutcome.NOT_CONFIGURED, message = "Not paired"))

        if (!LanDetector.isOnHomeLan(context, cfg.subnet)) {
            if (!silentOutsideLan) {
                SyncLogger.log(context, "INFO", "net", "Outside local network (skipped)")
            }
            return listOf(SyncReport(outcome = SyncOutcome.OUTSIDE_LAN, message = "Outside local network"))
        }

        val api = runCatching {
            VaultApiClient(cfg, connectTimeoutMs = 700L, readTimeoutMs = quickReadTimeoutMs)
        }.getOrElse { err ->
            SyncLogger.log(context, "ERR", "tls", err.message ?: "TLS client error")
            return listOf(SyncReport(outcome = SyncOutcome.ERROR, message = err.message ?: "TLS error"))
        }

        val reports = mutableListOf<SyncReport>()
        for (dbId in cfg.databases) {
            val report = syncSingleWithApi(api, dbId, silentOutsideLan)
            reports.add(report)
            // If server is unreachable on the first DB, abort remaining DBs immediately to save radio time.
            if (report.outcome == SyncOutcome.OUTSIDE_LAN) {
                break
            }
        }
        return reports
    }

    /**
     * Syncs a single database directly (single round-trip /meta check, no redundant /health probe).
     */
    fun syncOne(dbId: String, quickReadTimeoutMs: Long = 4000L): SyncReport {
        val cfg = prefs.loadConfig() ?: return SyncReport(dbId, SyncOutcome.NOT_CONFIGURED, "Not paired")

        if (!LanDetector.isOnHomeLan(context, cfg.subnet)) {
            return SyncReport(dbId, SyncOutcome.OUTSIDE_LAN, "Outside local network")
        }

        val api = runCatching {
            VaultApiClient(cfg, connectTimeoutMs = 700L, readTimeoutMs = quickReadTimeoutMs)
        }.getOrElse { err ->
            SyncLogger.log(context, "ERR", dbId, err.message ?: "TLS error")
            return SyncReport(dbId, SyncOutcome.ERROR, err.message ?: "TLS error")
        }

        return syncSingleWithApi(api, dbId, silentOutsideLan = false)
    }

    /** Queries the server for all database IDs belonging to the paired user. */
    fun discoverServerDatabases(): Result<List<String>> = runCatching {
        val cfg = prefs.loadConfig() ?: error("Not paired")
        require(LanDetector.isOnHomeLan(context, cfg.subnet)) { "Connect to local Wi-Fi first" }
        val api = VaultApiClient(cfg, connectTimeoutMs = 700L, readTimeoutMs = 3000L)
        api.listVaults()
    }

    private fun syncSingleWithApi(
        api: VaultApiClient,
        dbId: String,
        silentOutsideLan: Boolean,
    ): SyncReport = runCatching {
        val state = store.readState(dbId)
        val localBytes = store.readLocalBytes(dbId)
        val remoteMeta = api.getMeta(dbId)

        if (localBytes == null && remoteMeta == null) {
            return SyncReport(dbId, SyncOutcome.UP_TO_DATE, "No database yet")
        }

        if (localBytes == null) {
            val (bytes, sha) = api.downloadVault(dbId)
                ?: return SyncReport(dbId, SyncOutcome.ERROR, "Download failed")
            store.saveRemoteVault(dbId, bytes, sha)
            KpDocumentsProvider.notifyVaultChanged(context, dbId)
            SyncLogger.log(context, "INFO", dbId, "PULLED initial (${sha.take(8)})")
            return SyncReport(dbId, SyncOutcome.PULLED, "Downloaded from server")
        }

        if (remoteMeta == null) {
            return when (val res = api.putVault(dbId, localBytes, "*")) {
                is PutResult.Success -> {
                    store.markPushed(dbId, res.meta.sha256)
                    SyncLogger.log(context, "INFO", dbId, "PUSHED initial (${res.meta.sha256.take(8)})")
                    SyncReport(dbId, SyncOutcome.PUSHED, "Uploaded to server")
                }
                is PutResult.Conflict -> {
                    SyncLogger.log(context, "WARN", dbId, "Initial upload conflict")
                    SyncReport(dbId, SyncOutcome.CONFLICT, "Initial conflict")
                }
            }
        }

        val localHash = VaultStore.sha256Hex(localBytes)
        val remoteSha = remoteMeta.sha256

        if (localHash == remoteSha) {
            if (state.pendingPush || state.baseSha256 != localHash) {
                store.markPushed(dbId, localHash)
            }
            return SyncReport(dbId, SyncOutcome.UP_TO_DATE, "Up to date")
        }

        val localChanged = state.pendingPush || (state.baseSha256.isNotEmpty() && localHash != state.baseSha256)
        val remoteChanged = state.baseSha256.isEmpty() || remoteSha != state.baseSha256

        if (!localChanged && remoteChanged) {
            val (bytes, sha) = api.downloadVault(dbId)
                ?: return SyncReport(dbId, SyncOutcome.ERROR, "Download failed")
            store.saveRemoteVault(dbId, bytes, sha)
            KpDocumentsProvider.notifyVaultChanged(context, dbId)
            SyncLogger.log(context, "INFO", dbId, "PULLED (${sha.take(8)})")
            return SyncReport(dbId, SyncOutcome.PULLED, "Updated from server")
        }

        if (localChanged && !remoteChanged) {
            when (val res = api.putVault(dbId, localBytes, state.baseSha256.ifEmpty { "*" })) {
                is PutResult.Success -> {
                    store.markPushed(dbId, res.meta.sha256)
                    SyncLogger.log(context, "INFO", dbId, "PUSHED (${res.meta.sha256.take(8)})")
                    return SyncReport(dbId, SyncOutcome.PUSHED, "Pushed to server")
                }
                is PutResult.Conflict -> {
                    // Fall through to conflict upload below
                }
            }
        }

        val conflictName = api.uploadConflict(dbId, localBytes)
        store.markConflict(dbId, conflictName)
        val (canonBytes, canonSha) = api.downloadVault(dbId)
            ?: return SyncReport(dbId, SyncOutcome.CONFLICT, "Conflict saved: $conflictName")
        store.saveRemoteVault(dbId, canonBytes, canonSha)
        store.markConflict(dbId, conflictName)
        KpDocumentsProvider.notifyVaultChanged(context, dbId)
        ConflictNotifier.notifyConflict(context, conflictName)
        SyncLogger.log(context, "WARN", dbId, "CONFLICT saved as $conflictName")

        SyncReport(dbId, SyncOutcome.CONFLICT, "Conflict saved: $conflictName")
    }.getOrElse { err ->
        if (err is IOException) {
            // Connection timeout / host unreachable / TLS pin mismatch on foreign Wi-Fi -> treat as OUTSIDE_LAN.
            if (!silentOutsideLan) {
                SyncLogger.log(context, "INFO", "net", "Server unreachable on current Wi-Fi")
            }
            SyncReport(dbId, SyncOutcome.OUTSIDE_LAN, "Server unreachable on this Wi-Fi")
        } else {
            SyncLogger.log(context, "ERR", dbId, err.message ?: "Sync error")
            SyncReport(dbId, SyncOutcome.ERROR, err.message ?: "Sync error")
        }
    }
}
