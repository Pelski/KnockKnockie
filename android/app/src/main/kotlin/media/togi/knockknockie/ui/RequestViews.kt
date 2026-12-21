package media.togi.knockknockie.ui

import androidx.compose.material3.ListItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.Person
import androidx.compose.material.icons.filled.Warning
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Surface
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import media.togi.knockknockie.R
import media.togi.knockknockie.api.ApprovalScope
import media.togi.knockknockie.api.GateRequest
import media.togi.knockknockie.model.AppLabel
import media.togi.knockknockie.model.GateFormat
import media.togi.knockknockie.model.LetInDefaults
import media.togi.knockknockie.model.ServerActions
import media.togi.knockknockie.model.ServerState

/** "🇵🇱 198.51.100.7 · Safari, iPhone", or a line that says nothing is known. */
@Composable
fun requestMeta(request: GateRequest): String =
    listOfNotNull(GateFormat.place(request.ip, request.country), request.client.summaryOrNull())
        .takeIf { it.isNotEmpty() }?.joinToString(" · ") ?: stringResource(R.string.unknown_browser)

/** What a tap on "Let in" approves, in words: "1 hour · Only Grafana", or "1 hour · Everything". */
@Composable
fun letInSummary(request: GateRequest, defaults: LetInDefaults, addressRequired: Boolean = false): String = stringResource(
    if (defaults.bindAddress || addressRequired) R.string.let_in_summary_address else R.string.let_in_summary,
    stringResource(defaults.duration.labelRes),
    if (defaults.scope == ApprovalScope.All) stringResource(R.string.scope_everything) else request.app.name,
)

/** Only the bottom two actions decide. The row above them shows and edits the current settings. */
@Composable
fun LetInControl(request: GateRequest, state: ServerState, actions: ServerActions, modifier: Modifier = Modifier) {
    if (!state.approve) return
    var open by remember(request.id) { mutableStateOf(false) }
    val busy = request.id in state.deciding
    val defaults = state.effectiveDefaults
    val summary = letInSummary(request, defaults, state.addressRequired)
    val everything = defaults.scope == ApprovalScope.All
    val options = stringResource(R.string.let_in_options)
    val colors = MaterialTheme.colorScheme
    Column(modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Surface(
            onClick = { open = true },
            enabled = !busy,
            shape = RoundedCornerShape(16.dp),
            color = if (everything) colors.errorContainer else colors.surfaceContainerHigh,
            contentColor = if (everything) colors.onErrorContainer else colors.onSurface,
            modifier = Modifier.fillMaxWidth().semantics { contentDescription = options },
        ) {
            Row(
                Modifier.heightIn(min = 52.dp).padding(horizontal = 14.dp, vertical = 10.dp),
                horizontalArrangement = Arrangement.spacedBy(10.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                if (everything) Icon(Icons.Default.Warning, contentDescription = null)
                Column(Modifier.weight(1f)) {
                    Text(summary, style = MaterialTheme.typography.titleSmall)
                    if (everything) Text(stringResource(R.string.scope_everything_hint), style = MaterialTheme.typography.bodySmall)
                }
                Icon(painterResource(R.drawable.ic_tune), contentDescription = null, tint = if (everything) colors.onErrorContainer else colors.primary)
            }
        }
        FlowRow(
            Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(10.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
            maxItemsInEachRow = if (LocalDensity.current.fontScale > 1.3f) 1 else 2,
        ) {
            val item = Modifier.weight(1f).heightIn(min = 52.dp)
            val padding = PaddingValues(horizontal = 10.dp, vertical = 12.dp)
            Button(
                onClick = { actions.onDeny(request) },
                enabled = !busy,
                modifier = item,
                contentPadding = padding,
                colors = ButtonDefaults.buttonColors(containerColor = colors.error, contentColor = colors.onError),
            ) {
                Icon(Icons.Default.Close, contentDescription = null, modifier = Modifier.size(18.dp))
                Spacer(Modifier.width(6.dp))
                Text(stringResource(R.string.action_refuse))
            }
            Button(
                onClick = { actions.onApprove(request, defaults.duration, defaults.scope, bindAddress = defaults.bindAddress) },
                enabled = !busy,
                modifier = item.semantics { stateDescription = summary },
                contentPadding = padding,
            ) {
                if (busy) CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
                else Icon(Icons.Default.Check, contentDescription = null, modifier = Modifier.size(18.dp))
                Spacer(Modifier.width(6.dp))
                Text(stringResource(R.string.action_let_in))
            }
        }
    }
    if (open) {
        LetInSheet(
            request,
            initial = defaults,
            addressRequired = state.addressRequired,
            canBindAddress = state.canBindAddress,
            onConfirm = { duration, scope, remember, bindAddress ->
                open = false
                actions.onApprove(request, duration, scope, remember, bindAddress)
            },
            onDismiss = { open = false },
        )
    }
}

/** The host with the path the visitor asked for, when there is one beyond the root. */
fun hostAndPath(request: GateRequest): String = request.host + (request.path?.takeIf { it.isNotEmpty() && it != "/" } ?: "")

@Composable
private fun AppAndHost(request: GateRequest, appStyle: androidx.compose.ui.text.TextStyle, hostStyle: androidx.compose.ui.text.TextStyle, align: TextAlign? = null) {
    if (request.app.name == request.host) {
        Text(hostAndPath(request), style = appStyle, textAlign = align)
    } else {
        Text(request.app.name, style = appStyle, textAlign = align)
        Text(hostAndPath(request), style = hostStyle, textAlign = align, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
    // The name is a label; the id is what is signed.
    AppLabel.idToShow(request.app.id, request.app.name, request.host)?.let { id ->
        Text(stringResource(R.string.app_id_line, id), style = hostStyle, textAlign = align, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

@Composable
private fun failureLine(state: ServerState, request: GateRequest): String? = state.failures[request.id]?.let { stringResource(it.messageRes) }

/** "6 tries today │ Let in before": short facts about this address, side by side. */
@Composable
fun RequestHints(request: GateRequest, modifier: Modifier = Modifier) {
    val attempts = request.attemptsFromAddress?.takeIf { it > 1 }
    val before = request.letInBefore == true
    if (attempts == null && !before) return
    Row(
        modifier.fillMaxWidth().height(IntrinsicSize.Min).semantics(mergeDescendants = true) {},
        verticalAlignment = Alignment.CenterVertically,
    ) {
        val style = MaterialTheme.typography.bodySmall
        val half = Modifier.weight(1f)
        if (attempts != null) Text(pluralStringResource(R.plurals.attempts_today, attempts, attempts), half, style = style, maxLines = 1, textAlign = TextAlign.Center)
        if (attempts != null && before) androidx.compose.material3.VerticalDivider(Modifier.padding(vertical = 2.dp))
        if (before) Text(stringResource(R.string.let_in_before), half, style = style, maxLines = 1, textAlign = TextAlign.Center)
    }
}

/** The same facts in one line, for a compact row. Null when the server says nothing. */
@Composable
fun requestHistory(request: GateRequest): String? {
    val parts = listOfNotNull(
        request.attemptsFromAddress?.takeIf { it > 1 }?.let { pluralStringResource(R.plurals.attempts_today, it, it) },
        if (request.letInBefore == true) stringResource(R.string.let_in_before) else null,
    )
    return parts.takeIf { it.isNotEmpty() }?.joinToString(" · ")
}

@Composable
fun KnockHero(request: GateRequest, state: ServerState, actions: ServerActions, modifier: Modifier = Modifier, onOpen: () -> Unit = {}) {
    val isOver = rememberExpired(request.expiresAt)
    Column(
        modifier.fillMaxWidth().padding(top = 8.dp, bottom = 24.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        Column(horizontalAlignment = Alignment.CenterHorizontally) {
            AppAndHost(request, MaterialTheme.typography.headlineSmall, MaterialTheme.typography.bodyMedium, TextAlign.Center)
        }
        val codeColor = if (isOver) MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.onSurface
        val codeDescription = stringResource(R.string.code_description, request.code)
        Text(
            request.code,
            modifier = Modifier.semantics { contentDescription = codeDescription },
            style = MaterialTheme.typography.displayLarge,
            color = codeColor,
        )
        CodeDotsView(request.id, request.code, dimmed = isOver)
        DeadlineBar(request.createdAt, request.expiresAt, Modifier.fillMaxWidth(), isOver = isOver)
        // The browser row and the decision belong together: a small gap, no separator.
        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        ListItem(
            onClick = onOpen,
            colors = rowColors(),
            leadingContent = { Icon(Icons.Default.Person, contentDescription = null, tint = MaterialTheme.colorScheme.primary) },
            trailingContent = { Icon(Icons.Default.Info, contentDescription = stringResource(R.string.action_details)) },
            supportingContent = {
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    GateFormat.place(request.ip, request.country)?.let { Text(it) }
                    RequestHints(request)
                }
            },
        ) {
            Text(request.client.summaryOrNull() ?: stringResource(R.string.unknown_browser), style = MaterialTheme.typography.titleMedium)
        }
        failureLine(state, request)?.let {
            Text(it, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.error)
        }
        when {
            state.pending.none { it.id == request.id } -> TextButton(onClick = { actions.onDismiss(request) }) { Text(stringResource(R.string.action_close)) }
            isOver -> Text(stringResource(R.string.knock_expired), style = MaterialTheme.typography.titleSmall)
            else -> LetInControl(request, state, actions)
        }
        }
    }
}

/**
 * One of several knocks, as a row of the list of waiting knocks (a Material list item, separated from the next by the
 * system's divider): the code, who it is for and everything about the visitor, the answers last, and the time left as a
 * progress bar.
 */
@Composable
fun KnockRow(request: GateRequest, state: ServerState, actions: ServerActions, modifier: Modifier = Modifier, onOpen: () -> Unit = {}) {
    val isOver = rememberExpired(request.expiresAt)
    val settled = state.pending.none { it.id == request.id }
    Column(modifier) {
        ListItem(
            onClick = onOpen,
            colors = rowColors(),
            leadingContent = {
                val codeDescription = stringResource(R.string.code_description, request.code)
                Text(
                    request.code,
                    modifier = Modifier.semantics { contentDescription = codeDescription },
                    style = MaterialTheme.typography.headlineMedium,
                    color = if (isOver) MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.onSurface,
                )
            },
            supportingContent = {
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    // The host, the address and the code are what "Let in" signs: they are shown in full, never cut.
                    MetaLine(requestMeta(request), maxLines = Int.MAX_VALUE)
                    requestHistory(request)?.let { Text(it, style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.primary) }
                    failureLine(state, request)?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error) }
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End, verticalAlignment = Alignment.CenterVertically) {
                        when {
                            settled -> TextButton(onClick = { actions.onDismiss(request) }) { Text(stringResource(R.string.action_close)) }
                            isOver -> Text(stringResource(R.string.knock_expired), style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            else -> LetInControl(request, state, actions)
                        }
                    }
                }
            },
        ) { Column { AppAndHost(request, MaterialTheme.typography.titleSmall, MaterialTheme.typography.bodySmall) } }
        DeadlineBar(request.createdAt, request.expiresAt, Modifier.fillMaxWidth(), isOver = isOver)
        HorizontalDivider()
    }
}
