package net.guarnie.keelan.net

import android.util.Base64
import net.guarnie.keelan.data.CryptoPrefs
import net.guarnie.keelan.data.ServerConfig
import net.guarnie.keelan.data.VaultStore
import okhttp3.ConnectionPool
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.json.JSONObject
import java.io.ByteArrayInputStream
import java.net.InetSocketAddress
import java.security.KeyStore
import java.security.MessageDigest
import java.security.SecureRandom
import java.security.cert.CertificateException
import java.security.cert.CertificateFactory
import java.security.cert.X509Certificate
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.TimeUnit
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLSocket
import javax.net.ssl.TrustManagerFactory
import javax.net.ssl.X509TrustManager

/** Leaf certificate details fetched during short-PIN server probing before user confirmation. */
data class ProbedServerCert(
    val normalizedHost: String,
    val fingerprintHex: String,
    val verifyCode: String,
    val certDerBase64: String,
)

/** Credentials and network metadata returned after redeeming a single-use pairing PIN. */
data class PinExchangeResult(
    val token: String,
    val subnet: String,
    val fingerprintHex: String,
)

data class SelfPairInfo(
    val user: String,
    val pin: String,
    val expiresAt: String,
    val verifyCode: String,
    val host: String,
    val pairUri: String,
    val qrPngB64: String,
)

/** Canonical metadata for a single database on `keelan-server`. */
data class RemoteMeta(
    val id: String,
    val sha256: String,
    val size: Long,
    val updatedBy: String,
    val conflictsCount: Int,
)

/** Outcome of a conditional `PUT /v1/vaults/{id}` upload with `If-Match`. */
sealed class PutResult {
    data class Success(val meta: RemoteMeta) : PutResult()
    data class Conflict(val current: RemoteMeta) : PutResult()
}

/**
 * Play-Store-safe TLS 1.3 HTTP client.
 *
 * Uses a standard Java KeyStore + TrustManagerFactory pinned exclusively to the paired
 * Synology NAS X.509 certificate, together with OkHttp's default HostnameVerifier
 * (which validates the NAS IP/SAN). Zero custom TrustManagers or permissive HostnameVerifiers.
 */
class VaultApiClient(
    private val cfg: ServerConfig,
    connectTimeoutMs: Long = 800L,
    readTimeoutMs: Long = 5000L,
) {
    private val baseUrl = "https://${cfg.host.removePrefix("https://").removePrefix("http://").trimEnd('/')}"
    private val client: OkHttpClient = getOrCreateSharedClient(cfg.certDerBase64)
        .newBuilder()
        .connectTimeout(connectTimeoutMs, TimeUnit.MILLISECONDS)
        .readTimeout(readTimeoutMs, TimeUnit.MILLISECONDS)
        .writeTimeout(readTimeoutMs, TimeUnit.MILLISECONDS)
        .build()

    /** Performs an unauthenticated liveness check against `/v1/health`. */
    fun health(): Boolean {
        val req = Request.Builder().url("$baseUrl/v1/health").get().build()
        return runCatching {
            client.newCall(req).execute().use { it.isSuccessful }
        }.getOrDefault(false)
    }

    /**
     * Issues a fresh 5-minute single-use PIN and QR code (PNG base64) for the authenticated user.
     */
    fun pairSelf(): SelfPairInfo {
        val req = authBuilder("$baseUrl/v1/me/pair")
            .post("".toRequestBody("application/json".toMediaType()))
            .build()
        client.newCall(req).execute().use { resp ->
            val text = resp.body.string()
            if (!resp.isSuccessful) {
                val errMsg = runCatching { JSONObject(text).optString("error") }.getOrNull()
                    ?.ifBlank { null } ?: "HTTP ${resp.code}"
                error("Pair device failed: $errMsg")
            }
            val obj = JSONObject(text)
            return SelfPairInfo(
                user = obj.optString("user", ""),
                pin = obj.optString("pin", ""),
                expiresAt = obj.optString("expires_at", ""),
                verifyCode = obj.optString("verify_code", ""),
                host = obj.optString("host", ""),
                pairUri = obj.optString("pair_uri", ""),
                qrPngB64 = obj.optString("qr_png_b64", ""),
            )
        }
    }

    /** Returns all database IDs available on the server for the authenticated user. */
    fun listVaults(): List<String> {
        val req = authBuilder("$baseUrl/v1/vaults").get().build()
        client.newCall(req).execute().use { resp ->
            if (!resp.isSuccessful) error("listVaults failed: HTTP ${resp.code}")
            val arr = JSONObject(resp.body.string()).optJSONArray("vaults") ?: return emptyList()
            return buildList {
                for (i in 0 until arr.length()) {
                    val id = arr.getJSONObject(i).optString("id", "").trim()
                    if (id.isNotEmpty()) add(id)
                }
            }
        }
    }

    /** Fetches the server's current SHA-256 and metadata for [vaultId], or null on 404. */
    fun getMeta(vaultId: String): RemoteMeta? {
        val req = authBuilder("$baseUrl/v1/vaults/$vaultId/meta").get().build()
        client.newCall(req).execute().use { resp ->
            if (resp.code == 404) return null
            if (!resp.isSuccessful) error("getMeta failed: HTTP ${resp.code}")
            return parseMeta(JSONObject(resp.body.string()))
        }
    }

    fun downloadVault(vaultId: String): Pair<ByteArray, String>? {
        val req = authBuilder("$baseUrl/v1/vaults/$vaultId").get().build()
        client.newCall(req).execute().use { resp ->
            if (resp.code == 404) return null
            if (!resp.isSuccessful) error("download failed: HTTP ${resp.code}")
            val bytes = resp.body.bytes()
            val sha = resp.header("ETag")?.trim('"')?.ifBlank { null }
                ?: VaultStore.sha256Hex(bytes)
            return bytes to sha
        }
    }

    fun putVault(vaultId: String, data: ByteArray, ifMatch: String): PutResult {
        val req = authBuilder("$baseUrl/v1/vaults/$vaultId")
            .header("If-Match", ifMatch)
            .header("X-Device-Name", cfg.deviceName)
            .put(data.toRequestBody("application/octet-stream".toMediaType()))
            .build()

        client.newCall(req).execute().use { resp ->
            val bodyStr = resp.body.string()
            return when (resp.code) {
                200 -> PutResult.Success(parseMeta(JSONObject(bodyStr)))
                409 -> {
                    val currentObj = JSONObject(bodyStr).getJSONObject("current")
                    PutResult.Conflict(parseMeta(currentObj))
                }
                else -> error("putVault failed: HTTP ${resp.code} $bodyStr")
            }
        }
    }

    fun uploadConflict(vaultId: String, data: ByteArray): String {
        val req = authBuilder("$baseUrl/v1/vaults/$vaultId/conflicts")
            .header("X-Device-Name", cfg.deviceName)
            .post(data.toRequestBody("application/octet-stream".toMediaType()))
            .build()

        client.newCall(req).execute().use { resp ->
            val bodyStr = resp.body.string()
            if (!resp.isSuccessful) error("uploadConflict failed: HTTP ${resp.code}")
            return JSONObject(bodyStr).getString("name")
        }
    }

    private fun authBuilder(url: String): Request.Builder =
        Request.Builder()
            .url(url)
            .header("Authorization", "Bearer ${cfg.token}")

    private fun parseMeta(obj: JSONObject): RemoteMeta = RemoteMeta(
        id = obj.optString("id", cfg.primaryDatabase),
        sha256 = obj.getString("sha256"),
        size = obj.optLong("size", 0L),
        updatedBy = obj.optString("updated_by", "unknown"),
        conflictsCount = obj.optInt("conflicts_count", 0),
    )

    companion object {
        // Shared OkHttpClient cache keyed by certDerBase64: reuses TLS 1.3 sessions, dispatcher,
        // and a short 30s idle connection pool to minimize Wi-Fi radio & thread wakeups.
        private val SHARED_CLIENTS = ConcurrentHashMap<String, OkHttpClient>()

        private fun getOrCreateSharedClient(certDerBase64: String): OkHttpClient {
            require(certDerBase64.isNotBlank()) { "Server certificate missing: please re-pair" }
            return SHARED_CLIENTS.computeIfAbsent(certDerBase64) {
                buildPinnedClient(it, connectTimeoutMs = 700L, readTimeoutMs = 5000L)
            }
        }

        private fun buildPinnedClient(
            certDerBase64: String,
            connectTimeoutMs: Long,
            readTimeoutMs: Long,
        ): OkHttpClient {
            require(certDerBase64.isNotBlank()) { "Server certificate missing: please re-pair" }
            val derBytes = Base64.decode(certDerBase64, Base64.NO_WRAP)
            val cert = CertificateFactory.getInstance("X.509")
                .generateCertificate(ByteArrayInputStream(derBytes))

            val keyStore = KeyStore.getInstance(KeyStore.getDefaultType()).apply {
                load(null, null)
                setCertificateEntry("kp_server", cert)
            }

            val tmf = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm()).apply {
                init(keyStore)
            }
            val trustManager = tmf.trustManagers.filterIsInstance<X509TrustManager>().first()

            val sslContext = SSLContext.getInstance("TLSv1.3").apply {
                init(null, arrayOf(trustManager), SecureRandom())
            }

            return OkHttpClient.Builder()
                .sslSocketFactory(sslContext.socketFactory, trustManager)
                .connectionPool(ConnectionPool(1, 30, TimeUnit.SECONDS))
                .connectTimeout(connectTimeoutMs, TimeUnit.MILLISECONDS)
                .readTimeout(readTimeoutMs, TimeUnit.MILLISECONDS)
                .writeTimeout(readTimeoutMs, TimeUnit.MILLISECONDS)
                .build()
        }

        /**
         * Performs a TLS 1.3 handshake to capture the server's leaf certificate and SHA-256 fingerprint.
         * If expectedFingerprintHex is provided (compact QR), mismatches fail with CertificateException.
         * Used ONLY during one-time pairing before installing the cert into the standard KeyStore.
         */
        fun probeServerCertificate(
            rawHost: String,
            expectedFingerprintHex: String? = null,
            timeoutMs: Int = 3000,
        ): ProbedServerCert {
            val normalized = CryptoPrefs.normalizeHost(rawHost)
            val (host, port) = CryptoPrefs.splitHostPort(normalized)
            var capturedDer: ByteArray? = null
            var capturedFp = ""

            val expected = expectedFingerprintHex?.trim()?.lowercase()
            val pairingTm = object : X509TrustManager {
                override fun checkClientTrusted(chain: Array<out X509Certificate>?, authType: String?) {}
                override fun checkServerTrusted(chain: Array<out X509Certificate>?, authType: String?) {
                    val leaf = chain?.firstOrNull()
                        ?: throw CertificateException("Server presented no certificate")
                    leaf.checkValidity()
                    val der = leaf.encoded
                    val fp = MessageDigest.getInstance("SHA-256")
                        .digest(der)
                        .joinToString("") { "%02x".format(it) }
                    if (expected != null && fp != expected) {
                        throw CertificateException("Server certificate fingerprint mismatch")
                    }
                    capturedDer = der
                    capturedFp = fp
                }

                override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
            }

            val sslContext = SSLContext.getInstance("TLSv1.3").apply {
                init(null, arrayOf(pairingTm), SecureRandom())
            }
            val socket = sslContext.socketFactory.createSocket() as SSLSocket
            socket.use { s ->
                s.soTimeout = timeoutMs
                s.connect(InetSocketAddress(host, port), timeoutMs)
                s.startHandshake()
            }

            val der = capturedDer ?: error("Failed to retrieve server certificate")
            return ProbedServerCert(
                normalizedHost = normalized,
                fingerprintHex = capturedFp,
                verifyCode = CryptoPrefs.formatVerifyCode(capturedFp),
                certDerBase64 = Base64.encodeToString(der, Base64.NO_WRAP),
            )
        }

        /**
         * Registers a brand-new username on keelan-server over a strictly pinned TLS 1.3 connection.
         * Existing usernames are rejected with 409 Conflict.
         */
        fun registerUser(probed: ProbedServerCert, username: String): PinExchangeResult {
            val cli = buildPinnedClient(probed.certDerBase64, connectTimeoutMs = 2000L, readTimeoutMs = 5000L)
            val body = JSONObject().put("user", username.trim()).toString()
                .toRequestBody("application/json".toMediaType())
            val req = Request.Builder()
                .url("https://${probed.normalizedHost}/v1/register")
                .post(body)
                .build()

            cli.newCall(req).execute().use { resp ->
                val text = resp.body.string()
                if (!resp.isSuccessful) {
                    val errMsg = runCatching { JSONObject(text).optString("error") }.getOrNull()
                        ?.ifBlank { null } ?: "HTTP ${resp.code}"
                    error(errMsg)
                }
                val obj = JSONObject(text)
                return PinExchangeResult(
                    token = obj.getString("token"),
                    subnet = obj.optString("subnet", ""),
                    fingerprintHex = obj.optString("fingerprint", probed.fingerprintHex),
                )
            }
        }

        /**
         * Exchanges a short single-use PIN over a strictly pinned TLS 1.3 connection
         * (using standard KeyStore + TrustManagerFactory + OkHttp default HostnameVerifier).
         */
        fun exchangePin(probed: ProbedServerCert, pin: String): PinExchangeResult {
            val cli = buildPinnedClient(probed.certDerBase64, connectTimeoutMs = 2000L, readTimeoutMs = 5000L)
            val body = JSONObject().put("pin", pin.trim()).toString()
                .toRequestBody("application/json".toMediaType())
            val req = Request.Builder()
                .url("https://${probed.normalizedHost}/v1/pair/exchange")
                .post(body)
                .build()

            cli.newCall(req).execute().use { resp ->
                val text = resp.body.string()
                if (!resp.isSuccessful) {
                    val errMsg = runCatching { JSONObject(text).optString("error") }.getOrNull()
                        ?.ifBlank { null } ?: "HTTP ${resp.code}"
                    error("PIN exchange failed: $errMsg")
                }
                val obj = JSONObject(text)
                return PinExchangeResult(
                    token = obj.getString("token"),
                    subnet = obj.optString("subnet", ""),
                    fingerprintHex = obj.optString("fingerprint", probed.fingerprintHex),
                )
            }
        }
    }
}
