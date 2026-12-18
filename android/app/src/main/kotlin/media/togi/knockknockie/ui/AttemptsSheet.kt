package media.togi.knockknockie.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Clear
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.Lock
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Warning
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import java.time.Instant
import java.time.ZoneId
import media.togi.knockknockie.R
import media.togi.knockknockie.api.GateEntry
import media.togi.knockknockie.model.Attempts
import media.togi.knockknockie.model.AttemptsFilter
import media.togi.knockknockie.model.GateFormat
import media.togi.knockknockie.model.Outcome
import media.togi.knockknockie.model.outcomeOrDerived

/** The glyph and colour of an outcome: green for let in, red for refused, amber for what deserves a look. */
@Composable
private fun outcomeGlyph(outcome: Outcome): Pair<ImageVector, Color> {
    val tones = LocalTones.current
    return when (outcome) {
        Outcome.LetIn -> Icons.Default.Check to tones.good
        Outcome.Denied -> Icons.Default.Close to MaterialTheme.colorScheme.error
        Outcome.Expired -> Icons.Default.Info to MaterialTheme.colorScheme.onSurfaceVariant
        Outcome.Withdrawn -> Icons.Default.Info to tones.warn
        Outcome.Refused -> Icons.Default.Lock to MaterialTheme.colorScheme.onSurfaceVariant
        Outcome.Blocked -> Icons.Default.Warning to tones.warn
    }
}

/** The title and the count of the sheet: all that shows while it rests at its peek. */
@Composable
fun AttemptsHeader(count: Int, modifier: Modifier = Modifier) {
    Row(modifier.fillMaxWidth().padding(horizontal = 24.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
        Text(stringResource(R.string.recent_attempts), style = MaterialTheme.typography.titleMedium, modifier = Modifier.semantics { heading() })
        Text(count.toString(), style = MaterialTheme.typography.titleMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

/**
 * The history, pulled up from the bottom. By default only the attempts that were let in; the chips switch to refused or
 * all, the field searches host, application, address, country and client. A row opens everything about the attempt.
 */
@Composable
fun AttemptsSheet(
    entries: List<GateEntry>,
    onOpen: (String) -> Unit,
    modifier: Modifier = Modifier,
    now: Instant = Instant.now(),
    zone: ZoneId = ZoneId.systemDefault(),
    initialFilter: AttemptsFilter = AttemptsFilter.LetIn,
    initialQuery: String = "",
) {
    var filter by rememberSaveable { mutableStateOf(initialFilter) }
    var query by rememberSaveable { mutableStateOf(initialQuery) }
    val shown = remember(entries, filter, query) { Attempts.filter(entries, filter, query) }
    val days = remember(shown, zone) { GateFormat.groupByDay(shown, zone) }
    val today = now.atZone(zone).toLocalDate()
    Column(modifier.fillMaxWidth().navigationBarsPadding()) {
        AttemptsHeader(shown.size)
        Row(Modifier.padding(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            AttemptsFilter.entries.forEach { option ->
                FilterChip(
                    selected = filter == option,
                    onClick = { filter = option },
                    label = { Text(stringResource(option.labelRes)) },
                )
            }
        }
        OutlinedTextField(
            value = query,
            onValueChange = { query = it },
            placeholder = { Text(stringResource(R.string.attempts_search)) },
            leadingIcon = { Icon(Icons.Default.Search, contentDescription = null) },
            trailingIcon = { if (query.isNotEmpty()) IconButton(onClick = { query = "" }) { Icon(Icons.Default.Clear, contentDescription = stringResource(R.string.action_clear)) } },
            singleLine = true,
            keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp),
        )
        if (shown.isEmpty()) {
            EmptyAttempts(noneAtAll = entries.isEmpty(), onShowAll = if (filter != AttemptsFilter.All || query.isNotEmpty()) ({ filter = AttemptsFilter.All; query = "" }) else null)
        } else {
            LazyColumn(Modifier.fillMaxSize()) {
                days.forEach { day ->
                    item(key = "day-${day.day}") {
                        Text(
                            dayTitle(day.day, today),
                            style = MaterialTheme.typography.labelLarge,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(start = 16.dp, top = 16.dp, bottom = 4.dp).semantics { heading() },
                        )
                    }
                    items(day.entries, key = { "entry-${it.id}" }) { entry -> AttemptRow(entry, showOutcome = filter != AttemptsFilter.LetIn, zone = zone, onOpen = { onOpen(entry.id) }) }
                }
            }
        }
    }
}

@Composable
private fun EmptyAttempts(noneAtAll: Boolean, onShowAll: (() -> Unit)?, modifier: Modifier = Modifier) {
    Column(modifier.fillMaxWidth().padding(horizontal = 32.dp, vertical = 24.dp), horizontalAlignment = Alignment.CenterHorizontally) {
        DoorIllustration(size = 120.dp, animated = false)
        Spacer(Modifier.height(8.dp))
        Text(
            stringResource(if (noneAtAll) R.string.attempts_none else R.string.attempts_none_here),
            style = MaterialTheme.typography.titleMedium,
            textAlign = TextAlign.Center,
        )
        Spacer(Modifier.height(8.dp))
        Text(
            stringResource(if (noneAtAll) R.string.attempts_none_hint else R.string.attempts_none_here_hint),
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            textAlign = TextAlign.Center,
        )
        if (onShowAll != null && !noneAtAll) TextButton(onClick = onShowAll) { Text(stringResource(R.string.attempts_show_all)) }
    }
}

/** One attempt: what it was for, who asked, and when. */
@Composable
fun AttemptRow(entry: GateEntry, showOutcome: Boolean, zone: ZoneId, onOpen: () -> Unit, modifier: Modifier = Modifier) {
    val outcome = entry.outcomeOrDerived
    val (icon, tint) = outcomeGlyph(outcome)
    val appName = entry.app?.name?.takeIf { it != entry.host }
    val place = GateFormat.place(entry.ip, entry.country)
    val kind = stringResource(outcome.labelRes)
    val path = entry.path?.takeIf { it.isNotEmpty() && it != "/" }.orEmpty()
    val supporting = listOfNotNull(
        if (showOutcome) kind else null,
        when {
            entry.undone -> stringResource(R.string.refusal_taken_back)
            entry.undoable && entry.blockedUntil != null -> stringResource(R.string.blocked_until, formatTime(entry.blockedUntil, zone))
            else -> null
        },
        if (appName != null) entry.host + path else path.ifEmpty { null },
        place,
        entry.client?.summary?.takeIf { it.isNotEmpty() },
    ).joinToString(" · ")
    val time = formatTime(entry.at, zone)
    val count = if (entry.count > 1) stringResource(R.string.entry_count, entry.count) else null
    ItemRow(
        headline = appName ?: entry.host,
        supporting = supporting.ifEmpty { null },
        leading = icon,
        leadingTint = tint,
        onClick = onOpen,
        modifier = modifier,
        trailing = { Text(listOfNotNull(count, time).joinToString("  "), style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant) },
    )
}
