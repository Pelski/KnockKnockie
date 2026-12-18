package media.togi.knockknockie.ui

import androidx.compose.ui.graphics.Color
import android.content.res.Configuration.UI_MODE_NIGHT_YES
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.runtime.Composable
import androidx.compose.ui.unit.dp
import androidx.compose.ui.Modifier
import androidx.compose.ui.tooling.preview.Preview
import java.time.Instant
import media.togi.knockknockie.api.AppRef
import media.togi.knockknockie.api.ApprovalScope
import media.togi.knockknockie.api.ClientInfo
import media.togi.knockknockie.api.EntryKind
import media.togi.knockknockie.api.GateEntry
import media.togi.knockknockie.api.GateRequest
import media.togi.knockknockie.api.GateSession
import media.togi.knockknockie.api.Grant
import media.togi.knockknockie.api.RequestState
import media.togi.knockknockie.crypto.KeyProtection
import media.togi.knockknockie.data.PairedServer
import media.togi.knockknockie.model.AttemptsFilter
import media.togi.knockknockie.model.GateFailure
import media.togi.knockknockie.model.AppIcon
import media.togi.knockknockie.model.HomeTab
import media.togi.knockknockie.model.LetInDefaults
import media.togi.knockknockie.model.LetInDuration
import media.togi.knockknockie.model.PairFailure
import media.togi.knockknockie.model.PairingDraft
import media.togi.knockknockie.model.PairingState
import media.togi.knockknockie.model.ServerActions
import media.togi.knockknockie.model.ServerState
import media.togi.knockknockie.model.UnpairFailure

// Previews of every state of every screen, in light and dark, in Polish at a large font scale.

@Preview(name = "Light", showBackground = true, heightDp = 780)
@Preview(name = "Dark", uiMode = UI_MODE_NIGHT_YES, showBackground = true, heightDp = 780)
@Preview(name = "Polish, large text", locale = "pl", fontScale = 1.6f, showBackground = true, heightDp = 1100)
private annotation class AllLooks

@Composable
private fun Frame(content: @Composable () -> Unit) {
    KnockieTheme {
        AppBackground { Surface(Modifier.fillMaxSize(), color = Color.Transparent) { content() } }
    }
}

private fun soon(seconds: Long): Instant = Instant.now().plusSeconds(seconds)

private fun knock(
    id: String = "r1",
    code: String = "47",
    host: String = "stats.example.com",
    ip: String? = "198.51.100.7",
    left: Long = 210,
    client: ClientInfo? = ClientInfo("Safari", "iOS", "iPhone"),
    app: AppRef = AppRef(host, host),
    path: String? = "/",
    attempts: Int? = null,
    letInBefore: Boolean? = null,
) = GateRequest(
    id = id, challenge = "c-$id", code = code, state = RequestState.Pending, host = host, ip = ip, country = "PL", client = client,
    createdAt = soon(left - 300), expiresAt = soon(left), app = app, path = path,
    attemptsFromAddress = attempts, letInBefore = letInBefore, userAgent = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) Safari/604.1",
)

private fun session(
    id: String,
    host: String,
    left: Long,
    client: ClientInfo = ClientInfo("Firefox", "macOS"),
    grants: List<Grant> = listOf(Grant(host, host, soon(left), "r-$id", "010687e01558dc21")),
) = GateSession(
    id = id, challenge = "c-$id", host = host, ip = "203.0.113.20", country = "DE", client = client,
    createdAt = soon(-3_600), expiresAt = soon(left), lastIp = "203.0.113.21", grants = grants,
    lastSeenAt = soon(-240), lastHost = host, lastPath = "/d/abc123/home", requests = 218, approvedBy = "Pixel 9",
)

private fun entry(id: String, kind: EntryKind, host: String, agoSeconds: Long, count: Int = 1, path: String? = null, client: ClientInfo? = ClientInfo("Chrome", "Windows")) =
    GateEntry(id = id, kind = kind, host = host, path = path, ip = "192.0.2.${id.length + 40}", country = if (kind == EntryKind.Other) "NL" else "PL", client = client, count = count, at = soon(-agoSeconds),
        app = if (kind == EntryKind.Approved || kind == EntryKind.Denied) grafana else AppRef(host, host),
        outcome = when (kind) { EntryKind.Approved -> "let_in"; EntryKind.Denied -> "denied"; EntryKind.Expired -> "expired"; EntryKind.Other -> "blocked"; else -> "refused" },
        decidedBy = if (kind == EntryKind.Approved || kind == EntryKind.Denied) "Pixel 9" else null,
        ttlSeconds = if (kind == EntryKind.Approved) 28_800L else null)

private val grafana = AppRef("grafana", "Grafana")

private val sessions = listOf(
    session("s1", "stats.example.com", 7_200, grants = listOf(Grant("grafana", "Grafana", soon(7_200), "r1", "010687e01558dc21"))),
    session(
        "s2", "files.example.com", 3 * 86_400L, ClientInfo("Safari", "iOS"),
        grants = listOf(
            Grant("*", null, soon(3 * 86_400L), "r2", "010687e01558dc21"),
            Grant("grafana", "Grafana", soon(3_600), "r3", "010687e01558dc21"),
            Grant("files.example.com", "files.example.com", soon(900), "r4", "key:ab12cd34ef56"),
        ),
    ),
    session("s3", "id.example.com", 900),
)

private val entries = listOf(
    entry("e1", EntryKind.Approved, "stats.example.com", 600),
    entry("e2", EntryKind.Denied, "files.example.com", 5_400),
    entry("e3", EntryKind.Page, "id.example.com", 7_000, count = 3),
    entry("e4", EntryKind.Expired, "stats.example.com", 90_000),
    entry("e5", EntryKind.Other, "stats.example.com", 100_000, path = "/wp-login.php", client = null),
    entry("e6", EntryKind.Pass, "api.example.com", 200_000, client = null),
)

private fun ready(
    pending: List<GateRequest> = emptyList(),
    sessions: List<GateSession> = emptyList(),
    entries: List<GateEntry> = emptyList(),
    approve: Boolean = true,
    sessionNames: Map<String, String> = emptyMap(),
) = ServerState(phase = ServerState.Phase.Ready, serverName = "Home", approve = approve, pending = pending, sessions = sessions, sessionNames = sessionNames, entries = entries)

@Composable
private fun Home(state: ServerState, focus: String? = null) = Frame { ServerContent(state, ServerActions.None, focus = focus) }

@AllLooks @Composable private fun HomeLoading() = Home(ServerState())
@AllLooks @Composable private fun HomeReadFailed() = Home(ServerState(phase = ServerState.Phase.Failed(GateFailure.Offline)))
@AllLooks @Composable private fun HomeNobodyKnocked() = Home(ready())
@AllLooks @Composable private fun HomeNobodyWaiting() = Home(ready(sessions = sessions, entries = entries))
@AllLooks @Composable private fun HomeOneKnock() = Home(ready(pending = listOf(knock(attempts = 3, letInBefore = true, path = "/d/abc123/home")), sessions = sessions.take(1), entries = entries))
@AllLooks @Composable private fun HomeOneKnockOfANamedApp() = Home(ready(pending = listOf(knock(host = "stats.example.com", app = grafana)), sessions = sessions, entries = entries))
@AllLooks @Composable private fun HomeOneKnockUnknownClient() = Home(ready(pending = listOf(knock(ip = null, client = null))))
@AllLooks @Composable private fun HomeDeciding() = Home(ready(pending = listOf(knock())).copy(deciding = setOf("r1")))
@AllLooks @Composable private fun HomeFailedDecision() = Home(ready(pending = listOf(knock())).copy(failures = mapOf("r1" to GateFailure.Offline)))
@AllLooks @Composable private fun HomeAlreadyDecided() = Home(ready().copy(settled = listOf(knock()), failures = mapOf("r1" to GateFailure.AlreadyDecided)))
@AllLooks @Composable private fun HomeExpiredKnock() = Home(ready(pending = listOf(knock(left = -5))))
@AllLooks @Composable private fun HomeSeveralKnocks() = Home(
    ready(pending = listOf(knock("r1", "47"), knock("r2", "08", "id.example.com", left = 60), knock("r3", "135", "files.example.com", left = 280)), sessions = sessions, entries = entries),
)
@AllLooks @Composable private fun HomeSeveralKnocksOfNamedApps() = Home(
    ready(pending = listOf(knock("r1", "47", app = grafana), knock("r2", "08", "id.example.com", left = 60), knock("r3", "135", "files.example.com", left = 280, app = AppRef("files", "Family files")))),
)
@AllLooks @Composable private fun HomeSeveralKnocksFocused() = Home(
    ready(pending = listOf(knock("r1", "47"), knock("r2", "08", "id.example.com", left = 60))), focus = "r2",
)
@AllLooks @Composable private fun HomeOffline() = Home(ready(pending = listOf(knock()), sessions = sessions).copy(refreshFailure = GateFailure.Offline))
@AllLooks @Composable private fun HomeViewerOnly() = Home(ready(pending = listOf(knock()), approve = false))
@AllLooks @Composable private fun HomeEndingSessions() = Home(ready(sessions = sessions).copy(ending = setOf("s1"), sessionFailure = GateFailure.Offline))
@AllLooks @Composable private fun HomeNamedSessions() = Home(ready(sessions = sessions, sessionNames = mapOf("s1" to "Laptop Ani", "s2" to "Family photo library on the tablet in the kitchen")))

private val previewServer = PairedServer(
    id = "p1", name = "Home", url = "https://knock.example.com", keyId = "010687e01558dc21", deviceId = "d1", deviceName = "Pixel 9", approve = true, pairedAtSeconds = 0,
)

@Composable
private fun Device(info: DeviceInfoState, unpairing: Boolean = false, failure: UnpairFailure? = null, server: PairedServer = previewServer) = Frame {
    DeviceContent(server, info, unpairing, failure, onUnpair = {}, onForget = {}, onOpenNotificationSettings = {})
}

@AllLooks @Composable private fun DeviceStrongBoxPushOn() = Device(DeviceInfoState(true, KeyProtection.StrongBox, pushAvailable = true, notificationsAllowed = true, keyId = previewServer.keyId))
@AllLooks @Composable private fun DeviceNoPushInThisBuild() = Device(DeviceInfoState(true, KeyProtection.SecureHardware, pushAvailable = false, notificationsAllowed = true, keyId = previewServer.keyId))
@AllLooks @Composable private fun DeviceNotificationsBlocked() = Device(DeviceInfoState(true, KeyProtection.SecureHardware, pushAvailable = true, notificationsAllowed = false, keyId = previewServer.keyId))
@AllLooks @Composable private fun DeviceViewerOnlySoftwareKey() = Device(DeviceInfoState(false, KeyProtection.Software, pushAvailable = false, notificationsAllowed = true, keyId = previewServer.keyId))
@AllLooks @Composable private fun DeviceUnpairFailed() = Device(DeviceInfoState(true, KeyProtection.StrongBox, true, true, keyId = previewServer.keyId), failure = UnpairFailure.Unreachable)
@AllLooks @Composable private fun DeviceUnpairing() = Device(DeviceInfoState(true, KeyProtection.StrongBox, true, true, keyId = previewServer.keyId), unpairing = true)

@Composable
private fun Pair(state: PairingState) = Frame {
    PairContent(state, hasCamera = true, onScan = {}, onType = {})
}

/** The pairing sheet, as it looks resting on the sheet's own surface. */
@Composable
private fun PairSheetPreview(state: PairSheetState) = Frame {
    Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.surfaceContainerLow) { PairSheetContent(state, {}, {}, {}) }
}

@AllLooks @Composable private fun PairEmpty() = Pair(PairingState())
@AllLooks @Composable private fun AppIconPickerAutomatic() = Frame { AppIconPicker(AppIcon.Automatic, {}) }
@AllLooks @Composable private fun AppIconPickerIndigo() = Frame { AppIconPicker(AppIcon.Indigo, {}) }
@AllLooks @Composable private fun PairSheetConfirm() = PairSheetPreview(PairSheetState.Confirm("https://knock.example.com", working = false, failure = null))
@AllLooks @Composable private fun PairSheetNotSecure() = PairSheetPreview(PairSheetState.Confirm("http://knock.example.com:8080", working = false, failure = null))
@AllLooks @Composable private fun PairSheetWorking() = PairSheetPreview(PairSheetState.Confirm("https://knock.example.com", working = true, failure = null))
@AllLooks @Composable private fun PairSheetWrongCode() = PairSheetPreview(PairSheetState.Confirm("https://knock.example.com", working = false, failure = PairFailure.BadCode))
@AllLooks @Composable private fun PairSheetUnreachable() = PairSheetPreview(PairSheetState.Confirm("https://knock.example.com", working = false, failure = PairFailure.Unreachable))
@AllLooks @Composable private fun PairSheetPaired() = PairSheetPreview(PairSheetState.Success("Home", "https://knock.example.com", "010687e0 1558dc21"))
@AllLooks @Composable private fun PairWrongCode() = Pair(PairingState(failure = PairFailure.BadCode))
@AllLooks @Composable private fun PairUnreachable() = Pair(PairingState(failure = PairFailure.Unreachable))
@AllLooks @Composable private fun PairInsecureAddress() = Pair(PairingState(failure = PairFailure.InsecureAddress))

@AllLooks
@Composable
private fun KeyGone() = Frame {
    Notice(
        androidx.compose.ui.res.stringResource(media.togi.knockknockie.R.string.key_missing_title),
        detail = androidx.compose.ui.res.stringResource(media.togi.knockknockie.R.string.key_missing_message),
    )
}

// The choice of what a "Let in" covers and for how long (the content of the bottom sheet).
@Composable
private fun Choice(request: GateRequest, initial: LetInDefaults = LetInDefaults.Initial) = Frame { LetInChoice(request, { _, _, _, _ -> }, {}, initial = initial) }

private val everythingForAWeek = LetInDefaults(LetInDuration.Days7, ApprovalScope.All)

@AllLooks @Composable private fun LetInChoiceOnlyThisApp() = Choice(knock(app = grafana))
@AllLooks @Composable private fun LetInChoiceEverything() = Choice(knock(app = grafana), LetInDefaults(scope = ApprovalScope.All))
@AllLooks @Composable private fun LetInChoiceStartsAtSavedDefaults() = Choice(knock(app = grafana), everythingForAWeek)
@AllLooks @Composable private fun LetInChoiceAppNamedLikeItsHost() = Choice(knock())
@AllLooks @Composable private fun LetInChoiceLongAppName() = Choice(knock(app = AppRef("x", "Family photo library and document archive")), LetInDefaults(scope = ApprovalScope.All))
@AllLooks @Composable private fun LetInChoiceNameDiffersFromId() = Choice(knock(app = AppRef("admin-panel", "Grafana")))

// "Let in" with the defaults of its server on show: the usual ones, an everything default (the warning), a long app name.
@AllLooks @Composable private fun HomeOneKnockEverythingByDefault() = Home(ready(pending = listOf(knock(app = grafana)), entries = entries).copy(letInDefaults = everythingForAWeek))
@AllLooks @Composable private fun HomeSeveralKnocksEverythingByDefault() = Home(
    ready(pending = listOf(knock("r1", "47", app = grafana), knock("r2", "08", "id.example.com", left = 60))).copy(letInDefaults = everythingForAWeek),
)
@AllLooks @Composable private fun HomeSeveralKnocksLongAppName() = Home(
    ready(pending = listOf(knock("r1", "47", app = AppRef("x", "Family photo library and document archive")), knock("r2", "08", "id.example.com", left = 60))),
)
@AllLooks @Composable private fun KnockDetailEverythingByDefault() = Frame {
    val request = knock(app = grafana)
    KnockDetailContent(request, ready(pending = listOf(request)).copy(letInDefaults = everythingForAWeek), ServerActions.None, media.togi.knockknockie.model.Details.knock(request), Instant.now(), java.time.ZoneId.systemDefault(), androidx.compose.material3.SnackbarHostState())
}
@AllLooks @Composable private fun HomeOneKnockNameDiffersFromId() = Home(ready(pending = listOf(knock(app = AppRef("admin-panel", "Grafana")))))

// The home screen as a whole: one-row top app bar, the tab that is shown, and the navigation bar.
@Composable
private fun HomeWhole(state: ServerState, tab: HomeTab = HomeTab.Access, history: HistoryView = rememberHistoryView(null)) = KnockieTheme {
    AppBackground {
        HomeScaffold(
            state = state,
            actions = ServerActions.None,
            nav = HomeNav.None,
            tab = tab,
            onTab = {},
            history = history,
            title = { androidx.compose.material3.Text("Home") },
            settings = { DeviceContent(previewServer, DeviceInfoState(true, KeyProtection.StrongBox, true, true, previewServer.keyId), false, null, onUnpair = {}, onForget = {}, onOpenNotificationSettings = {}, modifier = it) },
        )
    }
}

@AllLooks @Composable private fun HomeWholeOneKnock() = HomeWhole(ready(pending = listOf(knock(attempts = 3, letInBefore = true, path = "/d/abc123/home", app = grafana)), sessions = sessions, entries = entries))
@AllLooks @Composable private fun HomeWholeNobody() = HomeWhole(ready())
@AllLooks @Composable private fun HomeWholeQuiet() = HomeWhole(ready(sessions = sessions, entries = entries))
@AllLooks @Composable private fun HomeWholeUnreachable() = HomeWhole(ServerState(phase = ServerState.Phase.Failed(GateFailure.Offline)))
@AllLooks @Composable private fun HomeWholeHistory() = HomeWhole(ready(pending = listOf(knock()), entries = entries), HomeTab.History)
@AllLooks @Composable private fun HomeWholeHistoryRefused() = HomeWhole(ready(entries = entries), HomeTab.History, rememberHistoryView(null, AttemptsFilter.Refused))
@AllLooks @Composable private fun HomeWholeHistoryLoading() = HomeWhole(ServerState(), HomeTab.History)
@AllLooks @Composable private fun HomeWholeSettings() = HomeWhole(ready(), HomeTab.Settings)

// Nobody is knocking.
@AllLooks @Composable private fun NobodyKnockingFirstTime() = Frame { NobodyKnocking(ready(), Instant.now()) }
@AllLooks @Composable private fun NobodyKnockingWithFacts() = Frame { NobodyKnocking(ready(sessions = sessions, entries = entries), Instant.now()) }
@AllLooks @Composable private fun DoorIllustrationAlone() = Frame { DoorIllustration(size = 280.dp, animated = false) }

// The History tab: the default (let in), refused, all, a search, and its empty states.
@Composable
private fun Attempts(entries: List<GateEntry>, filter: AttemptsFilter = AttemptsFilter.LetIn, query: String = "") =
    Frame { HistoryContent(entries, rememberHistoryView(null, filter, query), onOpen = {}) }

@AllLooks @Composable private fun AttemptsLetInByDefault() = Attempts(entries)
@AllLooks @Composable private fun AttemptsRefused() = Attempts(entries, AttemptsFilter.Refused)
@AllLooks @Composable private fun AttemptsAll() = Attempts(entries, AttemptsFilter.All)
@AllLooks @Composable private fun AttemptsSearch() = Attempts(entries, AttemptsFilter.All, "files")
@AllLooks @Composable private fun AttemptsNothingMatches() = Attempts(entries, AttemptsFilter.All, "zzz")
@AllLooks @Composable private fun AttemptsNoneAtAll() = Attempts(emptyList())

// Detail screens: everything the server knows, and the same with an older server that sends little.
@Composable
private fun KnockDetail(request: GateRequest) = Frame {
    val now = Instant.now()
    KnockDetailContent(request, ready(pending = listOf(request)), ServerActions.None, media.togi.knockknockie.model.Details.knock(request), now, java.time.ZoneId.systemDefault(), androidx.compose.material3.SnackbarHostState())
}

@AllLooks @Composable private fun KnockDetailFull() = KnockDetail(knock(app = grafana, attempts = 3, letInBefore = true, path = "/d/abc123/home"))
@AllLooks @Composable private fun KnockDetailFromAnOlderServer() = KnockDetail(knock(ip = null, client = null, path = null).copy(userAgent = null))

@AllLooks
@Composable
private fun SessionDetailFull() = Frame {
    val session = sessions[1]
    SessionDetailContent(session, ready(sessions = sessions), ServerActions.None, media.togi.knockknockie.model.Details.session(session), Instant.now(), java.time.ZoneId.systemDefault(), androidx.compose.material3.SnackbarHostState())
}

@AllLooks
@Composable
private fun SessionDetailNamed() = Frame {
    val session = sessions[1]
    SessionDetailContent(session, ready(sessions = sessions, sessionNames = mapOf(session.id to "Laptop Ani")), ServerActions.None, media.togi.knockknockie.model.Details.session(session), Instant.now(), java.time.ZoneId.systemDefault(), androidx.compose.material3.SnackbarHostState())
}

@AllLooks
@Composable
private fun EntryDetailLetIn() = Frame {
    EntryDetailContent(entries[0], ServerState(), ServerActions.None, media.togi.knockknockie.model.Details.entry(entries[0]), Instant.now(), java.time.ZoneId.systemDefault(), androidx.compose.material3.SnackbarHostState())
}

@AllLooks
@Composable
private fun EntryDetailBlocked() = Frame {
    EntryDetailContent(entries[4], ServerState(), ServerActions.None, media.togi.knockknockie.model.Details.entry(entries[4]), Instant.now(), java.time.ZoneId.systemDefault(), androidx.compose.material3.SnackbarHostState())
}

private val refusedOpen = entries[1].copy(undoable = true, blockedUntil = soon(1_500), challenge = "c", requestId = "e2")
private val refusedTakenBack = entries[1].copy(undone = true, undoneAt = soon(-60), undoneBy = "Pixel 9")
private val blockedNow = media.togi.knockknockie.api.BlockedAddress(
    requestId = "e2", challenge = "c", ip = "192.0.2.44", country = "RU", host = "files.example.com", client = ClientInfo("Chrome", "Android"),
    app = media.togi.knockknockie.api.AppRef("files", "Family files"), since = soon(-300), until = soon(1_500),
)

// Taking a refusal back: the refused attempt with its action, the same after it was taken back, and the home list of blocked addresses.
@AllLooks
@Composable
private fun EntryDetailRefusedCanBeTakenBack() = Frame {
    EntryDetailContent(refusedOpen, ServerState(), ServerActions.None, media.togi.knockknockie.model.Details.entry(refusedOpen), Instant.now(), java.time.ZoneId.systemDefault(), androidx.compose.material3.SnackbarHostState())
}

@AllLooks
@Composable
private fun EntryDetailRefusalTakenBack() = Frame {
    EntryDetailContent(refusedTakenBack, ServerState(), ServerActions.None, media.togi.knockknockie.model.Details.entry(refusedTakenBack), Instant.now(), java.time.ZoneId.systemDefault(), androidx.compose.material3.SnackbarHostState())
}

@AllLooks @Composable private fun HomeWholeBlockedAddresses() = HomeWhole(ready(sessions = sessions, entries = listOf(refusedOpen) + entries).copy(blocked = listOf(blockedNow)))

// The first-launch introduction, page by page, and pairing's success.
@AllLooks @Composable private fun OnboardingWhatThisIs() = Frame { OnboardingContent(true, false, { it() }, {}, initialPage = 0) }
@AllLooks @Composable private fun OnboardingPair() = Frame { OnboardingContent(true, false, { it() }, {}, initialPage = 1) }
@AllLooks @Composable private fun OnboardingNotificationsAsk() = Frame { OnboardingContent(true, false, { it() }, {}, initialPage = 2) }
@AllLooks @Composable private fun OnboardingNotificationsOn() = Frame { OnboardingContent(true, true, { it() }, {}, initialPage = 2) }
@AllLooks @Composable private fun OnboardingNotificationsNotInThisBuild() = Frame { OnboardingContent(false, false, { it() }, {}, initialPage = 2) }
@AllLooks @Composable private fun OnboardingFaceId() = Frame { OnboardingContent(true, true, { it() }, {}, initialPage = 3) }
