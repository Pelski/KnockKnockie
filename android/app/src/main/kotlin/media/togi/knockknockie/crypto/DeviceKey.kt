package media.togi.knockknockie.crypto

import java.security.MessageDigest

/** Where the private key physically lives, as far as the platform admits it. */
enum class KeyProtection { StrongBox, SecureHardware, Software, Unknown }

/**
 * The phone's P-256 signing key for one server. Everything the phone sends is signed with it. The private half is never
 * readable: the implementation on the device is an Android Keystore key.
 */
interface DeviceKey {
    /** The public key as an X9.63 uncompressed point: `0x04 || X || Y`, 65 bytes. */
    val publicKey: ByteArray

    val protection: KeyProtection

    /** ECDSA over SHA-256 of [message], raw `r || s` (64 bytes). */
    fun sign(message: ByteArray): ByteArray
}

/** The first 16 lowercase hex characters of the SHA-256 of the public key. */
val DeviceKey.keyId: String
    get() = keyIdOf(publicKey)

fun keyIdOf(publicKey: ByteArray): String =
    MessageDigest.getInstance("SHA-256").digest(publicKey).take(8).joinToString("") { "%02x".format(it) }

val DeviceKey.publicKeyText: String
    get() = Base64Url.encode(publicKey)

/** Signs the UTF-8 bytes of [message]; the signature as it goes on the wire. */
fun DeviceKey.signature(message: String): String = Base64Url.encode(sign(message.toByteArray(Charsets.UTF_8)))

/** Creates, opens and forgets the keys, one per paired server. */
interface DeviceKeys {
    /** A new key under [alias]; replaces nothing (fails if it exists). */
    fun create(alias: String): DeviceKey

    /** The key under [alias], or null when it is gone (the app was restored on another phone, for one). */
    fun open(alias: String): DeviceKey?

    fun delete(alias: String)
}
