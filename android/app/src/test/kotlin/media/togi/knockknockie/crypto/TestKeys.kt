package media.togi.knockknockie.crypto

import java.math.BigInteger
import java.security.AlgorithmParameters
import java.security.KeyFactory
import java.security.KeyPairGenerator
import java.security.PrivateKey
import java.security.PublicKey
import java.security.Signature
import java.security.interfaces.ECPublicKey
import java.security.spec.ECGenParameterSpec
import java.security.spec.ECParameterSpec
import java.security.spec.ECPoint
import java.security.spec.ECPrivateKeySpec
import java.security.spec.ECPublicKeySpec

private val p256: ECParameterSpec = AlgorithmParameters.getInstance("EC")
    .apply { init(ECGenParameterSpec("secp256r1")) }
    .getParameterSpec(ECParameterSpec::class.java)

/** A P-256 key in memory, for tests: signs the way the Keystore key does (DER from the provider, raw on the wire). */
class SoftwareKey(private val privateKey: PrivateKey, override val publicKey: ByteArray) : DeviceKey {
    override val protection = KeyProtection.Software

    override fun sign(message: ByteArray): ByteArray {
        val signature = Signature.getInstance("SHA256withECDSA")
        signature.initSign(privateKey)
        signature.update(message)
        return EcdsaSignature.derToRaw(signature.sign())
    }

    companion object {
        fun generate(): SoftwareKey {
            val pair = KeyPairGenerator.getInstance("EC").apply { initialize(ECGenParameterSpec("secp256r1")) }.generateKeyPair()
            return SoftwareKey(pair.private, AndroidDeviceKeys.x963(pair.public as ECPublicKey))
        }

        /** The published test key of `vectors.json`: a hex scalar and its X9.63 public key. */
        fun fromScalar(hex: String, publicKey: ByteArray): SoftwareKey =
            SoftwareKey(KeyFactory.getInstance("EC").generatePrivate(ECPrivateKeySpec(BigInteger(hex, 16), p256)), publicKey)
    }
}

/** Checks a signature the way the server does. Both low and high `s` are accepted. */
object Verify {
    fun publicKey(x963: ByteArray): PublicKey {
        require(x963.size == 65 && x963[0].toInt() == 4) { "not an X9.63 uncompressed point" }
        val x = BigInteger(1, x963.copyOfRange(1, 33))
        val y = BigInteger(1, x963.copyOfRange(33, 65))
        return KeyFactory.getInstance("EC").generatePublic(ECPublicKeySpec(ECPoint(x, y), p256))
    }

    fun signature(rawSignature: String, message: String, publicKey: ByteArray): Boolean {
        val raw = Base64Url.decode(rawSignature) ?: return false
        if (raw.size != EcdsaSignature.RAW_SIZE) return false
        val verifier = Signature.getInstance("SHA256withECDSA")
        verifier.initVerify(publicKey(publicKey))
        verifier.update(message.toByteArray(Charsets.UTF_8))
        return verifier.verify(EcdsaSignature.rawToDer(raw))
    }
}

fun hex(text: String): ByteArray = ByteArray(text.length / 2) { text.substring(it * 2, it * 2 + 2).toInt(16).toByte() }
