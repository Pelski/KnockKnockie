package media.togi.knockknockie.crypto

import android.os.Build
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyInfo
import android.security.keystore.KeyProperties

import java.security.KeyFactory
import java.security.KeyPairGenerator
import java.security.KeyStore
import java.security.PrivateKey
import java.security.ProviderException
import java.security.Signature
import java.security.interfaces.ECPublicKey
import java.security.spec.ECGenParameterSpec

/**
 * Keys in the Android Keystore: EC P-256, ECDSA with SHA-256, StrongBox when the phone has it, otherwise the trusted
 * environment. They cannot be exported.
 *
 * What is deliberately not set: `setUnlockedDeviceRequired` and `setUserAuthenticationRequired`. Both would stop the
 * "Refuse" action of a notification from signing on a locked phone, and `setUnlockedDeviceRequired` would also break a
 * decision that WorkManager retries after the phone was locked again. Whether a person is present is asked in the app
 * itself (BiometricPrompt before every "Let in"), and the notification's "Let in" insists on an unlocked device by
 * itself (see `DecisionReceiver`), the same split as on iOS.
 */
class AndroidDeviceKeys : DeviceKeys {
    private fun keyStore(): KeyStore = KeyStore.getInstance(PROVIDER).apply { load(null) }

    override fun create(alias: String): DeviceKey {
        val store = keyStore()
        check(!store.containsAlias(alias)) { "key $alias exists" }
        try {
            generate(alias, strongBox = true)
        } catch (_: ProviderException) {
            // No StrongBox on this phone (StrongBoxUnavailableException, or the bare ProviderException some devices throw).
            generate(alias, strongBox = false)
        }
        return open(alias) ?: error("key $alias was not stored")
    }

    private fun generate(alias: String, strongBox: Boolean) =
        KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC, PROVIDER).apply {
            val spec = KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_SIGN)
                .setAlgorithmParameterSpec(ECGenParameterSpec("secp256r1"))
                .setDigests(KeyProperties.DIGEST_SHA256)
                .setIsStrongBoxBacked(strongBox)
                .build()
            initialize(spec)
        }.generateKeyPair()

    override fun open(alias: String): DeviceKey? {
        val store = keyStore()
        val privateKey = store.getKey(alias, null) as? PrivateKey ?: return null
        val publicKey = store.getCertificate(alias)?.publicKey as? ECPublicKey ?: return null
        return KeystoreKey(privateKey, x963(publicKey))
    }

    override fun delete(alias: String) {
        runCatching { keyStore().deleteEntry(alias) }
    }

    private class KeystoreKey(private val privateKey: PrivateKey, override val publicKey: ByteArray) : DeviceKey {
        override val protection: KeyProtection = protectionOf(privateKey)

        override fun sign(message: ByteArray): ByteArray {
            val signature = Signature.getInstance("SHA256withECDSA")
            signature.initSign(privateKey)
            signature.update(message)
            return EcdsaSignature.derToRaw(signature.sign())
        }
    }

    companion object {
        private const val PROVIDER = "AndroidKeyStore"

        /** `0x04 || X || Y` with both coordinates left-padded to 32 bytes. */
        fun x963(key: ECPublicKey): ByteArray {
            fun fixed(value: java.math.BigInteger): ByteArray {
                val bytes = value.toByteArray().dropWhile { it.toInt() == 0 }.toByteArray()
                require(bytes.size <= EcdsaSignature.COORDINATE_SIZE) { "coordinate too large" }
                return ByteArray(EcdsaSignature.COORDINATE_SIZE - bytes.size) + bytes
            }
            return byteArrayOf(0x04) + fixed(key.w.affineX) + fixed(key.w.affineY)
        }

        @Suppress("DEPRECATION") // isInsideSecureHardware is only read below API 31, where securityLevel does not exist.
        private fun protectionOf(key: PrivateKey): KeyProtection = runCatching {
            val info = KeyFactory.getInstance(key.algorithm, PROVIDER).getKeySpec(key, KeyInfo::class.java)
            if (Build.VERSION.SDK_INT >= 31) {
                when (info.securityLevel) {
                    KeyProperties.SECURITY_LEVEL_STRONGBOX -> KeyProtection.StrongBox
                    KeyProperties.SECURITY_LEVEL_TRUSTED_ENVIRONMENT -> KeyProtection.SecureHardware
                    KeyProperties.SECURITY_LEVEL_SOFTWARE -> KeyProtection.Software
                    else -> KeyProtection.Unknown
                }
            } else {
                if (info.isInsideSecureHardware) KeyProtection.SecureHardware else KeyProtection.Software
            }
        }.getOrDefault(KeyProtection.Unknown)
    }
}
