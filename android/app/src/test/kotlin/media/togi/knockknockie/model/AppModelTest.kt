package media.togi.knockknockie.model

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import media.togi.knockknockie.api.TransportError
import media.togi.knockknockie.crypto.Messages
import media.togi.knockknockie.crypto.Verify
import media.togi.knockknockie.crypto.keyId

@OptIn(ExperimentalCoroutinesApi::class)
class AppModelTest {
    @Before
    fun setUp() = Dispatchers.setMain(UnconfinedTestDispatcher())

    @After
    fun tearDown() = Dispatchers.resetMain()

    private val link = "knockie://pair?u=https%3A%2F%2Fknock.example.com&t=7WQ3H6N2K9XTA4B8VYZ0C1DFGM"

    @Test
    fun withNoServerTheAppStartsOnPairingOnceTheIntroductionIsDone() {
        val model = AppModel(FakeEnv())
        assertEquals(Screen.Pair, model.state.value.screen)
    }

    @Test
    fun theFirstLaunchShowsTheIntroductionAndItIsNeverShownAgain() {
        val env = FakeEnv(store = FakeStore().also { it.onboarded = false })
        val model = AppModel(env)
        assertEquals(Screen.Onboarding, model.state.value.screen)
        assertFalse(model.back())
        model.finishOnboarding()
        assertEquals(Screen.Pair, model.state.value.screen)
        assertTrue(env.store.onboarded)
        // The next launch goes straight to pairing.
        assertEquals(Screen.Pair, AppModel(env).state.value.screen)
    }

    @Test
    fun pairingMarksTheIntroductionDoneEvenWhenItWasSkippedByALink() {
        val env = FakeEnv(store = FakeStore().also { it.onboarded = false })
        val model = AppModel(env)
        model.receiveLink(link)
        model.confirmDraft("Pixel")
        assertTrue(env.store.onboarded)
    }

    @Test
    fun aSuccessfulPairingShowsTheFingerprintScreenBeforeHome() {
        val env = FakeEnv()
        val model = AppModel(env)
        model.pairTyped("knock.example.com", "ABC", "")
        val server = model.state.value.servers.single()
        assertEquals(Screen.Paired(server.id), model.state.value.screen)
        model.finishPaired()
        assertEquals(Screen.Home, model.state.value.screen)
    }

    @Test
    fun detailScreensOpenAndBackLeavesThemForHome() {
        val one = server(id = "one")
        val env = FakeEnv(store = FakeStore(listOf(one)))
        env.keys.create(one.keyAlias)
        val model = AppModel(env)
        model.showKnock("r1")
        assertEquals(Screen.KnockDetail("r1"), model.state.value.screen)
        assertTrue(model.back())
        model.showSession("s1")
        assertEquals(Screen.SessionDetail("s1"), model.state.value.screen)
        assertTrue(model.back())
        model.showEntry("e1")
        assertEquals(Screen.EntryDetail("e1"), model.state.value.screen)
        assertTrue(model.back())
        assertEquals(Screen.Home, model.state.value.screen)
    }

    @Test
    fun aScannedLinkWaitsForTheTapBeforeAnythingIsSent() {
        val env = FakeEnv()
        val model = AppModel(env)
        assertTrue(model.receiveLink(link))
        val draft = model.state.value.pairing.draft!!
        assertEquals("https://knock.example.com", draft.origin)
        assertEquals("7WQ3H6N2K9XTA4B8VYZ0C1DFGM", draft.token)
        assertTrue(env.paired.isEmpty())
        assertTrue(env.keys.keys.isEmpty())
    }

    @Test
    fun somethingThatIsNotALinkIsLeftForTheScannerToKeepLooking() {
        assertFalse(AppModel(FakeEnv()).receiveLink("https://example.com/some-other-qr"))
    }

    @Test
    fun aLinkWithAPlainHttpAddressIsRefusedInTheRelease() {
        val model = AppModel(FakeEnv())
        model.receiveLink("knockie://pair?u=http%3A%2F%2Fknock.example.com&t=ABC")
        assertEquals(PairFailure.InsecureAddress, model.state.value.pairing.failure)
        assertNull(model.state.value.pairing.draft)
    }

    @Test
    fun confirmingPairsWithAFreshKeyAndAProofOverTheTokenAndStoresTheServer() {
        val env = FakeEnv()
        val model = AppModel(env)
        model.receiveLink(link)
        model.confirmDraft("My Pixel")

        val (origin, body) = env.paired.single()
        assertEquals("https://knock.example.com", origin)
        assertEquals("7WQ3H6N2K9XTA4B8VYZ0C1DFGM", body.token)
        assertEquals("My Pixel", body.name)
        assertEquals("android", body.platform)
        val key = env.keys.keys.values.single()
        assertEquals(media.togi.knockknockie.crypto.Base64Url.encode(key.publicKey), body.publicKey)
        assertTrue(Verify.signature(body.proof, Messages.pair(key.keyId, "7WQ3H6N2K9XTA4B8VYZ0C1DFGM"), key.publicKey))

        val state = model.state.value
        val server = state.servers.single()
        assertEquals("Home", server.name)
        assertEquals("dev-new", server.deviceId)
        assertEquals(key.keyId, server.keyId)
        assertEquals(Screen.Paired(server.id), state.screen)
        assertEquals(server.id, state.selectedId)
        assertEquals(listOf(server), env.store.servers())
        assertEquals(server.id, env.store.selectedId)
    }

    @Test
    fun theTypedCodeIsNormalisedAndTheExactNormalisedStringIsSigned() {
        val env = FakeEnv()
        val model = AppModel(env)
        model.pairTyped("knock.example.com", " 7wq3-h6n2-k9xt-a4b8-vyz0-c1df-gm ", "")
        val (origin, body) = env.paired.single()
        assertEquals("https://knock.example.com", origin)
        assertEquals("7WQ3H6N2K9XTA4B8VYZ0C1DFGM", body.token)
        assertEquals("Test phone", body.name)
        val key = env.keys.keys.values.single()
        assertTrue(Verify.signature(body.proof, Messages.pair(key.keyId, body.token), key.publicKey))
    }

    @Test
    fun aWholeLinkPastedIntoTheAddressFieldGetsTheSameConfirmationAsAScannedOne() {
        val env = FakeEnv()
        val model = AppModel(env)
        model.pairTyped(link, "", "Pixel")
        assertTrue(env.paired.isEmpty())
        assertEquals("7WQ3H6N2K9XTA4B8VYZ0C1DFGM", model.state.value.pairing.draft!!.token)
        model.confirmDraft("Pixel")
        assertEquals("7WQ3H6N2K9XTA4B8VYZ0C1DFGM", env.paired.single().second.token)
    }

    @Test
    fun aConfirmationOnScreenIsNotReplacedByAnotherLink() {
        val env = FakeEnv()
        val model = AppModel(env)
        model.receiveLink(link)
        model.receiveLink("knockie://pair?u=https%3A%2F%2Fevil.example.net&t=ZZZ")
        assertEquals("https://knock.example.com", model.state.value.pairing.draft!!.origin)
        model.cancelDraft()
        model.receiveLink("knockie://pair?u=https%3A%2F%2Fevil.example.net&t=ZZZ")
        assertEquals("https://evil.example.net", model.state.value.pairing.draft!!.origin)
    }

    @Test
    fun aServerThatEnrolledAnotherKeyFailsPairingAndLeavesNothingBehind() {
        for (claim in listOf("ffffffffffffffff", "")) {
            val env = FakeEnv()
            env.claimedKeyId = claim
            val model = AppModel(env)
            model.pairTyped("knock.example.com", "ABC", "")
            assertEquals(claim, PairFailure.KeyMismatch, model.state.value.pairing.failure)
            assertTrue(env.keys.keys.isEmpty())
            assertTrue(model.state.value.servers.isEmpty())
            assertTrue(env.store.servers().isEmpty())
        }
    }

    @Test
    fun theStoredFingerprintIsTheOneComputedFromTheOwnKey() {
        val env = FakeEnv()
        val model = AppModel(env)
        model.pairTyped("knock.example.com", "ABC", "")
        assertEquals(env.keys.keys.values.single().keyId, model.state.value.servers.single().keyId)
    }

    @Test
    fun aRefusedPairingLeavesNoKeyBehindAndSaysWhy() {
        val env = FakeEnv()
        env.pairFailure = media.togi.knockknockie.api.ApiError(403, "invalid_token")
        val model = AppModel(env)
        model.pairTyped("knock.example.com", "ABC", "Pixel")
        assertEquals(PairFailure.BadCode, model.state.value.pairing.failure)
        assertTrue(env.keys.keys.isEmpty())
        assertTrue(model.state.value.servers.isEmpty())
        assertFalse(model.state.value.pairing.working)
    }

    @Test
    fun tooManyAttemptsAndAnUnreachableServerAreToldApart() {
        val env = FakeEnv()
        val model = AppModel(env)
        env.pairFailure = media.togi.knockknockie.api.ApiError(429, "rate_limited")
        model.pairTyped("knock.example.com", "ABC", "")
        assertEquals(PairFailure.TooManyAttempts, model.state.value.pairing.failure)
        env.pairFailure = TransportError(java.io.IOException("down"))
        model.pairTyped("knock.example.com", "ABC", "")
        assertEquals(PairFailure.Unreachable, model.state.value.pairing.failure)
        assertTrue(env.keys.keys.isEmpty())
    }

    @Test
    fun serverLimitsOnPairingAreToldApartFromAWrongCode() {
        val env = FakeEnv()
        val model = AppModel(env)
        env.pairFailure = media.togi.knockknockie.api.ApiError(409, "already_paired")
        model.pairTyped("knock.example.com", "ABC", "")
        assertEquals(PairFailure.AlreadyPaired, model.state.value.pairing.failure)
        env.pairFailure = media.togi.knockknockie.api.ApiError(409, "too_many_devices")
        model.pairTyped("knock.example.com", "ABC", "")
        assertEquals(PairFailure.TooManyDevices, model.state.value.pairing.failure)
        assertTrue(env.keys.keys.isEmpty())
    }

    @Test
    fun aKeystoreThatCannotMakeAKeyEndsPairingBeforeTheServerIsAsked() {
        val env = FakeEnv()
        env.keys.failCreate = true
        val model = AppModel(env)
        model.pairTyped("knock.example.com", "ABC", "")
        assertEquals(PairFailure.KeyFailed, model.state.value.pairing.failure)
        assertTrue(env.paired.isEmpty())
    }

    @Test
    fun aMissingCodeOrAnAddressWithAPathIsRefusedBeforeAnyKeyIsMade() {
        val env = FakeEnv()
        val model = AppModel(env)
        model.pairTyped("knock.example.com", "  ", "")
        assertEquals(PairFailure.BadCode, model.state.value.pairing.failure)
        model.pairTyped("https://example.com/knock", "ABC", "")
        assertEquals(PairFailure.NotAnOrigin, model.state.value.pairing.failure)
        assertTrue(env.keys.keys.isEmpty())
    }

    @Test
    fun theScannerAndTheTypedFormArePushedFromPairingAndBackReturnsToPairing() {
        val env = FakeEnv()
        env.store.onboarded = true
        val model = AppModel(env)
        assertEquals(Screen.Pair, model.state.value.screen)
        model.showScan()
        assertEquals(Screen.Scan, model.state.value.screen)
        assertTrue(model.back())
        assertEquals(Screen.Pair, model.state.value.screen)
        model.showManualPairing()
        assertEquals(Screen.PairManual, model.state.value.screen)
        assertTrue(model.back())
        assertEquals(Screen.Pair, model.state.value.screen)
        // with nothing paired, back at pairing itself leaves the app
        assertFalse(model.back())
    }

    @Test
    fun aScannedLinkLeavesTheScannerForTheConfirmationOnPairing() {
        val env = FakeEnv()
        env.store.onboarded = true
        val model = AppModel(env)
        model.showScan()
        assertTrue(model.receiveLink(link))
        assertEquals(Screen.Pair, model.state.value.screen)
        assertEquals("https://knock.example.com", model.state.value.pairing.draft?.origin)
    }

    @Test
    fun aFailedPairingKeepsTheServerBeingConfirmedSoTheSheetCanTryAgain() {
        val env = FakeEnv()
        env.store.onboarded = true
        val model = AppModel(env)
        model.receiveLink(link)
        env.pairFailure = TransportError(java.io.IOException("down"))
        model.confirmDraft("Pixel")
        val failed = model.state.value
        assertEquals(Screen.Pair, failed.screen)
        assertEquals("https://knock.example.com", failed.pairing.draft?.origin)
        assertEquals(PairFailure.Unreachable, failed.pairing.failure)
        assertFalse(failed.pairing.working)
        assertTrue(env.keys.keys.isEmpty())
        // the same sheet, Try again: the server answers this time
        env.pairFailure = null
        model.confirmDraft("Pixel")
        val done = model.state.value
        assertTrue(done.screen is Screen.Paired)
        assertNull(done.pairing.draft)
        assertEquals(1, done.servers.size)
    }

    @Test
    fun cancellingTheSheetForgetsTheLinkAndSendsNothing() {
        val env = FakeEnv()
        env.store.onboarded = true
        val model = AppModel(env)
        model.receiveLink(link)
        model.cancelDraft()
        assertNull(model.state.value.pairing.draft)
        assertEquals(Screen.Pair, model.state.value.screen)
        assertTrue(env.paired.isEmpty())
    }

    @Test
    fun severalServersCanBePairedEachWithItsOwnKey() {
        val env = FakeEnv()
        val model = AppModel(env)
        model.pairTyped("one.example.com", "ABC", "")
        model.showPairing()
        model.pairTyped("two.example.com", "DEF", "")
        val servers = model.state.value.servers
        assertEquals(2, servers.size)
        assertEquals(2, env.keys.keys.size)
        assertTrue(servers[0].keyId != servers[1].keyId)
        assertEquals(servers[1].id, model.state.value.selectedId)
        model.select(servers[0].id)
        assertEquals(servers[0].id, env.store.selectedId)
    }

    @Test
    fun unpairingTellsTheServerThenForgetsTheKeyAndTheServer() {
        val env = FakeEnv()
        val model = AppModel(env)
        model.pairTyped("knock.example.com", "ABC", "")
        val server = model.state.value.servers.single()
        model.unpair(server.id)
        assertTrue(env.apis.getValue(server.id).deleted)
        assertTrue(model.state.value.servers.isEmpty())
        assertTrue(env.keys.keys.isEmpty())
        assertTrue(env.store.servers().isEmpty())
        assertEquals(Screen.Pair, model.state.value.screen)
    }

    @Test
    fun ifTheServerCannotBeReachedTheServerStaysAndTheOnlyWayOutIsToForgetItHere() {
        val env = FakeEnv()
        val model = AppModel(env)
        model.pairTyped("knock.example.com", "ABC", "")
        val server = model.state.value.servers.single()
        env.apis.getValue(server.id).deleteFailure = TransportError(java.io.IOException("down"))
        model.unpair(server.id)
        assertEquals(UnpairFailure.Unreachable, model.state.value.unpairFailure)
        assertEquals(1, model.state.value.servers.size)
        assertEquals(1, env.keys.keys.size)
        model.forget(server.id)
        assertTrue(model.state.value.servers.isEmpty())
        assertTrue(env.keys.keys.isEmpty())
    }

    @Test
    fun aServerThatNoLongerKnowsThePhoneCountsAsUnpaired() {
        val env = FakeEnv()
        val model = AppModel(env)
        model.pairTyped("knock.example.com", "ABC", "")
        val server = model.state.value.servers.single()
        env.apis.getValue(server.id).deleteFailure = media.togi.knockknockie.api.ApiError(401, "unauthorized")
        model.unpair(server.id)
        assertTrue(model.state.value.servers.isEmpty())
    }

    @Test
    fun theAppRestoresItsServersAndSelectionAndNotesAGoneKey() {
        val one = server(id = "one")
        val two = server(id = "two")
        val env = FakeEnv(store = FakeStore(listOf(one, two)))
        env.store.selectedId = "two"
        env.keys.create(one.keyAlias)
        val model = AppModel(env)
        assertEquals("two", model.state.value.selectedId)
        assertEquals(setOf("two"), model.state.value.keyMissing)
        assertNull(model.model(two))
        assertTrue(model.model(one) != null)
        assertEquals(Screen.Home, model.state.value.screen)
    }

    @Test
    fun eachServerStartsWithItsOwnLetInDefaultsAndUnpairingForgetsThem() {
        val one = server(id = "one")
        val two = server(id = "two")
        val env = FakeEnv(store = FakeStore(listOf(one, two)))
        env.keys.create(one.keyAlias)
        env.keys.create(two.keyAlias)
        val everything = LetInDefaults(LetInDuration.Days7, media.togi.knockknockie.api.ApprovalScope.All)
        env.store.setLetInDefaults("one", everything)
        val model = AppModel(env)
        assertEquals(everything, model.model(one)!!.state.value.letInDefaults)
        assertEquals(LetInDefaults.Initial, model.model(two)!!.state.value.letInDefaults)
        model.forget("one")
        assertFalse("one" in env.store.savedLetIn)
        assertEquals(LetInDefaults.Initial, env.store.letInDefaults("one"))
    }

    @Test
    fun aChoiceRememberedOnTheScreenIsStoredForThatServerOnly() {
        val one = server(id = "one")
        val two = server(id = "two")
        val env = FakeEnv(store = FakeStore(listOf(one, two)))
        env.keys.create(one.keyAlias)
        env.keys.create(two.keyAlias)
        val model = AppModel(env)
        model.setPresence(Presence { PresenceResult.Confirmed })
        val api = env.apis.getOrPut("one") { FakeApi() }
        api.state = api.state.copy(pending = listOf(request()))

        model.model(one)!!.onApprove(request(), LetInDuration.Hours8, media.togi.knockknockie.api.ApprovalScope.App, remember = true)

        assertEquals(1, api.decisions.size)
        assertEquals(mapOf("one" to LetInDefaults(LetInDuration.Hours8, media.togi.knockknockie.api.ApprovalScope.App)), env.store.savedLetIn)
        assertEquals(LetInDefaults.Initial, env.store.letInDefaults("two"))
    }

    @Test
    fun theTokenOfPushIsSentToEveryServerOnceAndAgainOnlyWhenItChanges() {
        val one = server(id = "one")
        val env = FakeEnv(store = FakeStore(listOf(one)))
        env.keys.create(one.keyAlias)
        val model = AppModel(env)
        model.registerPush()
        model.registerPush()
        assertEquals(listOf("fcm" to "fcm-token"), env.apis.getValue("one").pushed)
        env.token = "fcm-token-2"
        model.registerPush()
        assertEquals(2, env.apis.getValue("one").pushed.size)
    }

    @Test
    fun aBuildWithoutPushNeverAsksForATokenOrRegistersOne() {
        val one = server(id = "one")
        val env = FakeEnv(store = FakeStore(listOf(one)), pushAvailable = false)
        env.keys.create(one.keyAlias)
        AppModel(env).registerPush()
        assertTrue(env.apis["one"]?.pushed.orEmpty().isEmpty())
    }

    @Test
    fun tappingANotificationShowsThatServerAndFocusesThatKnock() {
        val one = server(id = "one")
        val two = server(id = "two")
        val env = FakeEnv(store = FakeStore(listOf(one, two)))
        env.keys.create(one.keyAlias)
        env.keys.create(two.keyAlias)
        val model = AppModel(env)
        model.openKnock("two", "r9", "own-focus-token")
        assertEquals("two", model.state.value.selectedId)
        assertEquals("r9", model.state.value.focus)
        assertEquals(Screen.Home, model.state.value.screen)
    }

    @Test
    fun anIntentWithoutTheAppsOwnTokenCannotChooseTheKnockThatIsShownFirst() {
        val one = server(id = "one")
        val two = server(id = "two")
        val env = FakeEnv(store = FakeStore(listOf(one, two)))
        env.keys.create(one.keyAlias)
        env.keys.create(two.keyAlias)
        env.store.selectedId = "one"
        val model = AppModel(env)
        for (forged in listOf(null, "", "guess", "own-focus-token ")) {
            model.openKnock("two", "r9", forged)
            assertEquals("one", model.state.value.selectedId)
            assertNull(model.state.value.focus)
        }
        model.openKnock("two", "r9", "own-focus-token")
        assertEquals("two", model.state.value.selectedId)
        assertEquals("r9", model.state.value.focus)
    }

    @Test
    fun aSelfUnpairTheServerCouldNotSaveKeepsThePhonePaired() {
        val env = FakeEnv()
        val model = AppModel(env)
        model.pairTyped("knock.example.com", "ABC", "")
        val server = model.state.value.servers.single()
        env.apis.getValue(server.id).deleteFailure = media.togi.knockknockie.api.ApiError(500, "storage_error")
        model.unpair(server.id)
        assertEquals(UnpairFailure.StorageError, model.state.value.unpairFailure)
        assertEquals(1, model.state.value.servers.size)
        assertEquals(1, env.keys.keys.size)
        assertEquals(1, env.store.servers().size)
        // Trying again works once the server can save.
        env.apis.getValue(server.id).deleteFailure = null
        model.unpair(server.id)
        assertTrue(model.state.value.servers.isEmpty())
        assertTrue(env.keys.keys.isEmpty())
    }

    @Test
    fun backLeavesDetailScreensAndNeverTheLastScreen() {
        val one = server(id = "one")
        val env = FakeEnv(store = FakeStore(listOf(one)))
        env.keys.create(one.keyAlias)
        val model = AppModel(env)
        assertFalse(model.back())
        model.showEntry("e1")
        assertTrue(model.back())
        assertEquals(Screen.Home, model.state.value.screen)
        model.showPairing()
        assertTrue(model.back())

        val empty = AppModel(FakeEnv())
        assertFalse(empty.back())
    }

    private fun twoServers(): Pair<FakeEnv, AppModel> {
        val one = server(id = "one")
        val two = server(id = "two")
        val env = FakeEnv(store = FakeStore(listOf(one, two)))
        env.keys.create(one.keyAlias)
        env.keys.create(two.keyAlias)
        return env to AppModel(env)
    }

    @Test
    fun homeStartsOnAccessAndTheHistoryTabStaysWhileADetailScreenIsOpenedAndLeft() {
        val (_, model) = twoServers()
        assertEquals(HomeTab.Access, model.state.value.tab)
        model.showTab(HomeTab.History)
        model.showEntry("e1")
        assertEquals(Screen.EntryDetail("e1"), model.state.value.screen)
        assertTrue(model.back())
        assertEquals(Screen.Home, model.state.value.screen)
        assertEquals(HomeTab.History, model.state.value.tab)
    }

    @Test
    fun aTappedNotificationAlwaysLeadsToAccess() {
        val (_, model) = twoServers()
        model.showTab(HomeTab.Settings)
        model.showEntry("e1")
        model.openKnock("one", "r9", "own-focus-token")
        assertEquals(Screen.Home, model.state.value.screen)
        assertEquals(HomeTab.Access, model.state.value.tab)
        assertEquals("r9", model.state.value.focus)
        // Also when it is about another server.
        model.showTab(HomeTab.History)
        model.openKnock("two", "r10", "own-focus-token")
        assertEquals("two", model.state.value.selectedId)
        assertEquals(HomeTab.Access, model.state.value.tab)
    }

    @Test
    fun anIntentThatIsNotTheAppsOwnLeavesTheTabAlone() {
        val (_, model) = twoServers()
        model.showTab(HomeTab.History)
        model.openKnock("two", "r9", "guess")
        assertEquals(HomeTab.History, model.state.value.tab)
    }

    @Test
    fun switchingServerShowsItsAccessTab() {
        val (_, model) = twoServers()
        model.showTab(HomeTab.History)
        model.select("two")
        assertEquals(HomeTab.Access, model.state.value.tab)
    }

    @Test
    fun sessionNamesBelongToOnePairingAndComeBackAfterARelaunch() {
        val (env, model) = twoServers()
        env.store.setSessionNames("one", mapOf("s1" to "Laptop Ani"))
        assertEquals(mapOf("s1" to "Laptop Ani"), model.model(server(id = "one"))!!.state.value.sessionNames)
        assertTrue(model.model(server(id = "two"))!!.state.value.sessionNames.isEmpty())
        // A new run of the app reads the same names.
        assertEquals(mapOf("s1" to "Laptop Ani"), AppModel(env).model(server(id = "one"))!!.state.value.sessionNames)
    }

    @Test
    fun aNameIsStoredUnderItsPairingAndForgottenWhenThatServerIsUnpairedOrRemoved() = runTest {
        val (env, model) = twoServers()
        env.apis["one"] = FakeApi().also { it.state = it.state.copy(sessions = listOf(session("s1"))) }
        env.apis["two"] = FakeApi().also { it.state = it.state.copy(sessions = listOf(session("s1"))) }
        val one = model.model(server(id = "one"))!!
        val two = model.model(server(id = "two"))!!
        one.refresh()
        two.refresh()
        one.onNameSession("s1", "Laptop Ani")
        two.onNameSession("s1", "Office")
        assertEquals(mapOf("one" to mapOf("s1" to "Laptop Ani"), "two" to mapOf("s1" to "Office")), env.store.savedSessionNames)

        model.unpair("one")
        assertEquals(mapOf("two" to mapOf("s1" to "Office")), env.store.savedSessionNames)
        // A read that finishes after the pairing is gone does not bring its names back.
        one.onNameSession("s1", "Late")
        assertEquals(setOf("two"), env.store.savedSessionNames.keys)
        model.forget("two")
        assertTrue(env.store.savedSessionNames.isEmpty())
    }
}
