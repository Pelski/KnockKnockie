package media.togi.knockknockie.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.Lock
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.Warning
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import java.time.Instant
import media.togi.knockknockie.R
import media.togi.knockknockie.api.GateSession
import media.togi.knockknockie.model.EmptyFacts
import media.togi.knockknockie.model.GateFormat
import media.togi.knockknockie.model.ServerActions
import media.togi.knockknockie.model.ServerState

/** Where a tap on a knock, a browser or an attempt leads. */
interface HomeNav {
    fun onKnock(requestId: String)
    fun onSession(sessionId: String)
    fun onEntry(entryId: String)

    data object None : HomeNav {
        override fun onKnock(requestId: String) = Unit
        override fun onSession(sessionId: String) = Unit
        override fun onEntry(entryId: String) = Unit
    }
}

/**
 * The Access tab, the state of one server: whoever is knocking is the hero (several are rows), and below sit the browsers
 * that are let in. [focus] is the knock to put first when several wait (the one a notification was about).
 */
@Composable
fun ServerContent(
    state: ServerState,
    actions: ServerActions,
    modifier: Modifier = Modifier,
    focus: String? = null,
    isRefreshing: Boolean = false,
    now: Instant = Instant.now(),
    nav: HomeNav = HomeNav.None,
    serverAddress: String? = null,
) {
    PhaseContent(state, actions, modifier, isRefreshing, serverAddress) { ReadyContent(state, actions, focus, now, nav) }
}

/**
 * What a tab of the home screen shows until the server has been read: a spinner, or why it could not be. Once read,
 * [ready] is the tab itself. Pulling down reads again.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun PhaseContent(
    state: ServerState,
    actions: ServerActions,
    modifier: Modifier = Modifier,
    isRefreshing: Boolean = false,
    serverAddress: String? = null,
    ready: @Composable () -> Unit,
) {
    PullToRefreshBox(isRefreshing = isRefreshing, onRefresh = actions::onRefresh, modifier = modifier.fillMaxSize()) {
        when (val phase = state.phase) {
            ServerState.Phase.Loading -> Column(Modifier.fillMaxSize(), verticalArrangement = Arrangement.Center, horizontalAlignment = Alignment.CenterHorizontally) {
                val loading = stringResource(R.string.loading)
                CircularProgressIndicator(Modifier.semantics { contentDescription = loading })
            }
            is ServerState.Phase.Failed -> LazyColumn(Modifier.fillMaxSize()) {
                item {
                    Column(Modifier.padding(top = 32.dp, start = 16.dp, end = 16.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                        DoorIllustration(size = 160.dp, animated = false)
                        Notice(
                            stringResource(R.string.read_failed),
                            detail = listOfNotNull(stringResource(phase.failure.messageRes), serverAddress).joinToString("\n"),
                            modifier = Modifier.padding(vertical = 16.dp),
                            action = { Button(onClick = actions::onRefresh) { Text(stringResource(R.string.action_try_again)) } },
                        )
                    }
                }
            }
            ServerState.Phase.Ready -> ready()
        }
    }
}

@Composable
private fun ReadyContent(state: ServerState, actions: ServerActions, focus: String?, now: Instant, nav: HomeNav) {
    val waiting = state.waiting
    val hero = if (waiting.size == 1) waiting.first() else waiting.firstOrNull { it.id == focus }
    val rest = waiting.filter { it.id != hero?.id }
    LazyColumn(
        Modifier.fillMaxSize(),
        contentPadding = PaddingValues(bottom = 16.dp),
        verticalArrangement = Arrangement.spacedBy(0.dp),
    ) {
        if (state.isOffline || state.refreshFailure != null || !state.approve) {
            item(key = "notices") {
                Column(Modifier.padding(start = 16.dp, end = 16.dp, bottom = 8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (state.isOffline) IconLine(Icons.Default.Info, stringResource(R.string.notice_offline), MaterialTheme.colorScheme.onSurfaceVariant)
                    else state.refreshFailure?.let { IconLine(Icons.Default.Warning, stringResource(it.messageRes), LocalTones.current.warn) }
                    if (!state.approve) IconLine(Icons.Default.Lock, stringResource(R.string.notice_cannot_approve), LocalTones.current.warn)
                }
            }
        }
        // Knocks, the empty state and the sections fade and move into place as they come and go.
        if (hero != null) item(key = "hero-${hero.id}") { KnockHero(hero, state, actions, Modifier.animateItem().padding(horizontal = 16.dp), onOpen = { nav.onKnock(hero.id) }) }
        if (rest.isNotEmpty()) {
            items(rest, key = { "row-${it.id}" }) { request ->
                KnockRow(request, state, actions, Modifier.animateItem(), onOpen = { nav.onKnock(request.id) })
            }
        }
        if (waiting.isEmpty()) {
            item(key = "nobody") { NobodyKnocking(state, now, Modifier.animateItem()) }
        }
        if (state.blocked.isNotEmpty()) item(key = "blocked") { androidx.compose.foundation.layout.Box(Modifier.animateItem()) { BlockedSection(state, actions, java.time.ZoneId.systemDefault()) } }
        if (waiting.isNotEmpty() || state.sessions.isNotEmpty()) item(key = "sessions") { androidx.compose.foundation.layout.Box(Modifier.animateItem()) { SessionsSection(state, actions, nav, now) } }
    }
}

/**
 * Nobody is knocking: the door ajar with its two eyes (animated, unless the phone says no animation), what this screen is
 * for in one friendly line, and the small facts the server lets us know: when somebody last knocked, how many browsers are in.
 */
@Composable
fun NobodyKnocking(state: ServerState, now: Instant, modifier: Modifier = Modifier, zone: java.time.ZoneId = java.time.ZoneId.systemDefault()) {
    val screenHeight = with(androidx.compose.ui.platform.LocalDensity.current) { androidx.compose.ui.platform.LocalWindowInfo.current.containerSize.height.toDp().value }
    val size = (screenHeight * (if (state.sessions.isEmpty()) 0.32f else 0.26f)).coerceIn(160f, 340f).dp
    val last = remember(state.entries) { EmptyFacts.lastKnock(state.entries) }
    // More room above the door than below it.
    Column(modifier.fillMaxWidth().padding(top = 32.dp, bottom = 4.dp, start = 16.dp, end = 16.dp), horizontalAlignment = Alignment.CenterHorizontally) {
        DoorIllustration(size = size)
        Spacer(Modifier.height(8.dp))
        Text(stringResource(R.string.nobody_knocking), style = MaterialTheme.typography.headlineSmall, modifier = Modifier.semantics { heading() })
        Spacer(Modifier.height(8.dp))
        // Both texts stay in the layout when empty-handed so the spacing does not jump, but are neither seen nor read.
        Text(
            stringResource(R.string.nobody_knocking_hint),
            style = MaterialTheme.typography.bodyLarge,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            textAlign = androidx.compose.ui.text.style.TextAlign.Center,
            modifier = Modifier.alpha(0f).clearAndSetSemantics {},
        )
        val lastText = last?.let { lastKnockText(it, now, zone) }
        if (lastText != null) {
            Spacer(Modifier.height(12.dp))
            Text(lastText, style = MaterialTheme.typography.labelLarge, modifier = Modifier.alpha(0f).clearAndSetSemantics {})
        }
    }
}

/** "Last knock yesterday at 13:18". */
@Composable
private fun lastKnockText(at: Instant, now: Instant, zone: java.time.ZoneId): String {
    val day = at.atZone(zone).toLocalDate()
    val today = now.atZone(zone).toLocalDate()
    val time = formatTime(at, zone)
    return when (day) {
        today -> stringResource(R.string.last_knock_today, time)
        today.minusDays(1) -> stringResource(R.string.last_knock_yesterday, time)
        else -> stringResource(R.string.last_knock_on, dayTitle(day, today), time)
    }
}

/** "Refused, still blocked": the addresses that cannot ask because their request was refused, each with the way to let it ask again. */
@Composable
private fun BlockedSection(state: ServerState, actions: ServerActions, zone: java.time.ZoneId) {
    Column(Modifier.padding(top = 16.dp)) {
        Text(
            stringResource(R.string.blocked_section),
            style = MaterialTheme.typography.titleMedium,
            modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp).semantics { heading() },
        )
        state.blocked.forEach { blocked ->
            val where = GateFormat.place(blocked.ip, blocked.country)
            val meta = listOfNotNull(
                stringResource(R.string.blocked_until, formatTime(blocked.until, zone)),
                listOfNotNull(where, blocked.client?.summary?.takeIf { it.isNotEmpty() }).joinToString(" · ").ifEmpty { null },
                state.undoFailures[blocked.requestId]?.let { stringResource(it.messageRes) },
            ).joinToString("\n")
            ItemRow(
                headline = blocked.app?.name?.takeIf { it.isNotEmpty() } ?: blocked.host,
                supporting = meta,
                leading = Icons.Default.Lock,
                trailing = {
                    TextButton(onClick = { actions.onUndo(blocked.requestId, blocked.challenge) }, enabled = blocked.requestId !in state.undoing) {
                        Text(stringResource(R.string.action_ask_again))
                    }
                },
            )
        }
    }
}

/** "Let in": the browsers that are in now, one item each; a tap opens everything about it, the menu ends it. */
@Composable
private fun SessionsSection(state: ServerState, actions: ServerActions, nav: HomeNav, now: Instant) {
    var confirmingAll by remember { mutableStateOf(false) }
    Column(Modifier.padding(top = 16.dp)) {
        androidx.compose.foundation.layout.Row(
            Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(stringResource(R.string.let_in_section), style = MaterialTheme.typography.titleMedium, modifier = Modifier.semantics { heading() })
            if (state.sessions.size > 1) {
                TextButton(onClick = { confirmingAll = true }, enabled = !state.endingAll) {
                    Text(stringResource(R.string.action_end_all), color = MaterialTheme.colorScheme.error)
                }
            }
        }
        if (state.sessions.isEmpty()) {
            Text(stringResource(R.string.nobody_in), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp))
        }
        state.sessions.forEach { session -> SessionItem(session, state, actions, nav, now) }
        state.sessionFailure?.let {
            Text(stringResource(it.messageRes), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.error, modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 4.dp))
        }
    }
    if (confirmingAll) {
        AlertDialog(
            onDismissRequest = { confirmingAll = false },
            title = { Text(stringResource(R.string.end_all_title)) },
            text = { Text(stringResource(R.string.end_all_message)) },
            confirmButton = {
                TextButton(onClick = {
                    confirmingAll = false
                    actions.onEndAll()
                }) { Text(stringResource(R.string.action_end_all), color = MaterialTheme.colorScheme.error) }
            },
            dismissButton = { TextButton(onClick = { confirmingAll = false }) { Text(stringResource(R.string.action_cancel)) } },
        )
    }
}

/** What the browser is let in for, in one line: "Grafana, Everything · 3 days left". */
@Composable
private fun sessionSummary(session: GateSession, now: Instant): String {
    val grants = session.grants.map { grantName(it.app, it.appName) }
    val left = remainingText(session.expiresAt, now)
    return if (grants.isEmpty()) left else stringResource(R.string.session_summary, grants.joinToString(", "), left)
}

@Composable
private fun SessionItem(session: GateSession, state: ServerState, actions: ServerActions, nav: HomeNav, now: Instant) {
    var menu by remember { mutableStateOf(false) }
    val where = GateFormat.place(session.lastIp ?: session.ip, session.country)
    // A name given on this phone leads; the host, the address and the client stay on the lines below it.
    val name = state.sessionNames[session.id]
    val meta = listOfNotNull(
        if (name != null) session.host else null,
        sessionSummary(session, now),
        listOfNotNull(where, session.client?.summary?.takeIf { it.isNotEmpty() }).joinToString(" · ").ifEmpty { null },
    ).joinToString("\n")
    val label = stringResource(R.string.session_description, name ?: session.host)
    ItemRow(
        headline = name ?: session.host,
        supporting = meta,
        leading = if (session.grants.any { it.isEverything }) Icons.Default.Warning else Icons.Default.Check,
        leadingTint = if (session.grants.any { it.isEverything }) LocalTones.current.warn else LocalTones.current.good,
        onClick = { nav.onSession(session.id) },
        modifier = Modifier.semantics(mergeDescendants = true) {},
        trailing = {
            if (session.id in state.ending) {
                CircularProgressIndicator(Modifier.padding(12.dp).size(24.dp), strokeWidth = 2.dp)
            } else {
                Column {
                    IconButton(onClick = { menu = true }) { Icon(Icons.Default.MoreVert, contentDescription = label) }
                    DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                        DropdownMenuItem(
                            text = { Text(stringResource(R.string.action_end_session), color = MaterialTheme.colorScheme.error) },
                            onClick = {
                                menu = false
                                actions.onEnd(session)
                            },
                        )
                    }
                }
            }
        },
    )
}
