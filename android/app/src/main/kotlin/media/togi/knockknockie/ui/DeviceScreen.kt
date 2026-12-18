package media.togi.knockknockie.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.size
import androidx.compose.ui.Alignment
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import media.togi.knockknockie.R
import media.togi.knockknockie.model.AppIcon
import media.togi.knockknockie.crypto.KeyProtection
import media.togi.knockknockie.data.PairedServer
import media.togi.knockknockie.model.GateFormat
import media.togi.knockknockie.model.UnpairFailure

/** What the device screen shows besides the server itself. */
data class DeviceInfoState(
    /** Whether the server lets this phone decide, as of the last read. */
    val approve: Boolean,
    /** Where the key lives; null when the key is gone. */
    val protection: KeyProtection?,
    val pushAvailable: Boolean,
    /** Whether the phone lets the app post notifications. */
    val notificationsAllowed: Boolean,
    /** The key id computed from the key in the Keystore, never what a server said. */
    val keyId: String,
)

/** This phone for one server: its key's fingerprint, the server, whether it may let people in, and unpairing. */
@Composable
fun DeviceContent(
    server: PairedServer,
    info: DeviceInfoState,
    unpairing: Boolean,
    unpairFailure: UnpairFailure?,
    onUnpair: () -> Unit,
    onForget: () -> Unit,
    onOpenNotificationSettings: () -> Unit,
    modifier: Modifier = Modifier,
    /** Android 13+: the system screen for this app's language. */
    onOpenLanguageSettings: (() -> Unit)? = null,
    icon: AppIcon = AppIcon.Automatic,
    onChooseIcon: ((AppIcon) -> Unit)? = null,
    /** Starts pairing with another server. */
    onPairAnother: () -> Unit = {},
) {
    var confirming by remember { mutableStateOf(false) }
    Column(modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(vertical = 8.dp)) {
        val fingerprint = GateFormat.fingerprint(info.keyId)
        Field(
            label = stringResource(R.string.device_fingerprint),
            value = fingerprint,
            hint = stringResource(R.string.device_fingerprint_hint),
        )
        Field(
            label = stringResource(R.string.device_key_storage),
            value = stringResource(
                when (info.protection) {
                    KeyProtection.StrongBox -> R.string.device_key_strongbox
                    KeyProtection.SecureHardware -> R.string.device_key_hardware
                    KeyProtection.Software -> R.string.device_key_software
                    KeyProtection.Unknown -> R.string.device_key_unknown
                    null -> R.string.device_key_missing
                },
            ),
            hint = stringResource(R.string.device_key_hint),
        )
        Field(stringResource(R.string.device_server), server.title, hint = server.url)
        Field(stringResource(R.string.device_name), server.deviceName)
        Field(
            label = stringResource(R.string.device_may_approve),
            value = stringResource(if (info.approve) R.string.device_may_approve_yes else R.string.device_may_approve_no),
            hint = if (info.approve) null else stringResource(R.string.device_may_approve_no_hint),
        )
        Field(
            label = stringResource(R.string.device_notifications),
            value = stringResource(
                when {
                    !info.pushAvailable -> R.string.device_push_absent
                    info.notificationsAllowed -> R.string.device_push_on
                    else -> R.string.device_push_blocked
                },
            ),
            hint = stringResource(if (info.pushAvailable) R.string.device_push_hint else R.string.device_push_absent_hint),
            trailing = if (info.pushAvailable && !info.notificationsAllowed) {
                { TextButton(onClick = onOpenNotificationSettings) { Text(stringResource(R.string.action_open_settings)) } }
            } else null,
        )
        if (onOpenLanguageSettings != null) {
            Field(
                label = stringResource(R.string.device_language),
                value = stringResource(R.string.device_language_value),
                trailing = { TextButton(onClick = onOpenLanguageSettings) { Text(stringResource(R.string.action_change)) } },
            )
        }
        if (onChooseIcon != null) AppIconPicker(icon, onChooseIcon)
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            FilledTonalButton(onClick = onPairAnother, modifier = Modifier.fillMaxWidth()) { Text(stringResource(R.string.action_pair_another)) }
            unpairFailure?.let {
                Text(stringResource(it.messageRes), color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium)
                FilledTonalButton(onClick = onForget, modifier = Modifier.fillMaxWidth()) { Text(stringResource(R.string.action_forget_here)) }
            }
            Button(
                onClick = { confirming = true },
                enabled = !unpairing,
                modifier = Modifier.fillMaxWidth(),
                colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error, contentColor = MaterialTheme.colorScheme.onError),
            ) {
                if (unpairing) CircularProgressIndicator(Modifier.padding(end = 8.dp).size(18.dp), strokeWidth = 2.dp)
                Text(stringResource(R.string.action_unpair))
            }
        }
    }
    if (confirming) {
        AlertDialog(
            onDismissRequest = { confirming = false },
            title = { Text(stringResource(R.string.unpair_title, server.title)) },
            text = { Text(stringResource(R.string.unpair_message)) },
            confirmButton = {
                TextButton(onClick = {
                    confirming = false
                    onUnpair()
                }) { Text(stringResource(R.string.action_unpair), color = MaterialTheme.colorScheme.error) }
            },
            dismissButton = { TextButton(onClick = { confirming = false }) { Text(stringResource(R.string.action_cancel)) } },
        )
    }
}

/** A labelled value with an optional line of explanation under it: a Material list item. */
@Composable
private fun Field(
    label: String,
    value: String,
    modifier: Modifier = Modifier,
    hint: String? = null,
    trailing: (@Composable () -> Unit)? = null,
) {
    Column {
        ListItem(
            modifier = modifier,
            overlineContent = { Text(label) },
            supportingContent = hint?.let { { Text(it) } },
            trailingContent = trailing,
            colors = rowColors(),
        ) { Text(value) }
        HorizontalDivider()
    }
}
