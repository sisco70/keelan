package net.guarnie.keelan.ui

import android.Manifest
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.BitmapFactory
import android.net.Uri
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.util.Base64
import androidx.core.content.ContextCompat
import androidx.activity.ComponentActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.FilterQuality
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ElevatedCard
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedCard
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.dynamicDarkColorScheme
import androidx.compose.material3.dynamicLightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import net.guarnie.keelan.data.CryptoPrefs
import net.guarnie.keelan.data.ServerConfig
import net.guarnie.keelan.data.SyncLogger
import net.guarnie.keelan.data.VaultState
import net.guarnie.keelan.data.VaultStore
import net.guarnie.keelan.net.LanDetector
import net.guarnie.keelan.net.ProbedServerCert
import net.guarnie.keelan.net.SelfPairInfo
import net.guarnie.keelan.net.VaultApiClient
import net.guarnie.keelan.provider.KpDocumentsProvider
import net.guarnie.keelan.sync.SyncEngine
import net.guarnie.keelan.sync.SyncOutcome
import net.guarnie.keelan.sync.SyncWorker
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

private enum class ServerReachability {
    OFFLINE,
    CHECKING,
    REACHABLE,
    UNREACHABLE,
}

private val KpBrandGreenDark = Color(0xFF6CAC4D)
private val KpBrandGreenLight = Color(0xFF2E7D32)

// Android 17 (API 37) Local Network Protection permission required for apps targeting SDK 37+.
private const val PERMISSION_LOCAL_NETWORK = "android.permission.ACCESS_LOCAL_NETWORK"

private fun hasLocalNetworkPermission(context: Context): Boolean {
    if (Build.VERSION.SDK_INT < 37) return true
    return ContextCompat.checkSelfPermission(context, PERMISSION_LOCAL_NETWORK) ==
        PackageManager.PERMISSION_GRANTED
}

/**
 * Main Material 3 Compose activity for KeeLan Android.
 * Handles pairing (QR deep-link URI or short PIN), multi-database status, manual sync,
 * and .kdbx import/export.
 */
class MainActivity : ComponentActivity() {
    private val incomingPairUri = mutableStateOf<String?>(null)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        handlePairingIntent(intent)
        enableEdgeToEdge()
        setContent {
            val systemDark = isSystemInDarkTheme()
            val colorScheme = if (systemDark) {
                dynamicDarkColorScheme(this)
            } else {
                dynamicLightColorScheme(this)
            }

            MaterialTheme(colorScheme = colorScheme) {
                KeeLanScreen(
                    incomingUri = incomingPairUri.value,
                    brandTitleColor = if (systemDark) KpBrandGreenDark else KpBrandGreenLight,
                )
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handlePairingIntent(intent)
    }

    private fun handlePairingIntent(intent: Intent?) {
        val data = intent?.data ?: return
        if (data.scheme == "keelan" && data.host == "pair") {
            incomingPairUri.value = data.toString()
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun KeeLanScreen(
    incomingUri: String? = null,
    brandTitleColor: Color = KpBrandGreenDark,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val prefs = remember { CryptoPrefs(context) }
    val store = remember { VaultStore(context) }
    val snackbarHostState = remember { SnackbarHostState() }

    var config by remember { mutableStateOf(prefs.loadConfig()) }
    var setupNewUserTab by remember { mutableStateOf(true) }
    var pairingUri by remember { mutableStateOf(incomingUri ?: "") }
    var pinHostInput by remember { mutableStateOf("") }
    var regUsernameInput by remember { mutableStateOf("") }
    var pinField by remember { mutableStateOf(TextFieldValue("")) }
    var pinErrorMsg by remember { mutableStateOf<String?>(null) }
    var pendingPinProbe by remember { mutableStateOf<ProbedServerCert?>(null) }
    var pendingProbeIsRegister by remember { mutableStateOf(false) }
    var activeSelfPair by remember { mutableStateOf<SelfPairInfo?>(null) }
    var dbIdInput by remember { mutableStateOf("main") }
    var deviceInput by remember { mutableStateOf(config?.deviceName ?: (Build.MODEL ?: "android")) }
    var showUriPair by remember { mutableStateOf(false) }
    var showLogsDialog by remember { mutableStateOf(false) }
    var showAboutDialog by remember { mutableStateOf(false) }
    var showAddDbDialog by remember { mutableStateOf(false) }
    var pendingRemoveDb by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    var refreshTick by remember { mutableIntStateOf(0) }
    var reachability by remember { mutableStateOf(ServerReachability.OFFLINE) }
    var localNetGranted by remember { mutableStateOf(hasLocalNetworkPermission(context)) }
    var permRequestInFlight by remember { mutableStateOf(false) }
    var pendingPairUriAfterPerm by remember { mutableStateOf<String?>(null) }
    var pendingPinProbeAfterPerm by remember { mutableStateOf(false) }

    var pendingImportDb by remember { mutableStateOf<String?>(null) }
    var pendingExportDb by remember { mutableStateOf<String?>(null) }

    suspend fun completeUriPairing(rawUri: String) {
        val parsed = CryptoPrefs.parsePairingUri(rawUri).getOrElse { err ->
            snackbarHostState.showSnackbar(err.message ?: "Invalid pairing URI")
            return
        }
        busy = true
        val res = withContext(Dispatchers.IO) {
            runCatching {
                val certB64 = parsed.certDerBase64.ifBlank {
                    VaultApiClient.probeServerCertificate(
                        rawHost = parsed.host,
                        expectedFingerprintHex = parsed.fingerprintHex,
                    ).certDerBase64
                }
                val newCfg = ServerConfig(
                    host = parsed.host,
                    fingerprint = parsed.fingerprintHex,
                    certDerBase64 = certB64,
                    token = parsed.token,
                    subnet = parsed.subnet,
                    databases = listOf(dbIdInput.trim().ifBlank { "main" }),
                    deviceName = deviceInput.trim().ifBlank { Build.MODEL ?: "android" },
                )
                prefs.saveConfig(newCfg)
                SyncWorker.schedulePeriodicOnWifi(context)
                SyncWorker.scheduleOnWifi(context)
                SyncLogger.log(context, "INFO", "pair", "Paired with ${newCfg.host}")
                val reports = SyncEngine(context).syncAll()
                newCfg to reports
            }
        }
        busy = false
        res.onFailure { err ->
            SyncLogger.log(context, "ERR", "pair", err.message ?: "Pairing failed")
            snackbarHostState.showSnackbar("Pairing failed: ${err.message}")
        }.onSuccess { (newCfg, reports) ->
            config = newCfg
            refreshTick++
            reports.firstOrNull { it.outcome == SyncOutcome.ERROR || it.outcome == SyncOutcome.CONFLICT }
                ?.let { snackbarHostState.showSnackbar("${it.outcome}: ${it.message}") }
        }
    }

    fun triggerSyncAll() {
        busy = true
        scope.launch {
            val reports = withContext(Dispatchers.IO) {
                SyncEngine(context).syncAll()
            }
            busy = false
            refreshTick++
            reports.firstOrNull { it.outcome == SyncOutcome.ERROR || it.outcome == SyncOutcome.CONFLICT }
                ?.let { snackbarHostState.showSnackbar("${it.outcome}: ${it.message}") }
        }
    }

    fun startPinProbe(isRegister: Boolean = false) {
        pinErrorMsg = null
        pendingProbeIsRegister = isRegister
        busy = true
        scope.launch {
            val probed = withContext(Dispatchers.IO) {
                runCatching {
                    VaultApiClient.probeServerCertificate(pinHostInput)
                }
            }
            busy = false
            probed.onFailure { err ->
                pinErrorMsg = "Server unreachable: ${err.message}"
            }.onSuccess { info ->
                pendingPinProbe = info
            }
        }
    }

    fun requestSelfPair() {
        val cfg = config ?: return
        busy = true
        scope.launch {
            val res = withContext(Dispatchers.IO) {
                runCatching { VaultApiClient(cfg).pairSelf() }
            }
            busy = false
            res.onFailure { err ->
                snackbarHostState.showSnackbar(err.message ?: "Pair device failed")
            }.onSuccess { info ->
                activeSelfPair = info
            }
        }
    }

    val permissionsLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestMultiplePermissions(),
    ) {
        permRequestInFlight = false
        val granted = hasLocalNetworkPermission(context)
        localNetGranted = granted
        val queuedUri = pendingPairUriAfterPerm
        val queuedPin = pendingPinProbeAfterPerm
        pendingPairUriAfterPerm = null
        pendingPinProbeAfterPerm = false
        if (granted) {
            refreshTick++
            when {
                !queuedUri.isNullOrBlank() -> scope.launch { completeUriPairing(queuedUri) }
                queuedPin -> startPinProbe(pendingProbeIsRegister)
            }
        } else if (!queuedUri.isNullOrBlank() || queuedPin) {
            scope.launch {
                snackbarHostState.showSnackbar("Local Network permission is required to connect to your LAN server")
            }
        }
    }

    fun requestPermissionsIfNeeded(perms: List<String>) {
        if (perms.isEmpty() || permRequestInFlight) return
        permRequestInFlight = true
        permissionsLauncher.launch(perms.toTypedArray())
    }

    val importLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.OpenDocument(),
    ) { uri ->
        val dbId = pendingImportDb
        pendingImportDb = null
        if (uri == null || dbId == null) return@rememberLauncherForActivityResult

        scope.launch {
            busy = true
            val result = withContext(Dispatchers.IO) {
                runCatching {
                    val bytes = context.contentResolver.openInputStream(uri)?.use { it.readBytes() }
                        ?: error("Unable to read selected file")
                    store.importBytes(dbId, bytes).onFailure { throw it }
                    KpDocumentsProvider.notifyVaultChanged(context, dbId)
                    SyncLogger.log(context, "INFO", dbId, "Imported local .kdbx (${bytes.size} bytes)")
                    val report = SyncEngine(context).syncOne(dbId)
                    if (report.outcome == SyncOutcome.OUTSIDE_LAN || report.outcome == SyncOutcome.ERROR) {
                        SyncWorker.scheduleOnWifi(context)
                    }
                    report
                }
            }
            busy = false
            refreshTick++
            result.onFailure { err ->
                SyncLogger.log(context, "ERR", dbId, "Import failed: ${err.message}")
                snackbarHostState.showSnackbar("Import failed: ${err.message}")
            }.onSuccess { report ->
                when (report.outcome) {
                    SyncOutcome.CONFLICT -> snackbarHostState.showSnackbar("Conflict on $dbId: ${report.message}")
                    SyncOutcome.ERROR -> snackbarHostState.showSnackbar("Imported locally, sync error: ${report.message}")
                    else -> snackbarHostState.showSnackbar("Imported $dbId.kdbx")
                }
            }
        }
    }

    val exportLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.CreateDocument("application/octet-stream"),
    ) { uri ->
        val dbId = pendingExportDb
        pendingExportDb = null
        if (uri == null || dbId == null) return@rememberLauncherForActivityResult

        scope.launch {
            val res = withContext(Dispatchers.IO) {
                runCatching {
                    val bytes = store.readLocalBytes(dbId)
                        ?: error("No local copy of $dbId.kdbx to export")
                    context.contentResolver.openOutputStream(uri)?.use { it.write(bytes) }
                        ?: error("Unable to open destination file")
                    SyncLogger.log(context, "INFO", dbId, "Exported backup (${bytes.size} bytes)")
                }
            }
            res.onFailure { err ->
                snackbarHostState.showSnackbar("Export failed: ${err.message}")
            }.onSuccess {
                snackbarHostState.showSnackbar("Exported $dbId.kdbx backup")
            }
        }
    }

    LaunchedEffect(Unit) {
        val toRequest = buildList {
            if (ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS)
                != PackageManager.PERMISSION_GRANTED
            ) {
                add(Manifest.permission.POST_NOTIFICATIONS)
            }
            if (!hasLocalNetworkPermission(context)) {
                add(PERMISSION_LOCAL_NETWORK)
            }
        }
        requestPermissionsIfNeeded(toRequest)
    }

    LaunchedEffect(config) {
        if (config != null) {
            SyncWorker.schedulePeriodicOnWifi(context)
        }
    }

    LaunchedEffect(config, refreshTick) {
        val cfg = config
        if (cfg == null || !LanDetector.isOnHomeLan(context, cfg.subnet)) {
            reachability = ServerReachability.OFFLINE
            return@LaunchedEffect
        }
        reachability = ServerReachability.CHECKING
        val ok = withContext(Dispatchers.IO) {
            runCatching {
                VaultApiClient(cfg, connectTimeoutMs = 700L, readTimeoutMs = 1500L).health()
            }.getOrDefault(false)
        }
        reachability = if (ok) ServerReachability.REACHABLE else ServerReachability.UNREACHABLE
    }

    LaunchedEffect(incomingUri) {
        if (!incomingUri.isNullOrBlank()) {
            pairingUri = incomingUri
            if (hasLocalNetworkPermission(context)) {
                completeUriPairing(incomingUri)
            } else {
                pendingPairUriAfterPerm = incomingUri
                requestPermissionsIfNeeded(listOf(PERMISSION_LOCAL_NETWORK))
            }
        }
    }

    DisposableEffect(context) {
        val cm = context.getSystemService(ConnectivityManager::class.java)
        val callback = object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) {
                refreshTick++
            }

            override fun onLost(network: Network) {
                refreshTick++
            }
        }
        val req = NetworkRequest.Builder()
            .addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
            .build()
        try {
            cm?.registerNetworkCallback(req, callback)
        } catch (_: Exception) {
        }
        onDispose {
            try {
                cm?.unregisterNetworkCallback(callback)
            } catch (_: Exception) {
            }
        }
    }

    Scaffold(
        topBar = {
            TopAppBar(
                title = {
                    Text(
                        "KeeLan",
                        fontFamily = FontFamily.SansSerif,
                        fontWeight = FontWeight.Bold,
                        letterSpacing = (-0.4).sp,
                        color = brandTitleColor,
                    )
                },
                actions = {
                    if (config != null && reachability == ServerReachability.REACHABLE) {
                        FilledTonalButton(
                            enabled = !busy,
                            onClick = { requestSelfPair() },
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                        ) {
                            Text("Pair", style = MaterialTheme.typography.labelMedium)
                        }
                    }
                    TextButton(onClick = { showLogsDialog = true }) {
                        Text("Logs")
                    }
                    TextButton(onClick = { showAboutDialog = true }) {
                        Text("About")
                    }
                },
            )
        },
        snackbarHost = { SnackbarHost(snackbarHostState) },
    ) { padding ->
        Box(
            modifier = Modifier
                .fillMaxSize()
                .padding(padding),
        ) {
            Column(
                modifier = Modifier
                    .fillMaxSize()
                    .padding(horizontal = 16.dp)
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(14.dp),
            ) {
            if (config != null) {
                val cfg = config!!

                // HIGHLIGHTED SERVER CARD
                val serverBorderColor = when (reachability) {
                    ServerReachability.REACHABLE -> MaterialTheme.colorScheme.primary.copy(alpha = 0.55f)
                    ServerReachability.UNREACHABLE -> MaterialTheme.colorScheme.error.copy(alpha = 0.65f)
                    ServerReachability.CHECKING -> Color(0xFFEF6C00).copy(alpha = 0.55f)
                    ServerReachability.OFFLINE -> MaterialTheme.colorScheme.outlineVariant
                }
                val serverBgColor = when (reachability) {
                    ServerReachability.REACHABLE -> MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.45f)
                    ServerReachability.UNREACHABLE -> MaterialTheme.colorScheme.errorContainer.copy(alpha = 0.45f)
                    ServerReachability.CHECKING -> MaterialTheme.colorScheme.surfaceVariant
                    ServerReachability.OFFLINE -> MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.5f)
                }

                OutlinedCard(
                    modifier = Modifier.fillMaxWidth(),
                    shape = RoundedCornerShape(18.dp),
                    border = BorderStroke(1.5.dp, serverBorderColor),
                    colors = CardDefaults.outlinedCardColors(containerColor = serverBgColor),
                ) {
                    Column(
                        modifier = Modifier.padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.Top,
                        ) {
                            Column(
                                modifier = Modifier
                                    .weight(1f)
                                    .padding(end = 8.dp),
                                verticalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                Text(
                                    "SYNC SERVER",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.primary,
                                    fontWeight = FontWeight.Bold,
                                    letterSpacing = 0.8.sp,
                                )
                                Text(
                                    cfg.host,
                                    style = MaterialTheme.typography.titleMedium,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                Text(
                                    "Device: ${cfg.deviceName} • Auto-sync active",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }

                            when (reachability) {
                                ServerReachability.REACHABLE -> StatusPill(
                                    label = "LAN",
                                    dotColor = Color(0xFF4CAF50),
                                    containerColor = MaterialTheme.colorScheme.surface,
                                    contentColor = Color(0xFF81C784),
                                    onClick = { refreshTick++ },
                                )
                                ServerReachability.UNREACHABLE -> StatusPill(
                                    label = "Unreachable",
                                    dotColor = Color(0xFFE53935),
                                    containerColor = MaterialTheme.colorScheme.surface,
                                    contentColor = Color(0xFFEF9A9A),
                                    prefixIcon = "!",
                                    onClick = { refreshTick++ },
                                )
                                ServerReachability.CHECKING -> StatusPill(
                                    label = "Checking...",
                                    dotColor = Color(0xFFFFA726),
                                    containerColor = MaterialTheme.colorScheme.surface,
                                    contentColor = Color(0xFFFFCC80),
                                    onClick = { refreshTick++ },
                                )
                                ServerReachability.OFFLINE -> StatusPill(
                                    label = "Offline",
                                    dotColor = Color(0xFF90A4AE),
                                    containerColor = MaterialTheme.colorScheme.surface,
                                    contentColor = MaterialTheme.colorScheme.onSurfaceVariant,
                                    onClick = { refreshTick++ },
                                )
                            }
                        }

                        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.5f))

                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            FilledTonalButton(
                                enabled = !busy,
                                onClick = { triggerSyncAll() },
                                contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                            ) {
                                Text(
                                    if (busy) "Syncing..." else "Force sync all",
                                    style = MaterialTheme.typography.labelMedium,
                                )
                            }
                            TextButton(
                                onClick = {
                                    SyncWorker.cancelAll(context)
                                    prefs.clearConfig()
                                    config = null
                                },
                            ) {
                                Text(
                                    "Unpair",
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    style = MaterialTheme.typography.labelMedium,
                                )
                            }
                        }
                    }
                }

                // Critical Conflict Banner (ONLY when a conflict exists)
                val conflicts = remember(cfg, refreshTick, busy) {
                    cfg.databases.mapNotNull { id ->
                        store.readState(id).lastConflictName?.let { id to it }
                    }
                }
                if (conflicts.isNotEmpty()) {
                    Card(
                        modifier = Modifier.fillMaxWidth(),
                        colors = CardDefaults.cardColors(
                            containerColor = MaterialTheme.colorScheme.errorContainer,
                        ),
                    ) {
                        Column(
                            modifier = Modifier.padding(14.dp),
                            verticalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            Text(
                                "Conflict requires merge",
                                style = MaterialTheme.typography.titleSmall,
                                color = MaterialTheme.colorScheme.onErrorContainer,
                                fontWeight = FontWeight.SemiBold,
                            )
                            conflicts.forEach { (dbId, file) ->
                                Text(
                                    "$dbId.kdbx → $file",
                                    style = MaterialTheme.typography.bodySmall,
                                    fontFamily = FontFamily.Monospace,
                                    color = MaterialTheme.colorScheme.onErrorContainer,
                                )
                            }
                            Text(
                                "Run 'keelan resolve' on desktop to merge safely.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onErrorContainer,
                            )
                        }
                    }
                }

                // Databases section header with compact + icon button
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(start = 4.dp),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        "DATABASES",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        fontWeight = FontWeight.Bold,
                        letterSpacing = 0.8.sp,
                    )
                    IconButton(
                        enabled = !busy,
                        onClick = { showAddDbDialog = true },
                    ) {
                        Box(
                            modifier = Modifier
                                .size(28.dp)
                                .clip(CircleShape)
                                .background(MaterialTheme.colorScheme.primaryContainer),
                            contentAlignment = Alignment.Center,
                        ) {
                            Text(
                                "+",
                                fontSize = 18.sp,
                                fontWeight = FontWeight.Bold,
                                color = MaterialTheme.colorScheme.onPrimaryContainer,
                                lineHeight = 18.sp,
                            )
                        }
                    }
                }

                // Ultra-clean Multi-DB cards (only ⋮ menu on the right, containing Force sync)
                if (cfg.databases.isEmpty()) {
                    Surface(
                        modifier = Modifier.fillMaxWidth(),
                        shape = RoundedCornerShape(14.dp),
                        color = MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.35f),
                    ) {
                        Text(
                            "No databases configured. Tap '+' to add or discover one from the server.",
                            modifier = Modifier.padding(14.dp),
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }

                cfg.databases.forEach { dbId ->
                    val state = remember(dbId, refreshTick, busy) { store.readState(dbId) }
                    val file = remember(dbId, refreshTick, busy) { store.vaultFile(dbId) }
                    val exists = file.exists()
                    val sizeKb = if (exists) "${(file.length() + 1023) / 1024} KB" else "Not downloaded"

                    DatabaseRowCard(
                        dbId = dbId,
                        sizeLabel = sizeKb,
                        existsLocally = exists,
                        state = state,
                        busy = busy,
                        onForceSync = {
                            busy = true
                            scope.launch {
                                val report = withContext(Dispatchers.IO) {
                                    SyncEngine(context).syncOne(dbId)
                                }
                                busy = false
                                refreshTick++
                                if (report.outcome == SyncOutcome.ERROR || report.outcome == SyncOutcome.CONFLICT) {
                                    snackbarHostState.showSnackbar("${report.outcome}: ${report.message}")
                                }
                            }
                        },
                        onImport = {
                            pendingImportDb = dbId
                            importLauncher.launch(arrayOf("*/*"))
                        },
                        onExport = {
                            pendingExportDb = dbId
                            exportLauncher.launch("$dbId-backup.kdbx")
                        },
                        onRemove = {
                            pendingRemoveDb = dbId
                        },
                    )
                }

                Surface(
                    modifier = Modifier.fillMaxWidth(),
                    shape = RoundedCornerShape(12.dp),
                    color = MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.4f),
                ) {
                    Text(
                        "KeePassDX → Open existing database → select 'KeeLan'. " +
                            "Syncs automatically on open, save, and every 30 min on Wi-Fi.",
                        modifier = Modifier.padding(12.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }

                Spacer(modifier = Modifier.height(12.dp))
            } else {
                // Unpaired: QR + Short PIN + Paste URI fallback
                if (!localNetGranted) {
                    OutlinedCard(
                        modifier = Modifier.fillMaxWidth(),
                        border = BorderStroke(1.dp, MaterialTheme.colorScheme.error),
                    ) {
                        Column(
                            modifier = Modifier.padding(16.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(
                                "Local Network permission required",
                                style = MaterialTheme.typography.titleSmall,
                                fontWeight = FontWeight.SemiBold,
                                color = MaterialTheme.colorScheme.error,
                            )
                            Text(
                                "Android 17+ blocks connections to LAN servers until you grant Local Network access.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                Button(
                                    onClick = {
                                        requestPermissionsIfNeeded(listOf(PERMISSION_LOCAL_NETWORK))
                                    },
                                ) {
                                    Text("Grant access")
                                }
                                TextButton(
                                    onClick = {
                                        val intent = Intent(
                                            Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                                            Uri.fromParts("package", context.packageName, null),
                                        )
                                        context.startActivity(intent)
                                    },
                                ) {
                                    Text("App settings")
                                }
                            }
                        }
                    }
                }

                // Segmented switcher: New user (self-register) vs Existing user (QR / PIN)
                Surface(
                    modifier = Modifier.fillMaxWidth(),
                    shape = RoundedCornerShape(14.dp),
                    color = MaterialTheme.colorScheme.surfaceVariant,
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(4.dp),
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        Surface(
                            modifier = Modifier
                                .weight(1f)
                                .clickable {
                                    setupNewUserTab = true
                                    pinErrorMsg = null
                                },
                            shape = RoundedCornerShape(10.dp),
                            color = if (setupNewUserTab) MaterialTheme.colorScheme.surface else Color.Transparent,
                        ) {
                            Text(
                                "New user",
                                modifier = Modifier.padding(vertical = 8.dp),
                                textAlign = androidx.compose.ui.text.style.TextAlign.Center,
                                style = MaterialTheme.typography.labelLarge,
                                fontWeight = if (setupNewUserTab) FontWeight.SemiBold else FontWeight.Medium,
                            )
                        }
                        Surface(
                            modifier = Modifier
                                .weight(1f)
                                .clickable {
                                    setupNewUserTab = false
                                    pinErrorMsg = null
                                },
                            shape = RoundedCornerShape(10.dp),
                            color = if (!setupNewUserTab) MaterialTheme.colorScheme.surface else Color.Transparent,
                        ) {
                            Text(
                                "Existing user",
                                modifier = Modifier.padding(vertical = 8.dp),
                                textAlign = androidx.compose.ui.text.style.TextAlign.Center,
                                style = MaterialTheme.typography.labelLarge,
                                fontWeight = if (!setupNewUserTab) FontWeight.SemiBold else FontWeight.Medium,
                            )
                        }
                    }
                }

                if (setupNewUserTab) {
                    ElevatedCard(modifier = Modifier.fillMaxWidth()) {
                        Column(
                            modifier = Modifier.padding(18.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            Text(
                                "Create account on LAN server",
                                style = MaterialTheme.typography.titleMedium,
                                fontWeight = FontWeight.SemiBold,
                            )
                            Text(
                                "Register a new username directly on your server. Existing accounts remain protected.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                            OutlinedTextField(
                                value = pinHostInput,
                                onValueChange = {
                                    pinHostInput = it
                                    pinErrorMsg = null
                                },
                                label = { Text("Server (default port 8443)") },
                                placeholder = { Text("hostname or IP address") },
                                modifier = Modifier.fillMaxWidth(),
                                singleLine = true,
                            )
                            OutlinedTextField(
                                value = regUsernameInput,
                                onValueChange = {
                                    regUsernameInput = it
                                    pinErrorMsg = null
                                },
                                label = { Text("Choose your username") },
                                placeholder = { Text("e.g. alex") },
                                supportingText = if (pinErrorMsg != null) {
                                    { Text(pinErrorMsg!!, color = MaterialTheme.colorScheme.error) }
                                } else {
                                    null
                                },
                                isError = pinErrorMsg != null,
                                modifier = Modifier.fillMaxWidth(),
                                singleLine = true,
                            )
                            Button(
                                enabled = !busy && pinHostInput.isNotBlank() && regUsernameInput.isNotBlank(),
                                modifier = Modifier.fillMaxWidth(),
                                onClick = {
                                    if (!hasLocalNetworkPermission(context)) {
                                        pinErrorMsg = null
                                        pendingProbeIsRegister = true
                                        pendingPinProbeAfterPerm = true
                                        requestPermissionsIfNeeded(listOf(PERMISSION_LOCAL_NETWORK))
                                        return@Button
                                    }
                                    startPinProbe(isRegister = true)
                                },
                            ) {
                                Text(if (busy) "Connecting..." else "Register & connect")
                            }
                        }
                    }
                } else {
                    ElevatedCard(modifier = Modifier.fillMaxWidth()) {
                        Column(
                            modifier = Modifier.padding(18.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text("Pair with QR code", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                            Text(
                                "Scan the QR code from another paired device (Pair device) or server admin with your phone camera and tap the link.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                    }

                    ElevatedCard(modifier = Modifier.fillMaxWidth()) {
                        Column(
                            modifier = Modifier.padding(18.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            Text("Pair with short PIN", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                            OutlinedTextField(
                                value = pinHostInput,
                                onValueChange = {
                                    pinHostInput = it
                                    pinErrorMsg = null
                                },
                                label = { Text("Server (default port 8443)") },
                                placeholder = { Text("hostname or IP address") },
                                modifier = Modifier.fillMaxWidth(),
                                singleLine = true,
                            )
                            OutlinedTextField(
                                value = pinField,
                                onValueChange = { incoming ->
                                    val clean = incoming.text.uppercase().filter { it.isLetterOrDigit() }.take(8)
                                    val formatted = if (clean.length > 4) {
                                        clean.substring(0, 4) + "-" + clean.substring(4)
                                    } else {
                                        clean
                                    }
                                    pinField = TextFieldValue(formatted, selection = TextRange(formatted.length))
                                    pinErrorMsg = null
                                },
                                label = { Text("PIN (XXXX-XXXX)") },
                                placeholder = { Text("XXXX-XXXX") },
                                supportingText = {
                                    Text(
                                        pinErrorMsg ?: "Auto-formatted as 4 + 4 characters",
                                        color = if (pinErrorMsg != null) {
                                            MaterialTheme.colorScheme.error
                                        } else {
                                            MaterialTheme.colorScheme.onSurfaceVariant
                                        },
                                    )
                                },
                                isError = pinErrorMsg != null,
                                modifier = Modifier.fillMaxWidth(),
                                singleLine = true,
                            )
                            val pinReady = pinField.text.replace("-", "").length == 8
                            Button(
                                enabled = !busy && pinHostInput.isNotBlank() && pinReady,
                                modifier = Modifier.fillMaxWidth(),
                                onClick = {
                                    if (!hasLocalNetworkPermission(context)) {
                                        pinErrorMsg = null
                                        pendingProbeIsRegister = false
                                        pendingPinProbeAfterPerm = true
                                        requestPermissionsIfNeeded(listOf(PERMISSION_LOCAL_NETWORK))
                                        return@Button
                                    }
                                    startPinProbe(isRegister = false)
                                },
                            ) {
                                Text(if (busy) "Connecting..." else "Continue with PIN")
                            }
                        }
                    }

                    TextButton(
                        onClick = { showUriPair = !showUriPair },
                        modifier = Modifier.align(Alignment.CenterHorizontally),
                    ) {
                        Text(if (showUriPair) "Hide URI paste" else "Or paste pairing URI")
                    }

                    if (showUriPair) {
                        ElevatedCard(modifier = Modifier.fillMaxWidth()) {
                            Column(
                                modifier = Modifier.padding(16.dp),
                                verticalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                OutlinedTextField(
                                    value = pairingUri,
                                    onValueChange = { pairingUri = it },
                                    label = { Text("Pairing URI (keelan://pair?...)") },
                                    modifier = Modifier.fillMaxWidth(),
                                    minLines = 2,
                                )
                                Button(
                                    enabled = !busy && pairingUri.isNotBlank(),
                                    modifier = Modifier.fillMaxWidth(),
                                    onClick = {
                                        if (!hasLocalNetworkPermission(context)) {
                                            pendingPairUriAfterPerm = pairingUri
                                            requestPermissionsIfNeeded(listOf(PERMISSION_LOCAL_NETWORK))
                                        } else {
                                            scope.launch { completeUriPairing(pairingUri) }
                                        }
                                    },
                                ) {
                                    Text("Connect & sync")
                                }
                            }
                        }
                    }
                }
            }
            Spacer(modifier = Modifier.height(12.dp))
        }
        }
    }

    // Server Verify Code dialog for New User Registration or Short PIN pairing
    pendingPinProbe?.let { probed ->
        val isReg = pendingProbeIsRegister
        AlertDialog(
            onDismissRequest = { pendingPinProbe = null },
            title = { Text("Verify server") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        "Confirm that this verification code matches your server output:",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    Text(
                        probed.verifyCode,
                        style = MaterialTheme.typography.headlineSmall,
                        fontFamily = FontFamily.Monospace,
                        fontWeight = FontWeight.Bold,
                    )
                    Text(
                        if (isReg) "Server: ${probed.normalizedHost} • User: ${regUsernameInput.trim()}"
                        else "Server: ${probed.normalizedHost}",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            },
            confirmButton = {
                Button(
                    enabled = !busy,
                    onClick = {
                        val pinToSend = pinField.text
                        val userToReg = regUsernameInput.trim()
                        pendingPinProbe = null
                        busy = true
                        scope.launch {
                            val res = withContext(Dispatchers.IO) {
                                runCatching {
                                    val exchanged = if (isReg) {
                                        VaultApiClient.registerUser(probed, userToReg)
                                    } else {
                                        VaultApiClient.exchangePin(probed, pinToSend)
                                    }
                                    val newCfg = ServerConfig(
                                        host = probed.normalizedHost,
                                        fingerprint = exchanged.fingerprintHex,
                                        certDerBase64 = probed.certDerBase64,
                                        token = exchanged.token,
                                        subnet = exchanged.subnet,
                                        databases = listOf("main"),
                                        deviceName = deviceInput.trim().ifBlank { Build.MODEL ?: "android" },
                                    )
                                    prefs.saveConfig(newCfg)
                                    SyncWorker.schedulePeriodicOnWifi(context)
                                    SyncWorker.scheduleOnWifi(context)
                                    SyncLogger.log(
                                        context,
                                        "INFO",
                                        if (isReg) "register" else "pair",
                                        if (isReg) "Registered '$userToReg' on ${newCfg.host}" else "Paired via PIN with ${newCfg.host}",
                                    )
                                    val reports = SyncEngine(context).syncAll()
                                    newCfg to reports
                                }
                            }
                            busy = false
                            res.onFailure { err ->
                                val msg = err.message ?: if (isReg) "Registration failed" else "PIN exchange failed"
                                pinErrorMsg = msg
                                SyncLogger.log(context, "ERR", if (isReg) "register" else "pair", msg)
                                snackbarHostState.showSnackbar(msg)
                            }.onSuccess { (newCfg, reports) ->
                                config = newCfg
                                pinField = TextFieldValue("")
                                pinErrorMsg = null
                                refreshTick++
                                reports.firstOrNull {
                                    it.outcome == SyncOutcome.ERROR || it.outcome == SyncOutcome.CONFLICT
                                }?.let { snackbarHostState.showSnackbar("${it.outcome}: ${it.message}") }
                            }
                        }
                    },
                ) {
                    Text(if (isReg) "Confirm & register" else "Confirm & pair")
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingPinProbe = null }) {
                    Text("Cancel", color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            },
        )
    }

    // Self-service Pair Device dialog (QR + 5-min PIN + Copy URI)
    activeSelfPair?.let { info ->
        val qrBitmap = remember(info.qrPngB64) {
            if (info.qrPngB64.isBlank()) null
            else runCatching {
                val bytes = Base64.decode(info.qrPngB64, Base64.DEFAULT)
                BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap()
            }.getOrNull()
        }
        var remainingSec by remember(info.expiresAt) { mutableIntStateOf(300) }
        LaunchedEffect(info.expiresAt) {
            val expMillis = runCatching { java.time.Instant.parse(info.expiresAt).toEpochMilli() }.getOrNull()
            if (expMillis != null) {
                while (true) {
                    val rem = ((expMillis - System.currentTimeMillis()) / 1000L).toInt().coerceAtLeast(0)
                    remainingSec = rem
                    if (rem == 0) break
                    kotlinx.coroutines.delay(1000L)
                }
            }
        }
        AlertDialog(
            onDismissRequest = { activeSelfPair = null },
            title = {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text("Pair device — ${info.user}", style = MaterialTheme.typography.titleMedium)
                    Text(
                        if (remainingSec == 0) "Expired" else "%d:%02d".format(remainingSec / 60, remainingSec % 60),
                        style = MaterialTheme.typography.labelMedium,
                        fontFamily = FontFamily.Monospace,
                        color = if (remainingSec == 0) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            },
            text = {
                Column(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    if (qrBitmap != null) {
                        Surface(
                            shape = RoundedCornerShape(14.dp),
                            color = Color.White,
                            border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
                        ) {
                            Image(
                                bitmap = qrBitmap,
                                contentDescription = "Pairing QR code",
                                filterQuality = FilterQuality.None,
                                modifier = Modifier
                                    .padding(10.dp)
                                    .size(180.dp),
                            )
                        }
                    }
                    if (info.pin.isNotBlank()) {
                        Surface(
                            modifier = Modifier.fillMaxWidth(),
                            shape = RoundedCornerShape(12.dp),
                            color = MaterialTheme.colorScheme.surfaceVariant,
                        ) {
                            Column(
                                modifier = Modifier.padding(10.dp),
                                horizontalAlignment = Alignment.CenterHorizontally,
                                verticalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                Text(
                                    "SINGLE-USE PIN",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                                Text(
                                    info.pin,
                                    style = MaterialTheme.typography.headlineSmall,
                                    fontFamily = FontFamily.Monospace,
                                    fontWeight = FontWeight.Bold,
                                    color = MaterialTheme.colorScheme.primary,
                                )
                                Text(
                                    "${info.host} • Verify: ${info.verifyCode}",
                                    style = MaterialTheme.typography.labelSmall,
                                    fontFamily = FontFamily.Monospace,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                        }
                    }
                    if (info.pairUri.isNotBlank()) {
                        FilledTonalButton(
                            onClick = {
                                val cm = context.getSystemService(ClipboardManager::class.java)
                                cm?.setPrimaryClip(ClipData.newPlainText("KeeLan pairing URI", info.pairUri))
                                scope.launch { snackbarHostState.showSnackbar("Pairing URI copied") }
                            },
                        ) {
                            Text("Copy URI")
                        }
                    }
                }
            },
            confirmButton = {
                Button(onClick = { activeSelfPair = null }) {
                    Text("Close")
                }
            },
            dismissButton = {
                TextButton(enabled = !busy, onClick = { requestSelfPair() }) {
                    Text("New PIN")
                }
            },
        )
    }

    // Confirm Remove database locally (never deletes server copy)
    pendingRemoveDb?.let { dbId ->
        val cfg = config
        AlertDialog(
            onDismissRequest = { pendingRemoveDb = null },
            title = { Text("Remove $dbId.kdbx?") },
            text = {
                Text(
                    "Removes the local copy from this device only. The database on the server is not affected.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            },
            confirmButton = {
                Button(
                    onClick = {
                        pendingRemoveDb = null
                        if (cfg != null) {
                            val updated = cfg.copy(databases = cfg.databases.filterNot { it == dbId })
                            prefs.saveConfig(updated)
                            store.deleteLocalDatabase(dbId)
                            KpDocumentsProvider.notifyVaultChanged(context, dbId)
                            SyncLogger.log(context, "INFO", dbId, "Removed local database")
                            config = updated
                            refreshTick++
                        }
                    },
                ) {
                    Text("Remove")
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingRemoveDb = null }) {
                    Text("Cancel", color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            },
        )
    }

    if (showAddDbDialog && config != null) {
        val cfg = config!!
        AddDatabaseDialog(
            existing = cfg.databases,
            onDismiss = { showAddDbDialog = false },
            onDiscover = {
                withContext(Dispatchers.IO) {
                    SyncEngine(context).discoverServerDatabases()
                }
            },
            onAddSelected = { selectedIds ->
                val updated = cfg.copy(databases = (cfg.databases + selectedIds).distinct())
                prefs.saveConfig(updated)
                config = updated
                showAddDbDialog = false
                busy = true
                scope.launch {
                    val reports = withContext(Dispatchers.IO) {
                        selectedIds.map { SyncEngine(context).syncOne(it) }
                    }
                    busy = false
                    refreshTick++
                    reports.firstOrNull {
                        it.outcome == SyncOutcome.ERROR || it.outcome == SyncOutcome.CONFLICT
                    }?.let { snackbarHostState.showSnackbar("${it.outcome}: ${it.message}") }
                }
            },
        )
    }

    // On-demand Logs Dialog: Close highlighted, Clear muted
    if (showLogsDialog) {
        var lines by remember { mutableStateOf(SyncLogger.readLines(context).reversed()) }
        AlertDialog(
            onDismissRequest = { showLogsDialog = false },
            title = { Text("Sync logs") },
            text = {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 120.dp, max = 380.dp)
                        .verticalScroll(rememberScrollState()),
                ) {
                    if (lines.isEmpty()) {
                        Text(
                            "No log entries yet.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    } else {
                        Text(
                            text = lines.joinToString("\n"),
                            fontFamily = FontFamily.Monospace,
                            fontSize = 11.sp,
                            lineHeight = 15.sp,
                        )
                    }
                }
            },
            confirmButton = {
                Button(onClick = { showLogsDialog = false }) {
                    Text("Close")
                }
            },
            dismissButton = {
                TextButton(
                    onClick = {
                        SyncLogger.clear(context)
                        lines = emptyList()
                    },
                ) {
                    Text(
                        "Clear",
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            },
        )
    }

    if (showAboutDialog) {
        val appVersion = remember(context) {
            runCatching {
                context.packageManager.getPackageInfo(context.packageName, 0).versionName
            }.getOrNull().orEmpty().ifBlank { "0.1.6" }
        }
        val openExternal: (String) -> Unit = { url ->
            try {
                context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
            } catch (_: Exception) {
            }
        }

        AlertDialog(
            onDismissRequest = { showAboutDialog = false },
            title = {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    KeeLanEmblem(modifier = Modifier.size(40.dp))
                    Column {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(
                                "KeeLan",
                                style = MaterialTheme.typography.titleLarge,
                                fontWeight = FontWeight.Bold,
                            )
                            Surface(
                                shape = RoundedCornerShape(999.dp),
                                color = MaterialTheme.colorScheme.primaryContainer,
                            ) {
                                Text(
                                    text = if (appVersion.startsWith("v")) appVersion else "v$appVersion",
                                    modifier = Modifier.padding(horizontal = 8.dp, vertical = 2.dp),
                                    style = MaterialTheme.typography.labelSmall,
                                    fontFamily = FontFamily.Monospace,
                                    fontWeight = FontWeight.SemiBold,
                                    color = MaterialTheme.colorScheme.onPrimaryContainer,
                                )
                            }
                        }
                    }
                }
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        "Private, local-network sync for your KeePass vaults across Android, Linux, and macOS — no cloud required.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    HorizontalDivider()
                    AboutInfoRow("Author", "Francesco Guarnieri (@sisco70)")
                    AboutInfoRow("License", "Apache License 2.0")
                    AboutInfoRow("Client", "Android 14+ · Kotlin Compose", mono = true)
                    AboutInfoRow("Protocol", "HTTPS v1 · TLS 1.3 · CAS", mono = true)
                    HorizontalDivider()
                    Row(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        GitHubLinkPill(onClick = { openExternal("https://github.com/sisco70/keelan") })
                        KofiLinkPill(onClick = { openExternal("https://ko-fi.com/sisco70") })
                    }
                }
            },
            confirmButton = {
                Button(onClick = { showAboutDialog = false }) {
                    Text("Close")
                }
            },
        )
    }
}

@Composable
private fun DatabaseRowCard(
    dbId: String,
    sizeLabel: String,
    existsLocally: Boolean,
    state: VaultState,
    busy: Boolean,
    onForceSync: () -> Unit,
    onImport: () -> Unit,
    onExport: () -> Unit,
    onRemove: () -> Unit,
) {
    var menuExpanded by remember { mutableStateOf(false) }

    ElevatedCard(
        modifier = Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(16.dp),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(start = 16.dp, end = 6.dp, top = 12.dp, bottom = 12.dp),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(
                modifier = Modifier
                    .weight(1f)
                    .padding(end = 8.dp),
                verticalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        "$dbId.kdbx",
                        style = MaterialTheme.typography.titleMedium,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    when {
                        state.lastConflictName != null -> StatusPill(
                            label = "Conflict",
                            dotColor = Color(0xFFE53935),
                            containerColor = Color(0xFF4A1C1C),
                            contentColor = Color(0xFFFFCDD2),
                        )
                        state.pendingPush -> StatusPill(
                            label = "Pending",
                            dotColor = Color(0xFFFFA726),
                            containerColor = Color(0xFF3E2B14),
                            contentColor = Color(0xFFFFE0B2),
                        )
                    }
                }

                // Line 1: Sync date
                Text(
                    if (state.lastSyncMs > 0L) formatTime(state.lastSyncMs) else "Not synced yet",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )

                // Line 2: short hash ID • KB
                val idAndSize = if (state.baseSha256.isNotEmpty()) {
                    "${state.baseSha256.take(8)} • $sizeLabel"
                } else {
                    sizeLabel
                }
                Text(
                    idAndSize,
                    style = MaterialTheme.typography.bodySmall,
                    fontFamily = FontFamily.Monospace,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }

            // Right side: consistent ⋮ menu with Force sync, Import, Export, Remove
            Box {
                IconButton(
                    enabled = !busy,
                    onClick = { menuExpanded = true },
                ) {
                    Text(
                        "⋮",
                        fontSize = 20.sp,
                        fontWeight = FontWeight.Bold,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                DropdownMenu(
                    expanded = menuExpanded,
                    onDismissRequest = { menuExpanded = false },
                ) {
                    DropdownMenuItem(
                        text = {
                            Text(
                                "Force sync",
                                color = MaterialTheme.colorScheme.primary,
                                fontWeight = FontWeight.Medium,
                            )
                        },
                        onClick = {
                            menuExpanded = false
                            onForceSync()
                        },
                    )
                    DropdownMenuItem(
                        text = { Text("Import from .kdbx") },
                        onClick = {
                            menuExpanded = false
                            onImport()
                        },
                    )
                    DropdownMenuItem(
                        text = { Text("Export to .kdbx") },
                        enabled = existsLocally,
                        onClick = {
                            menuExpanded = false
                            onExport()
                        },
                    )
                    HorizontalDivider()
                    DropdownMenuItem(
                        text = { Text("Remove", color = MaterialTheme.colorScheme.error) },
                        onClick = {
                            menuExpanded = false
                            onRemove()
                        },
                    )
                }
            }
        }
    }
}

@Composable
private fun StatusPill(
    label: String,
    dotColor: Color,
    containerColor: Color,
    contentColor: Color,
    prefixIcon: String? = null,
    onClick: (() -> Unit)? = null,
) {
    val content: @Composable () -> Unit = {
        Row(
            modifier = Modifier.padding(horizontal = 10.dp, vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            if (prefixIcon != null) {
                Box(
                    modifier = Modifier
                        .size(14.dp)
                        .clip(CircleShape)
                        .background(dotColor),
                    contentAlignment = Alignment.Center,
                ) {
                    Text(
                        prefixIcon,
                        color = Color.White,
                        fontSize = 10.sp,
                        fontWeight = FontWeight.Bold,
                        lineHeight = 10.sp,
                    )
                }
            } else {
                Box(
                    modifier = Modifier
                        .size(8.dp)
                        .clip(CircleShape)
                        .background(dotColor),
                )
            }
            Text(
                label,
                style = MaterialTheme.typography.labelSmall,
                color = contentColor,
                fontWeight = FontWeight.Medium,
            )
        }
    }

    if (onClick != null) {
        Surface(
            onClick = onClick,
            shape = RoundedCornerShape(50),
            color = containerColor,
            content = content,
        )
    } else {
        Surface(
            shape = RoundedCornerShape(50),
            color = containerColor,
            content = content,
        )
    }
}

@Composable
private fun AddDatabaseDialog(
    existing: List<String>,
    onDismiss: () -> Unit,
    onDiscover: suspend () -> Result<List<String>>,
    onAddSelected: (List<String>) -> Unit,
) {
    var loading by remember { mutableStateOf(true) }
    var available by remember { mutableStateOf<List<String>>(emptyList()) }
    var selected by remember { mutableStateOf<Set<String>>(emptySet()) }
    var errorMsg by remember { mutableStateOf<String?>(null) }
    var reloadTick by remember { mutableIntStateOf(0) }

    LaunchedEffect(reloadTick) {
        loading = true
        errorMsg = null
        onDiscover()
            .onSuccess { list ->
                available = list.filterNot { it in existing }
                selected = emptySet()
            }
            .onFailure { err ->
                available = emptyList()
                errorMsg = err.message ?: "Unable to fetch databases from server"
            }
        loading = false
    }

    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Add databases") },
        text = {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(max = 320.dp)
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                when {
                    loading -> {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                            modifier = Modifier.padding(vertical = 8.dp),
                        ) {
                            CircularProgressIndicator(modifier = Modifier.size(20.dp), strokeWidth = 2.dp)
                            Text("Loading available databases...", style = MaterialTheme.typography.bodySmall)
                        }
                    }
                    errorMsg != null -> {
                        Text(
                            errorMsg!!,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.error,
                        )
                        TextButton(onClick = { reloadTick++ }) {
                            Text("Retry")
                        }
                    }
                    available.isEmpty() -> {
                        Text(
                            "No additional databases available on server.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    else -> {
                        if (available.size > 1) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.End,
                            ) {
                                val allSelected = selected.size == available.size
                                TextButton(
                                    onClick = {
                                        selected = if (allSelected) emptySet() else available.toSet()
                                    },
                                    contentPadding = PaddingValues(horizontal = 8.dp, vertical = 0.dp),
                                ) {
                                    Text(
                                        if (allSelected) "Deselect all" else "Select all",
                                        style = MaterialTheme.typography.labelMedium,
                                    )
                                }
                            }
                        }

                        available.forEach { dbId ->
                            val isChecked = dbId in selected
                            val borderColor = if (isChecked) {
                                MaterialTheme.colorScheme.primary
                            } else {
                                MaterialTheme.colorScheme.outlineVariant
                            }
                            val bgColor = if (isChecked) {
                                MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.35f)
                            } else {
                                MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.35f)
                            }

                            Surface(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(RoundedCornerShape(14.dp))
                                    .clickable {
                                        selected = if (isChecked) selected - dbId else selected + dbId
                                    },
                                shape = RoundedCornerShape(14.dp),
                                color = bgColor,
                                border = BorderStroke(if (isChecked) 1.5.dp else 1.dp, borderColor),
                            ) {
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .padding(horizontal = 14.dp, vertical = 12.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                ) {
                                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                        Text(
                                            "$dbId.kdbx",
                                            style = MaterialTheme.typography.bodyLarge,
                                            fontWeight = if (isChecked) FontWeight.SemiBold else FontWeight.Medium,
                                            color = MaterialTheme.colorScheme.onSurface,
                                        )
                                        Text(
                                            if (isChecked) "Selected" else "Available on server",
                                            style = MaterialTheme.typography.labelSmall,
                                            color = if (isChecked) {
                                                MaterialTheme.colorScheme.primary
                                            } else {
                                                MaterialTheme.colorScheme.onSurfaceVariant
                                            },
                                        )
                                    }

                                    // Clean circular check indicator
                                    Surface(
                                        modifier = Modifier.size(24.dp),
                                        shape = CircleShape,
                                        color = if (isChecked) {
                                            MaterialTheme.colorScheme.primary
                                        } else {
                                            Color.Transparent
                                        },
                                        border = if (isChecked) {
                                            null
                                        } else {
                                            BorderStroke(1.5.dp, MaterialTheme.colorScheme.outlineVariant)
                                        },
                                    ) {
                                        if (isChecked) {
                                            Box(contentAlignment = Alignment.Center) {
                                                Text(
                                                    "✓",
                                                    color = MaterialTheme.colorScheme.onPrimary,
                                                    fontSize = 14.sp,
                                                    fontWeight = FontWeight.Bold,
                                                )
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        },
        confirmButton = {
            Button(
                enabled = selected.isNotEmpty(),
                onClick = { onAddSelected(selected.toList().sorted()) },
            ) {
                Text(if (selected.size > 1) "Add (${selected.size})" else "Add")
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) {
                Text("Cancel", color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        },
    )
}

private fun formatTime(epochMs: Long): String =
    DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm")
        .withZone(ZoneId.systemDefault())
        .format(Instant.ofEpochMilli(epochMs))

@Composable
private fun AboutInfoRow(label: String, value: String, mono: Boolean = false) {
    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.SpaceBetween,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = label,
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Text(
            text = value,
            style = MaterialTheme.typography.bodySmall,
            fontFamily = if (mono) FontFamily.Monospace else FontFamily.SansSerif,
            fontWeight = if (mono) FontWeight.Medium else FontWeight.SemiBold,
        )
    }
}

@Composable
private fun KeeLanEmblem(modifier: Modifier = Modifier) {
    Canvas(modifier = modifier) {
        val w = size.width
        val h = size.height
        drawRoundRect(
            color = Color(0xFF1B6E38),
            cornerRadius = CornerRadius(w * 0.22f, h * 0.22f),
        )
        drawCircle(
            color = Color(0xFF237D42),
            radius = w * 0.42f,
        )
        // Key ring + shaft
        val stroke = Stroke(width = w * 0.065f)
        drawCircle(
            color = Color.White,
            radius = w * 0.11f,
            center = Offset(w * 0.38f, h * 0.50f),
            style = stroke,
        )
        drawLine(
            color = Color.White,
            start = Offset(w * 0.49f, h * 0.50f),
            end = Offset(w * 0.72f, h * 0.50f),
            strokeWidth = w * 0.065f,
        )
        drawLine(
            color = Color.White,
            start = Offset(w * 0.62f, h * 0.50f),
            end = Offset(w * 0.62f, h * 0.60f),
            strokeWidth = w * 0.065f,
        )
        drawLine(
            color = Color.White,
            start = Offset(w * 0.71f, h * 0.50f),
            end = Offset(w * 0.71f, h * 0.58f),
            strokeWidth = w * 0.065f,
        )
    }
}

@Composable
private fun GitHubLinkPill(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    Surface(
        modifier = modifier
            .clip(RoundedCornerShape(999.dp))
            .clickable(onClick = onClick),
        shape = RoundedCornerShape(999.dp),
        color = Color.Transparent,
        border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
    ) {
        Text(
            text = "GitHub",
            modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
            style = MaterialTheme.typography.labelSmall,
            fontWeight = FontWeight.SemiBold,
            color = MaterialTheme.colorScheme.onSurface,
        )
    }
}

/**
 * Coral-tinted Ko-fi link pill with a vector coffee-cup-and-heart icon drawn via Compose Canvas.
 */
@Composable
private fun KofiLinkPill(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val isDark = isSystemInDarkTheme()
    val kofiCoral = Color(0xFFFF5E5B)
    val bgColor = if (isDark) Color(0xFF2B1B1B) else Color(0xFFFFF1F1)
    val borderColor = kofiCoral.copy(alpha = if (isDark) 0.48f else 0.42f)
    val textColor = if (isDark) Color(0xFFFF9B99) else Color(0xFFD63B38)

    Surface(
        modifier = modifier
            .clip(RoundedCornerShape(999.dp))
            .clickable(onClick = onClick),
        shape = RoundedCornerShape(999.dp),
        color = bgColor,
        border = BorderStroke(1.dp, borderColor),
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Canvas(modifier = Modifier.size(15.dp)) {
                val w = size.width
                val h = size.height
                drawRoundRect(
                    color = kofiCoral,
                    topLeft = Offset(w * 0.08f, h * 0.22f),
                    size = Size(w * 0.64f, h * 0.60f),
                    cornerRadius = CornerRadius(w * 0.16f, w * 0.16f),
                )
                drawArc(
                    color = kofiCoral,
                    startAngle = -90f,
                    sweepAngle = 180f,
                    useCenter = false,
                    topLeft = Offset(w * 0.56f, h * 0.30f),
                    size = Size(w * 0.34f, h * 0.36f),
                    style = Stroke(width = w * 0.12f),
                )
                val cx = w * 0.40f
                val cy = h * 0.52f
                val r = w * 0.13f
                val heart = Path().apply {
                    moveTo(cx, cy + r * 1.15f)
                    cubicTo(cx - r * 1.6f, cy + r * 0.1f, cx - r * 1.3f, cy - r * 1.1f, cx, cy - r * 0.35f)
                    cubicTo(cx + r * 1.3f, cy - r * 1.1f, cx + r * 1.6f, cy + r * 0.1f, cx, cy + r * 1.15f)
                    close()
                }
                drawPath(path = heart, color = Color.White)
            }
            Text(
                text = "Ko-fi",
                style = MaterialTheme.typography.labelSmall,
                fontWeight = FontWeight.SemiBold,
                color = textColor,
            )
        }
    }
}
