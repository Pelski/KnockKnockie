package media.togi.knockknockie.ui

import androidx.compose.ui.graphics.Color
import android.Manifest
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.ArrowDropDown
import androidx.compose.material.icons.filled.Check
import androidx.compose.material3.Button
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.IconButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import java.time.Instant
import java.time.ZoneId
import kotlinx.coroutines.launch
import media.togi.knockknockie.R
import media.togi.knockknockie.api.ApprovalScope
import media.togi.knockknockie.api.GateRequest
import media.togi.knockknockie.api.GateSession
import media.togi.knockknockie.api.Grant
import media.togi.knockknockie.crypto.keyId
import media.togi.knockknockie.data.AppIcons
import media.togi.knockknockie.data.PairedServer
import media.togi.knockknockie.model.AppModel
import media.togi.knockknockie.model.AppState
import media.togi.knockknockie.model.Details
import media.togi.knockknockie.model.GateFormat
import media.togi.knockknockie.model.HomeTab
import media.togi.knockknockie.model.LetInDuration
import media.togi.knockknockie.model.Screen
import media.togi.knockknockie.model.ServerActions
import media.togi.knockknockie.model.ServerModel
import media.togi.knockknockie.model.ServerState

private fun hasCamera(context: Context) = context.packageManager.hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY)

private fun notificationsAllowed(context: Context): Boolean =
    NotificationManagerCompat.from(context).areNotificationsEnabled()

private fun openNotificationSettings(context: Context) {
    context.startActivity(
        Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
            .putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
    )
}

/** Per-app language (Android 13+): the system's own screen for it. */
private fun openLanguageSettings(context: Context) {
    context.startActivity(
        Intent(Settings.ACTION_APP_LOCALE_SETTINGS).setData(Uri.fromParts("package", context.packageName, null)).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
    )
}

/** The app: the introduction, pairing, the state screen of the selected server, its detail screens and the device screen. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun KnockieRoot(model: AppModel) {
    val state by model.state.collectAsStateWithLifecycle()
    val context = LocalContext.current
    var notificationsOn by remember { mutableStateOf(notificationsAllowed(context)) }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { notificationsOn = notificationsAllowed(context) }

    // Android 13+ asks for the permission to post notifications. The introduction asks in context; this is the fallback
    // for a phone that skipped it: once, after the first server is paired, when push is part of the build.
    // What the introduction does once the permission sheet is answered, whatever the answer: move on.
    var afterAnswer by remember { mutableStateOf<(() -> Unit)?>(null) }
    val askNotifications = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        notificationsOn = it || notificationsAllowed(context)
        afterAnswer?.invoke()
        afterAnswer = null
    }
    val needsAsk = model.pushAvailable && state.servers.isNotEmpty() && Build.VERSION.SDK_INT >= 33 &&
        ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
    LaunchedEffect(needsAsk, state.screen) {
        if (needsAsk && state.screen == Screen.Home && !model.notificationsAsked) {
            model.notificationsAsked = true
            askNotifications.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
    }
    val allowNotifications = { then: () -> Unit ->
        model.notificationsAsked = true
        afterAnswer = then
        if (Build.VERSION.SDK_INT >= 33) askNotifications.launch(Manifest.permission.POST_NOTIFICATIONS) else { openNotificationSettings(context); then(); afterAnswer = null }
    }

    BackHandler(enabled = state.screen != Screen.Home && state.screen != Screen.Onboarding && !(state.screen == Screen.Pair && state.servers.isEmpty())) { model.back() }
    // On History and Settings, back goes to Access (the first tab) before it leaves the app.
    BackHandler(enabled = state.screen == Screen.Home && state.tab != HomeTab.Access && state.selected != null) { model.showTab(HomeTab.Access) }

    val selected = state.selected
    // Kept here, not in the home screen, so a detail screen opened from the history leaves the filter, search and scroll as they were.
    val history = rememberHistoryView(selected?.id)
    AppBackground {
        androidx.compose.animation.AnimatedContent(
            state.screen,
            contentKey = { it.motionKey },
            transitionSpec = { screenTransition(forward = targetState.depth >= initialState.depth) },
            label = "screen",
        ) { screen ->
        when (screen) {
            Screen.Onboarding -> OnboardingContent(model.pushAvailable, notificationsOn, allowNotifications, onFinish = model::finishOnboarding)
            Screen.Home -> if (selected == null) {
                PairingScreen(model)
            } else {
                HomeHost(model, selected, state.focus, state.keyMissing, state.tab, history, notificationsOn)
            }
            Screen.Pair, is Screen.Paired -> {
                PairingScreen(model)
                PairSheetHost(model, state, screen)
            }
            Screen.Scan -> ScanContent(onScanned = { model.receiveLink(it) }, onBack = { model.back() })
            Screen.PairManual -> ManualPairContent(state.pairing, model.defaultDeviceName, onPair = model::pairTyped, onBack = { model.back() })
            is Screen.KnockDetail, is Screen.SessionDetail, is Screen.EntryDetail -> if (selected != null) DetailHost(model, selected, screen)
        }
        }
    }
}

/** Screens that should not animate between one another share a key: pairing and its confirmation sheet are one place. */
private val Screen.motionKey: Any
    get() = when (this) {
        Screen.Pair, is Screen.Paired -> "pair"
        is Screen.KnockDetail -> "knock-$requestId"
        is Screen.SessionDetail -> "session-$sessionId"
        is Screen.EntryDetail -> "entry-$entryId"
        else -> this::class
    }

/** How deep a screen sits: going deeper slides in from the right, going back from the left. */
private val Screen.depth: Int
    get() = when (this) {
        Screen.Onboarding, Screen.Home -> 0
        Screen.Pair, is Screen.Paired -> 1
        Screen.Scan, Screen.PairManual -> 2
        is Screen.KnockDetail, is Screen.SessionDetail, is Screen.EntryDetail -> 1
    }

/** A screen with a small top app bar and, when [onBack] is given, a back arrow. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun PlainScaffold(title: String, onBack: (() -> Unit)?, snackbars: SnackbarHostState? = null, content: @Composable (Modifier) -> Unit) {
    Scaffold(
        containerColor = Color.Transparent,
        topBar = {
            TopAppBar(
                colors = barColors(),
                title = { Text(title, modifier = Modifier.semantics { heading() }) },
                navigationIcon = {
                    if (onBack != null) IconButton(onClick = onBack) { Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = stringResource(R.string.action_back)) }
                },
            )
        },
        snackbarHost = { if (snackbars != null) SnackbarHost(snackbars) },
    ) { padding -> content(Modifier.padding(padding)) }
}

/** The server's name, which opens the list of paired servers and "Add a server". */
@Composable
private fun ServerTitle(servers: List<PairedServer>, selected: PairedServer, model: AppModel) {
    var open by remember { mutableStateOf(false) }
    Row(Modifier.clickable { open = true }, verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(2.dp)) {
        Text(selected.title, maxLines = 1, style = MaterialTheme.typography.headlineSmall, modifier = Modifier.weight(1f, fill = false).semantics { heading() })
        Icon(Icons.Default.ArrowDropDown, contentDescription = stringResource(R.string.servers_menu))
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            servers.forEach { server ->
                DropdownMenuItem(
                    text = { Text(server.title) },
                    leadingIcon = { if (server.id == selected.id) Icon(Icons.Default.Check, contentDescription = null) },
                    onClick = {
                        open = false
                        model.select(server.id)
                    },
                )
            }
            HorizontalDivider()
            DropdownMenuItem(
                text = { Text(stringResource(R.string.action_add_server)) },
                leadingIcon = { Icon(Icons.Default.Add, contentDescription = null) },
                onClick = {
                    open = false
                    model.showPairing()
                },
            )
        }
    }
}

/** Actions that also give a haptic tick: a firm one for letting in, a sharp one for refusing. */
@Composable
private fun rememberActions(model: ServerModel, onRefresh: () -> Unit): ServerActions {
    val haptic = LocalHapticFeedback.current
    return remember(model) {
        object : ServerActions by model {
            override fun onApprove(request: GateRequest, duration: LetInDuration, scope: ApprovalScope, remember: Boolean, bindAddress: Boolean) {
                haptic.performHapticFeedback(HapticFeedbackType.Confirm)
                model.onApprove(request, duration, scope, remember, bindAddress)
            }

            override fun onDeny(request: GateRequest) {
                haptic.performHapticFeedback(HapticFeedbackType.Reject)
                model.onDeny(request)
            }

            override fun onRefresh() = onRefresh()
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun HomeHost(model: AppModel, server: PairedServer, focus: String?, keyMissing: Set<String>, tab: HomeTab, history: HistoryView, notificationsOn: Boolean) {
    val serverModel: ServerModel? = remember(server.id, server.keyId) { model.model(server) }
    val appState by model.state.collectAsStateWithLifecycle()
    if (serverModel == null || server.id in keyMissing) {
        PlainScaffold(server.title, onBack = null) { padding ->
            Notice(
                stringResource(R.string.key_missing_title),
                detail = stringResource(R.string.key_missing_message),
                modifier = padding,
                action = { Button(onClick = { model.forget(server.id) }) { Text(stringResource(R.string.action_forget_here)) } },
            )
        }
        return
    }
    val state by serverModel.state.collectAsStateWithLifecycle()
    var refreshing by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val actions = rememberActions(serverModel) {
        scope.launch {
            refreshing = true
            try {
                serverModel.refresh()
            } finally {
                refreshing = false
            }
        }
    }
    val nav = remember(model) {
        object : HomeNav {
            override fun onKnock(requestId: String) = model.showKnock(requestId)
            override fun onSession(sessionId: String) = model.showSession(sessionId)
            override fun onEntry(entryId: String) = model.showEntry(entryId)
        }
    }
    HomeScaffold(
        state = state,
        actions = actions,
        nav = nav,
        tab = tab,
        onTab = model::showTab,
        history = history,
        focus = focus,
        isRefreshing = refreshing,
        serverAddress = server.url,
        title = { ServerTitle(appState.servers, server, model) },
        settings = { DeviceScreen(model, server, notificationsOn, it) },
    )
}

/** The detail screen of a knock, a browser that is let in, or an attempt: everything the server told, as rows that can be copied. */
@Composable
private fun DetailHost(model: AppModel, server: PairedServer, screen: Screen) {
    val serverModel = remember(server.id) { model.model(server) } ?: return
    val state by serverModel.state.collectAsStateWithLifecycle()
    val snackbars = remember { SnackbarHostState() }
    val actions = rememberActions(serverModel) { serverModel.onRefresh() }
    val now = Instant.now()
    val zone = ZoneId.systemDefault()
    val title = stringResource(
        when (screen) {
            is Screen.KnockDetail -> R.string.detail_knock
            is Screen.SessionDetail -> R.string.detail_session
            else -> R.string.detail_attempt
        },
    )
    PlainScaffold(title, onBack = { model.back() }, snackbars = snackbars) { modifier ->
        when (screen) {
            is Screen.KnockDetail -> {
                val request = state.waiting.firstOrNull { it.id == screen.requestId }
                if (request == null) GoneNotice(modifier) { model.back() }
                else KnockDetailContent(request, state, actions, Details.knock(request), now, zone, snackbars, modifier)
            }
            is Screen.SessionDetail -> {
                val session = state.sessions.firstOrNull { it.id == screen.sessionId }
                // A session that was ended or ran out has nothing left to show: go back to the list.
                if (session == null) androidx.compose.runtime.LaunchedEffect(screen.sessionId) { model.back() }
                else SessionDetailContent(session, state, actions, Details.session(session), now, zone, snackbars, modifier)
            }
            is Screen.EntryDetail -> {
                val entry = state.entries.firstOrNull { it.id == screen.entryId }
                if (entry == null) GoneNotice(modifier) { model.back() }
                else EntryDetailContent(entry, state, actions, Details.entry(entry), now, zone, snackbars, modifier)
            }
            else -> Unit
        }
    }
}

@Composable
private fun GoneNotice(modifier: Modifier, onBack: () -> Unit) {
    Notice(
        stringResource(R.string.detail_gone),
        detail = stringResource(R.string.detail_gone_hint),
        modifier = modifier,
        action = { Button(onClick = onBack) { Text(stringResource(R.string.action_back)) } },
    )
}

@Composable
private fun DeviceScreen(model: AppModel, server: PairedServer, notificationsOn: Boolean, modifier: Modifier) {
    val appState by model.state.collectAsStateWithLifecycle()
    val serverModel = remember(server.id) { model.model(server) }
    val approve = serverModel?.let { it.state.collectAsStateWithLifecycle().value.approve } ?: server.approve
    val context = LocalContext.current
    var icon by remember { mutableStateOf(AppIcons.current(context)) }
    DeviceContent(
        server = server,
        info = model.deviceKey(server).let { key -> DeviceInfoState(approve, key?.protection, model.pushAvailable, notificationsOn, key?.keyId ?: server.keyId) },
        unpairing = appState.unpairing,
        unpairFailure = appState.unpairFailure,
        onUnpair = { model.unpair(server.id) },
        onForget = { model.forget(server.id) },
        onPairAnother = model::showPairing,
        onOpenNotificationSettings = { openNotificationSettings(context) },
        onOpenLanguageSettings = if (Build.VERSION.SDK_INT >= 33) ({ openLanguageSettings(context) }) else null,
        icon = icon,
        onChooseIcon = { chosen ->
            AppIcons.apply(context, chosen)
            icon = chosen
        },
        modifier = modifier,
    )
}

@Composable
private fun PairingScreen(model: AppModel) {
    val state by model.state.collectAsStateWithLifecycle()
    val context = LocalContext.current
    // The camera permission is asked from the primary button; the scanner screen explains what to do when it is refused.
    val askCamera = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { model.showScan() }
    PairContent(
        pairing = state.pairing,
        hasCamera = hasCamera(context),
        onScan = {
            if (ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED) model.showScan()
            else askCamera.launch(Manifest.permission.CAMERA)
        },
        onType = model::showManualPairing,
    )
}

/**
 * The sheet over the pairing screen: the confirmation of a scanned, pasted or opened link, which turns into the success
 * in place. It is one composition for both, so it never closes and reopens in between.
 */
@Composable
private fun PairSheetHost(model: AppModel, state: AppState, screen: Screen) {
    val sheetState: PairSheetState? = when {
        screen is Screen.Paired -> state.servers.firstOrNull { it.id == screen.serverId }?.let { server ->
            PairSheetState.Success(server.title, server.url, GateFormat.fingerprint(model.deviceKey(server)?.keyId ?: server.keyId))
        }
        state.pairing.draft != null -> PairSheetState.Confirm(state.pairing.draft.origin, state.pairing.working, state.pairing.failure)
        else -> null
    }
    if (screen is Screen.Paired && sheetState == null) LaunchedEffect(Unit) { model.finishPaired() }
    if (sheetState != null) {
        PairSheet(sheetState, onPair = { model.confirmDraft(model.defaultDeviceName) }, onCancel = model::cancelDraft, onDone = model::finishPaired)
    }
}
