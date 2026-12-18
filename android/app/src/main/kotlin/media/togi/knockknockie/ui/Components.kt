package media.togi.knockknockie.ui

import androidx.compose.ui.text.TextStyle
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.ListItem
import androidx.compose.foundation.shape.RoundedCornerShape
import java.time.Instant
import kotlinx.coroutines.delay
import media.togi.knockknockie.model.CodeDots

/** True from the moment [expiresAt] has passed, flipped when it does and not before. */
@Composable
fun rememberExpired(expiresAt: Instant, now: () -> Long = System::currentTimeMillis): Boolean {
    var over by remember(expiresAt) { mutableStateOf(expiresAt.toEpochMilli() <= now()) }
    LaunchedEffect(expiresAt) {
        val left = expiresAt.toEpochMilli() - now()
        if (left > 0) delay(left)
        over = true
    }
    return over
}

/** The time left of a knock as a Material progress bar that empties. */
@Composable
fun DeadlineBar(
    createdAt: Instant,
    expiresAt: Instant,
    modifier: Modifier = Modifier,
    isOver: Boolean = false,
    now: () -> Long = System::currentTimeMillis,
) {
    val total = (expiresAt.toEpochMilli() - createdAt.toEpochMilli()).coerceAtLeast(1)
    fun fraction() = ((expiresAt.toEpochMilli() - now()).toFloat() / total).coerceIn(0f, 1f)
    val progress = remember(expiresAt) { Animatable(fraction()) }
    LaunchedEffect(expiresAt) {
        val left = expiresAt.toEpochMilli() - now()
        progress.snapTo(fraction())
        if (left > 0) progress.animateTo(0f, tween(durationMillis = left.toInt().coerceAtMost(Int.MAX_VALUE), easing = LinearEasing))
    }
    // The bar is decoration: what it says is spoken by the line with the time.
    LinearProgressIndicator(progress = { if (isOver) 0f else progress.value }, modifier = modifier.clearAndSetSemantics {})
}

/**
 * The code as dots: per digit a 3×3 square of small circles with that many lit, the same ones the gate's page draws.
 * Purely visual: the code itself is read from its text.
 */
@Composable
fun CodeDotsView(requestId: String, code: String, modifier: Modifier = Modifier, dot: Dp = 8.dp, gap: Dp = 5.dp, dimmed: Boolean = false) {
    val cells = remember(requestId, code) { CodeDots.cells(requestId, code) }
    val lit = MaterialTheme.colorScheme.onSurface.copy(alpha = if (dimmed) 0.35f else 0.9f)
    val off = MaterialTheme.colorScheme.onSurface.copy(alpha = 0.12f)
    Row(modifier.clearAndSetSemantics {}, horizontalArrangement = Arrangement.spacedBy(dot * 2.5f)) {
        cells.forEach { litCells ->
            val side = dot * 3 + gap * 2
            Canvas(Modifier.size(side)) {
                val d = dot.toPx()
                val g = gap.toPx()
                for (index in 0 until 9) {
                    val x = (index % 3) * (d + g) + d / 2
                    val y = (index / 3) * (d + g) + d / 2
                    drawCircle(if (index in litCells) lit else off, radius = d / 2, center = Offset(x, y))
                }
            }
        }
    }
}

/** A small icon in front of a line of text. */
@Composable
fun IconLine(icon: ImageVector, text: String, color: Color, modifier: Modifier = Modifier) {
    Row(modifier, verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Icon(icon, contentDescription = null, tint = color, modifier = Modifier.size(18.dp))
        Text(text, style = MaterialTheme.typography.bodyMedium, color = color)
    }
}

/** A calm centred state: a line, maybe more under it and a way on. */
@Composable
fun Notice(title: String, modifier: Modifier = Modifier, detail: String? = null, action: @Composable (() -> Unit)? = null) {
    Column(
        modifier
            .fillMaxWidth()
            .padding(vertical = 48.dp, horizontal = 16.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Text(title, style = MaterialTheme.typography.titleMedium, textAlign = TextAlign.Center)
        if (detail != null) {
            Text(detail, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant, textAlign = TextAlign.Center)
        }
        if (action != null) {
            Spacer(Modifier.height(4.dp))
            action()
        }
    }
}

/** The one line about who: "🇵🇱 198.51.100.7 · Firefox, macOS". It shortens from the end; at large text sizes it wraps. */
@Composable
fun MetaLine(
    text: String,
    modifier: Modifier = Modifier,
    color: Color = MaterialTheme.colorScheme.onSurfaceVariant,
    textAlign: TextAlign? = null,
    maxLines: Int = 2,
) {
    Text(
        text,
        modifier = modifier,
        style = MaterialTheme.typography.bodyMedium,
        color = color,
        textAlign = textAlign,
        maxLines = maxLines,
        overflow = TextOverflow.Ellipsis,
    )
}

/**
 * A Material 3 list item with an optional leading icon, a headline, supporting text and something at the end; [onClick]
 * makes the whole item tappable; a hairline divider (the system's) separates it from the next. Default metrics, colours and typography.
 */
@Composable
fun ItemRow(
    headline: String,
    modifier: Modifier = Modifier,
    leading: ImageVector? = null,
    leadingTint: Color = MaterialTheme.colorScheme.onSurfaceVariant,
    supporting: String? = null,
    overline: String? = null,
    onClick: (() -> Unit)? = null,
    divider: Boolean = true,
    headlineStyle: TextStyle = TextStyle.Default,
    headlineColor: Color = Color.Unspecified,
    trailing: (@Composable () -> Unit)? = null,
) {
    val lead: (@Composable () -> Unit)? = leading?.let { icon -> { Icon(icon, contentDescription = null, tint = leadingTint) } }
    val over: (@Composable () -> Unit)? = overline?.let { { Text(it) } }
    val sup: (@Composable () -> Unit)? = supporting?.let { { Text(it) } }
    Column {
        if (onClick != null) {
            ListItem(onClick = onClick, modifier = modifier, leadingContent = lead, overlineContent = over, supportingContent = sup, trailingContent = trailing, colors = rowColors()) { Text(headline, style = headlineStyle, color = headlineColor) }
        } else {
            ListItem(modifier = modifier, leadingContent = lead, overlineContent = over, supportingContent = sup, trailingContent = trailing, colors = rowColors()) { Text(headline, style = headlineStyle, color = headlineColor) }
        }
        if (divider) HorizontalDivider()
    }
}

/** The product's mark: the door ajar with its two eyes, from the vector of the launcher icon. */
@Composable
fun BrandMark(modifier: Modifier = Modifier, size: Dp = 96.dp) {
    Image(
        painter = painterResource(media.togi.knockknockie.R.drawable.logo_mark),
        contentDescription = null,
        modifier = modifier.size(size).clearAndSetSemantics {},
    )
}
