package media.togi.knockknockie.ui

import androidx.compose.material3.ListItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Close
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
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
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import media.togi.knockknockie.R
import media.togi.knockknockie.api.ApprovalScope
import media.togi.knockknockie.api.GateRequest
import media.togi.knockknockie.model.AppLabel
import media.togi.knockknockie.model.GateFormat
import media.togi.knockknockie.model.LetInDuration
import media.togi.knockknockie.model.ServerActions
import media.togi.knockknockie.model.ServerState

/** "🇵🇱 198.51.100.7 · Safari, iPhone", or a line that says nothing is known. */
@Composable
fun requestMeta(request: GateRequest): String =
    listOfNotNull(GateFormat.place(request.ip, request.country), request.client.summaryOrNull())
        .takeIf { it.isNotEmpty() }?.joinToString(" · ") ?: stringResource(R.string.unknown_browser)

/** The "Let in" button; it opens the choice of scope and duration. */
@Composable
fun LetInButton(request: GateRequest, onChoose: (LetInDuration, ApprovalScope) -> Unit, enabled: Boolean, compact: Boolean, modifier: Modifier = Modifier) {
    var open by remember { mutableStateOf(false) }
    val description = stringResource(R.string.let_in_description)
    val label: @Composable () -> Unit = { Text(stringResource(R.string.action_let_in)) }
    if (compact) {
        FilledTonalButton(onClick = { open = true }, enabled = enabled, modifier = modifier.semantics { contentDescription = description }) { label() }
    } else {
        Button(onClick = { open = true }, enabled = enabled, modifier = modifier.fillMaxWidth().semantics { contentDescription = description }) { label() }
    }
    if (open) {
        LetInSheet(request, onChoose = { duration, scope ->
            open = false
            onChoose(duration, scope)
        }, onDismiss = { open = false })
    }
}

/** What the request is for: the application's name above the host, or just the host when the application is the host. */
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

/** What the server knows about this address: how often it knocked today and whether it was let in before. Null when it says nothing. */
@Composable
fun requestHistory(request: GateRequest): String? {
    val parts = listOfNotNull(
        request.attemptsFromAddress?.takeIf { it > 1 }?.let { pluralStringResource(R.plurals.attempts_today, it, it) },
        if (request.letInBefore == true) stringResource(R.string.let_in_before) else null,
    )
    return parts.takeIf { it.isNotEmpty() }?.joinToString(" · ")
}

/** The only knock: the screen's subject. The host, the code as the one large thing, who, the time left as a thin bar, two answers. */
@Composable
fun KnockHero(request: GateRequest, state: ServerState, actions: ServerActions, modifier: Modifier = Modifier, onOpen: () -> Unit = {}) {
    val isOver = rememberExpired(request.expiresAt)
    val deciding = request.id in state.deciding
    val settled = state.pending.none { it.id == request.id }
    val canAct = !isOver && !deciding && state.approve
    Column(
        modifier
            .fillMaxWidth()
            .padding(top = 32.dp, bottom = 24.dp),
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
        // Nothing here is cut: host, address and code are what is signed, and "Let in" is on this screen.
        MetaLine(requestMeta(request), textAlign = TextAlign.Center, maxLines = Int.MAX_VALUE)
        requestHistory(request)?.let { Text(it, style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary, textAlign = TextAlign.Center) }
        DeadlineBar(request.createdAt, request.expiresAt, Modifier.fillMaxWidth(), isOver = isOver)
        failureLine(state, request)?.let {
            Text(it, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.error, textAlign = TextAlign.Center)
        }
        when {
            settled -> TextButton(onClick = { actions.onDismiss(request) }) { Text(stringResource(R.string.action_close)) }
            isOver -> Text(stringResource(R.string.knock_expired), style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            else -> Column(Modifier.widthIn(max = 360.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                if (state.approve) {
                    LetInButton(request, { duration, scope -> actions.onApprove(request, duration, scope) }, enabled = canAct, compact = false)
                }
                RefuseButton(onClick = { actions.onDeny(request) }, enabled = !deciding, modifier = Modifier.fillMaxWidth())
                if (deciding) CircularProgressIndicator(Modifier.align(Alignment.CenterHorizontally))
            }
        }
        TextButton(onClick = onOpen) { Text(stringResource(R.string.action_details)) }
    }
}

/** Refuse: a tonal button in the scheme's error colours (a fill, not an outline). */
@Composable
fun RefuseButton(onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true) {
    FilledTonalButton(
        onClick = onClick,
        modifier = modifier,
        enabled = enabled,
        colors = ButtonDefaults.filledTonalButtonColors(containerColor = MaterialTheme.colorScheme.errorContainer, contentColor = MaterialTheme.colorScheme.onErrorContainer),
    ) { Text(stringResource(R.string.action_refuse)) }
}

/**
 * One of several knocks, as a row of the list of waiting knocks (a Material list item, separated from the next by the
 * system's divider): the code, who it is for and everything about the visitor, the answers last, and the time left as a
 * progress bar.
 */
@Composable
fun KnockRow(request: GateRequest, state: ServerState, actions: ServerActions, modifier: Modifier = Modifier, onOpen: () -> Unit = {}) {
    val isOver = rememberExpired(request.expiresAt)
    val deciding = request.id in state.deciding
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
                            else -> {
                                TextButton(onClick = { actions.onDeny(request) }, enabled = !deciding, colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error)) {
                                    Text(stringResource(R.string.action_refuse))
                                }
                                if (state.approve) LetInButton(request, { duration, scope -> actions.onApprove(request, duration, scope) }, enabled = !deciding, compact = true)
                            }
                        }
                    }
                }
            },
        ) { Column { AppAndHost(request, MaterialTheme.typography.titleSmall, MaterialTheme.typography.bodySmall) } }
        DeadlineBar(request.createdAt, request.expiresAt, Modifier.fillMaxWidth(), isOver = isOver)
        HorizontalDivider()
    }
}
