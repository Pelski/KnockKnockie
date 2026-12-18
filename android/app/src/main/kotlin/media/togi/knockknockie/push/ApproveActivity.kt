package media.togi.knockknockie.push

import android.app.KeyguardManager
import android.os.Bundle
import androidx.fragment.app.FragmentActivity
import androidx.lifecycle.lifecycleScope
import kotlinx.coroutines.launch
import media.togi.knockknockie.BiometricPresence
import media.togi.knockknockie.KnockieApp
import media.togi.knockknockie.api.ApprovalScope
import media.togi.knockknockie.model.Approval
import media.togi.knockknockie.model.DecisionResponder
import media.togi.knockknockie.model.GateFailure
import media.togi.knockknockie.model.NotificationApproval
import media.togi.knockknockie.model.PresenceResult

/**
 * "Let in" from a notification: a transparent activity that shows the biometric prompt (or the device credential) and
 * only after it succeeds hands the approval to [DecisionWork]. A phone without a screen lock cannot approve here.
 * If the prompt is cancelled the knock notification comes back, so the person can try again.
 */
class ApproveActivity : FragmentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val payload = PushIntents.payloadOf(intent)
        val container = (application as KnockieApp).container
        val server = payload?.let { DecisionResponder.resolve(container.store.servers(), it) }
        // A recreated activity (process death) must not show a prompt nobody asked for.
        if (payload == null || server == null || savedInstanceState != null) {
            finish()
            return
        }
        val secure = getSystemService(KeyguardManager::class.java).isDeviceSecure
        NotificationApproval.precheck(payload, secure)?.let { problem ->
            Notifications.showFailure(this, payload, approve = true, failure = problem, server = server)
            finish()
            return
        }
        lifecycleScope.launch {
            when (BiometricPresence(this@ApproveActivity).confirm(Approval(payload.host.orEmpty(), payload.code.orEmpty(), payload.ip.orEmpty(), payload.appName ?: payload.host.orEmpty(), payload.appId.orEmpty(), ApprovalScope.App))) {
                PresenceResult.Confirmed -> DecisionWork.enqueue(applicationContext, payload, approve = true, server = server)
                PresenceResult.Cancelled -> Notifications.showKnock(applicationContext, payload, server)
                PresenceResult.Unavailable -> Notifications.showFailure(applicationContext, payload, true, GateFailure.NoScreenLock, server)
            }
            finish()
        }
    }
}
