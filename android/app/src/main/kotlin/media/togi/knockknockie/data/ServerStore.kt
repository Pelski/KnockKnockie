package media.togi.knockknockie.data

import android.content.Context
import androidx.core.content.edit
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.builtins.MapSerializer
import kotlinx.serialization.builtins.serializer
import media.togi.knockknockie.api.WireJson
import media.togi.knockknockie.model.LetInDefaults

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

    /** What the primary "Let in" approves on this server; the initial defaults until the person chooses otherwise. */
    fun letInDefaults(serverId: String): LetInDefaults

    /** Remembers [defaults] for this server; null forgets them (the server was unpaired). */
    fun setLetInDefaults(serverId: String, defaults: LetInDefaults?)

    /**
     * The names this phone gave to the active browser sessions of one pairing, by the server's opaque session id. They
     * stay on the phone: never sent, never logged.
     */
    fun sessionNames(serverId: String): Map<String, String>

    /** Remembers [names] for this pairing; an empty map forgets them (the server was unpaired). */
    fun setSessionNames(serverId: String, names: Map<String, String>)
}

/** [ServerStore] in the app's private SharedPreferences. */
class PrefsServerStore(context: Context) : ServerStore {
    private val prefs = context.applicationContext.getSharedPreferences("knockie", Context.MODE_PRIVATE)
    private val serversSerializer = ListSerializer(PairedServer.serializer())
    private val tokensSerializer = MapSerializer(String.serializer(), String.serializer())
    private val sessionNamesSerializer = MapSerializer(String.serializer(), tokensSerializer)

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

    override fun letInDefaults(serverId: String): LetInDefaults = LetInDefaults.decode(letInValues()[serverId])

    override fun setLetInDefaults(serverId: String, defaults: LetInDefaults?) {
        val updated = letInValues().toMutableMap().also { if (defaults == null) it.remove(serverId) else it[serverId] = defaults.encode() }
        prefs.edit { putString(LET_IN_DEFAULTS, WireJson.encodeToString(tokensSerializer, updated)) }
    }

    override fun sessionNames(serverId: String): Map<String, String> = allSessionNames()[serverId].orEmpty()

    override fun setSessionNames(serverId: String, names: Map<String, String>) {
        val updated = allSessionNames().toMutableMap().also { if (names.isEmpty()) it.remove(serverId) else it[serverId] = names }
        prefs.edit { putString(SESSION_NAMES, WireJson.encodeToString(sessionNamesSerializer, updated)) }
    }

    private fun allSessionNames(): Map<String, Map<String, String>> =
        prefs.getString(SESSION_NAMES, null)?.let { runCatching { WireJson.decodeFromString(sessionNamesSerializer, it) }.getOrNull() }.orEmpty()

    private fun letInValues(): Map<String, String> =
        prefs.getString(LET_IN_DEFAULTS, null)?.let { runCatching { WireJson.decodeFromString(tokensSerializer, it) }.getOrNull() }.orEmpty()

    private companion object {
        const val LET_IN_DEFAULTS = "letInDefaults"
        const val SESSION_NAMES = "sessionNames"
        const val SERVERS = "servers"
        const val SELECTED = "selected"
        const val PUSH_TOKENS = "pushTokens"
        const val ASKED_NOTIFICATIONS = "askedNotifications"
        const val FOCUS_TOKEN = "focusToken"
        const val ONBOARDED = "onboarded"
    }
}
