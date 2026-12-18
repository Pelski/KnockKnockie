package media.togi.knockknockie.push

import android.content.Context
import androidx.work.BackoffPolicy
import androidx.work.Constraints
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.OutOfQuotaPolicy
import androidx.work.WorkManager
import java.util.concurrent.TimeUnit
import media.togi.knockknockie.data.PairedServer
import media.togi.knockknockie.model.KnockPayload

/** Hands a decision taken from a notification to [DecisionWorker]. */
object DecisionWork {
    /** For an approval the caller has already asked the person to authenticate. */
    fun enqueue(context: Context, payload: KnockPayload, approve: Boolean, server: PairedServer?) {
        Notifications.showSending(context, payload, approve, server)
        val work = OneTimeWorkRequestBuilder<DecisionWorker>()
            .setInputData(DecisionWorker.inputOf(payload, approve))
            .setConstraints(Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build())
            .setBackoffCriteria(BackoffPolicy.EXPONENTIAL, 10, TimeUnit.SECONDS)
            .setExpedited(OutOfQuotaPolicy.RUN_AS_NON_EXPEDITED_WORK_REQUEST)
            .build()
        // One decision per knock: pressing the other button replaces a decision that is still waiting.
        WorkManager.getInstance(context).enqueueUniqueWork("decision-" + payload.requestId, ExistingWorkPolicy.REPLACE, work)
    }
}
