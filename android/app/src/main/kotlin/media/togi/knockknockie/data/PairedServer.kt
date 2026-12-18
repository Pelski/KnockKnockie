package media.togi.knockknockie.data

import java.net.URI
import java.net.URLDecoder
import java.util.Locale
import kotlinx.serialization.Serializable

/** One server this phone is paired with. Its key is in the Keystore under [keyAlias]; nothing secret is stored here. */
@Serializable
data class PairedServer(
    /** Local identifier, also the suffix of the key alias. */
    val id: String,
    /** The server's own name for itself, as told when pairing. */
    val name: String,
    /** The origin of the app API, e.g. `https://knock.example.com`. */
    val url: String,
    val keyId: String,
    /** The server's id of this device; push messages carry it. */
    val deviceId: String,
    val deviceName: String,
    val approve: Boolean,
    val pairedAtSeconds: Long,
) {
    val keyAlias: String get() = keyAlias(id)

    /** What to call the server when it has no name. */
    val title: String get() = name.ifBlank { hostOf(url) }

    companion object {
        fun keyAlias(id: String) = "kk-$id"
    }
}

fun hostOf(url: String): String = runCatching { URI(url).host }.getOrNull() ?: url

/** A server address the person typed or scanned, made into the origin the API lives at. */
sealed interface Address {
    data class Valid(val origin: String) : Address

    /** Not an address at all. */
    data object Malformed : Address

    /** A plain `http://` address in a build that only talks TLS. */
    data object Insecure : Address

    /** An address with a path, a query or credentials: the API is published on a host of its own. */
    data object NotAnOrigin : Address
}

object ServerAddress {
    /** [allowCleartext] is true for debug builds only (a server on the local network). */
    fun parse(input: String, allowCleartext: Boolean): Address {
        val text = input.trim()
        if (text.isEmpty() || text.any { it.isWhitespace() }) return Address.Malformed
        val withScheme = if ("://" in text) text else "https://$text"
        val uri = try {
            URI(withScheme)
        } catch (_: Exception) {
            return Address.Malformed
        }
        val scheme = uri.scheme?.lowercase(Locale.ROOT) ?: return Address.Malformed
        if (scheme != "https" && scheme != "http") return Address.Malformed
        val host = uri.host?.lowercase(Locale.ROOT)?.takeIf { it.isNotEmpty() } ?: return Address.Malformed
        if (uri.userInfo != null || uri.rawQuery != null || uri.rawFragment != null) return Address.NotAnOrigin
        if (!uri.rawPath.isNullOrEmpty() && uri.rawPath != "/") return Address.NotAnOrigin
        if (scheme == "http" && !allowCleartext) return Address.Insecure
        // `URI.host` keeps the brackets of an IPv6 literal.
        val port = if (uri.port == -1) "" else ":${uri.port}"
        return Address.Valid("$scheme://$host$port")
    }
}

/** The pairing code as typed or as carried by a link: 26 Crockford base32 characters, hyphens and spaces are decoration. */
object PairingCode {
    fun normalize(input: String): String = input.filterNot { it == '-' || it.isWhitespace() }.uppercase(Locale.ROOT)
}

/** `knockie://pair?u=<api url>&t=<token>` (what `knockknockie pair` prints and its QR code holds). */
data class PairingLink(val address: String, val token: String) {
    companion object {
        fun parse(text: String): PairingLink? {
            val trimmed = text.trim()
            val prefix = "knockie://pair"
            if (!trimmed.startsWith(prefix, ignoreCase = true)) return null
            val rest = trimmed.substring(prefix.length)
            if (rest.isNotEmpty() && rest[0] != '?' && rest[0] != '/') return null
            val query = rest.substringAfter('?', "")
            val values = query.substringBefore('#').split('&').filter { it.isNotEmpty() }.associate {
                val name = it.substringBefore('=')
                val value = it.substringAfter('=', "")
                runCatching { URLDecoder.decode(name, "UTF-8") }.getOrDefault(name) to runCatching { URLDecoder.decode(value, "UTF-8") }.getOrDefault(value)
            }
            val address = values["u"]?.takeIf { it.isNotBlank() } ?: return null
            val token = values["t"]?.let(PairingCode::normalize)?.takeIf { it.isNotEmpty() } ?: return null
            return PairingLink(address, token)
        }
    }
}
