package media.togi.knockknockie.ui

import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.List
import androidx.compose.material.icons.filled.Lock
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarDuration
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.SnackbarResult
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.res.stringResource
import java.time.Instant
import java.time.ZoneId
import kotlinx.coroutines.withTimeoutOrNull
import media.togi.knockknockie.R
import media.togi.knockknockie.model.HomeTab
import media.togi.knockknockie.model.ServerActions
import media.togi.knockknockie.model.ServerState

/**
 * The home screen: one top app bar row (the server's name, large and bold; it slides away on scroll and returns on the
 * way back) over three tabs in a navigation bar. Access, the default, is whoever is knocking and who is let in; History
 * is the log of attempts; Settings is this phone for the server ([settings] draws it).
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun HomeScaffold(
    state: ServerState,
    actions: ServerActions,
    nav: HomeNav,
    tab: HomeTab,
    onTab: (HomeTab) -> Unit,
    history: HistoryView,
    title: @Composable () -> Unit,
    settings: @Composable (Modifier) -> Unit,
    modifier: Modifier = Modifier,
    focus: String? = null,
    isRefreshing: Boolean = false,
    now: Instant = Instant.now(),
    zone: ZoneId = ZoneId.systemDefault(),
    serverAddress: String? = null,
) {
    val scroll = TopAppBarDefaults.enterAlwaysScrollBehavior()
    val snackbars = remember { SnackbarHostState() }
    // Right after refusing: a Snackbar with Undo for a few seconds. Taking it back needs no Face ID, nothing is let in.
    state.undoOffer?.let { offer ->
        val message = stringResource(R.string.refused_snackbar, offer.host)
        val label = stringResource(R.string.action_undo)
        LaunchedEffect(offer.requestId) {
            val result = withTimeoutOrNull(8_000) { snackbars.showSnackbar(message, label, duration = SnackbarDuration.Indefinite) }
            if (result == SnackbarResult.ActionPerformed) actions.onUndo(offer.requestId, offer.challenge)
            actions.onUndoOfferOver(offer.requestId)
        }
    }
    // The server held an approval to its shortest or longest session: say what it gave, for a few seconds.
    state.approvalNotice?.let { notice ->
        val message = stringResource(R.string.approval_adjusted_snackbar, durationText(notice.grantedSeconds.toLong()), durationText(notice.askedSeconds.toLong()))
        LaunchedEffect(notice) {
            withTimeoutOrNull(8_000) { snackbars.showSnackbar(message) }
            actions.onApprovalNoticeOver(notice.requestId)
        }
    }
    // A tab is shown from its top, with the app bar back in view.
    LaunchedEffect(tab) { scroll.state.heightOffset = 0f }
    Scaffold(
        modifier = modifier.nestedScroll(scroll.nestedScrollConnection),
        containerColor = Color.Transparent,
        snackbarHost = { SnackbarHost(snackbars) },
        topBar = { TopAppBar(title = title, scrollBehavior = scroll, colors = barColors()) },
        bottomBar = { HomeTabs(tab, onTab, waiting = state.waiting.size) },
    ) { padding ->
        // The bar already clears the system bars; the keyboard only takes what is left of its height, so the results stay in view.
        val content = Modifier.padding(padding).consumeWindowInsets(padding).imePadding()
        androidx.compose.animation.AnimatedContent(tab, transitionSpec = { tabTransition() }, label = "tab") { shown ->
            when (shown) {
                HomeTab.Access -> ServerContent(state, actions, content, focus = focus, isRefreshing = isRefreshing, now = now, nav = nav, serverAddress = serverAddress)
                HomeTab.History -> PhaseContent(state, actions, content, isRefreshing = isRefreshing, serverAddress = serverAddress) {
                    HistoryContent(state.entries, history, onOpen = nav::onEntry, now = now, zone = zone)
                }
                HomeTab.Settings -> settings(content)
            }
        }
    }
}

/** The Material 3 navigation bar of the home screen; a badge on Access counts what waits for a decision. */
@Composable
private fun HomeTabs(selected: HomeTab, onSelect: (HomeTab) -> Unit, waiting: Int) {
    NavigationBar {
        HomeTab.entries.forEach { tab ->
            val label = stringResource(tab.labelRes)
            NavigationBarItem(
                selected = tab == selected,
                onClick = { onSelect(tab) },
                icon = {
                    if (tab == HomeTab.Access && waiting > 0) {
                        BadgedBox(badge = { Badge { Text(waiting.toString()) } }) { Icon(tab.icon, contentDescription = null) }
                    } else {
                        Icon(tab.icon, contentDescription = null)
                    }
                },
                label = { Text(label, maxLines = 1) },
            )
        }
    }
}

private val HomeTab.icon: ImageVector
    get() = when (this) {
        HomeTab.Access -> Icons.Default.Lock
        HomeTab.History -> Icons.AutoMirrored.Filled.List
        HomeTab.Settings -> Icons.Default.Settings
    }
