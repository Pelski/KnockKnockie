package media.togi.knockknockie.push

import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage
import java.time.Instant
import kotlinx.coroutines.launch
import media.togi.knockknockie.KnockieApp
import media.togi.knockknockie.model.DecisionResponder
import media.togi.knockknockie.model.KnockPayload
import media.togi.knockknockie.model.PushRegistrar

/**
 * Receives the data-only messages the server sends for a new knock and writes the notification itself (a notification
 * message could not carry the "Let in" and "Refuse" buttons).
 */
class KnockieMessagingService : FirebaseMessagingService() {
    override fun onMessageReceived(message: RemoteMessage) {
        val payload = KnockPayload.parse(message.data) ?: return
        if (payload.expiresAt?.isBefore(Instant.now()) == true) return
        val container = (application as KnockieApp).container
        // A push that cannot be pinned to exactly one paired server is not shown.
        val server = DecisionResponder.resolve(container.store.servers(), payload) ?: return
        Notifications.showKnock(this, payload, server)
    }

    @Suppress("OVERRIDE_DEPRECATION") // see PushPlatform.token
    override fun onNewToken(token: String) {
        val container = (application as KnockieApp).container
        container.scope.launch { PushRegistrar(container).register(token) }
    }
}
