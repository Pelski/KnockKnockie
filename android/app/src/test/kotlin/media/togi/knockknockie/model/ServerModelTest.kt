package media.togi.knockknockie.model

import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.async
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import media.togi.knockknockie.api.ApprovalScope
import media.togi.knockknockie.api.AppRef
import media.togi.knockknockie.api.DeviceInfo
import media.togi.knockknockie.api.Grant
import media.togi.knockknockie.api.StreamEvent
import media.togi.knockknockie.api.TransportError
import media.togi.knockknockie.crypto.Messages
import media.togi.knockknockie.crypto.SoftwareKey
import media.togi.knockknockie.crypto.Verify
import media.togi.knockknockie.crypto.keyId

@OptIn(ExperimentalCoroutinesApi::class)
class ServerModelTest {
    private val key = SoftwareKey.generate()
    private val api = FakeApi()
    private var presenceAnswer: PresenceResult = PresenceResult.Confirmed
    private val asked = mutableListOf<String>()
    private val approvals = mutableListOf<Approval>()
    private val pendingSeen = mutableListOf<Set<String>>()
    private val savedDefaults = mutableListOf<LetInDefaults>()
    private val savedNames = mutableListOf<Map<String, String>>()

    private fun TestScope.model(approve: Boolean = true, defaults: LetInDefaults = LetInDefaults.Initial, names: Map<String, String> = emptyMap()) = ServerModel(
        server = server(approve = approve),
        api = api,
        signer = GateSigner(key) { 1_765_740_000L },
        scope = this,
        presence = { Presence { what -> asked += what.host; approvals += what; presenceAnswer } },
        onPending = { pendingSeen += it },
        clock = { testScheduler.currentTime },
        defaults = defaults,
        saveDefaults = { savedDefaults += it },
        sessionNames = names,
        saveSessionNames = { savedNames += it },
    ).also { api.clock = { testScheduler.currentTime } }

    @Test
    fun theFirstReadFillsTheScreen() = runTest {
        api.state = api.state.copy(pending = listOf(request()), sessions = listOf(session()))
        val model = model()
        assertEquals(ServerState.Phase.Loading, model.state.value.phase)
        model.refresh()
        val state = model.state.value
        assertEquals(ServerState.Phase.Ready, state.phase)
        assertEquals(listOf("r1"), state.pending.map { it.id })
        assertEquals(listOf("s1"), state.sessions.map { it.id })
        assertEquals(listOf(setOf("r1")), pendingSeen)
    }

    @Test
    fun aFailedFirstReadIsAFailurePhaseAndALaterOneKeepsTheOldData() = runTest {
        val model = model()
        api.failure = TransportError(java.io.IOException("down"))
        model.refresh()
        assertEquals(ServerState.Phase.Failed(GateFailure.Offline), model.state.value.phase)
        api.failure = null
        api.state = api.state.copy(pending = listOf(request()))
        model.refresh()
        assertEquals(ServerState.Phase.Ready, model.state.value.phase)
        api.failure = TransportError(java.io.IOException("down"))
        model.refresh()
        assertEquals(ServerState.Phase.Ready, model.state.value.phase)
        assertEquals(1, model.state.value.pending.size)
        assertTrue(model.state.value.isOffline)
        api.failure = null
        model.refresh()
        assertFalse(model.state.value.isOffline)
    }

    @Test
    fun requestsThatAreNotPendingAreNotShown() = runTest {
        api.state = api.state.copy(pending = listOf(request("a"), request("b").copy(state = media.togi.knockknockie.api.RequestState.Approved)))
        val model = model()
        model.refresh()
        assertEquals(listOf("a"), model.state.value.pending.map { it.id })
    }

    @Test
    fun aReadRequestedWhileOneRunsRunsOnceMoreAfterwardsNotInParallel() = runTest {
        val model = model()
        val gate = CompletableDeferred<Unit>()
        api.gate = gate
        val first = async { model.refresh() }
        runCurrent()
        assertEquals(1, api.stateCalls)
        // Asked again while the first read waits: it returns at once and marks the state dirty.
        model.refresh()
        model.refresh()
        assertEquals(1, api.stateCalls)
        api.gate = null
        gate.complete(Unit)
        first.await()
        assertEquals(2, api.stateCalls)
    }

    @Test
    fun theAddressIsBoundOnlyWhereTheServerKnowsSessionBinding() = runTest {
        val saved = LetInDefaults(LetInDuration.Hours8, ApprovalScope.App, bindAddress = true)
        api.state = api.state.copy(pending = listOf(request())) // an older server: no sessionBind
        val model = model(defaults = saved)
        model.refresh()
        assertFalse(model.state.value.canBindAddress)
        assertFalse(model.state.value.effectiveDefaults.bindAddress)
        model.approve(request(), LetInDuration.Hours8, ApprovalScope.App, bindAddress = true)
        assertNull("an older server refuses a decision that asks for it", api.decisions.single().bind)
        assertEquals("the saved choice waits for a server that can bind", saved, model.state.value.letInDefaults)

        api.decisions.clear()
        api.state = api.state.copy(pending = listOf(request()), sessionBind = "off")
        model.refresh()
        assertTrue(model.state.value.effectiveDefaults.bindAddress)
        model.approve(request(), LetInDuration.Hours8, ApprovalScope.App, bindAddress = true)
        assertEquals("address", api.decisions.single().bind)
    }

    @Test
    fun letInAsksForPresenceThenPostsADecisionTheServerAccepts() = runTest {
        api.state = api.state.copy(pending = listOf(request()))
        val model = model()
        model.refresh()
        model.approve(request(), LetInDuration.Hours8, ApprovalScope.App)

        assertEquals(listOf("stats.example.com"), asked)
        val body = api.decisions.single()
        assertEquals("approve", body.decision)
        assertEquals(28_800, body.ttlSeconds)
        val message = Messages.decision("r1", "challenge-r1", true, 28_800, ApprovalScope.App, "stats.example.com", "stats.example.com", "198.51.100.7", "47")
        assertTrue(Verify.signature(body.signature, message, key.publicKey))
        assertTrue(model.state.value.pending.isEmpty())
        assertTrue(model.state.value.deciding.isEmpty())
    }

    @Test
    fun aRequestWithoutAnAddressIsSignedWithAnEmptyOne() = runTest {
        val knock = request(ip = null)
        api.state = api.state.copy(pending = listOf(knock))
        val model = model()
        model.refresh()
        model.approve(knock, LetInDuration.Hour1, ApprovalScope.App)
        val message = Messages.decision("r1", "challenge-r1", true, 3600, ApprovalScope.App, "stats.example.com", "stats.example.com", "", "47")
        assertTrue(Verify.signature(api.decisions.single().signature, message, key.publicKey))
    }

    @Test
    fun cancellingThePresencePromptSendsNothing() = runTest {
        api.state = api.state.copy(pending = listOf(request()))
        val model = model()
        model.refresh()
        presenceAnswer = PresenceResult.Cancelled
        model.approve(request(), LetInDuration.Hour1, ApprovalScope.App)
        assertTrue(api.decisions.isEmpty())
        assertTrue(model.state.value.failures.isEmpty())
        assertEquals(1, model.state.value.pending.size)
    }

    @Test
    fun aPhoneWithoutAScreenLockSaysSoAndSendsNothing() = runTest {
        api.state = api.state.copy(pending = listOf(request()))
        val model = model()
        model.refresh()
        presenceAnswer = PresenceResult.Unavailable
        model.approve(request(), LetInDuration.Hour1, ApprovalScope.App)
        assertTrue(api.decisions.isEmpty())
        assertEquals(GateFailure.NoScreenLock, model.state.value.failures["r1"])
    }

    @Test
    fun refusingNeedsNoPresenceAndIsSignedWithTtlZero() = runTest {
        api.state = api.state.copy(pending = listOf(request()))
        val model = model()
        model.refresh()
        model.deny(request())
        assertTrue(asked.isEmpty())
        val body = api.decisions.single()
        assertEquals("deny", body.decision)
        assertEquals(0, body.ttlSeconds)
        val message = Messages.decision("r1", "challenge-r1", false, 0, ApprovalScope.App, "stats.example.com", "stats.example.com", "198.51.100.7", "47")
        assertTrue(Verify.signature(body.signature, message, key.publicKey))
    }

    private fun blocked(id: String = "r1") = media.togi.knockknockie.api.BlockedAddress(
        requestId = id, challenge = "challenge-$id", ip = "198.51.100.7", country = "PL", host = "stats.example.com",
        since = T0, until = T0.plusSeconds(1800),
    )

    @Test
    fun refusingOffersToTakeTheRefusalBackAndApprovingDoesNot() = runTest {
        api.state = api.state.copy(pending = listOf(request(), request(id = "r2", code = "08")))
        val model = model()
        model.refresh()
        model.deny(request())
        assertEquals(UndoOffer("r1", "challenge-r1", "stats.example.com"), model.state.value.undoOffer)
        model.onUndoOfferOver("r1")
        assertEquals(null, model.state.value.undoOffer)
        model.approve(request(id = "r2", code = "08"), LetInDuration.Hour1, ApprovalScope.App)
        assertEquals(null, model.state.value.undoOffer)
    }

    @Test
    fun anApprovalTheServerHeldToItsLimitsIsSaidAfterwards() = runTest {
        api.sessionBounds = 1800..86_400
        api.state = api.state.copy(pending = listOf(request(), request(id = "r2", code = "08"), request(id = "r3", code = "09")))
        val model = model()
        model.refresh()
        model.approve(request(), LetInDuration.Days7, ApprovalScope.App)
        assertEquals(ApprovalNotice("r1", 604_800, 86_400), model.state.value.approvalNotice)
        // what is signed is what the person chose
        assertEquals(604_800, api.decisions.single().ttlSeconds)
        // a stale note is not cleared by another request's
        model.onApprovalNoticeOver("other")
        assertEquals("r1", model.state.value.approvalNotice?.requestId)
        model.onApprovalNoticeOver("r1")
        assertEquals(null, model.state.value.approvalNotice)
        // shorter than the shortest, then within limits: the next decision replaces the note
        model.approve(request(id = "r2", code = "08"), LetInDuration.Minutes15, ApprovalScope.App)
        assertEquals(ApprovalNotice("r2", 900, 1_800), model.state.value.approvalNotice)
        model.approve(request(id = "r3", code = "09"), LetInDuration.Hour1, ApprovalScope.App)
        assertEquals(null, model.state.value.approvalNotice)
    }

    @Test
    fun nothingIsSaidByAServerThatDoesNotSayWhatItGave() = runTest {
        api.state = api.state.copy(pending = listOf(request()))
        val model = model()
        model.refresh()
        model.approve(request(), LetInDuration.Days7, ApprovalScope.App)
        assertEquals(null, model.state.value.approvalNotice)
    }

    @Test
    fun takingARefusalBackIsSignedOverTheRefusedChallengeNeedsNoPresenceAndLiftsTheBlock() = runTest {
        api.state = api.state.copy(pending = listOf(request()))
        val model = model()
        model.refresh()
        model.deny(request())
        api.state = api.state.copy(blocked = listOf(blocked()))
        model.refresh()
        assertEquals(listOf("r1"), model.state.value.blocked.map { it.requestId })
        model.undo("r1", "challenge-r1")
        assertTrue(asked.isEmpty())
        val body = api.undos.single()
        assertEquals("r1", body.requestId)
        assertTrue(Verify.signature(body.signature, Messages.undo("r1", "challenge-r1"), key.publicKey))
        assertTrue(model.state.value.blocked.isEmpty())
        assertEquals(null, model.state.value.undoOffer)
        assertTrue(model.state.value.undoFailures.isEmpty())
    }

    @Test
    fun aBlockThatRanOutIsToldApartAndTheScreenIsReadAgain() = runTest {
        api.state = api.state.copy(blocked = listOf(blocked()))
        val model = model()
        model.refresh()
        api.undoFailure = apiError(409, "nothing_to_undo")
        api.state = api.state.copy(blocked = emptyList())
        val before = api.stateCalls
        model.undo("r1", "challenge-r1")
        assertEquals(GateFailure.NothingToUndo, model.state.value.undoFailures["r1"])
        assertTrue(api.stateCalls > before)
        assertTrue(model.state.value.blocked.isEmpty())
        assertFalse("r1" in model.state.value.undoing)
    }

    @Test
    fun aRefusedUndoForAnotherReasonIsSaidAndCanBeTriedAgain() = runTest {
        api.state = api.state.copy(blocked = listOf(blocked()))
        val model = model()
        model.refresh()
        api.undoFailure = apiError(403, "not_approver")
        model.undo("r1", "challenge-r1")
        assertEquals(GateFailure.NotApprover, model.state.value.undoFailures["r1"])
        assertEquals(listOf("r1"), model.state.value.blocked.map { it.requestId })
        api.undoFailure = null
        model.undo("r1", "challenge-r1")
        assertTrue(model.state.value.undoFailures.isEmpty())
        assertTrue(model.state.value.blocked.isEmpty())
    }

    @Test
    fun aPhoneThatMayNotApproveIsToldSoAndNothingIsAsked() = runTest {
        api.state = api.state.copy(pending = listOf(request()), device = DeviceInfo("Pixel", approve = false))
        val model = model()
        model.refresh()
        model.approve(request(), LetInDuration.Hour1, ApprovalScope.App)
        assertTrue(asked.isEmpty())
        assertTrue(api.decisions.isEmpty())
        assertEquals(GateFailure.NotApprover, model.state.value.failures["r1"])
    }

    @Test
    fun theScreenStartsWithTheDefaultsStoredForTheServerAndAReadKeepsThem() = runTest {
        val stored = LetInDefaults(LetInDuration.Days7, ApprovalScope.All)
        api.state = api.state.copy(pending = listOf(request()))
        val remembering = model(defaults = stored)
        assertEquals(stored, remembering.state.value.letInDefaults)
        remembering.refresh()
        assertEquals(stored, remembering.state.value.letInDefaults)
        assertEquals(LetInDefaults.Initial, model().state.value.letInDefaults)
    }

    @Test
    fun anApprovalThatAsksToRememberSavesItsChoiceOnceTheDeviceConfirmed() = runTest {
        val knock = request(app = AppRef("grafana", "Grafana"))
        api.state = api.state.copy(pending = listOf(knock))
        val model = model()
        model.refresh()
        model.approve(knock, LetInDuration.Days3, ApprovalScope.All, remember = true)
        val chosen = LetInDefaults(LetInDuration.Days3, ApprovalScope.All)
        assertEquals(listOf(chosen), savedDefaults)
        assertEquals(chosen, model.state.value.letInDefaults)
        // what was signed is what was chosen and what the prompt showed
        assertEquals(259_200, api.decisions.single().ttlSeconds)
        assertEquals("all", api.decisions.single().scope)
        assertEquals(ApprovalScope.All, approvals.single().scope)
    }

    @Test
    fun aOneOffApprovalLeavesTheDefaultsAsTheyWere() = runTest {
        val stored = LetInDefaults(LetInDuration.Hour1, ApprovalScope.App)
        api.state = api.state.copy(pending = listOf(request()))
        val model = model(defaults = stored)
        model.refresh()
        model.approve(request(), LetInDuration.Days30, ApprovalScope.All)
        assertEquals(1, api.decisions.size)
        assertTrue(savedDefaults.isEmpty())
        assertEquals(stored, model.state.value.letInDefaults)
    }

    @Test
    fun aFailedApprovalCannotWidenTheNextApproval() = runTest {
        val knock = request()
        api.state = api.state.copy(pending = listOf(knock))
        val model = model()
        model.refresh()
        api.decideFailure = apiError(410, "expired")
        model.approve(knock, LetInDuration.Days30, ApprovalScope.All, remember = true)
        assertEquals(LetInDefaults.Initial, model.state.value.letInDefaults)
        assertTrue(savedDefaults.isEmpty())
    }

    @Test
    fun nothingIsRememberedWhenTheDeviceDidNotConfirm() = runTest {
        api.state = api.state.copy(pending = listOf(request()))
        val model = model()
        model.refresh()
        presenceAnswer = PresenceResult.Cancelled
        model.approve(request(), LetInDuration.Days30, ApprovalScope.All, remember = true)
        presenceAnswer = PresenceResult.Unavailable
        model.approve(request(), LetInDuration.Days30, ApprovalScope.All, remember = true)
        assertTrue(api.decisions.isEmpty())
        assertTrue(savedDefaults.isEmpty())
        assertEquals(LetInDefaults.Initial, model.state.value.letInDefaults)
    }

    @Test
    fun aPhoneThatMayNotApproveRemembersNothingEither() = runTest {
        api.state = api.state.copy(pending = listOf(request()), device = DeviceInfo("Pixel", approve = false))
        val model = model()
        model.refresh()
        model.approve(request(), LetInDuration.Days30, ApprovalScope.All, remember = true)
        assertTrue(asked.isEmpty())
        assertTrue(savedDefaults.isEmpty())
    }

    @Test
    fun rememberingWhatIsAlreadyTheDefaultWritesNothing() = runTest {
        api.state = api.state.copy(pending = listOf(request()))
        val model = model()
        model.refresh()
        model.approve(request(), LetInDuration.Hour1, ApprovalScope.App, remember = true)
        assertEquals(1, api.decisions.size)
        assertTrue(savedDefaults.isEmpty())
    }

    @Test
    fun refusingNeverTouchesTheDefaults() = runTest {
        val stored = LetInDefaults(LetInDuration.Hours8, ApprovalScope.All)
        api.state = api.state.copy(pending = listOf(request()))
        val model = model(defaults = stored)
        model.refresh()
        model.deny(request())
        assertTrue(savedDefaults.isEmpty())
        assertEquals(stored, model.state.value.letInDefaults)
    }

    @Test
    fun aKnockSomebodyElseDecidedStaysWithTheReasonUntilClosed() = runTest {
        api.state = api.state.copy(pending = listOf(request()))
        val model = model()
        model.refresh()
        api.decideFailure = apiError(409, "already_decided")
        // The server has meanwhile moved the request out of "pending".
        api.state = api.state.copy(pending = emptyList())
        model.approve(request(), LetInDuration.Hour1, ApprovalScope.App)
        val state = model.state.value
        assertEquals(GateFailure.AlreadyDecided, state.failures["r1"])
        assertEquals(listOf("r1"), state.waiting.map { it.id })
        model.dismiss(request())
        assertTrue(model.state.value.waiting.isEmpty())
        assertTrue(model.state.value.failures.isEmpty())
    }

    @Test
    fun aNetworkFailureKeepsTheKnockAndSaysTheServerIsNotAnswering() = runTest {
        api.state = api.state.copy(pending = listOf(request()))
        val model = model()
        model.refresh()
        api.decideFailure = TransportError(java.io.IOException("down"))
        model.deny(request())
        assertEquals(GateFailure.Offline, model.state.value.failures["r1"])
        assertEquals(1, model.state.value.pending.size)
    }

    @Test
    fun endingOneSessionIsSignedOverItsChallenge() = runTest {
        api.state = api.state.copy(sessions = listOf(session("s1"), session("s2")))
        val model = model()
        model.refresh()
        model.end(session("s1"))
        val body = api.endings.single()
        assertEquals("s1", body.sessionId)
        assertTrue(Verify.signature(body.signature, Messages.end("s1", "sc-s1"), key.publicKey))
        assertEquals(listOf("s2"), model.state.value.sessions.map { it.id })
    }

    @Test
    fun endingAllUsesAStrictlyIncreasingTimestampEvenWithinTheSameSecond() = runTest {
        api.state = api.state.copy(sessions = listOf(session("s1"), session("s2")))
        val model = model()
        model.refresh()
        model.endAll()
        model.endAll()
        val stamps = api.endings.map { it.timestamp!! }
        assertEquals(1_765_740_000L, stamps[0])
        assertEquals(1_765_740_001L, stamps[1])
        assertTrue(Verify.signature(api.endings[0].signature, Messages.endAll(stamps[0]), key.publicKey))
        assertTrue(Verify.signature(api.endings[1].signature, Messages.endAll(stamps[1]), key.publicKey))
        assertEquals(true, api.endings[0].all)
    }

    @Test
    fun aFailedEndingIsToldOnTheSessionsAndDoesNotEmptyThem() = runTest {
        api.state = api.state.copy(sessions = listOf(session("s1")))
        val model = model()
        model.refresh()
        api.endFailure = TransportError(java.io.IOException("down"))
        model.end(session("s1"))
        assertEquals(GateFailure.Offline, model.state.value.sessionFailure)
        assertEquals(1, model.state.value.sessions.size)
        assertTrue(model.state.value.ending.isEmpty())
    }

    @Test
    fun theEventStreamRefreshesOnConnectAndOnEveryChange() = runTest {
        val model = model()
        model.startEvents()
        runCurrent()
        assertEquals(1, api.stateCalls)
        api.state = api.state.copy(pending = listOf(request()))
        api.stream.emit(StreamEvent.Change)
        advanceTimeBy(1_100)
        runCurrent()
        assertEquals(2, api.stateCalls)
        assertEquals(1, model.state.value.pending.size)
        model.stopEvents()
    }

    @Test
    fun aBrokenStreamIsReopenedAfterAPause() = runTest {
        api.streamFailure = TransportError(java.io.IOException("reset"))
        val model = model()
        model.startEvents()
        runCurrent()
        assertEquals(1, api.streamOpens)
        advanceTimeBy(1_100)
        runCurrent()
        assertEquals(2, api.streamOpens)
        api.streamFailure = null
        advanceTimeBy(2_100)
        runCurrent()
        assertEquals(3, api.streamOpens)
        assertTrue(api.stateCalls >= 1)
        model.stopEvents()
    }

    @Test
    fun theKeyIdOfTheSignerIsTheOneTheServerKnows() {
        assertEquals(16, key.keyId.length)
    }

    @Test
    fun readsAreNeverCloserThanTheMinimumIntervalWhateverTheSpacingOfEvents() = runTest {
        val model = model()
        model.startEvents()
        runCurrent()
        // Events spaced wider than a read (300 ms apart, the read itself is instant) used to cost one read each.
        repeat(20) {
            api.stream.emit(StreamEvent.Change)
            advanceTimeBy(300)
            runCurrent()
        }
        advanceTimeBy(5_000)
        runCurrent()
        val gaps = api.stateTimes.zipWithNext { a, b -> b - a }
        assertTrue("reads: ${api.stateTimes}", api.stateTimes.size >= 3)
        assertTrue("gaps: $gaps", gaps.all { it >= 1_000 })
        // 20 events in 6 s: at most one read per second, so about 7 including the first, not 21.
        assertTrue(api.stateTimes.size <= 8)
        model.stopEvents()
    }

    @Test
    fun aDecisionDoesNotBreakTheMinimumIntervalEither() = runTest {
        api.state = api.state.copy(pending = listOf(request("a"), request("b")))
        val model = model()
        model.refresh()
        model.deny(request("a"))
        model.deny(request("b"))
        val gaps = api.stateTimes.zipWithNext { a, b -> b - a }
        assertTrue("gaps: $gaps", gaps.all { it >= 1_000 })
    }

    @Test
    fun thePromptIsGivenTheHostTheCodeAndTheAddressOfTheKnockBeingApproved() = runTest {
        api.state = api.state.copy(pending = listOf(request(code = "47", host = "stats.example.com", ip = "198.51.100.7")))
        val model = model()
        model.refresh()
        model.approve(request(code = "47", host = "stats.example.com", ip = "198.51.100.7"), LetInDuration.Hour1, ApprovalScope.App)
        assertEquals(Approval("stats.example.com", "47", "198.51.100.7", "stats.example.com", "stats.example.com", ApprovalScope.App), approvals.single())
    }

    @Test
    fun aStorageErrorOnEndingIsItsOwnFailureAndKeepsTheSession() = runTest {
        api.state = api.state.copy(sessions = listOf(session("s1")))
        val model = model()
        model.refresh()
        api.endFailure = apiError(500, "storage_error")
        model.end(session("s1"))
        assertEquals(GateFailure.StorageError, model.state.value.sessionFailure)
        assertEquals(1, model.state.value.sessions.size)
        // Not treated as done: nothing was refreshed away, and trying again is possible.
        api.endFailure = null
        model.end(session("s1"))
        assertTrue(model.state.value.sessions.isEmpty())
    }

    @Test
    fun storageErrorIsNotJustTheServerBeingDown() {
        assertEquals(GateFailure.StorageError, GateFailure.of(apiError(500, "storage_error")))
        assertEquals(GateFailure.ServerError, GateFailure.of(apiError(500, "internal")))
        assertEquals(false, GateFailure.StorageError.isFinal)
    }

    @Test
    fun aRequestWithAControlCharacterInWhatIsSignedIsNeverSigned() = runTest {
        val tricky = request(host = "evil.example.com\nattacker")
        api.state = api.state.copy(pending = listOf(tricky))
        val model = model()
        model.refresh()
        model.deny(tricky)
        assertTrue(api.decisions.isEmpty())
        assertEquals(GateFailure.NoKey, model.state.value.failures["r1"])
    }

    @Test
    fun everythingIsSignedAsScopeAllWithTheRequestsOwnAppAndShownInThePrompt() = runTest {
        val knock = request(host = "stats.example.com", app = AppRef("grafana", "Grafana"))
        api.state = api.state.copy(pending = listOf(knock))
        val model = model()
        model.refresh()
        model.approve(knock, LetInDuration.Hours3, ApprovalScope.All)
        val body = api.decisions.single()
        assertEquals("all", body.scope)
        assertEquals(10_800, body.ttlSeconds)
        val message = Messages.decision("r1", "challenge-r1", true, 10_800, ApprovalScope.All, "grafana", "stats.example.com", "198.51.100.7", "47")
        assertTrue(Verify.signature(body.signature, message, key.publicKey))
        assertEquals(Approval("stats.example.com", "47", "198.51.100.7", "Grafana", "grafana", ApprovalScope.All), approvals.single())
    }

    @Test
    fun onlyThisAppIsSignedAsScopeAppWithTheAppsId() = runTest {
        val knock = request(app = AppRef("grafana", "Grafana"))
        api.state = api.state.copy(pending = listOf(knock))
        val model = model()
        model.refresh()
        model.approve(knock, LetInDuration.Hour1, ApprovalScope.App)
        val body = api.decisions.single()
        assertEquals("app", body.scope)
        val message = Messages.decision("r1", "challenge-r1", true, 3600, ApprovalScope.App, "grafana", "stats.example.com", "198.51.100.7", "47")
        assertTrue(Verify.signature(body.signature, message, key.publicKey))
    }

    @Test
    fun aRefusalGoesOutAsScopeAppEvenForARequestOfANamedApp() = runTest {
        val knock = request(app = AppRef("grafana", "Grafana"))
        api.state = api.state.copy(pending = listOf(knock))
        val model = model()
        model.refresh()
        model.deny(knock)
        assertEquals("app", api.decisions.single().scope)
    }

    @Test
    fun oneGrantOfASessionCanBeEndedAloneAndTheOthersStay() = runTest {
        val everything = Grant("*", null, T0.plusSeconds(3600), "r1", "dev")
        val grafana = Grant("grafana", "Grafana", T0.plusSeconds(1800), "r2", "dev")
        api.state = api.state.copy(sessions = listOf(session("s1", listOf(everything, grafana))))
        val model = model()
        model.refresh()
        model.endGrant(model.state.value.sessions.single(), grafana)
        val body = api.endings.single()
        assertEquals("s1", body.sessionId)
        assertEquals("grafana", body.appId)
        assertTrue(Verify.signature(body.signature, Messages.endGrant("s1", "sc-s1", "grafana"), key.publicKey))
        assertEquals(listOf("*"), model.state.value.sessions.single().grants.map { it.app })
        // Ending the last grant ends the session.
        model.endGrant(model.state.value.sessions.single(), everything)
        assertEquals("*", api.endings[1].appId)
        assertTrue(Verify.signature(api.endings[1].signature, Messages.endGrant("s1", "sc-s1", "*"), key.publicKey))
        assertTrue(model.state.value.sessions.isEmpty())
    }

    @Test
    fun endingAWholeSessionStillUsesTheSessionMessageWithNoAppId() = runTest {
        api.state = api.state.copy(sessions = listOf(session("s1")))
        val model = model()
        model.refresh()
        model.end(session("s1"))
        assertEquals(null, api.endings.single().appId)
        assertTrue(Verify.signature(api.endings.single().signature, Messages.end("s1", "sc-s1"), key.publicKey))
    }

    @Test
    fun anEndingIsSignedOverTheLatestChallengeOfTheSessionNotTheOneOnScreen() = runTest {
        val old = session("s1")
        api.state = api.state.copy(sessions = listOf(old))
        val model = model()
        model.refresh()
        // Meanwhile a grant was added on the server: its challenge moved on, and no event has reached the phone yet.
        api.state = api.state.copy(sessions = listOf(old.copy(challenge = "sc-s1-new")))
        model.end(old)
        val body = api.endings.single()
        assertTrue(Verify.signature(body.signature, Messages.end("s1", "sc-s1-new"), key.publicKey))
        assertFalse(Verify.signature(body.signature, Messages.end("s1", "sc-s1"), key.publicKey))
    }

    @Test
    fun endingOneGrantIsSignedOverTheLatestChallengeToo() = runTest {
        val grafana = Grant("grafana", "Grafana", T0.plusSeconds(1800), "r2", "dev")
        val files = Grant("files", "Files", T0.plusSeconds(1800), "r3", "dev")
        val old = session("s1", listOf(grafana, files))
        api.state = api.state.copy(sessions = listOf(old))
        val model = model()
        model.refresh()
        api.state = api.state.copy(sessions = listOf(old.copy(challenge = "sc-s1-new")))
        model.endGrant(old, grafana)
        val body = api.endings.single()
        assertEquals("grafana", body.appId)
        assertTrue(Verify.signature(body.signature, Messages.endGrant("s1", "sc-s1-new", "grafana"), key.publicKey))
    }

    @Test
    fun aSessionNameIsTrimmedKeptAndStoredButNothingIsSentOrAsked() = runTest {
        api.state = api.state.copy(sessions = listOf(session("s1"), session("s2")))
        val model = model()
        model.refresh()
        val reads = api.stateCalls
        model.onNameSession("s1", "  Laptop \n  Ani ")
        assertEquals(mapOf("s1" to "Laptop Ani"), model.state.value.sessionNames)
        assertEquals(listOf(mapOf("s1" to "Laptop Ani")), savedNames)
        assertEquals(reads, api.stateCalls)
        assertTrue(api.endings.isEmpty() && api.decisions.isEmpty())
        // Editing replaces it; naming the same thing again stores nothing new.
        model.onNameSession("s1", "Kitchen iPad")
        model.onNameSession("s1", " Kitchen iPad ")
        assertEquals(mapOf("s1" to "Kitchen iPad"), model.state.value.sessionNames)
        assertEquals(2, savedNames.size)
    }

    @Test
    fun anEmptyNameClearsItAndOnlyAnActiveSessionCanBeNamed() = runTest {
        api.state = api.state.copy(sessions = listOf(session("s1")))
        val model = model()
        model.refresh()
        model.onNameSession("s1", "Laptop Ani")
        model.onNameSession("s1", "   ")
        assertTrue(model.state.value.sessionNames.isEmpty())
        assertEquals(emptyMap<String, String>(), savedNames.last())
        savedNames.clear()
        model.onNameSession("s1", "")
        model.onNameSession("unknown", "Ghost")
        assertTrue(model.state.value.sessionNames.isEmpty())
        assertTrue(savedNames.isEmpty())
    }

    @Test
    fun aNameTooLongIsCutWithoutSplittingACharacter() = runTest {
        api.state = api.state.copy(sessions = listOf(session("s1")))
        val model = model()
        model.refresh()
        model.onNameSession("s1", "😀".repeat(SessionNames.MAX_LENGTH + 5))
        assertEquals("😀".repeat(SessionNames.MAX_LENGTH), model.state.value.sessionNames["s1"])
    }

    @Test
    fun namesStoredBeforeAreShownAtOnceAndOnlyTheReadDecidesWhichSessionsAreGone() = runTest {
        val model = model(names = mapOf("s1" to "Laptop Ani", "s2" to "Old tablet"))
        assertEquals(mapOf("s1" to "Laptop Ani", "s2" to "Old tablet"), model.state.value.sessionNames)
        // A failed read says nothing about what is active: every name stays.
        api.failure = TransportError(java.io.IOException("down"))
        model.refresh()
        assertEquals(2, model.state.value.sessionNames.size)
        assertTrue(savedNames.isEmpty())
        api.failure = null
        api.state = api.state.copy(sessions = listOf(session("s1")))
        model.refresh()
        assertEquals(mapOf("s1" to "Laptop Ani"), model.state.value.sessionNames)
        assertEquals(listOf(mapOf("s1" to "Laptop Ani")), savedNames)
    }

    @Test
    fun aSessionThatEndsLosesItsNameAndTheOthersKeepTheirs() = runTest {
        api.state = api.state.copy(sessions = listOf(session("s1"), session("s2")))
        val model = model()
        model.refresh()
        model.onNameSession("s1", "Laptop Ani")
        model.onNameSession("s2", "Tablet")
        model.end(session("s1"))
        assertEquals(mapOf("s2" to "Tablet"), model.state.value.sessionNames)
        assertEquals(mapOf("s2" to "Tablet"), savedNames.last())
    }

    @Test
    fun aGrantThatIsGoneByTheTimeOfSigningIsNotSignedAtAll() = runTest {
        val grafana = Grant("grafana", "Grafana", T0.plusSeconds(1800), "r2", "dev")
        val files = Grant("files", "Files", T0.plusSeconds(1800), "r3", "dev")
        val old = session("s1", listOf(grafana, files))
        api.state = api.state.copy(sessions = listOf(old))
        val model = model()
        model.refresh()
        api.state = api.state.copy(sessions = listOf(old.copy(challenge = "sc-s1-new", grants = listOf(files))))
        model.endGrant(old, grafana)
        assertTrue(api.endings.isEmpty())
        assertEquals(listOf("files"), model.state.value.sessions.single().grants.map { it.app })
    }
}
