package media.togi.knockknockie.ui

import media.togi.knockknockie.R
import kotlinx.coroutines.withTimeoutOrNull
import androidx.compose.ui.res.stringResource
import androidx.compose.runtime.remember
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.material3.SnackbarResult
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarDuration
import androidx.compose.ui.graphics.Color
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.BottomSheetScaffold
import androidx.compose.material3.BottomSheetScaffoldState
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.MaterialTheme
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.material3.SheetValue
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.rememberBottomSheetScaffoldState
import androidx.compose.material3.rememberBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.unit.dp
import java.time.Instant
import java.time.ZoneId
import media.togi.knockknockie.model.ServerActions
import media.togi.knockknockie.model.ServerState

/**
 * The home screen: one top app bar row (the server's name, large and bold, and the settings button on the same row; it
 * slides away on scroll and returns on the way back), whoever is knocking and who is let in as the content, and
 * the history of attempts as a bottom sheet that rests at a peek (handle, title, count) and is pulled up to read it.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun HomeScaffold(
    state: ServerState,
    actions: ServerActions,
    nav: HomeNav,
    title: @Composable () -> Unit,
    barActions: @Composable androidx.compose.foundation.layout.RowScope.() -> Unit,
    modifier: Modifier = Modifier,
    focus: String? = null,
    isRefreshing: Boolean = false,
    now: Instant = Instant.now(),
    zone: ZoneId = ZoneId.systemDefault(),
    serverAddress: String? = null,
    scaffoldState: BottomSheetScaffoldState = rememberBottomSheetScaffoldState(
        rememberBottomSheetState(initialValue = SheetValue.PartiallyExpanded),
    ),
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
    // The peek shows the handle, the title and the count: its height follows the text size so large fonts are not cut.
    val peek = 52.dp + with(LocalDensity.current) { MaterialTheme.typography.titleMedium.lineHeight.toDp() } + WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
    BottomSheetScaffold(
        scaffoldState = scaffoldState,
        sheetPeekHeight = peek,
        modifier = modifier.nestedScroll(scroll.nestedScrollConnection),
        containerColor = Color.Transparent,
        snackbarHost = { SnackbarHost(snackbars) },
        topBar = { TopAppBar(title = title, actions = barActions, scrollBehavior = scroll, colors = barColors()) },
        sheetContent = {
            Column(Modifier.fillMaxHeight(0.9f)) {
                AttemptsSheet(state.entries, onOpen = nav::onEntry, now = now, zone = zone)
            }
        },
    ) { padding ->
        ServerContent(state, actions, Modifier.padding(padding), focus = focus, isRefreshing = isRefreshing, now = now, nav = nav, serverAddress = serverAddress)
    }
}
