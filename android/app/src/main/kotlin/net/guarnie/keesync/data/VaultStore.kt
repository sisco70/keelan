package net.guarnie.keesync.data

import android.content.Context
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.security.MessageDigest
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.locks.ReentrantLock
import kotlin.concurrent.withLock

data class VaultState(
    val baseSha256: String = "",
    val localSha256: String = "",
    val pendingPush: Boolean = false,
    val lastSyncMs: Long = 0L,
    val lastConflictName: String? = null,
)

/**
 * Manages local atomic storage of .kdbx databases inside app-private filesDir.
 */
class VaultStore(context: Context) {

    private val rootDir = File(context.filesDir, "vaults").apply { mkdirs() }
    private val stagingDir = File(context.filesDir, "staging").apply { mkdirs() }

    fun lockFor(dbId: String): ReentrantLock =
        LOCKS.computeIfAbsent(dbId) { ReentrantLock() }

    fun vaultDir(dbId: String): File = File(rootDir, dbId).apply { mkdirs() }
    fun vaultFile(dbId: String): File = File(vaultDir(dbId), "vault.kdbx")
    private fun stateFile(dbId: String): File = File(vaultDir(dbId), "state.json")

    fun createStagingFile(dbId: String): File {
        stagingDir.mkdirs()
        return File.createTempFile("stage-${dbId}-", ".kdbx", stagingDir)
    }

    fun readState(dbId: String): VaultState = lockFor(dbId).withLock {
        readStateLocked(dbId)
    }

    fun writeState(dbId: String, state: VaultState) = lockFor(dbId).withLock {
        writeStateLocked(dbId, state)
    }

    fun commitStagedWrite(dbId: String, stagedFile: File): Result<VaultState> =
        lockFor(dbId).withLock {
            runCatching {
                val bytes = stagedFile.readBytes()
                require(isValidKdbx(bytes)) { "Invalid or truncated KDBX file" }
                val newHash = sha256Hex(bytes)
                atomicWrite(vaultFile(dbId), bytes)

                val prev = readStateLocked(dbId)
                val next = prev.copy(
                    localSha256 = newHash,
                    pendingPush = (newHash != prev.baseSha256),
                )
                writeStateLocked(dbId, next)
                next
            }.also {
                stagedFile.delete()
            }
        }

    /**
     * Imports an external .kdbx byte array chosen by the user via SAF picker.
     */
    fun importBytes(dbId: String, bytes: ByteArray): Result<VaultState> =
        lockFor(dbId).withLock {
            runCatching {
                require(isValidKdbx(bytes)) { "Selected file is not a valid KeePass (.kdbx) database" }
                val newHash = sha256Hex(bytes)
                atomicWrite(vaultFile(dbId), bytes)

                val prev = readStateLocked(dbId)
                val next = prev.copy(
                    localSha256 = newHash,
                    pendingPush = (newHash != prev.baseSha256),
                    lastConflictName = null,
                )
                writeStateLocked(dbId, next)
                next
            }
        }

    fun saveRemoteVault(dbId: String, bytes: ByteArray, sha256: String): VaultState =
        lockFor(dbId).withLock {
            require(isValidKdbx(bytes)) { "Remote payload is not a valid KDBX" }
            atomicWrite(vaultFile(dbId), bytes)
            val prev = readStateLocked(dbId)
            val next = prev.copy(
                baseSha256 = sha256,
                localSha256 = sha256,
                pendingPush = false,
                lastSyncMs = System.currentTimeMillis(),
            )
            writeStateLocked(dbId, next)
            next
        }

    fun markPushed(dbId: String, newSha256: String): VaultState = lockFor(dbId).withLock {
        val prev = readStateLocked(dbId)
        val next = prev.copy(
            baseSha256 = newSha256,
            localSha256 = newSha256,
            pendingPush = false,
            lastSyncMs = System.currentTimeMillis(),
            lastConflictName = null,
        )
        writeStateLocked(dbId, next)
        next
    }

    fun markConflict(dbId: String, conflictName: String): VaultState = lockFor(dbId).withLock {
        val prev = readStateLocked(dbId)
        val next = prev.copy(lastConflictName = conflictName)
        writeStateLocked(dbId, next)
        next
    }

    fun readLocalBytes(dbId: String): ByteArray? = lockFor(dbId).withLock {
        val f = vaultFile(dbId)
        if (!f.exists()) null else f.readBytes()
    }

    fun deleteLocalDatabase(dbId: String) = lockFor(dbId).withLock {
        File(rootDir, dbId).deleteRecursively()
    }

    private fun readStateLocked(dbId: String): VaultState {
        val f = stateFile(dbId)
        if (!f.exists()) return VaultState()
        return runCatching {
            val obj = JSONObject(f.readText(Charsets.UTF_8))
            VaultState(
                baseSha256 = obj.optString("baseSha256", ""),
                localSha256 = obj.optString("localSha256", ""),
                pendingPush = obj.optBoolean("pendingPush", false),
                lastSyncMs = obj.optLong("lastSyncMs", 0L),
                lastConflictName = obj.optString("lastConflictName", "").ifBlank { null },
            )
        }.getOrDefault(VaultState())
    }

    private fun writeStateLocked(dbId: String, state: VaultState) {
        val obj = JSONObject().apply {
            put("baseSha256", state.baseSha256)
            put("localSha256", state.localSha256)
            put("pendingPush", state.pendingPush)
            put("lastSyncMs", state.lastSyncMs)
            put("lastConflictName", state.lastConflictName ?: "")
        }
        atomicWrite(stateFile(dbId), obj.toString().toByteArray(Charsets.UTF_8))
    }

    private fun atomicWrite(target: File, data: ByteArray) {
        target.parentFile?.mkdirs()
        val tmp = File(target.parentFile, ".${target.name}.tmp-${System.nanoTime()}")
        try {
            FileOutputStream(tmp).use { fos ->
                fos.write(data)
                fos.fd.sync()
            }
            if (!tmp.renameTo(target)) {
                throw IllegalStateException("Atomic rename failed for ${target.name}")
            }
        } finally {
            if (tmp.exists()) tmp.delete()
        }
    }

    companion object {
        private val LOCKS = ConcurrentHashMap<String, ReentrantLock>()
        private val KDBX_MAGIC = byteArrayOf(0x03, 0xD9.toByte(), 0xA2.toByte(), 0x9A.toByte())

        fun isValidKdbx(data: ByteArray): Boolean {
            if (data.size < 12) return false
            for (i in KDBX_MAGIC.indices) {
                if (data[i] != KDBX_MAGIC[i]) return false
            }
            return true
        }

        fun sha256Hex(data: ByteArray): String {
            val digest = MessageDigest.getInstance("SHA-256").digest(data)
            return digest.joinToString("") { "%02x".format(it) }
        }
    }
}
