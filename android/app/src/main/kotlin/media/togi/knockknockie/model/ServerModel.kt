package media.togi.knockknockie.model

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import media.togi.knockknockie.api.ApprovalScope
import media.togi.knockknockie.api.GateApi
import media.togi.knockknockie.api.Grant
import media.togi.knockknockie.api.GateEntry
import media.togi.knockknockie.api.GateRequest
import media.togi.knockknockie.api.GateSession
import media.togi.knockknockie.api.RequestState
import media.togi.knockknockie.api.StreamEvent
import media.togi.knockknockie.api.BlockedAddress
import media.togi.knockknockie.data.PairedServer

/** The answer to "is the person holding the phone?" before a browser is let in. */
sealed interface PresenceResult {
    data object Confirmed : PresenceResult
    data object Cancelled : PresenceResult

    /** The phone has no biometrics and no screen lock to ask. */
    data object Unavailable : PresenceResult
}

/** What the person is about to approve, as the prompt must show it: the same host, code and address that get signed. */
data class Approval(
    val host: String,
    val code: String,
    val ip: String,
    /** The application's name, and whether the approval covers everything instead of only it. */
    val appName: String,
    /** What the phone signs for the application; the name is only a label. */
    val appId: String,
    val scope: ApprovalScope,
)

fun interface Presence {
    suspend fun confirm(what: Approval): PresenceResult
}

/** What the person can do on a server's screen; the model does it in its own scope. */
interface ServerActions {
    /**
     * Lets a browser in. [remember] makes [duration] and [scope] the defaults of this server's primary "Let in", but only
     * once the person has proved they hold the phone and the server has accepted the decision.
     */
    fun onApprove(request: GateRequest, duration: LetInDuration, scope: ApprovalScope, remember: Boolean = false, bindAddress: Boolean = false)
    fun onDeny(request: GateRequest)
    fun onDismiss(request: GateRequest)

    /** Takes a refusal back ([BlockedAddress.requestId] or an entry's request id, with the challenge the server gave). */
    fun onUndo(requestId: String, challenge: String)

    /** The offer to undo the refusal that was just made is over (it timed out or was used). */
    fun onUndoOfferOver(requestId: String)

    /** The note that the server changed an approval's duration was shown (or is out of date). */
    fun onApprovalNoticeOver(requestId: String)
    fun onEnd(session: GateSession)
    fun onEndGrant(session: GateSession, grant: Grant)
    fun onEndAll()
    fun onRefresh()

    /**
     * Names an active browser session on this phone only; nothing is sent. Blank [name] clears it, anything else is
     * trimmed and kept (see [SessionNames]).
     */
    fun onNameSession(sessionId: String, name: String)

    /** Does nothing: for previews. */
    data object None : ServerActions {
        override fun onApprove(request: GateRequest, duration: LetInDuration, scope: ApprovalScope, remember: Boolean, bindAddress: Boolean) = Unit
        override fun onDeny(request: GateRequest) = Unit
        override fun onDismiss(request: GateRequest) = Unit
        override fun onUndo(requestId: String, challenge: String) = Unit
        override fun onUndoOfferOver(requestId: String) = Unit
        override fun onApprovalNoticeOver(requestId: String) = Unit
        override fun onEnd(session: GateSession) = Unit
        override fun onEndGrant(session: GateSession, grant: Grant) = Unit
        override fun onEndAll() = Unit
        override fun onRefresh() = Unit
        override fun onNameSession(sessionId: String, name: String) = Unit
    }
}

/** A refusal that was just made: what it takes to take it back. */
data class UndoOffer(val requestId: String, val challenge: String, val host: String)

/** An approval the server gave for another time than the one asked (it holds approvals to its shortest and longest session). */
data class ApprovalNotice(val requestId: String, val askedSeconds: Int, val grantedSeconds: Int)

/** What one server's screen shows. */
data class ServerState(
    val phase: Phase = Phase.Loading,
    val serverName: String = "",
    /** Whether the server lets this phone decide. */
    val approve: Boolean = true,
    val pending: List<GateRequest> = emptyList(),
    val sessions: List<GateSession> = emptyList(),
    /** The names given on this phone to browser sessions, by session id; only sessions the server still lists keep one. */
    val sessionNames: Map<String, String> = emptyMap(),
    val entries: List<GateEntry> = emptyList(),
    /** Requests whose decision failed for good (somebody else decided, it expired): they stay with the reason until closed. */
    val settled: List<GateRequest> = emptyList(),
    val failures: Map<String, GateFailure> = emptyMap(),
    val deciding: Set<String> = emptySet(),
    val ending: Set<String> = emptySet(),
    val endingAll: Boolean = false,
    val sessionFailure: GateFailure? = null,
    /** The refusal that was just made and can be taken back right away (the Undo of a snackbar). */
    val undoOffer: UndoOffer? = null,
    /** The last approval, when the server gave another time than the one chosen (a Snackbar says so); cleared by the next decision. */
    val approvalNotice: ApprovalNotice? = null,
    /** Addresses blocked after a refusal, newest first; each can be let ask again. */
    val blocked: List<BlockedAddress> = emptyList(),
    val undoing: Set<String> = emptySet(),
    val undoFailures: Map<String, GateFailure> = emptyMap(),
    /** The last read failed while older data is still shown. */
    val refreshFailure: GateFailure? = null,
    /** What the primary "Let in" approves on this server. */
    val letInDefaults: LetInDefaults = LetInDefaults.Initial,
    /** The server binds every session to the address of its knock (`sessionBind == "address"`), so an approval need not ask. */
    val addressRequired: Boolean = false,
    /** The server says `sessionBind` at all: only then may an approval ask for the address (an older server refuses the decision). */
    val canBindAddress: Boolean = false,
) {
    /** [letInDefaults] as they apply here: the address binding counts only where the server can bind; it stays saved for when it can. */
    val effectiveDefaults: LetInDefaults get() = if (canBindAddress) letInDefaults else letInDefaults.copy(bindAddress = false)

    sealed interface Phase {
        data object Loading : Phase
        data object Ready : Phase

        /** The first read failed. */
        data class Failed(val failure: GateFailure) : Phase
    }

    /** What waits for a decision, with the requests that failed for good after it. */
    val waiting: List<GateRequest> get() = pending + settled.filter { s -> pending.none { it.id == s.id } }

    val isOffline: Boolean get() = refreshFailure == GateFailure.Offline
}

/**
 * One paired server: reads its state, keeps it live over the event stream and signs what the person decides. Meant to
 * be used from one thread (the main one); it does no locking of its own.
 */
class ServerModel(
    val server: PairedServer,
    private val api: GateApi,
    private val signer: GateSigner,
    private val scope: CoroutineScope,
    private val presence: () -> Presence?,
    /** Called after every successful read with the requests still waiting, so notifications about others can go. */
    private val onPending: (Set<String>) -> Unit = {},
    /** Milliseconds on a monotonic clock; tests pass their virtual time. */
    private val clock: () -> Long = { System.nanoTime() / 1_000_000 },
    /** What the primary "Let in" approves, as stored for this server. */
    defaults: LetInDefaults = LetInDefaults.Initial,
    /** Stores an explicitly remembered choice after a successful approval. */
    private val saveDefaults: (LetInDefaults) -> Unit = {},
    /** The session names stored for this pairing. */
    sessionNames: Map<String, String> = emptyMap(),
    /** Stores the session names after they changed. */
    private val saveSessionNames: (Map<String, String>) -> Unit = {},
) : ServerActions {
    private val mutableState = MutableStateFlow(
        ServerState(serverName = server.name, approve = server.approve, letInDefaults = defaults, sessionNames = sessionNames),
    )
    val state: StateFlow<ServerState> = mutableState.asStateFlow()

    private var isRefreshing = false
    private var isDirty = false
    private var lastEndAll: Long? = null
    private var lastReadAt: Long? = null
    private var events: Job? = null

    /** Reads the state again. A call that arrives while one runs makes it run once more afterwards, not in parallel. */
    suspend fun refresh() {
        if (isRefreshing) {
            isDirty = true
            return
        }
        isRefreshing = true
        try {
            do {
                isDirty = false
                load()
            } while (isDirty)
        } finally {
            isRefreshing = false
        }
    }

    private suspend fun load() {
        // A true minimum interval between reads, whatever the spacing of events: a flood of change events (a visitor
        // can cause them) must not use up the server's rate limit, which "Let in", "Refuse" and "End" share.
        lastReadAt?.let { last ->
            val wait = last + MIN_READ_INTERVAL_MS - clock()
            if (wait > 0) delay(wait)
        }
        lastReadAt = clock()
        try {
            apply(api.state())
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            val failure = GateFailure.of(e)
            mutableState.update {
                if (it.phase == ServerState.Phase.Loading || it.phase is ServerState.Phase.Failed) it.copy(phase = ServerState.Phase.Failed(failure))
                else it.copy(refreshFailure = failure)
            }
        }
    }

    private fun apply(read: media.togi.knockknockie.api.GateState) {
        val namesBefore = mutableState.value.sessionNames
        mutableState.update { old ->
            val pending = read.pending.filter { it.state == RequestState.Pending }
            val live = pending.map { it.id }.toSet()
            val settled = old.settled.filterNot { it.id in live }
            val kept = live + settled.map { it.id }
            old.copy(
                phase = ServerState.Phase.Ready,
                serverName = read.serverName.ifBlank { old.serverName },
                approve = read.device.approve,
                addressRequired = read.sessionBind == "address",
                canBindAddress = read.sessionBind != null,
                pending = pending,
                sessions = read.sessions,
                // A read is the authority on which sessions are active: a name of one that is gone is forgotten.
                sessionNames = old.sessionNames.filterKeys { id -> read.sessions.any { it.id == id } },
                entries = read.entries,
                blocked = read.blocked,
                settled = settled,
                failures = old.failures.filterKeys { it in kept },
                refreshFailure = null,
            )
        }
        mutableState.value.sessionNames.let { if (it != namesBefore) saveSessionNames(it) }
        onPending(mutableState.value.pending.map { it.id }.toSet())
    }

    /** Keeps the state live while the screen is in front: refreshes on every (re)connect and on every change event. */
    fun startEvents() {
        if (events?.isActive == true) return
        events = scope.launch {
            var backoff = FIRST_RETRY_MS
            while (isActive) {
                try {
                    api.events().collect { event ->
                        if (event == StreamEvent.Connected) backoff = FIRST_RETRY_MS
                        scope.launch { refresh() }
                    }
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {
                    // The stream broke or could not be opened; try again after a pause.
                }
                delay(backoff)
                backoff = minOf(backoff * 2, MAX_RETRY_MS)
            }
        }
    }

    fun stopEvents() {
        events?.cancel()
        events = null
    }

    override fun onApprove(request: GateRequest, duration: LetInDuration, scope: ApprovalScope, remember: Boolean, bindAddress: Boolean) {
        this.scope.launch { approve(request, duration, scope, remember, bindAddress) }
    }

    override fun onDeny(request: GateRequest) {
        scope.launch { deny(request) }
    }

    override fun onDismiss(request: GateRequest) = dismiss(request)

    override fun onUndo(requestId: String, challenge: String) {
        scope.launch { undo(requestId, challenge) }
    }

    override fun onUndoOfferOver(requestId: String) {
        mutableState.update { if (it.undoOffer?.requestId == requestId) it.copy(undoOffer = null) else it }
    }

    override fun onApprovalNoticeOver(requestId: String) {
        mutableState.update { if (it.approvalNotice?.requestId == requestId) it.copy(approvalNotice = null) else it }
    }

    override fun onEnd(session: GateSession) {
        scope.launch { end(session) }
    }

    override fun onEndGrant(session: GateSession, grant: Grant) {
        scope.launch { endGrant(session, grant) }
    }

    override fun onEndAll() {
        scope.launch { endAll() }
    }

    override fun onRefresh() {
        scope.launch { refresh() }
    }

    override fun onNameSession(sessionId: String, name: String) {
        val state = mutableState.value
        if (state.sessions.none { it.id == sessionId }) return
        val clean = SessionNames.normalize(name)
        val names = if (clean == null) state.sessionNames - sessionId else state.sessionNames + (sessionId to clean)
        if (names == state.sessionNames) return
        mutableState.update { it.copy(sessionNames = names) }
        saveSessionNames(names)
    }

    // Decisions

    /**
     * Lets a browser in for [duration], after the person proved they hold the phone. The outcome is on the request's card.
     * With [remember], the choice becomes this server's defaults only after the server accepts the approval.
     */
    suspend fun approve(request: GateRequest, duration: LetInDuration, approvalScope: ApprovalScope, remember: Boolean = false, bindAddress: Boolean = false) {
        if (!begin(request)) return
        try {
            if (!mutableState.value.approve) {
                fail(request, GateFailure.NotApprover)
                return
            }
            val asked = presence() ?: return
            when (asked.confirm(Approval(request.host, request.code, request.ip.orEmpty(), request.app.name, request.app.id, approvalScope))) {
                PresenceResult.Confirmed -> decide(request, duration, approvalScope, remember, bindAddress)
                PresenceResult.Cancelled -> Unit
                PresenceResult.Unavailable -> fail(request, GateFailure.NoScreenLock)
            }
        } finally {
            mutableState.update { it.copy(deciding = it.deciding - request.id) }
        }
    }

    private fun saveAsDefaults(defaults: LetInDefaults) {
        if (mutableState.value.letInDefaults == defaults) return
        mutableState.update { it.copy(letInDefaults = defaults) }
        saveDefaults(defaults)
    }

    /** Turns a browser away. */
    suspend fun deny(request: GateRequest) {
        if (!begin(request)) return
        try {
            decide(request, duration = null, scope = ApprovalScope.App)
        } finally {
            mutableState.update { it.copy(deciding = it.deciding - request.id) }
        }
    }

    /**
     * Takes a refusal back: the address can ask again, nothing is let in. Signed like a decision but with no presence
     * check, because nothing is let in. Taking back twice is harmless.
     */
    suspend fun undo(requestId: String, challenge: String) {
        if (requestId in mutableState.value.undoing) return
        mutableState.update { it.copy(undoing = it.undoing + requestId, undoFailures = it.undoFailures - requestId) }
        try {
            val body = try {
                signer.undo(requestId, challenge)
            } catch (e: Exception) {
                if (e is CancellationException) throw e
                throw NoKey()
            }
            api.undo(body)
            mutableState.update { state ->
                state.copy(
                    blocked = state.blocked.filterNot { it.requestId == requestId },
                    undoOffer = if (state.undoOffer?.requestId == requestId) null else state.undoOffer,
                )
            }
            refresh()
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            val failure = if (e is NoKey) GateFailure.NoKey else GateFailure.of(e)
            mutableState.update { it.copy(undoFailures = it.undoFailures + (requestId to failure)) }
            // the block ran out or was replaced: what is on screen is out of date
            if (failure == GateFailure.NothingToUndo || failure == GateFailure.Offline) refresh()
        } finally {
            mutableState.update { it.copy(undoing = it.undoing - requestId) }
        }
    }

    /** Takes a request that failed for good off the screen. */
    fun dismiss(request: GateRequest) {
        mutableState.update { state ->
            val stillPending = state.pending.any { it.id == request.id }
            state.copy(settled = state.settled.filterNot { it.id == request.id }, failures = if (stillPending) state.failures else state.failures - request.id)
        }
    }

    private fun begin(request: GateRequest): Boolean {
        val state = mutableState.value
        if (request.id in state.deciding) return false
        mutableState.update { it.copy(deciding = it.deciding + request.id, failures = it.failures - request.id) }
        return true
    }

    private fun fail(request: GateRequest, failure: GateFailure) {
        mutableState.update { state ->
            val settled = if (failure.isFinal && state.settled.none { it.id == request.id }) state.settled + request else state.settled
            state.copy(failures = state.failures + (request.id to failure), settled = settled)
        }
    }

    private suspend fun decide(request: GateRequest, duration: LetInDuration?, scope: ApprovalScope, remember: Boolean = false, bindAddress: Boolean = false) {
        val approve = duration != null
        try {
            val body = try {
                // A server that binds every session to the address applies it anyway: nothing more to ask or sign.
                // One without session binding refuses a decision that asks for it.
                val current = mutableState.value
                signer.decision(
                    request.id, request.challenge, approve, duration?.seconds ?: 0, scope, request.app.id, request.host, request.ip.orEmpty(), request.code,
                    bindAddress = bindAddress && current.canBindAddress && !current.addressRequired,
                )
            } catch (e: Exception) {
                if (e is CancellationException) throw e
                throw NoKey()
            }
            val answer = api.decide(body)
            if (remember && duration != null) saveAsDefaults(LetInDefaults(duration, scope, bindAddress))
            mutableState.update { state ->
                state.copy(
                    pending = state.pending.filterNot { it.id == request.id },
                    // a refusal can be taken back right away; the offer is for the latest one only
                    undoOffer = if (approve) state.undoOffer else UndoOffer(request.id, request.challenge, request.host),
                    approvalNotice = answer.ttlSeconds?.takeIf { approve && it != duration?.seconds }?.let { ApprovalNotice(request.id, duration?.seconds ?: 0, it) },
                )
            }
            refresh()
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            val failure = if (e is NoKey) GateFailure.NoKey else GateFailure.of(e)
            fail(request, failure)
            if (failure.isFinal || failure == GateFailure.Offline) refresh()
        }
    }

    private class NoKey : Exception()

    // Sessions

    suspend fun end(session: GateSession) {
        if (session.id in mutableState.value.ending) return
        mutableState.update { it.copy(ending = it.ending + session.id, sessionFailure = null) }
        try {
            // A session's challenge changes whenever a grant is added or ended: sign over the latest one.
            refresh()
            val current = mutableState.value.sessions.firstOrNull { it.id == session.id }
            if (current == null) mutableState.update { it.copy(sessionFailure = GateFailure.UnknownRequest) }
            else endSessions { signer.ending(current.id, current.challenge) }
        } finally {
            mutableState.update { it.copy(ending = it.ending - session.id) }
        }
    }

    /** Ends one grant of a session; the browser keeps its other grants. */
    suspend fun endGrant(session: GateSession, grant: Grant) {
        val key = session.id + "\u0000" + grant.app
        if (key in mutableState.value.ending) return
        mutableState.update { it.copy(ending = it.ending + key, sessionFailure = null) }
        try {
            // The challenge changes whenever a grant is added or ended: sign over the latest one, for a grant it still has.
            refresh()
            val current = mutableState.value.sessions.firstOrNull { it.id == session.id }
            if (current == null || current.grants.none { it.app == grant.app }) mutableState.update { it.copy(sessionFailure = GateFailure.UnknownRequest) }
            else endSessions { signer.endingGrant(current.id, current.challenge, grant.app) }
        } finally {
            mutableState.update { it.copy(ending = it.ending - key) }
        }
    }

    suspend fun endAll() {
        if (mutableState.value.endingAll) return
        mutableState.update { it.copy(endingAll = true, sessionFailure = null) }
        try {
            endSessions {
                signer.endingAll(lastEndAll).also { lastEndAll = it.timestamp }
            }
        } finally {
            mutableState.update { it.copy(endingAll = false) }
        }
    }

    private suspend fun endSessions(sign: () -> media.togi.knockknockie.api.EndingBody) {
        try {
            val body = try {
                sign()
            } catch (e: Exception) {
                if (e is CancellationException) throw e
                throw NoKey()
            }
            val remaining = api.end(body)
            mutableState.update { it.copy(sessions = remaining) }
            refresh()
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            val failure = if (e is NoKey) GateFailure.NoKey else GateFailure.of(e)
            mutableState.update { it.copy(sessionFailure = failure) }
            // A signature the server refused may have been over a challenge that moved on: read again.
            if (failure.isFinal || failure == GateFailure.BadSignature) refresh()
        }
    }

    private companion object {
        const val MIN_READ_INTERVAL_MS = 1_000L
        const val FIRST_RETRY_MS = 1_000L
        const val MAX_RETRY_MS = 30_000L
    }
}
