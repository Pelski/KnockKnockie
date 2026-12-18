package media.togi.knockknockie

import android.app.Application
import android.content.Context
import android.os.Build
import java.util.Locale
import java.util.UUID
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import media.togi.knockknockie.api.GateApi
import media.togi.knockknockie.api.HttpGateApi
import media.togi.knockknockie.api.HttpPairing
import media.togi.knockknockie.api.PairAnswer
import media.togi.knockknockie.api.PairBody
import media.togi.knockknockie.crypto.AndroidDeviceKeys
import media.togi.knockknockie.crypto.DeviceKey
import media.togi.knockknockie.crypto.DeviceKeys
import media.togi.knockknockie.data.PairedServer
import media.togi.knockknockie.data.PrefsServerStore
import media.togi.knockknockie.data.ServerStore
import media.togi.knockknockie.model.AppEnvironment
import media.togi.knockknockie.push.Notifications
import media.togi.knockknockie.push.PushPlatform

class KnockieApp : Application() {
    val container: AppContainer by lazy { AppContainer(this) }

    override fun onCreate() {
        super.onCreate()
        Notifications.createChannels(this)
    }
}

/** The device's implementation of [AppEnvironment]: SharedPreferences, the Keystore, HttpURLConnection, FCM. */
class AppContainer(private val context: Context) : AppEnvironment {
    /** For work that has to outlive a screen (a new push token). */
    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)

    override val store: ServerStore = PrefsServerStore(context)
    override val keys: DeviceKeys = AndroidDeviceKeys()
    override val allowCleartext: Boolean = BuildConfig.DEBUG
    override val pushAvailable: Boolean = PushPlatform.AVAILABLE

    /** Make and model only: the name a person gave their phone often has their own name in it. It can be edited when pairing. */
    override fun deviceName(): String {
        val model = Build.MODEL.orEmpty()
        val maker = Build.MANUFACTURER.orEmpty().replaceFirstChar { it.titlecase(Locale.ROOT) }
        val name = if (model.startsWith(maker, ignoreCase = true) || maker.isEmpty()) model else "$maker $model"
        return name.ifBlank { "Android" }.take(64)
    }

    override fun nowSeconds(): Long = System.currentTimeMillis() / 1000

    override fun newId(): String = UUID.randomUUID().toString()

    override fun api(server: PairedServer, key: DeviceKey): GateApi = HttpGateApi(server.url, key)

    override suspend fun pair(origin: String, body: PairBody): PairAnswer = HttpPairing.pair(origin, body)

    override suspend fun pushToken(): String? = PushPlatform.token()

    override fun clearKnockNotifications(serverId: String, keep: Set<String>) = Notifications.clear(context, serverId, keep)
}
