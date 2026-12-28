package net.guarnie.keesync.data

import android.content.Context
import android.net.Uri
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayInputStream
import java.security.KeyStore
import java.security.MessageDigest
import java.security.cert.CertificateFactory
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

data class ServerConfig(
    val host: String,
    val fingerprint: String,
    val certDerBase64: String,
    val token: String,
    val subnet: String,
    val databases: List<String>,
    val deviceName: String,
) {
    val primaryDatabase: String get() = databases.firstOrNull() ?: "main"
}

/**
 * Intermediate result from parsing a compact or legacy keesync://pair URI.
 * If certDerBase64 is empty (compact QR), the caller fetches & verifies the server cert against fingerprint.
 */
data class ParsedPairingUri(
    val host: String,
    val fingerprintHex: String,
    val certDerBase64: String,
    val token: String,
    val subnet: String,
)

/**
 * Hardware-backed Android Keystore (AES-256-GCM) credential store with multi-database support.
 */
class CryptoPrefs(context: Context) {

    private val prefs = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    fun saveConfig(cfg: ServerConfig) {
        val dbArray = JSONArray()
        cfg.databases.distinct().forEach { dbArray.put(it) }

        val json = JSONObject().apply {
            put("host", normalizeHost(cfg.host))
            put("fingerprint", cfg.fingerprint.lowercase())
            put("certDerBase64", cfg.certDerBase64)
            put("token", cfg.token)
            put("subnet", cfg.subnet)
            put("databases", dbArray)
            put("deviceName", cfg.deviceName)
        }.toString()
        val encrypted = encrypt(json.toByteArray(Charsets.UTF_8))
        prefs.edit().putString(KEY_CONFIG, encrypted).apply()
    }

    fun loadConfig(): ServerConfig? {
        val blob = prefs.getString(KEY_CONFIG, null) ?: return null
        return runCatching {
            val plain = decrypt(blob).toString(Charsets.UTF_8)
            val obj = JSONObject(plain)
            val dbs = buildList {
                val arr = obj.optJSONArray("databases")
                if (arr != null) {
                    for (i in 0 until arr.length()) {
                        val id = arr.optString(i).trim()
                        if (id.isNotEmpty()) add(id)
                    }
                }
            }

            ServerConfig(
                host = normalizeHost(obj.getString("host")),
                fingerprint = obj.getString("fingerprint"),
                certDerBase64 = obj.optString("certDerBase64", ""),
                token = obj.getString("token"),
                subnet = obj.optString("subnet", ""),
                databases = dbs.distinct(),
                deviceName = obj.optString("deviceName", android.os.Build.MODEL ?: "android"),
            )
        }.getOrNull()
    }

    fun clearConfig() {
        prefs.edit().remove(KEY_CONFIG).apply()
    }

    private fun getOrCreateKey(): SecretKey {
        val ks = KeyStore.getInstance(ANDROID_KEYSTORE).apply { load(null) }
        (ks.getKey(KEY_ALIAS, null) as? SecretKey)?.let { return it }

        val keyGen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, ANDROID_KEYSTORE)
        val spec = KeyGenParameterSpec.Builder(
            KEY_ALIAS,
            KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT,
        )
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .setKeySize(256)
            .build()
        keyGen.init(spec)
        return keyGen.generateKey()
    }

    private fun encrypt(plain: ByteArray): String {
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.ENCRYPT_MODE, getOrCreateKey())
        val iv = cipher.iv
        val ct = cipher.doFinal(plain)
        val combined = ByteArray(1 + iv.size + ct.size)
        combined[0] = iv.size.toByte()
        System.arraycopy(iv, 0, combined, 1, iv.size)
        System.arraycopy(ct, 0, combined, 1 + iv.size, ct.size)
        return Base64.encodeToString(combined, Base64.NO_WRAP)
    }

    private fun decrypt(encoded: String): ByteArray {
        val combined = Base64.decode(encoded, Base64.NO_WRAP)
        val ivLen = combined[0].toInt() and 0xFF
        val iv = combined.copyOfRange(1, 1 + ivLen)
        val ct = combined.copyOfRange(1 + ivLen, combined.size)
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.DECRYPT_MODE, getOrCreateKey(), GCMParameterSpec(128, iv))
        return cipher.doFinal(ct)
    }

    companion object {
        const val DEFAULT_PORT = 8443
        private const val ANDROID_KEYSTORE = "AndroidKeyStore"
        private const val KEY_ALIAS = "keesync_master_aes_gcm"
        private const val TRANSFORMATION = "AES/GCM/NoPadding"
        private const val PREFS_NAME = "keesync_secure"
        private const val KEY_CONFIG = "server_config_v2"
        private val VALID_DB_ID = Regex("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$")

        fun isValidDatabaseId(id: String): Boolean = VALID_DB_ID.matches(id.trim())

        /**
         * Normalizes a host input (IP, .local, .lan, bare hostname, optional port) to host:port
         * using 8443 as the default port.
         */
        fun normalizeHost(raw: String): String {
            val cleaned = raw.trim()
                .removePrefix("https://")
                .removePrefix("http://")
                .trimEnd('/')
            if (cleaned.isEmpty()) return ""
            // IPv6 bracketed with port: [::1]:8443
            if (cleaned.startsWith("[")) {
                return if (cleaned.contains("]:")) cleaned else "$cleaned:$DEFAULT_PORT"
            }
            val colonIdx = cleaned.lastIndexOf(':')
            return if (colonIdx > 0 && cleaned.substring(colonIdx + 1).all { it.isDigit() }) {
                cleaned
            } else {
                "$cleaned:$DEFAULT_PORT"
            }
        }

        fun splitHostPort(normalizedHost: String): Pair<String, Int> {
            val h = normalizeHost(normalizedHost)
            if (h.startsWith("[")) {
                val endBracket = h.indexOf(']')
                val host = h.substring(1, endBracket)
                val port = h.substring(endBracket + 2).toIntOrNull() ?: DEFAULT_PORT
                return host to port
            }
            val idx = h.lastIndexOf(':')
            val host = if (idx > 0) h.substring(0, idx) else h
            val port = if (idx > 0) h.substring(idx + 1).toIntOrNull() ?: DEFAULT_PORT else DEFAULT_PORT
            return host to port
        }

        fun formatVerifyCode(fpHex: String): String {
            val up = fpHex.uppercase()
            return if (up.length >= 8) "${up.substring(0, 4)}-${up.substring(4, 8)}" else up
        }

        fun parsePairingUri(raw: String): Result<ParsedPairingUri> = runCatching {
            val uri = Uri.parse(raw.trim())
            require(uri.scheme == "keesync" && uri.host == "pair") {
                "URI must start with keesync://pair?"
            }
            val hostRaw = (uri.getQueryParameter("h") ?: uri.getQueryParameter("host")).orEmpty().trim()
            val fpRaw = (uri.getQueryParameter("f") ?: uri.getQueryParameter("fp")).orEmpty().trim()
            val token = (uri.getQueryParameter("t") ?: uri.getQueryParameter("token")).orEmpty().trim()
            val subnet = (uri.getQueryParameter("s") ?: uri.getQueryParameter("subnet")).orEmpty().trim()
            val certParam = uri.getQueryParameter("cert").orEmpty().trim()

            val host = normalizeHost(hostRaw)
            require(host.isNotEmpty() && token.isNotEmpty()) {
                "Incomplete pairing URI (host and token required)"
            }

            var fpHex = decodeFingerprintToHex(fpRaw)
            var certB64 = ""
            if (certParam.isNotEmpty()) {
                val derBytes = Base64.decode(certParam, Base64.URL_SAFE or Base64.NO_PADDING or Base64.NO_WRAP)
                CertificateFactory.getInstance("X.509").generateCertificate(ByteArrayInputStream(derBytes))
                val computedFp = MessageDigest.getInstance("SHA-256")
                    .digest(derBytes)
                    .joinToString("") { "%02x".format(it) }
                if (fpHex.isNotEmpty()) {
                    require(fpHex == computedFp) { "Certificate fingerprint mismatch" }
                }
                fpHex = computedFp
                certB64 = Base64.encodeToString(derBytes, Base64.NO_WRAP)
            }

            require(fpHex.length == 64) { "Invalid certificate fingerprint in URI" }

            ParsedPairingUri(
                host = host,
                fingerprintHex = fpHex,
                certDerBase64 = certB64,
                token = token,
                subnet = subnet,
            )
        }

        private fun decodeFingerprintToHex(raw: String): String {
            if (raw.length == 64 && raw.all { it in '0'..'9' || it in 'a'..'f' || it in 'A'..'F' }) {
                return raw.lowercase()
            }
            if (raw.isNotEmpty()) {
                val decoded = runCatching {
                    Base64.decode(raw, Base64.URL_SAFE or Base64.NO_PADDING or Base64.NO_WRAP)
                }.getOrNull()
                if (decoded != null && decoded.size == 32) {
                    return decoded.joinToString("") { "%02x".format(it) }
                }
            }
            return ""
        }
    }
}
