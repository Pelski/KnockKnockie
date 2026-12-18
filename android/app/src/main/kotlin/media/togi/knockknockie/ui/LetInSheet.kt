package media.togi.knockknockie.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.material3.AssistChip
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SheetValue
import androidx.compose.material3.rememberBottomSheetState
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import media.togi.knockknockie.R
import media.togi.knockknockie.api.ApprovalScope
import media.togi.knockknockie.api.GateRequest
import media.togi.knockknockie.model.AppLabel
import media.togi.knockknockie.model.LetInDuration

/** "Let in": what it covers and for how long. Tapping a duration lets the browser in. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun LetInSheet(request: GateRequest, onChoose: (LetInDuration, ApprovalScope) -> Unit, onDismiss: () -> Unit) {
    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = rememberBottomSheetState(initialValue = SheetValue.Expanded)) {
        LetInChoice(request, onChoose)
    }
}

/** The content of the sheet, on its own so it can be previewed. The scope starts at "only this application": the narrower one. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun LetInChoice(request: GateRequest, onChoose: (LetInDuration, ApprovalScope) -> Unit, modifier: Modifier = Modifier, initial: ApprovalScope = ApprovalScope.App) {
    var scope by rememberSaveable { mutableStateOf(initial) }
    Column(modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(bottom = 24.dp)) {
        Text(
            stringResource(R.string.let_in_title, request.host),
            style = MaterialTheme.typography.titleLarge,
            modifier = Modifier.padding(horizontal = 16.dp).semantics { heading() },
        )
        Text(
            stringResource(R.string.let_in_scope_title),
            style = MaterialTheme.typography.labelLarge,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 16.dp, bottom = 8.dp),
        )
        SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth().padding(horizontal = 16.dp)) {
            SegmentedButton(
                selected = scope == ApprovalScope.App,
                onClick = { scope = ApprovalScope.App },
                shape = SegmentedButtonDefaults.itemShape(0, 2),
            ) { Text(stringResource(R.string.scope_only_app, request.app.name)) }
            SegmentedButton(
                selected = scope == ApprovalScope.All,
                onClick = { scope = ApprovalScope.All },
                shape = SegmentedButtonDefaults.itemShape(1, 2),
            ) { Text(stringResource(R.string.scope_everything)) }
        }
        AppLabel.idToShow(request.app.id, request.app.name, request.host)?.let { id ->
            // The name above is a label the server chose; this is the id that gets signed.
            Text(
                stringResource(R.string.app_id_line, id),
                style = MaterialTheme.typography.bodySmall,
                modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 8.dp),
            )
        }
        Text(
            stringResource(if (scope == ApprovalScope.All) R.string.scope_everything_hint else R.string.scope_app_hint, request.app.name),
            style = MaterialTheme.typography.bodySmall,
            color = if (scope == ApprovalScope.All) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
        )
        Text(
            stringResource(R.string.let_in_duration_title),
            style = MaterialTheme.typography.labelLarge,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 4.dp),
        )
        FlowRow(
            Modifier.fillMaxWidth().padding(horizontal = 16.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            LetInDuration.entries.forEach { duration ->
                AssistChip(onClick = { onChoose(duration, scope) }, label = { Text(stringResource(duration.labelRes)) })
            }
        }
    }
}

/** The name of an application for people: its own name, or the word for "everything". */
@Composable
fun grantName(app: String, appName: String?): String =
    if (app == media.togi.knockknockie.api.Grant.EVERYTHING) stringResource(R.string.scope_everything) else appName ?: app
