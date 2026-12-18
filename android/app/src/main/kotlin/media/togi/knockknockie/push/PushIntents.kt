package media.togi.knockknockie.push

import android.content.Intent
import media.togi.knockknockie.model.KnockPayload

/** A knock travels between the push service, the notification and the receiver as string extras named like the push data. */
object PushIntents {
    const val ACTION_APPROVE = "media.togi.knockknockie.action.APPROVE"
    const val ACTION_DENY = "media.togi.knockknockie.action.DENY"

    /** Opens the app on a knock. */
    const val EXTRA_SERVER_ID = "serverId"
    const val EXTRA_REQUEST_ID = "requestId"

    /** Proves that the intent was made by this app's own notification (see `ServerStore.focusToken`). */
    const val EXTRA_FOCUS_TOKEN = "focusToken"

    private val keys = listOf("requestId", "challenge", "code", "host", "ip", "expiresAt", "deviceId", "server", "appId", "appName", "title", "body")

    fun put(intent: Intent, data: Map<String, String>): Intent {
        keys.forEach { key -> data[key]?.let { intent.putExtra(key, it) } }
        return intent
    }

    fun payloadOf(intent: Intent): KnockPayload? =
        KnockPayload.parse(keys.mapNotNull { key -> intent.getStringExtra(key)?.let { key to it } }.toMap())

    fun dataOf(payload: KnockPayload): Map<String, String> = buildMap {
        put("requestId", payload.requestId)
        put("challenge", payload.challenge)
        payload.code?.let { put("code", it) }
        payload.host?.let { put("host", it) }
        payload.ip?.let { put("ip", it) }
        payload.expiresAt?.let { put("expiresAt", it.toString()) }
        payload.deviceId?.let { put("deviceId", it) }
        payload.server?.let { put("server", it) }
        payload.appId?.let { put("appId", it) }
        payload.appName?.let { put("appName", it) }
        payload.title?.let { put("title", it) }
        payload.body?.let { put("body", it) }
    }
}
