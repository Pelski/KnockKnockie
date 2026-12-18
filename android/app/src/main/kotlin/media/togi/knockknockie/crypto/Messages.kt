package media.togi.knockknockie.crypto

import java.security.MessageDigest

/**
 * The texts the phone signs. Lines are joined with `\n`, with no trailing newline; they must match the server byte for
 * byte (`server/testdata/vectors.json` pins them).
 */
object Messages {
    fun api(keyId: String, unixSeconds: Long, nonce: String, method: String, pathAndQuery: String, body: ByteArray): String =
        join("kk-api-v1", keyId, unixSeconds.toString(), nonce, method, pathAndQuery, sha256Hex(body))

    fun pair(keyId: String, pairingToken: String): String = join("kk-pair-v1", keyId, pairingToken)

    /**
     * What the owner sees (application, host, address, code) is what is signed. [appId] is always the request's own
     * application id, also when the scope is "everything". A refusal is always scope "app" with a TTL of 0. An approval
     * that is bound ([bind], `"address"`) is the v2 message with the binding as its last line; a refusal never is.
     */
    fun decision(
        requestId: String,
        challenge: String,
        approve: Boolean,
        ttlSeconds: Int,
        scope: media.togi.knockknockie.api.ApprovalScope,
        appId: String,
        host: String,
        ip: String,
        code: String,
        bind: String? = null,
    ): String {
        val lines = listOf(
            if (approve && bind != null) "kk-decision-v2" else "kk-decision-v1", requestId, challenge, if (approve) "approve" else "deny",
            (if (approve) ttlSeconds else 0).toString(),
            (if (approve) scope else media.togi.knockknockie.api.ApprovalScope.App).wire, appId, host, ip, code,
        )
        return join(*(if (approve && bind != null) lines + bind else lines).toTypedArray())
    }

    /** Takes a refusal back: signed over the refused request's own challenge. */
    fun undo(requestId: String, challenge: String): String = join("kk-undo-v1", requestId, challenge)

    fun end(sessionId: String, challenge: String): String = join("kk-end-v1", sessionId, challenge)

    /** Ends one grant of a session; [appId] is the grant's `app` as listed (`*` for everything). */
    fun endGrant(sessionId: String, challenge: String, appId: String): String = join("kk-end-grant-v1", sessionId, challenge, appId)

    fun endAll(unixSeconds: Long): String = join("kk-end-all-v1", unixSeconds.toString())

    /**
     * Joins the lines of a message. A field that carries a control character (a newline above all) could be read as
     * more than one line, so nothing that does is ever signed.
     */
    private fun join(vararg lines: String): String {
        for (line in lines) require(line.none { it.code < 0x20 || it.code == 0x7f }) { "a message field contains a control character" }
        return lines.joinToString("\n")
    }

    fun sha256Hex(bytes: ByteArray): String =
        MessageDigest.getInstance("SHA-256").digest(bytes).joinToString("") { "%02x".format(it) }
}
