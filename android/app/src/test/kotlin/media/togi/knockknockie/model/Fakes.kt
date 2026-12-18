package media.togi.knockknockie.model

import java.time.Instant
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.flow
import media.togi.knockknockie.api.ApiError
import media.togi.knockknockie.api.AppRef
import media.togi.knockknockie.api.Grant
import media.togi.knockknockie.api.DecisionAnswer
import media.togi.knockknockie.api.DecisionBody
import media.togi.knockknockie.api.DeviceInfo
import media.togi.knockknockie.api.EndingBody
import media.togi.knockknockie.api.GateApi
import media.togi.knockknockie.api.GateRequest
import media.togi.knockknockie.api.GateSession
import media.togi.knockknockie.api.GateState
import media.togi.knockknockie.api.PairAnswer
import media.togi.knockknockie.api.PairBody
import media.togi.knockknockie.api.RequestState
import media.togi.knockknockie.api.StreamEvent
import media.togi.knockknockie.crypto.DeviceKey
import media.togi.knockknockie.crypto.DeviceKeys
import media.togi.knockknockie.crypto.SoftwareKey
import media.togi.knockknockie.data.PairedServer
import media.togi.knockknockie.data.ServerStore

val T0: Instant = Instant.parse("2026-12-14T10:00:00Z")

fun request(
    id: String = "r1",
    code: String = "47",
    host: String = "stats.example.com",
    ip: String? = "198.51.100.7",
    expiresIn: Long = 300,
    app: AppRef = AppRef(host, host),
) = GateRequest(
    id = id, challenge = "challenge-$id", code = code, state = RequestState.Pending, host = host, ip = ip, country = "PL",
    createdAt = T0, expiresAt = T0.plusSeconds(expiresIn), app = app,
)

fun session(id: String = "s1", grants: List<Grant> = listOf(Grant("stats.example.com", "stats.example.com", T0.plusSeconds(3600), "r0", "dev"))) =
    GateSession(id = id, challenge = "sc-$id", host = "stats.example.com", createdAt = T0, expiresAt = T0.plusSeconds(3600), grants = grants)

fun server(id: String = "local1", url: String = "https://knock.example.com", deviceId: String = "dev1", approve: Boolean = true) = PairedServer(
    id = id, name = "Home", url = url, keyId = "0000000000000000", deviceId = deviceId, deviceName = "Pixel", approve = approve, pairedAtSeconds = 1,
)

/** A [GateApi] that answers from fields and remembers what it was asked. */
class FakeApi : GateApi {
    var state = GateState(serverName = "Home", device = DeviceInfo("Pixel", true))
    var failure: Throwable? = null
    var decideFailure: Throwable? = null
    var endFailure: Throwable? = null
    var undoFailure: Throwable? = null
    val undos = mutableListOf<media.togi.knockknockie.api.UndoBody>()
    private val refused = mutableMapOf<String, GateRequest>()
    val decisions = mutableListOf<DecisionBody>()
    val endings = mutableListOf<EndingBody>()
    val pushed = mutableListOf<Pair<String, String>>()
    var stateCalls = 0
    var clock: () -> Long = { 0 }
    val stateTimes = mutableListOf<Long>()
    var gate: kotlinx.coroutines.CompletableDeferred<Unit>? = null
    var deleted = false
    var deleteFailure: Throwable? = null
    val stream = MutableSharedFlow<StreamEvent>(extraBufferCapacity = 16)
    var streamFailure: Throwable? = null
    var streamOpens = 0

    override suspend fun state(): GateState {
        stateCalls++
        stateTimes += clock()
        gate?.await()
        failure?.let { throw it }
        return state
    }

    /** The shortest and longest session the fake server gives; null: it gives what is asked and says nothing, like a server that predates the answer. */
    var sessionBounds: IntRange? = null

    override suspend fun decide(body: DecisionBody): DecisionAnswer {
        decideFailure?.let { throw it }
        decisions += body
        val request = state.pending.first { it.id == body.requestId }
        state = state.copy(pending = state.pending.filterNot { it.id == body.requestId })
        if (body.decision != "approve") refused[request.id] = request
        val approved = body.decision == "approve"
        return DecisionAnswer(
            request.copy(state = if (approved) RequestState.Approved else RequestState.Denied),
            ttlSeconds = sessionBounds?.takeIf { approved }?.let { body.ttlSeconds.coerceIn(it) },
        )
    }

    override suspend fun undo(body: media.togi.knockknockie.api.UndoBody): GateRequest {
        undoFailure?.let { throw it }
        undos += body
        val request = refused[body.requestId] ?: request(id = body.requestId)
        state = state.copy(blocked = state.blocked.filterNot { it.requestId == body.requestId })
        return request.copy(state = RequestState.Denied, undone = true)
    }

    override suspend fun end(body: EndingBody): List<GateSession> {
        endFailure?.let { throw it }
        endings += body
        state = state.copy(
            sessions = when {
                body.all == true -> emptyList()
                body.appId != null -> state.sessions.mapNotNull { session ->
                    if (session.id != body.sessionId) session
                    else session.copy(grants = session.grants.filterNot { it.app == body.appId }).takeIf { it.grants.isNotEmpty() }
                }
                else -> state.sessions.filterNot { it.id == body.sessionId }
            },
        )
        return state.sessions
    }

    override suspend fun putPush(provider: String, token: String) {
        failure?.let { throw it }
        pushed += provider to token
    }

    override suspend fun deletePush() = Unit

    override suspend fun deleteDevice() {
        deleteFailure?.let { throw it }
        deleted = true
    }

    override fun events(): Flow<StreamEvent> = flow {
        streamOpens++
        streamFailure?.let { throw it }
        emit(StreamEvent.Connected)
        stream.collect { emit(it) }
    }
}

class FakeKeys : DeviceKeys {
    val keys = mutableMapOf<String, SoftwareKey>()
    var failCreate = false

    override fun create(alias: String): DeviceKey {
        check(!failCreate) { "no keystore" }
        return SoftwareKey.generate().also { keys[alias] = it }
    }

    override fun open(alias: String): DeviceKey? = keys[alias]

    override fun delete(alias: String) {
        keys.remove(alias)
    }
}

class FakeStore(servers: List<PairedServer> = emptyList()) : ServerStore {
    private var saved = servers
    override fun servers(): List<PairedServer> = saved
    override fun saveServers(servers: List<PairedServer>) {
        saved = servers
    }
    override var selectedId: String? = null
    override var askedNotifications: Boolean = false
    override fun focusToken(): String = "own-focus-token"
    override var onboarded: Boolean = true
    val tokens = mutableMapOf<String, String>()
    override fun registeredPushToken(serverId: String): String? = tokens[serverId]
    override fun setRegisteredPushToken(serverId: String, token: String?) {
        if (token == null) tokens.remove(serverId) else tokens[serverId] = token
    }
    val savedLetIn = mutableMapOf<String, LetInDefaults>()
    override fun letInDefaults(serverId: String): LetInDefaults = savedLetIn[serverId] ?: LetInDefaults.Initial
    override fun setLetInDefaults(serverId: String, defaults: LetInDefaults?) {
        if (defaults == null) savedLetIn.remove(serverId) else savedLetIn[serverId] = defaults
    }
    val savedSessionNames = mutableMapOf<String, Map<String, String>>()
    override fun sessionNames(serverId: String): Map<String, String> = savedSessionNames[serverId].orEmpty()
    override fun setSessionNames(serverId: String, names: Map<String, String>) {
        if (names.isEmpty()) savedSessionNames.remove(serverId) else savedSessionNames[serverId] = names
    }
}

class FakeEnv(
    override val store: FakeStore = FakeStore(),
    override val keys: FakeKeys = FakeKeys(),
    override val pushAvailable: Boolean = true,
) : AppEnvironment {
    override val allowCleartext = false
    val apis = mutableMapOf<String, FakeApi>()
    var pairAnswer = PairAnswer(deviceId = "dev-new", keyId = "", approve = true, serverName = "Home")

    /** What the fake server claims the enrolled key id is; null means it tells the truth about the key it was sent. */
    var claimedKeyId: String? = null
    var pairFailure: Throwable? = null
    val paired = mutableListOf<Pair<String, PairBody>>()
    var token: String? = "fcm-token"
    val cleared = mutableListOf<Pair<String, Set<String>>>()
    private var counter = 0
    var clock = 1_765_740_000L

    override fun deviceName() = "Test phone"
    override fun nowSeconds() = clock
    override fun newId() = "local${++counter}"
    override fun api(server: PairedServer, key: DeviceKey): GateApi = apis.getOrPut(server.id) { FakeApi() }
    override suspend fun pair(origin: String, body: PairBody): PairAnswer {
        paired += origin to body
        pairFailure?.let { throw it }
        val enrolled = media.togi.knockknockie.crypto.keyIdOf(media.togi.knockknockie.crypto.Base64Url.decode(body.publicKey)!!)
        return pairAnswer.copy(keyId = claimedKeyId ?: enrolled)
    }
    override suspend fun pushToken() = token
    override fun clearKnockNotifications(serverId: String, keep: Set<String>) {
        cleared += serverId to keep
    }
}

fun apiError(status: Int, code: String = "") = ApiError(status, code)
