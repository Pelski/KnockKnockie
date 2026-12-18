package media.togi.knockknockie.model

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import media.togi.knockknockie.api.ApiError
import media.togi.knockknockie.api.PairBody
import media.togi.knockknockie.api.TransportError
import media.togi.knockknockie.crypto.keyId
import media.togi.knockknockie.crypto.publicKeyText
import media.togi.knockknockie.crypto.signature
import media.togi.knockknockie.crypto.Messages
import media.togi.knockknockie.data.Address
import media.togi.knockknockie.data.PairedServer
import media.togi.knockknockie.data.PairingCode
import media.togi.knockknockie.data.PairingLink
import media.togi.knockknockie.data.ServerAddress

sealed interface Screen {
    /** The state of the selected server (or pairing, when there is none). */
    data object Home : Screen
    data object Pair : Screen

    /** Scanning the pairing QR code, pushed from [Pair]. */
    data object Scan : Screen

    /** Typing the server address and the pairing code, pushed from [Pair]. */
    data object PairManual : Screen

    /** The first-launch introduction; never shown again once finished or skipped. */
    data object Onboarding : Screen

    /** Pairing worked: the server's name and the key fingerprint to compare with the console. */
    data class Paired(val serverId: String) : Screen

    /** Everything the server knows about a waiting knock, a browser that is let in, or an attempt. */
    data class KnockDetail(val requestId: String) : Screen
    data class SessionDetail(val sessionId: String) : Screen
    data class EntryDetail(val entryId: String) : Screen
}

/** The tabs of the home screen: who is knocking or let in now, the history of attempts, and this phone's settings. */
enum class HomeTab { Access, History, Settings }

/** Why pairing did not work. */
enum class PairFailure { BadAddress, InsecureAddress, NotAnOrigin, BadCode, TooManyAttempts, AlreadyPaired, TooManyDevices, KeyMismatch, Unreachable, ServerError, KeyFailed, Unknown }

/** Why unpairing did not reach the server. */
enum class UnpairFailure { Unreachable, StorageError, Unknown }

/** A server address and a pairing code that were scanned or opened from a link, waiting for the person to agree. */
data class PairingDraft(val origin: String, val token: String)

data class PairingState(
    val draft: PairingDraft? = null,
    val working: Boolean = false,
    val failure: PairFailure? = null,
)

data class AppState(
    val servers: List<PairedServer> = emptyList(),
    val selectedId: String? = null,
    val screen: Screen = Screen.Home,
    /** The tab of the home screen; it stays while a detail screen is open and when it is left. */
    val tab: HomeTab = HomeTab.Access,
    val pairing: PairingState = PairingState(),
    /** The knock to put first when several wait (the one a notification was about). */
    val focus: String? = null,
    val unpairing: Boolean = false,
    val unpairFailure: UnpairFailure? = null,
    /** Servers whose key is gone from the Keystore: they can only be removed. */
    val keyMissing: Set<String> = emptySet(),
) {
    val selected: PairedServer? get() = servers.firstOrNull { it.id == selectedId } ?: servers.firstOrNull()
}

/** The app's state and what the person does with it, apart from drawing it. */
class AppModel(private val env: AppEnvironment) : ViewModel() {
    private val mutableState = MutableStateFlow(AppState())
    val state: StateFlow<AppState> = mutableState.asStateFlow()

    private val models = HashMap<String, ServerModel>()
    private var presence: Presence? = null
    private var isForeground = false
    private val registrar = PushRegistrar(env)

    init {
        val servers = env.store.servers()
        val selected = env.store.selectedId?.takeIf { id -> servers.any { it.id == id } } ?: servers.firstOrNull()?.id
        val missing = servers.filter { env.keys.open(it.keyAlias) == null }.map { it.id }.toSet()
        mutableState.value = AppState(
            servers = servers,
            selectedId = selected,
            screen = if (servers.isNotEmpty()) Screen.Home else if (env.store.onboarded) Screen.Pair else Screen.Onboarding,
            keyMissing = missing,
        )
    }

    val pushAvailable: Boolean get() = env.pushAvailable
    val allowCleartext: Boolean get() = env.allowCleartext

    /** Whether the notification permission was asked for already. */
    var notificationsAsked: Boolean
        get() = env.store.askedNotifications
        set(value) {
            env.store.askedNotifications = value
        }
    val defaultDeviceName: String get() = env.deviceName()

    /** Set by the activity that can show the biometric prompt. */
    fun setPresence(value: Presence?) {
        presence = value
    }

    /** The model of [server], or null when its key is gone. */
    fun model(server: PairedServer): ServerModel? {
        models[server.id]?.let { return it }
        val key = env.keys.open(server.keyAlias) ?: return null
        val model = ServerModel(
            server = server,
            api = env.api(server, key),
            signer = GateSigner(key, env::nowSeconds),
            scope = viewModelScope,
            presence = { presence },
            onPending = { env.clearKnockNotifications(server.id, it) },
            defaults = env.store.letInDefaults(server.id),
            saveDefaults = { env.store.setLetInDefaults(server.id, it) },
            sessionNames = env.store.sessionNames(server.id),
            // A read that finishes after the server was forgotten must not bring its names back.
            saveSessionNames = { if (mutableState.value.servers.any { s -> s.id == server.id }) env.store.setSessionNames(server.id, it) },
        )
        models[server.id] = model
        return model
    }

    /** The key of [server] as the Keystore holds it now; null when it is gone. */
    fun deviceKey(server: PairedServer): media.togi.knockknockie.crypto.DeviceKey? = env.keys.open(server.keyAlias)

    // Life cycle

    /** The app is in front: the selected server is read and kept live, and push is registered. */
    fun onForeground() {
        isForeground = true
        selectedModel()?.let {
            it.startEvents()
            viewModelScope.launch { it.refresh() }
        }
        registerPush()
    }

    fun onBackground() {
        isForeground = false
        models.values.forEach { it.stopEvents() }
    }

    private fun selectedModel(): ServerModel? = mutableState.value.selected?.let { model(it) }

    fun registerPush() {
        if (!env.pushAvailable) return
        viewModelScope.launch {
            val token = env.pushToken() ?: return@launch
            registrar.register(token)
        }
    }

    // Navigation

    fun select(serverId: String) {
        if (mutableState.value.servers.none { it.id == serverId }) return
        models.values.forEach { it.stopEvents() }
        env.store.selectedId = serverId
        mutableState.update { it.copy(selectedId = serverId, screen = Screen.Home, tab = HomeTab.Access, focus = null) }
        if (isForeground) onForeground()
    }

    fun showTab(tab: HomeTab) = mutableState.update { it.copy(tab = tab) }

    fun showPairing() {
        mutableState.update { it.copy(screen = Screen.Pair, pairing = PairingState()) }
    }

    fun showScan() = mutableState.update { it.copy(screen = Screen.Scan, pairing = PairingState()) }

    fun showManualPairing() = mutableState.update { it.copy(screen = Screen.PairManual, pairing = PairingState()) }

    /** Back: from the scanner and the typed form to pairing, from every other screen but the first one to the state screen. */
    fun back(): Boolean {
        val state = mutableState.value
        return when {
            state.screen == Screen.Home || state.screen == Screen.Onboarding -> false
            state.screen == Screen.Pair && state.servers.isEmpty() -> false
            state.screen == Screen.Scan || state.screen == Screen.PairManual -> {
                mutableState.update { it.copy(screen = Screen.Pair, pairing = PairingState()) }
                true
            }
            // The tab stays: back from a detail screen leaves the history where it was.
            else -> {
                mutableState.update { it.copy(screen = Screen.Home, pairing = PairingState()) }
                true
            }
        }
    }

    /** The introduction was read or skipped: on to pairing, or home when a server is paired already. */
    fun finishOnboarding() {
        env.store.onboarded = true
        mutableState.update { it.copy(screen = if (it.servers.isEmpty()) Screen.Pair else Screen.Home) }
    }

    /** The success screen of pairing was read. */
    fun finishPaired() {
        mutableState.update { it.copy(screen = Screen.Home) }
    }

    fun showKnock(requestId: String) = mutableState.update { it.copy(screen = Screen.KnockDetail(requestId)) }

    fun showSession(sessionId: String) = mutableState.update { it.copy(screen = Screen.SessionDetail(sessionId)) }

    fun showEntry(entryId: String) = mutableState.update { it.copy(screen = Screen.EntryDetail(entryId)) }

    /** A notification was tapped: show that server's Access tab and, among several knocks, that one first. */
    fun openKnock(serverId: String?, requestId: String?, token: String?) {
        // The activity is exported: extras from any other app are ignored, only the app's own notifications carry the token.
        if (token == null || !java.security.MessageDigest.isEqual(token.toByteArray(), env.store.focusToken().toByteArray())) return
        val servers = mutableState.value.servers
        val target = servers.firstOrNull { it.id == serverId } ?: servers.firstOrNull { it.id == mutableState.value.selectedId }
        if (target == null) return
        if (target.id != mutableState.value.selectedId) select(target.id)
        mutableState.update { it.copy(screen = Screen.Home, tab = HomeTab.Access, focus = requestId) }
        viewModelScope.launch { model(target)?.refresh() }
    }

    // Pairing

    /** A scanned QR code or an opened link. Returns false when the text is not a pairing link. */
    fun receiveLink(text: String): Boolean {
        val link = PairingLink.parse(text) ?: return false
        // A confirmation the person is looking at is never replaced from outside: another app could swap the address
        // under their finger. They cancel it first.
        if (mutableState.value.pairing.draft != null || mutableState.value.pairing.working) return true
        val draft = when (val address = ServerAddress.parse(link.address, env.allowCleartext)) {
            is Address.Valid -> PairingDraft(address.origin, link.token)
            Address.Insecure -> return fail(PairFailure.InsecureAddress)
            Address.NotAnOrigin -> return fail(PairFailure.NotAnOrigin)
            Address.Malformed -> return fail(PairFailure.BadAddress)
        }
        mutableState.update { it.copy(screen = Screen.Pair, pairing = PairingState(draft = draft)) }
        return true
    }

    private fun fail(failure: PairFailure): Boolean {
        mutableState.update { it.copy(screen = Screen.Pair, pairing = PairingState(failure = failure)) }
        return true
    }

    fun cancelDraft() {
        mutableState.update { it.copy(pairing = PairingState()) }
    }

    /** The typed address and code (the address field may also hold a whole `knockie://pair` link). */
    fun pairTyped(addressText: String, codeText: String, deviceName: String) {
        // A whole link pasted into the address field gets the same confirmation as a scanned one.
        if (PairingLink.parse(addressText) != null) {
            receiveLink(addressText)
            return
        }
        pair(addressText, PairingCode.normalize(codeText), deviceName)
    }

    /** The person agreed to the draft they saw. */
    fun confirmDraft(deviceName: String) {
        val draft = mutableState.value.pairing.draft ?: return
        pair(draft.origin, draft.token, deviceName)
    }

    private fun pair(addressText: String, token: String, deviceName: String) {
        if (mutableState.value.pairing.working) return
        val origin = when (val address = ServerAddress.parse(addressText, env.allowCleartext)) {
            is Address.Valid -> address.origin
            Address.Insecure -> return setFailure(PairFailure.InsecureAddress)
            Address.NotAnOrigin -> return setFailure(PairFailure.NotAnOrigin)
            Address.Malformed -> return setFailure(PairFailure.BadAddress)
        }
        if (token.isEmpty()) return setFailure(PairFailure.BadCode)
        mutableState.update { it.copy(pairing = it.pairing.copy(working = true, failure = null)) }
        viewModelScope.launch {
            val id = env.newId()
            val alias = PairedServer.keyAlias(id)
            try {
                val key = try {
                    env.keys.create(alias)
                } catch (e: Exception) {
                    if (e is CancellationException) throw e
                    return@launch setFailure(PairFailure.KeyFailed)
                }
                val name = deviceName.trim().ifEmpty { env.deviceName() }
                try {
                    val answer = env.pair(
                        origin,
                        PairBody(token, name, "android", key.publicKeyText, key.signature(Messages.pair(key.keyId, token))),
                    )
                    // The key the server enrolled must be the one this phone made. A server that answers with another
                    // key id (a relay in the middle) would otherwise make the owner's cross-check pass for the wrong key.
                    if (answer.keyId != key.keyId) throw KeyMismatch()
                    val server = PairedServer(
                        id = id,
                        name = answer.serverName,
                        url = origin,
                        keyId = key.keyId,
                        deviceId = answer.deviceId,
                        deviceName = name,
                        approve = answer.approve,
                        pairedAtSeconds = env.nowSeconds(),
                    )
                    val servers = mutableState.value.servers + server
                    env.store.saveServers(servers)
                    env.store.selectedId = id
                    models.values.forEach { it.stopEvents() }
                    env.store.onboarded = true
                    mutableState.update { it.copy(servers = servers, selectedId = id, screen = Screen.Paired(id), tab = HomeTab.Access, pairing = PairingState(), focus = null) }
                    if (isForeground) onForeground() else registerPush()
                } catch (e: CancellationException) {
                    env.keys.delete(alias)
                    throw e
                } catch (e: Exception) {
                    env.keys.delete(alias)
                    setFailure(pairFailureOf(e))
                }
            } finally {
                mutableState.update { it.copy(pairing = it.pairing.copy(working = false)) }
            }
        }
    }

    private fun setFailure(failure: PairFailure) {
        mutableState.update { it.copy(pairing = it.pairing.copy(failure = failure)) }
    }

    private class KeyMismatch : Exception()

    private fun pairFailureOf(e: Throwable): PairFailure = when (e) {
        is KeyMismatch -> PairFailure.KeyMismatch
        is TransportError -> PairFailure.Unreachable
        is ApiError -> when {
            e.status == 429 -> PairFailure.TooManyAttempts
            e.code == "already_paired" -> PairFailure.AlreadyPaired
            e.code == "too_many_devices" -> PairFailure.TooManyDevices
            e.status in 400..499 -> PairFailure.BadCode
            e.status >= 500 -> PairFailure.ServerError
            else -> PairFailure.Unknown
        }
        else -> PairFailure.Unknown
    }

    // Unpairing

    /** The device removes itself on the server, then forgets the server and its key. */
    fun unpair(serverId: String) {
        val server = mutableState.value.servers.firstOrNull { it.id == serverId } ?: return
        if (mutableState.value.unpairing) return
        mutableState.update { it.copy(unpairing = true, unpairFailure = null) }
        viewModelScope.launch {
            try {
                val key = env.keys.open(server.keyAlias)
                if (key != null) {
                    try {
                        env.api(server, key).deleteDevice()
                    } catch (e: CancellationException) {
                        throw e
                    } catch (e: ApiError) {
                        // The server could not save the removal: this phone is still paired there, and stays paired here.
                        if (GateFailure.of(e) == GateFailure.StorageError) return@launch mutableState.update { it.copy(unpairFailure = UnpairFailure.StorageError) }
                        // 401: the server no longer knows this phone, so there is nothing to remove there.
                        if (e.status != 401) return@launch mutableState.update { it.copy(unpairFailure = UnpairFailure.Unknown) }
                    } catch (e: TransportError) {
                        return@launch mutableState.update { it.copy(unpairFailure = UnpairFailure.Unreachable) }
                    } catch (e: Exception) {
                        return@launch mutableState.update { it.copy(unpairFailure = UnpairFailure.Unknown) }
                    }
                }
                forget(serverId)
            } finally {
                mutableState.update { it.copy(unpairing = false) }
            }
        }
    }

    /** Removes the server from this phone only (it could not be told, or its key is gone). */
    fun forget(serverId: String) {
        val server = mutableState.value.servers.firstOrNull { it.id == serverId } ?: return
        models.remove(serverId)?.stopEvents()
        env.keys.delete(server.keyAlias)
        env.store.setRegisteredPushToken(serverId, null)
        env.store.setLetInDefaults(serverId, null)
        env.store.setSessionNames(serverId, emptyMap())
        val servers = mutableState.value.servers.filterNot { it.id == serverId }
        env.store.saveServers(servers)
        val selected = if (mutableState.value.selectedId == serverId) servers.firstOrNull()?.id else mutableState.value.selectedId
        env.store.selectedId = selected
        mutableState.update {
            it.copy(
                servers = servers,
                selectedId = selected,
                screen = if (servers.isEmpty()) Screen.Pair else Screen.Home,
                tab = HomeTab.Access,
                keyMissing = it.keyMissing - serverId,
                unpairFailure = null,
                focus = null,
            )
        }
        if (isForeground) onForeground()
    }
}
