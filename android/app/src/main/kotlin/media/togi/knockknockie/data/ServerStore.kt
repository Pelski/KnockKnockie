package media.togi.knockknockie.data

import android.content.Context
import androidx.core.content.edit
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.builtins.MapSerializer
import kotlinx.serialization.builtins.serializer
import media.togi.knockknockie.api.WireJson

/** What the app remembers between runs: the paired servers and which one is shown. */
interface ServerStore {
    fun servers(): List<PairedServer>

    fun saveServers(servers: List<PairedServer>)

    var selectedId: String?

    /** Whether the notification permission was asked for already (it is asked once). */
    var askedNotifications: Boolean

    /** The first-launch introduction was finished or skipped; it is never shown again. */
    var onboarded: Boolean

    /**
     * A secret the app puts in the intents of its own notifications. `MainActivity` is exported (it has to be, for the
     * launcher and for pairing links), so any app can start it with extras; only an intent that carries this token may
     * choose which knock is shown first.
     */
    fun focusToken(): String

    /** The push token last registered with this server, so it is sent again only when it changed. */
    fun registeredPushToken(serverId: String): String?

    fun setRegisteredPushToken(serverId: String, token: String?)
}

/** [ServerStore] in the app's private SharedPreferences. */
class PrefsServerStore(context: Context) : ServerStore {
    private val prefs = context.applicationContext.getSharedPreferences("knockie", Context.MODE_PRIVATE)
    private val serversSerializer = ListSerializer(PairedServer.serializer())
    private val tokensSerializer = MapSerializer(String.serializer(), String.serializer())

    override fun servers(): List<PairedServer> =
        prefs.getString(SERVERS, null)?.let { runCatching { WireJson.decodeFromString(serversSerializer, it) }.getOrNull() }.orEmpty()

    override fun saveServers(servers: List<PairedServer>) {
        prefs.edit { putString(SERVERS, WireJson.encodeToString(serversSerializer, servers)) }
    }

    override var selectedId: String?
        get() = prefs.getString(SELECTED, null)
        set(value) {
            prefs.edit { putString(SELECTED, value) }
        }

    override var askedNotifications: Boolean
        get() = prefs.getBoolean(ASKED_NOTIFICATIONS, false)
        set(value) {
            prefs.edit { putBoolean(ASKED_NOTIFICATIONS, value) }
        }

    override var onboarded: Boolean
        get() = prefs.getBoolean(ONBOARDED, false)
        set(value) {
            prefs.edit { putBoolean(ONBOARDED, value) }
        }

    override fun focusToken(): String {
        prefs.getString(FOCUS_TOKEN, null)?.let { return it }
        val fresh = media.togi.knockknockie.crypto.Base64Url.encode(ByteArray(16).also(java.security.SecureRandom()::nextBytes))
        prefs.edit { putString(FOCUS_TOKEN, fresh) }
        return fresh
    }

    private fun tokens(): Map<String, String> =
        prefs.getString(PUSH_TOKENS, null)?.let { runCatching { WireJson.decodeFromString(tokensSerializer, it) }.getOrNull() }.orEmpty()

    override fun registeredPushToken(serverId: String): String? = tokens()[serverId]

    override fun setRegisteredPushToken(serverId: String, token: String?) {
        val updated = tokens().toMutableMap().also { if (token == null) it.remove(serverId) else it[serverId] = token }
        prefs.edit { putString(PUSH_TOKENS, WireJson.encodeToString(tokensSerializer, updated)) }
    }

    private companion object {
        const val SERVERS = "servers"
        const val SELECTED = "selected"
        const val PUSH_TOKENS = "pushTokens"
        const val ASKED_NOTIFICATIONS = "askedNotifications"
        const val FOCUS_TOKEN = "focusToken"
        const val ONBOARDED = "onboarded"
    }
}
