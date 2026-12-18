package media.togi.knockknockie.model

import media.togi.knockknockie.api.GateApi
import media.togi.knockknockie.api.PairAnswer
import media.togi.knockknockie.api.PairBody
import media.togi.knockknockie.crypto.DeviceKey
import media.togi.knockknockie.crypto.DeviceKeys
import media.togi.knockknockie.data.PairedServer
import media.togi.knockknockie.data.ServerStore

/** Everything the app's logic needs from the platform; the device implements it once, tests with fakes. */
interface AppEnvironment {
    val store: ServerStore
    val keys: DeviceKeys

    /** True in debug builds only: a server on the local network may speak plain HTTP. */
    val allowCleartext: Boolean

    /** Whether push (FCM) is compiled into this build. */
    val pushAvailable: Boolean

    fun deviceName(): String

    fun nowSeconds(): Long

    fun newId(): String

    fun api(server: PairedServer, key: DeviceKey): GateApi

    suspend fun pair(origin: String, body: PairBody): PairAnswer

    /** The FCM token of this install; null without push or when it cannot be had. */
    suspend fun pushToken(): String?

    /** Removes the notifications about knocks of [serverId] that are not among [keep] any more. */
    fun clearKnockNotifications(serverId: String, keep: Set<String>)
}

/** Tells every paired server this install's push token, once per token. */
class PushRegistrar(private val env: AppEnvironment) {
    suspend fun register(token: String) {
        for (server in env.store.servers()) {
            if (env.store.registeredPushToken(server.id) == token) continue
            val key = env.keys.open(server.keyAlias) ?: continue
            try {
                env.api(server, key).putPush("fcm", token)
                env.store.setRegisteredPushToken(server.id, token)
            } catch (e: kotlinx.coroutines.CancellationException) {
                throw e
            } catch (_: Exception) {
                // The next time the app opens it tries again.
            }
        }
    }
}
