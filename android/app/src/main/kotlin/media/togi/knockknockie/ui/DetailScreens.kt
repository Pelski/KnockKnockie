package media.togi.knockknockie.ui

import media.togi.knockknockie.api.GateEntry
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.clickable
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Clear
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.Warning
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.unit.dp
import java.time.Instant
import java.time.ZoneId
import kotlinx.coroutines.launch
import media.togi.knockknockie.R
import media.togi.knockknockie.api.ApprovalScope
import media.togi.knockknockie.api.GateRequest
import media.togi.knockknockie.api.GateSession
import media.togi.knockknockie.api.Grant
import media.togi.knockknockie.model.DetailField
import media.togi.knockknockie.model.FieldKind
import media.togi.knockknockie.model.FieldValue
import media.togi.knockknockie.model.GateFormat
import media.togi.knockknockie.model.LetInDuration
import media.togi.knockknockie.model.SessionNames
import media.togi.knockknockie.model.ServerActions
import media.togi.knockknockie.model.ServerState

/** The text a row shows for its value, in the phone's language. */
@Composable
fun fieldText(field: DetailField, now: Instant, zone: ZoneId): String = when (val value = field.value) {
    is FieldValue.Text -> value.text
    is FieldValue.Time -> "${relativeTime(value.at, now)} · ${absoluteTime(value.at, zone)}"
    is FieldValue.Seconds -> durationText(value.seconds)
    is FieldValue.Number -> if (field.kind == FieldKind.Attempts) pluralStringResource(R.plurals.attempts_today, value.value, value.value) else value.value.toString()
    is FieldValue.Flag -> stringResource(if (value.value) R.string.yes else R.string.no)
    is FieldValue.OutcomeValue -> stringResource(value.outcome.labelRes)
    is FieldValue.ScopeValue -> stringResource(if (value.everything) R.string.scope_everything else R.string.scope_only_one_app)
    is FieldValue.Bound -> stringResource(if (value.address) R.string.bound_address else R.string.bound_network, value.where)
    is FieldValue.CountryCode -> listOfNotNull(GateFormat.flag(value.code), countryName(value.code)).joinToString(" ")
}

/** One labelled row (a Material list item). Tapping a row that can be copied copies its value. */
@Composable
fun FieldRow(field: DetailField, now: Instant, zone: ZoneId, onCopy: (label: String, text: String) -> Unit) {
    val label = stringResource(field.kind.labelRes)
    val text = fieldText(field, now, zone)
    val copyable = field.copy
    val headline: @Composable () -> Unit = {
        Text(text, style = if (field.kind == FieldKind.Code) MaterialTheme.typography.headlineMedium else MaterialTheme.typography.bodyLarge)
    }
    Column {
        if (copyable != null) {
            ListItem(onClick = { onCopy(label, copyable) }, overlineContent = { Text(label) }, colors = rowColors()) { headline() }
        } else {
            ListItem(overlineContent = { Text(label) }, colors = rowColors()) { headline() }
        }
        HorizontalDivider()
    }
}

/** A copy helper that also gives a haptic tick and, below Android 13 (which shows its own), a snackbar. */
@Composable
fun rememberCopier(snackbars: SnackbarHostState): (String, String) -> Unit {
    val context = LocalContext.current
    val haptic = LocalHapticFeedback.current
    val scope = rememberCoroutineScope()
    val copied = stringResource(R.string.copied)
    return { label, text ->
        context.getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText(label, text))
        haptic.performHapticFeedback(HapticFeedbackType.Confirm)
        scope.launch { snackbars.showSnackbar(copied) }
    }
}

/** Every row the server told about a waiting knock, with the answers while it is still waiting. */
@Composable
fun KnockDetailContent(
    request: GateRequest,
    state: ServerState,
    actions: ServerActions,
    fields: List<DetailField>,
    now: Instant,
    zone: ZoneId,
    snackbars: SnackbarHostState,
    modifier: Modifier = Modifier,
) {
    val copy = rememberCopier(snackbars)
    val waiting = state.pending.any { it.id == request.id } && state.approve
    LazyColumn(modifier.fillMaxSize(), contentPadding = androidx.compose.foundation.layout.PaddingValues(bottom = 24.dp)) {
        if (waiting) {
            item {
                if (rememberExpired(request.expiresAt)) Text(stringResource(R.string.knock_expired), Modifier.padding(16.dp))
                else LetInControl(request, state, actions, Modifier.padding(16.dp))
                HorizontalDivider()
            }
        }
        items(fields, key = { it.kind.name }) { field -> FieldRow(field, now, zone, copy) }
    }
}

/** Every row the server told about a browser that is let in, then what it is let in for, one grant at a time. */
@Composable
fun SessionDetailContent(
    session: GateSession,
    state: ServerState,
    actions: ServerActions,
    fields: List<DetailField>,
    now: Instant,
    zone: ZoneId,
    snackbars: SnackbarHostState,
    modifier: Modifier = Modifier,
) {
    val copy = rememberCopier(snackbars)
    LazyColumn(modifier.fillMaxSize(), contentPadding = androidx.compose.foundation.layout.PaddingValues(bottom = 24.dp)) {
        item { SessionNameRow(session.id, state.sessionNames[session.id], actions) }
        item {
            Text(
                stringResource(R.string.session_grants_title),
                style = MaterialTheme.typography.titleMedium,
                modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 16.dp, bottom = 4.dp).semantics { heading() },
            )
        }
        items(session.grants, key = { "grant-" + it.app }) { grant ->
            GrantDetail(session, grant, ending = (session.id + "\u0000" + grant.app) in state.ending, actions = actions, now = now, zone = zone)
        }
        item {
            Column(Modifier.padding(16.dp)) {
                Button(
                    onClick = { actions.onEnd(session) },
                    enabled = session.id !in state.ending,
                    modifier = Modifier.fillMaxWidth(),
                    colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error, contentColor = MaterialTheme.colorScheme.onError),
                ) { Text(stringResource(R.string.action_end_session)) }
                state.sessionFailure?.let {
                    Text(stringResource(it.messageRes), color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.padding(top = 8.dp))
                }
            }
            HorizontalDivider()
        }
        items(fields, key = { it.kind.name }) { field -> FieldRow(field, now, zone, copy) }
    }
}

/** The name given to this session on this phone, with the way to change it. Nothing here is sent to the server. */
@Composable
private fun SessionNameRow(sessionId: String, name: String?, actions: ServerActions) {
    var editing by rememberSaveable(sessionId) { mutableStateOf(false) }
    ItemRow(
        overline = stringResource(R.string.session_name),
        headline = name ?: stringResource(R.string.session_name_none),
        headlineColor = if (name == null) MaterialTheme.colorScheme.onSurfaceVariant else androidx.compose.ui.graphics.Color.Unspecified,
        supporting = stringResource(R.string.session_name_local),
        onClick = { editing = true },
        trailing = { Icon(Icons.Default.Edit, contentDescription = null) },
    )
    if (editing) {
        SessionNameDialog(
            initial = name.orEmpty(),
            onSave = {
                editing = false
                actions.onNameSession(sessionId, it)
            },
            onCancel = { editing = false },
        )
    }
}

/** Edits a session's name: Save keeps what was typed (trimmed; nothing typed clears the name), Cancel leaves it as it was. */
@Composable
private fun SessionNameDialog(initial: String, onSave: (String) -> Unit, onCancel: () -> Unit) {
    var text by rememberSaveable { mutableStateOf(initial) }
    val focus = remember { FocusRequester() }
    AlertDialog(
        onDismissRequest = onCancel,
        title = { Text(stringResource(R.string.session_name)) },
        text = {
            OutlinedTextField(
                value = text,
                onValueChange = { text = SessionNames.clip(it) },
                singleLine = true,
                supportingText = { Text(stringResource(R.string.session_name_local)) },
                trailingIcon = { if (text.isNotEmpty()) IconButton(onClick = { text = "" }) { Icon(Icons.Default.Clear, contentDescription = stringResource(R.string.action_clear)) } },
                keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Words, imeAction = ImeAction.Done),
                keyboardActions = KeyboardActions(onDone = { onSave(text) }),
                modifier = Modifier.fillMaxWidth().focusRequester(focus),
            )
            LaunchedEffect(Unit) { focus.requestFocus() }
        },
        confirmButton = { TextButton(onClick = { onSave(text) }) { Text(stringResource(R.string.action_save)) } },
        dismissButton = { TextButton(onClick = onCancel) { Text(stringResource(R.string.action_cancel)) } },
    )
}

@Composable
private fun GrantDetail(session: GateSession, grant: Grant, ending: Boolean, actions: ServerActions, now: Instant, zone: ZoneId) {
    val name = grantName(grant.app, grant.appName)
    val by = grant.approvedByName?.let { stringResource(R.string.grant_approved_by, it) }
    ItemRow(
        headline = name,
        supporting = listOfNotNull(
            stringResource(R.string.grant_until, relativeTime(grant.expiresAt, now).replaceFirstChar { it.lowercase() }, absoluteTime(grant.expiresAt, zone)),
            by,
        ).joinToString("\n"),
        leading = if (grant.isEverything) Icons.Default.Warning else Icons.Default.Check,
        leadingTint = if (grant.isEverything) LocalTones.current.warn else LocalTones.current.good,
        trailing = {
            androidx.compose.material3.TextButton(onClick = { actions.onEndGrant(session, grant) }, enabled = !ending) {
                Text(stringResource(R.string.action_end), color = MaterialTheme.colorScheme.error)
            }
        },
    )
}

/**
 * Every row the server told about one attempt. A refusal whose block is still in force has the one action of the screen,
 * "Let them ask again" (no Face ID: nothing is let in); once taken back, the screen says so.
 */
@Composable
fun EntryDetailContent(
    entry: GateEntry,
    state: ServerState,
    actions: ServerActions,
    fields: List<DetailField>,
    now: Instant,
    zone: ZoneId,
    snackbars: SnackbarHostState,
    modifier: Modifier = Modifier,
) {
    val copy = rememberCopier(snackbars)
    val requestId = entry.requestId ?: entry.id
    val challenge = entry.challenge
    LazyColumn(modifier.fillMaxSize(), contentPadding = androidx.compose.foundation.layout.PaddingValues(vertical = 8.dp)) {
        if (entry.undone) {
            item {
                ItemRow(
                    headline = entry.undoneBy?.takeIf { it.isNotEmpty() }?.let { stringResource(R.string.refusal_taken_back_by, it) } ?: stringResource(R.string.refusal_taken_back),
                    leading = Icons.Default.Check,
                    leadingTint = LocalTones.current.good,
                )
            }
        } else if (entry.undoable && challenge != null) {
            item {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(
                        onClick = { actions.onUndo(requestId, challenge) },
                        enabled = requestId !in state.undoing,
                        modifier = Modifier.fillMaxWidth(),
                    ) { Text(stringResource(R.string.action_ask_again)) }
                    state.undoFailures[requestId]?.let {
                        Text(stringResource(it.messageRes), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.error)
                    }
                }
                HorizontalDivider()
            }
        }
        items(fields, key = { it.kind.name }) { field -> FieldRow(field, now, zone, copy) }
    }
}
