package media.togi.knockknockie.model

import media.togi.knockknockie.api.ApprovalScope
import media.togi.knockknockie.api.DecisionBody
import media.togi.knockknockie.api.EndingBody
import media.togi.knockknockie.api.UndoBody
import media.togi.knockknockie.crypto.DeviceKey
import media.togi.knockknockie.crypto.Messages
import media.togi.knockknockie.crypto.signature

/** Builds the signed bodies of the decisions and endings the phone sends. */
class GateSigner(private val key: DeviceKey, private val nowSeconds: () -> Long) {
    /**
     * [appId], [host], [ip] and [code] are exactly what the request carries and the phone shows: the owner signs what
     * they see. [scope] is what the owner chose; a refusal is always scope "app".
     */
    fun decision(
        requestId: String,
        challenge: String,
        approve: Boolean,
        ttlSeconds: Int,
        scope: ApprovalScope,
        appId: String,
        host: String,
        ip: String,
        code: String,
        bindAddress: Boolean = false,
    ): DecisionBody {
        val ttl = if (approve) ttlSeconds else 0
        val signedScope = if (approve) scope else ApprovalScope.App
        val bind = if (approve && bindAddress) "address" else null
        val message = Messages.decision(requestId, challenge, approve, ttl, signedScope, appId, host, ip, code, bind)
        return DecisionBody(requestId, if (approve) "approve" else "deny", ttl, signedScope.wire, key.signature(message), bind)
    }

    fun undo(requestId: String, challenge: String): UndoBody =
        UndoBody(requestId, key.signature(Messages.undo(requestId, challenge)))

    fun ending(sessionId: String, challenge: String): EndingBody =
        EndingBody(sessionId = sessionId, signature = key.signature(Messages.end(sessionId, challenge)))

    /** Ends one grant of a session, [appId] being the grant's `app` (`*` for everything). */
    fun endingGrant(sessionId: String, challenge: String, appId: String): EndingBody =
        EndingBody(sessionId = sessionId, appId = appId, signature = key.signature(Messages.endGrant(sessionId, challenge, appId)))

    /** [last] is the timestamp of the previous "end all"; the server refuses a repeated or older one, so this one is later. */
    fun endingAll(last: Long? = null): EndingBody {
        val seconds = maxOf(nowSeconds(), (last ?: 0L) + 1)
        return EndingBody(all = true, timestamp = seconds, signature = key.signature(Messages.endAll(seconds)))
    }
}
