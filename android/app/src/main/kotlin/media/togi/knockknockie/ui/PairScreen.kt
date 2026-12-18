package media.togi.knockknockie.ui

import android.Manifest
import android.content.pm.PackageManager
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material3.Button
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.ListItem
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalInspectionMode
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import media.togi.knockknockie.R
import media.togi.knockknockie.data.hostOf
import media.togi.knockknockie.model.PairFailure
import media.togi.knockknockie.model.PairingState

/**
 * Pairing, in the same frame as the introduction ([StepFrame]): the scanner is the primary action and typing the code
 * is a quiet route to a screen of its own. A scanned, pasted or opened link is confirmed in [PairSheet], over this screen.
 */
@Composable
fun PairContent(
    pairing: PairingState,
    hasCamera: Boolean,
    onScan: () -> Unit,
    onType: () -> Unit,
    modifier: Modifier = Modifier,
) {
    StepFrame(
        modifier = modifier,
        primaryLabel = { Text(stringResource(if (hasCamera) R.string.action_scan else R.string.action_type_code)) },
        onPrimary = if (hasCamera) onScan else onType,
        topAction = if (hasCamera) ({ TextButton(onClick = onType) { Text(stringResource(R.string.action_type_code)) } }) else null,
    ) {
        StepContent(
            illustration = { DoorIllustration(size = 260.dp) },
            title = stringResource(R.string.pair_step_title),
        ) {
            StepBody(stringResource(R.string.pair_step_body))
            PairFailureText(pairing)
        }
    }
}

@Composable
private fun PairFailureText(pairing: PairingState) {
    // With a server waiting for the person's agreement, its failure is shown in the sheet.
    if (pairing.draft != null) return
    val failure = pairing.failure ?: return
    Text(
        stringResource(failure.messageRes),
        color = MaterialTheme.colorScheme.error,
        style = MaterialTheme.typography.bodyMedium,
        textAlign = TextAlign.Center,
        modifier = Modifier.padding(top = 16.dp),
    )
    if (failure == PairFailure.BadCode) {
        Text(
            stringResource(R.string.pair_failure_code_hint),
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            textAlign = TextAlign.Center,
            modifier = Modifier.padding(top = 4.dp),
        )
    }
}

@Composable
private fun DeviceNameField(name: String, onName: (String) -> Unit, ime: ImeAction, modifier: Modifier = Modifier) {
    OutlinedTextField(
        value = name,
        onValueChange = { onName(it.take(64)) },
        label = { Text(stringResource(R.string.pair_device_name)) },
        singleLine = true,
        keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Words, imeAction = ime),
        modifier = modifier.fillMaxWidth(),
    )
}

/**
 * Scanning, pushed from the pairing screen: the camera fills the screen under a top app bar. When the camera is not
 * allowed, it says so and offers the permission or the app's settings.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ScanContent(onScanned: (String) -> Unit, onBack: () -> Unit, modifier: Modifier = Modifier) {
    val context = LocalContext.current
    val inspecting = LocalInspectionMode.current
    fun allowed() = inspecting || ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED
    var granted by remember { mutableStateOf(allowed()) }
    var asked by remember { mutableStateOf(false) }
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted = it; asked = true }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { granted = allowed() }
    Scaffold(
        modifier = modifier,
        containerColor = Color.Transparent,
        topBar = {
            TopAppBar(
                colors = barColors(),
                title = { Text(stringResource(R.string.scan_title), modifier = Modifier.semantics { heading() }) },
                navigationIcon = { IconButton(onClick = onBack) { Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = stringResource(R.string.action_back)) } },
            )
        },
    ) { padding ->
        Column(Modifier.padding(padding).fillMaxSize().padding(16.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(16.dp)) {
            if (granted && !inspecting) {
                QrScanner(onScanned, Modifier.weight(1f).fillMaxWidth().clip(MaterialTheme.shapes.extraLarge))
                Text(stringResource(R.string.scan_hint), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant, textAlign = TextAlign.Center)
            } else {
                Column(Modifier.weight(1f).fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center) {
                    Text(
                        stringResource(if (asked) R.string.scan_camera_denied else R.string.scan_camera_needed),
                        style = MaterialTheme.typography.bodyLarge,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        textAlign = TextAlign.Center,
                    )
                }
                if (asked) {
                    Button(
                        onClick = {
                            context.startActivity(
                                android.content.Intent(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS)
                                    .setData(android.net.Uri.fromParts("package", context.packageName, null)),
                            )
                        },
                        modifier = Modifier.fillMaxWidth(),
                    ) { Text(stringResource(R.string.action_app_settings)) }
                } else {
                    Button(onClick = { launcher.launch(Manifest.permission.CAMERA) }, modifier = Modifier.fillMaxWidth()) { Text(stringResource(R.string.action_allow_camera)) }
                }
            }
        }
    }
}

/** Typing the server address and the pairing code: a screen of its own, with Pair pinned at the bottom. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ManualPairContent(
    pairing: PairingState,
    deviceName: String,
    onPair: (address: String, code: String, deviceName: String) -> Unit,
    onBack: () -> Unit,
    modifier: Modifier = Modifier,
) {
    var name by rememberSaveable(deviceName) { mutableStateOf(deviceName) }
    var address by rememberSaveable { mutableStateOf("") }
    var code by rememberSaveable { mutableStateOf("") }
    val ready = address.isNotBlank() && (code.isNotBlank() || address.trim().startsWith("knockie://", ignoreCase = true))
    Scaffold(
        modifier = modifier,
        containerColor = Color.Transparent,
        topBar = {
            TopAppBar(
                colors = barColors(),
                title = { Text(stringResource(R.string.manual_title), modifier = Modifier.semantics { heading() }) },
                navigationIcon = { IconButton(onClick = onBack) { Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = stringResource(R.string.action_back)) } },
            )
        },
    ) { padding ->
        Column(Modifier.padding(padding).fillMaxSize().imePadding()) {
            Column(Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
                Text(stringResource(R.string.manual_body), style = MaterialTheme.typography.bodyLarge, color = MaterialTheme.colorScheme.onSurfaceVariant)
                OutlinedTextField(
                    value = address,
                    onValueChange = { address = it },
                    label = { Text(stringResource(R.string.pair_address)) },
                    placeholder = { Text("knock.example.com") },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Next, capitalization = KeyboardCapitalization.None, autoCorrectEnabled = false),
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = code,
                    onValueChange = { code = it },
                    label = { Text(stringResource(R.string.pair_code)) },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Ascii, imeAction = ImeAction.Next, capitalization = KeyboardCapitalization.Characters, autoCorrectEnabled = false),
                    modifier = Modifier.fillMaxWidth(),
                )
                DeviceNameField(name, { name = it }, ImeAction.Done)
                pairing.failure?.let { failure ->
                    Text(stringResource(failure.messageRes), color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium)
                    if (failure == PairFailure.BadCode) {
                        Text(stringResource(R.string.pair_failure_code_hint), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
            }
            Button(
                onClick = { onPair(address, code, name) },
                enabled = !pairing.working && ready,
                modifier = Modifier.fillMaxWidth().padding(16.dp),
            ) {
                if (pairing.working) CircularProgressIndicator(Modifier.padding(end = 8.dp).size(18.dp), strokeWidth = 2.dp, color = LocalContentColor.current)
                Text(stringResource(R.string.action_pair))
            }
            // the same place as the primary button of the other pairing screens, which have a page indicator row above it
            Spacer(Modifier.navigationBarsPadding().height(24.dp))
        }
    }
}
