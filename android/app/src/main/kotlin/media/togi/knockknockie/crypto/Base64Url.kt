package media.togi.knockknockie.crypto

import java.util.Base64

/** Base64url without padding: how keys, signatures, nonces and challenges travel. */
object Base64Url {
    fun encode(bytes: ByteArray): String = Base64.getUrlEncoder().withoutPadding().encodeToString(bytes)

    /** Null when [text] is not valid unpadded base64url. */
    fun decode(text: String): ByteArray? =
        if (text.any { it == '=' || it == '+' || it == '/' }) null
        else runCatching { Base64.getUrlDecoder().decode(text) }.getOrNull()
}
