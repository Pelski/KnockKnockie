package media.togi.knockknockie.ui

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.Crossfade
import androidx.compose.animation.SizeTransform
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Lock
import androidx.compose.material.icons.filled.Warning
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ListItem
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.SheetValue
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch
import media.togi.knockknockie.R
import media.togi.knockknockie.data.hostOf
import media.togi.knockknockie.model.PairFailure

/** What the pairing sheet shows: the server to agree to (while pairing and after a failure), then the result. */
sealed interface PairSheetState {
    /** The address that was scanned, pasted or opened, waiting for the person to agree; [working] while it is being paired. */
    data class Confirm(val origin: String, val working: Boolean, val failure: PairFailure?) : PairSheetState

    /** Paired: the server's name and the fingerprint of this phone's new key, to compare with the console. */
    data class Success(val serverName: String, val address: String, val fingerprint: String) : PairSheetState
}

/**
 * The confirmation after a pairing code was scanned, pasted or opened, as a bottom sheet: the server to check, what
 * pairing grants, one primary button and a quiet Cancel. The same sheet shows the progress and then the success, it never
 * closes and reopens in between. It cannot be dismissed while the pairing is under way.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun PairSheet(state: PairSheetState, onPair: () -> Unit, onCancel: () -> Unit, onDone: () -> Unit) {
    val busy by rememberUpdatedState(state is PairSheetState.Confirm && state.working)
    val sheet = rememberBottomSheetState(initialValue = SheetValue.Expanded, confirmValueChange = { !(it == SheetValue.Hidden && busy) })
    val scope = rememberCoroutineScope()
    // Closing from a button slides the sheet away first, then tells the model.
    fun closeThen(then: () -> Unit) {
        scope.launch { sheet.hide() }.invokeOnCompletion { then() }
    }
    ModalBottomSheet(
        onDismissRequest = { if (state is PairSheetState.Confirm) onCancel() else onDone() },
        sheetState = sheet,
    ) {
        PairSheetContent(state, onPair = onPair, onCancel = { closeThen(onCancel) }, onDone = { closeThen(onDone) })
    }
}

/** The content of the sheet, on its own so it can be previewed. */
@Composable
fun PairSheetContent(state: PairSheetState, onPair: () -> Unit, onCancel: () -> Unit, onDone: () -> Unit, modifier: Modifier = Modifier) {
    val confirm = state as? PairSheetState.Confirm
    Column(modifier.fillMaxWidth().navigationBarsPadding()) {
        // The same row in every state, so nothing moves when the state changes; Cancel is a quiet item in its corner.
        Box(Modifier.fillMaxWidth().height(48.dp).padding(end = 8.dp), contentAlignment = Alignment.CenterEnd) {
            if (confirm != null) TextButton(onClick = onCancel, enabled = !confirm.working) { Text(stringResource(R.string.action_cancel)) }
        }
        AnimatedContent(
            targetState = state is PairSheetState.Success,
            modifier = Modifier.weight(1f, fill = false),
            transitionSpec = { fadeIn() togetherWith fadeOut() using SizeTransform(clip = false) },
            label = "pair-sheet",
        ) { success ->
            Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()), horizontalAlignment = Alignment.CenterHorizontally) {
                BrandMark(size = 72.dp)
                when {
                    success && state is PairSheetState.Success -> SuccessBody(state)
                    confirm != null -> ConfirmBody(confirm)
                }
            }
        }
        Button(
            onClick = if (confirm == null) onDone else onPair,
            enabled = confirm?.working != true,
            modifier = Modifier.fillMaxWidth().padding(16.dp),
        ) {
            if (confirm?.working == true) CircularProgressIndicator(Modifier.padding(end = 8.dp).size(18.dp), strokeWidth = 2.dp, color = LocalContentColor.current)
            Crossfade(
                when {
                    confirm == null -> R.string.action_done
                    confirm.working -> R.string.pair_working
                    confirm.failure != null -> R.string.action_try_again
                    else -> R.string.action_pair
                },
                label = "pair-primary",
            ) { Text(stringResource(it)) }
        }
    }
}

@Composable
private fun ConfirmBody(state: PairSheetState.Confirm) {
    val host = hostOf(state.origin)
    Text(
        stringResource(R.string.pair_confirm_title, host),
        style = MaterialTheme.typography.headlineSmall,
        textAlign = TextAlign.Center,
        modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 16.dp, bottom = 8.dp).semantics { heading() },
    )
    Column(Modifier.fillMaxWidth()) {
        // The address is the fact to check: the host in full, never cut, in digits that cannot be mistaken for each other.
        ItemRow(
            headline = host,
            overline = stringResource(R.string.pair_sheet_address),
            supporting = state.origin.takeIf { it != "https://$host" },
            headlineStyle = MaterialTheme.typography.titleLarge.copy(fontFamily = FontFamily.Monospace),
        )
        if (state.origin.startsWith("http://", ignoreCase = true)) {
            ItemRow(
                headline = stringResource(R.string.pair_sheet_insecure_title),
                supporting = stringResource(R.string.pair_sheet_insecure),
                leading = Icons.Default.Warning,
                leadingTint = LocalTones.current.warn,
            )
        }
        ItemRow(headline = stringResource(R.string.pair_confirm_message), leading = Icons.Default.Lock)
        state.failure?.let { failure ->
            ItemRow(
                headline = stringResource(failure.messageRes),
                supporting = if (failure == PairFailure.BadCode) stringResource(R.string.pair_failure_code_hint) else null,
                leading = Icons.Default.Warning,
                leadingTint = MaterialTheme.colorScheme.error,
                headlineColor = MaterialTheme.colorScheme.error,
                divider = false,
            )
        }
    }
}

@Composable
private fun SuccessBody(state: PairSheetState.Success) {
    Text(
        stringResource(R.string.paired_title, state.serverName),
        style = MaterialTheme.typography.headlineSmall,
        textAlign = TextAlign.Center,
        modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 16.dp, bottom = 8.dp).semantics { heading() },
    )
    Column(Modifier.fillMaxWidth()) {
        ItemRow(headline = hostOf(state.address), overline = stringResource(R.string.pair_sheet_address), headlineStyle = MaterialTheme.typography.titleLarge.copy(fontFamily = FontFamily.Monospace))
        ListItem(
            colors = rowColors(),
            overlineContent = { Text(stringResource(R.string.device_fingerprint)) },
            supportingContent = { Text(stringResource(R.string.paired_compare)) },
        ) { Text(state.fingerprint, style = MaterialTheme.typography.titleLarge.copy(fontFamily = FontFamily.Monospace)) }
    }
}
