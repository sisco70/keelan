package net.guarnie.keesync.sync

import android.content.Context
import androidx.work.BackoffPolicy
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import androidx.work.workDataOf
import net.guarnie.keesync.data.CryptoPrefs
import net.guarnie.keesync.data.VaultStore
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.util.concurrent.TimeUnit

class SyncWorker(
    appContext: Context,
    params: WorkerParameters,
) : CoroutineWorker(appContext, params) {

    override suspend fun doWork(): Result = withContext(Dispatchers.IO) {
        val isPeriodic = inputData.getBoolean(KEY_IS_PERIODIC, false)
        val reports = SyncEngine(applicationContext).syncAll(silentOutsideLan = isPeriodic)

        if (reports.any { it.outcome == SyncOutcome.OUTSIDE_LAN }) {
            if (isPeriodic || runAttemptCount >= 2) {
                return@withContext Result.success()
            }
            val cfg = CryptoPrefs(applicationContext).loadConfig()
            val store = VaultStore(applicationContext)
            val hasPending = cfg?.databases?.any { store.readState(it).pendingPush } == true
            return@withContext if (hasPending) Result.retry() else Result.success()
        }

        if (reports.any { it.outcome == SyncOutcome.ERROR }) {
            return@withContext if (isPeriodic || runAttemptCount >= 3) Result.success() else Result.retry()
        }

        Result.success()
    }

    companion object {
        private const val UNIQUE_ONESHOT_NAME = "keesync_wifi_sync"
        private const val UNIQUE_PERIODIC_NAME = "keesync_wifi_periodic"
        private const val KEY_IS_PERIODIC = "is_periodic"

        private val wifiConstraints = Constraints.Builder()
            .setRequiredNetworkType(NetworkType.UNMETERED)
            .build()

        private val periodicWifiConstraints = Constraints.Builder()
            .setRequiredNetworkType(NetworkType.UNMETERED)
            .setRequiresBatteryNotLow(true)
            .build()

        fun scheduleOnWifi(context: Context) {
            val request = OneTimeWorkRequestBuilder<SyncWorker>()
                .setConstraints(wifiConstraints)
                .setBackoffCriteria(BackoffPolicy.LINEAR, 2, TimeUnit.MINUTES)
                .build()

            WorkManager.getInstance(context).enqueueUniqueWork(
                UNIQUE_ONESHOT_NAME,
                ExistingWorkPolicy.REPLACE,
                request,
            )
        }

        fun schedulePeriodicOnWifi(context: Context) {
            val request = PeriodicWorkRequestBuilder<SyncWorker>(30, TimeUnit.MINUTES)
                .setConstraints(periodicWifiConstraints)
                .setInputData(workDataOf(KEY_IS_PERIODIC to true))
                .build()

            WorkManager.getInstance(context).enqueueUniquePeriodicWork(
                UNIQUE_PERIODIC_NAME,
                ExistingPeriodicWorkPolicy.KEEP,
                request,
            )
        }

        fun cancelAll(context: Context) {
            val wm = WorkManager.getInstance(context)
            wm.cancelUniqueWork(UNIQUE_ONESHOT_NAME)
            wm.cancelUniqueWork(UNIQUE_PERIODIC_NAME)
        }
    }
}
