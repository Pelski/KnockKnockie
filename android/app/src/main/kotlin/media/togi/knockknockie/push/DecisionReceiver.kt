package media.togi.knockknockie.push

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import media.togi.knockknockie.KnockieApp
import media.togi.knockknockie.model.DecisionResponder

/**
 * The "Refuse" button of a knock notification. Refusing never lets anyone in, so it works from the lock screen. It
 * deliberately handles nothing else: "Let in" goes through [ApproveActivity], which asks for the person first.
 */
class DecisionReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != PushIntents.ACTION_DENY) return
        val payload = PushIntents.payloadOf(intent) ?: return
        val app = context.applicationContext as KnockieApp
        val server = DecisionResponder.resolve(app.container.store.servers(), payload) ?: return
        DecisionWork.enqueue(context, payload, approve = false, server = server)
    }
}
