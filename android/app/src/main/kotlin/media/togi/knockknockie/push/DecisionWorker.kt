package media.togi.knockknockie.push

import android.content.Context
import androidx.work.CoroutineWorker
import androidx.work.Data
import androidx.work.ForegroundInfo
import androidx.work.WorkerParameters
import java.time.Instant
import media.togi.knockknockie.KnockieApp
import media.togi.knockknockie.model.DecisionResponder
import media.togi.knockknockie.model.KnockPayload
import media.togi.knockknockie.model.Responded

/**
 * Signs and posts a decision taken in a notification. WorkManager gives what a receiver cannot: it runs when the network
 * is there, survives the process being killed, and retries with a back-off while the request is still open. It is
 * expedited, so it starts at once rather than whenever the system finds a slot.
 */
class DecisionWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    override suspend fun doWork(): Result {
        val payload = KnockPayload.parse(inputData.keyValueMap.mapNotNull { (k, v) -> (v as? String)?.let { k to it } }.toMap())
            ?: return Result.failure()
        val approve = inputData.getBoolean(APPROVE, false)
        val app = applicationContext as KnockieApp
        val container = app.container
        val responder = DecisionResponder(container.store, container.keys, container::api, container::nowSeconds)
        val server = DecisionResponder.resolve(container.store.servers(), payload)

        return when (val result = responder.respond(payload, approve)) {
            is Responded.Done -> {
                Notifications.cancel(applicationContext, payload.requestId)
                Result.success()
            }
            is Responded.Failed -> {
                // Network trouble is retried while the request is open; the rest cannot get better by waiting.
                val open = payload.expiresAt?.isAfter(Instant.now()) ?: (runAttemptCount < MAX_ATTEMPTS_WITHOUT_EXPIRY)
                if (result.failure.isTransient && open) {
                    Result.retry()
                } else {
                    Notifications.showFailure(applicationContext, payload, approve, result.failure, server)
                    Result.failure()
                }
            }
        }
    }

    /** Needed by expedited work on Android 11 and older, where it runs as a foreground service. */
    override suspend fun getForegroundInfo(): ForegroundInfo =
        ForegroundInfo(FOREGROUND_ID, Notifications.sendingForeground(applicationContext))

    companion object {
        const val APPROVE = "kk.approve"
        private const val FOREGROUND_ID = 2
        private const val MAX_ATTEMPTS_WITHOUT_EXPIRY = 5

        /** The push data of the knock and the answer as WorkManager input. */
        fun inputOf(payload: KnockPayload, approve: Boolean): Data =
            Data.Builder().apply {
                PushIntents.dataOf(payload).forEach { (k, v) -> putString(k, v) }
                putBoolean(APPROVE, approve)
            }.build()
    }
}
