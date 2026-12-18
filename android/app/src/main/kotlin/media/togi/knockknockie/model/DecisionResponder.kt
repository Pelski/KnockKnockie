package media.togi.knockknockie.model

import kotlinx.coroutines.CancellationException
import media.togi.knockknockie.api.ApprovalScope
import media.togi.knockknockie.api.GateApi
import media.togi.knockknockie.crypto.DeviceKey
import media.togi.knockknockie.crypto.DeviceKeys
import media.togi.knockknockie.data.PairedServer
import media.togi.knockknockie.data.ServerStore

/** How a notification action ended. */
sealed interface Responded {
    /** The server took the decision (or the request was decided already, which is the same for the person). */
    data class Done(val server: PairedServer) : Responded

    data class Failed(val failure: GateFailure) : Responded
}

/**
 * Answers a knock from the notification: finds the server it came from, signs the decision from the push data and posts
 * it. No UI, no fetch: it works from a background worker.
 */
class DecisionResponder(
    private val store: ServerStore,
    private val keys: DeviceKeys,
    private val apiFor: (PairedServer, DeviceKey) -> GateApi,
    private val nowSeconds: () -> Long,
) {
    /** "Let in" in a notification lets a browser in for an hour, for this application only. */
    suspend fun respond(payload: KnockPayload, approve: Boolean): Responded {
        val host = payload.host
        val ip = payload.ip
        val code = payload.code
        val appId = payload.appId
        if (host == null || ip == null || code == null || appId == null) return Responded.Failed(GateFailure.NeedsApp)
        // The push names the device it was sent to: only that server's key may sign it. A message that cannot be
        // pinned to one server is never posted anywhere (the other servers would learn the request).
        val server = resolve(store.servers(), payload) ?: return Responded.Failed(GateFailure.UnknownRequest)
        val key = keys.open(server.keyAlias) ?: return Responded.Failed(GateFailure.NoKey)
        if (approve && !server.approve) return Responded.Failed(GateFailure.NotApprover)
        return try {
            val body = GateSigner(key, nowSeconds).decision(payload.requestId, payload.challenge, approve, APPROVE_SECONDS, ApprovalScope.App, appId, host, ip, code)
            apiFor(server, key).decide(body)
            Responded.Done(server)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            Responded.Failed(GateFailure.of(e))
        }
    }

    companion object {
        const val APPROVE_SECONDS = 3600

        /**
         * The one server a push belongs to: the one whose device id the push carries. Without a device id the push is
         * accepted only when a single server is paired. A push that also names its server's address must agree with it.
         */
        fun resolve(servers: List<PairedServer>, payload: KnockPayload): PairedServer? {
            val server = if (payload.deviceId != null) servers.singleOrNull { it.deviceId == payload.deviceId } else servers.singleOrNull()
            if (server == null) return null
            val origin = payload.server?.trimEnd('/')
            return if (origin != null && !server.url.equals(origin, ignoreCase = true)) null else server
        }
    }
}
