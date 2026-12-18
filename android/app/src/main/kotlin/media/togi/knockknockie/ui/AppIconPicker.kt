package media.togi.knockknockie.ui

import androidx.annotation.DrawableRes
import androidx.annotation.StringRes
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import media.togi.knockknockie.R
import media.togi.knockknockie.model.AppIcon

@StringRes
private fun AppIcon.label(): Int = when (this) {
    AppIcon.Automatic -> R.string.icon_automatic
    AppIcon.Light -> R.string.icon_light
    AppIcon.Dark -> R.string.icon_dark
    AppIcon.Blue -> R.string.icon_blue
    AppIcon.Graphite -> R.string.icon_graphite
    AppIcon.Indigo -> R.string.icon_indigo
    AppIcon.Orange -> R.string.icon_orange
}

@DrawableRes
private fun AppIcon.mark(): Int = when (this) {
    AppIcon.Automatic, AppIcon.Light, AppIcon.Dark -> R.drawable.logo_mark
    AppIcon.Blue -> R.drawable.logo_mark_blue
    AppIcon.Graphite -> R.drawable.logo_mark_graphite
    AppIcon.Indigo -> R.drawable.logo_mark_indigo
    AppIcon.Orange -> R.drawable.logo_mark_orange
}

/** The background of an icon, as the launcher draws it (the same colours as the adaptive icon's background layer). */
private fun AppIcon.background(): Brush? = when (this) {
    AppIcon.Automatic -> null
    AppIcon.Light -> Brush.verticalGradient(listOf(Color.White, Color.White))
    AppIcon.Dark -> Brush.verticalGradient(listOf(Color.Black, Color.Black))
    AppIcon.Blue -> Brush.verticalGradient(listOf(Color(0xFF2B8CFF), Color(0xFF0058D6)))
    AppIcon.Graphite -> Brush.verticalGradient(listOf(Color(0xFF3A3A3C), Color(0xFF1C1C1E)))
    AppIcon.Indigo -> Brush.verticalGradient(listOf(Color(0xFF6E6CF0), Color(0xFF3F3DB8)))
    AppIcon.Orange -> Brush.verticalGradient(listOf(Color(0xFFFFA21A), Color(0xFFF2620A)))
}

/** What an icon looks like: its background and the mark in the adaptive icon's safe zone. "Automatic" is half white, half black. */
@Composable
fun AppIconPreview(icon: AppIcon, modifier: Modifier = Modifier, size: Dp = 64.dp) {
    Box(
        modifier
            .size(size)
            .clip(RoundedCornerShape(size * 0.22f))
            .drawBehind {
                val brush = icon.background()
                if (brush != null) {
                    drawRect(brush)
                } else {
                    drawRect(Color.White)
                    drawPath(Path().apply { moveTo(this@drawBehind.size.width, 0f); lineTo(this@drawBehind.size.width, this@drawBehind.size.height); lineTo(0f, this@drawBehind.size.height); close() }, Color.Black)
                }
            },
        contentAlignment = Alignment.Center,
    ) {
        Image(painterResource(icon.mark()), contentDescription = null, modifier = Modifier.size(size * (73.5f / 108f)))
    }
}

/**
 * The choice of app icon: a grid of previews, the one in use marked with a check. Choosing is explicit; the launcher may
 * refresh or restart for a moment when the icon changes, so nothing here switches by itself.
 */
@Composable
fun AppIconPicker(selected: AppIcon, onChoose: (AppIcon) -> Unit, modifier: Modifier = Modifier) {
    Column(modifier.fillMaxWidth()) {
        Text(
            stringResource(R.string.icon_title),
            style = MaterialTheme.typography.titleMedium,
            modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 16.dp).semantics { heading() },
        )
        Text(
            stringResource(R.string.icon_hint),
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 4.dp, bottom = 8.dp),
        )
        FlowRow(Modifier.fillMaxWidth().padding(horizontal = 8.dp, vertical = 4.dp), horizontalArrangement = Arrangement.Start) {
            AppIcon.entries.forEach { icon ->
                val isSelected = icon == selected
                Column(
                    Modifier
                        .width(88.dp)
                        .selectable(selected = isSelected, role = Role.RadioButton, onClick = { onChoose(icon) })
                        .padding(8.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                ) {
                    Box {
                        AppIconPreview(icon)
                        if (isSelected) {
                            Box(
                                Modifier.align(Alignment.BottomEnd).offset(x = 6.dp, y = 6.dp).size(24.dp).clip(CircleShape).background(MaterialTheme.colorScheme.primary),
                                contentAlignment = Alignment.Center,
                            ) { Icon(Icons.Default.Check, contentDescription = null, tint = MaterialTheme.colorScheme.onPrimary, modifier = Modifier.size(16.dp)) }
                        }
                    }
                    Text(
                        stringResource(icon.label()),
                        style = MaterialTheme.typography.labelMedium,
                        color = if (isSelected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
                        textAlign = TextAlign.Center,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.padding(top = 8.dp),
                    )
                }
            }
        }
        HorizontalDivider(Modifier.padding(top = 8.dp))
    }
}
