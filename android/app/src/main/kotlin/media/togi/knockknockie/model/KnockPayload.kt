package media.togi.knockknockie.model

import java.time.Instant

/**
 * The data of a push message about a new knock: what a notification action needs to sign a decision without fetching
 * anything. Every value arrives as a string.
 */
data class KnockPayload(
    val requestId: String,
    val challenge: String,
    val code: String?,
    val host: String?,
    val ip: String?,
    val expiresAt: Instant?,
    /** The server's id of this device: picks the key when several servers are paired. */
    val deviceId: String?,
    /** The server's public API origin, when it says. */
    val server: String?,
    /** The application the knock is for: the decision message names it, so a notification action needs it. */
    val appId: String?,
    val appName: String?,
    /** Ready-made texts the operator configured. */
    val title: String?,
    val body: String?,
) {
    /** A decision is signed over host, address and code; without all of them it cannot be answered from the notification. */
    val canDecide: Boolean get() = host != null && ip != null && code != null && appId != null

    companion object {
        /** Null when the message is not a knock. */
        fun parse(data: Map<String, String>): KnockPayload? {
            val id = data["requestId"]?.takeIf { it.isNotEmpty() } ?: return null
            val challenge = data["challenge"]?.takeIf { it.isNotEmpty() } ?: return null
            return KnockPayload(
                requestId = id,
                challenge = challenge,
                code = data["code"],
                host = data["host"],
                ip = data["ip"],
                expiresAt = data["expiresAt"]?.let { runCatching { Instant.parse(it) }.getOrNull() },
                deviceId = data["deviceId"]?.takeIf { it.isNotEmpty() },
                server = data["server"]?.takeIf { it.isNotEmpty() },
                appId = data["appId"]?.takeIf { it.isNotEmpty() },
                appName = data["appName"]?.takeIf { it.isNotBlank() },
                title = data["title"]?.takeIf { it.isNotBlank() },
                body = data["body"]?.takeIf { it.isNotBlank() },
            )
        }
    }
}

/** What a notification's "Let in" demands before the person is even asked. */
object NotificationApproval {
    /** Null when the approval may go on to ask for presence; otherwise why it cannot. */
    fun precheck(payload: KnockPayload, deviceSecure: Boolean): GateFailure? = when {
        !payload.canDecide -> GateFailure.NeedsApp
        // Without a screen lock there is nobody to authenticate: the notification must not let anyone in.
        !deviceSecure -> GateFailure.NoScreenLock
        else -> null
    }
}

/** The text of a knock notification. What the person decides on (host, code, address) always comes from the signed fields. */
object KnockText {
    /** The signed fields first, then whatever the server's template added. */
    fun body(codeLine: String?, ip: String?, serverBody: String?, appName: String? = null): String {
        val signed = listOfNotNull(appName?.takeIf { it.isNotBlank() }, codeLine, ip?.takeIf { it.isNotEmpty() }).joinToString(" · ")
        return listOf(signed, serverBody.orEmpty().trim()).filter { it.isNotEmpty() }.joinToString("\n")
    }
}
