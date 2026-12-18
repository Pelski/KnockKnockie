package media.togi.knockknockie.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import media.togi.knockknockie.R

/** The height of the illustration area on every step of the introduction and of pairing: it never changes. */
val IllustrationHeight = 280.dp

/**
 * The one fixed layout of the introduction and of pairing: a top row with at most a quiet text action, the content
 * ([content], filling the middle), a page indicator row, and exactly one primary button pinned to the bottom. Nothing
 * here moves from one step to the next; only [content] changes.
 */
@Composable
fun StepFrame(
    primaryLabel: @Composable () -> Unit,
    onPrimary: () -> Unit,
    modifier: Modifier = Modifier,
    primaryEnabled: Boolean = true,
    topAction: (@Composable () -> Unit)? = null,
    indicator: (@Composable () -> Unit)? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    Surface(modifier.fillMaxSize(), color = Color.Transparent) {
        Column(Modifier.fillMaxSize().statusBarsPadding().navigationBarsPadding()) {
            Box(Modifier.fillMaxWidth().height(56.dp).padding(end = 8.dp), contentAlignment = Alignment.CenterEnd) { topAction?.invoke() }
            Column(Modifier.weight(1f).fillMaxWidth(), content = content)
            Box(Modifier.fillMaxWidth().height(24.dp), contentAlignment = Alignment.Center) { indicator?.invoke() }
            Button(onClick = onPrimary, enabled = primaryEnabled, modifier = Modifier.fillMaxWidth().padding(16.dp)) { primaryLabel() }
        }
    }
}

/** One step's content: the illustration in its fixed area, a title (two lines reserved) and one short paragraph. */
@Composable
fun StepContent(
    illustration: @Composable () -> Unit,
    title: String,
    modifier: Modifier = Modifier,
    illustrationModifier: Modifier = Modifier,
    textModifier: Modifier = Modifier,
    body: @Composable ColumnScope.() -> Unit,
) {
    // Two lines are reserved for the title (centred in them) so the paragraph starts at the same place on every page.
    val titleHeight = with(LocalDensity.current) { MaterialTheme.typography.headlineSmall.lineHeight.toDp() * 2 }
    Column(
        modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 16.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center,
    ) {
        Box(illustrationModifier.fillMaxWidth().height(IllustrationHeight), contentAlignment = Alignment.Center) { illustration() }
        Column(textModifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally) {
            Box(Modifier.fillMaxWidth().heightIn(min = titleHeight).padding(top = 8.dp), contentAlignment = Alignment.Center) {
                Text(title, style = MaterialTheme.typography.headlineSmall, textAlign = TextAlign.Center, modifier = Modifier.semantics { heading() })
            }
            Column(Modifier.padding(top = 8.dp), horizontalAlignment = Alignment.CenterHorizontally, content = body)
        }
    }
}

/** The paragraph of a step, in the secondary colour. */
@Composable
fun StepBody(text: String, modifier: Modifier = Modifier, minLines: Int = 1, color: Color = MaterialTheme.colorScheme.onSurfaceVariant) {
    Text(text, style = MaterialTheme.typography.bodyLarge, color = color, textAlign = TextAlign.Center, minLines = minLines, modifier = modifier)
}

/** The page indicator: small dots, the current one longer; spoken as "Page 2 of 4". */
@Composable
fun PageDots(count: Int, current: Int, modifier: Modifier = Modifier) {
    val description = stringResource(R.string.page_of, current + 1, count)
    Row(modifier.clearAndSetSemantics { stateDescription = description }, horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
        repeat(count) { i ->
            Box(
                Modifier.size(8.dp).clip(CircleShape)
                    .background(if (i == current) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.outlineVariant),
            )
        }
    }
}

// Illustrations of the introduction, drawn natively in the logo's colours and the theme's neutrals.

/** Someone knocks → your phone → you answer, as one small picture of three steps. */
@Composable
fun HowItWorksIllustration(modifier: Modifier = Modifier) {
    Row(modifier.fillMaxWidth().padding(horizontal = 8.dp), horizontalArrangement = Arrangement.SpaceEvenly, verticalAlignment = Alignment.CenterVertically) {
        HowStep(stepIndex = 0, caption = stringResource(R.string.how_knock))
        HowArrow()
        HowStep(stepIndex = 1, caption = stringResource(R.string.how_phone))
        HowArrow()
        HowStep(stepIndex = 2, caption = stringResource(R.string.how_answer))
    }
}

@Composable
private fun HowStep(stepIndex: Int, caption: String) {
    val line = MaterialTheme.colorScheme.outline
    val fill = MaterialTheme.colorScheme.surfaceContainerHighest
    val error = MaterialTheme.colorScheme.error
    Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Canvas(Modifier.size(width = 76.dp, height = 112.dp).clearAndSetSemantics {}) {
            val w = size.width
            val h = size.height
            when (stepIndex) {
                0 -> {
                    // a browser window with the door in it
                    drawRoundRect(fill, size = Size(w, h * 0.74f), topLeft = Offset(0f, h * 0.13f), cornerRadius = CornerRadius(w * 0.14f))
                    for (i in 0 until 3) drawCircle(line, radius = 2.5.dp.toPx(), center = Offset(w * 0.16f + i * w * 0.12f, h * 0.22f))
                    drawRoundRect(Brand.frame, topLeft = Offset(w * 0.30f, h * 0.34f), size = Size(w * 0.40f, h * 0.44f), cornerRadius = CornerRadius(w * 0.05f))
                    drawRoundRect(Brand.doorway, topLeft = Offset(w * 0.40f, h * 0.40f), size = Size(w * 0.24f, h * 0.32f), cornerRadius = CornerRadius(w * 0.03f))
                    drawRoundRect(Brand.eyes, topLeft = Offset(w * 0.46f, h * 0.50f), size = Size(w * 0.05f, h * 0.09f), cornerRadius = CornerRadius(w * 0.025f))
                    drawRoundRect(Brand.eyes, topLeft = Offset(w * 0.55f, h * 0.50f), size = Size(w * 0.05f, h * 0.09f), cornerRadius = CornerRadius(w * 0.025f))
                    drawRoundRect(Brand.doorFrom, topLeft = Offset(w * 0.22f, h * 0.36f), size = Size(w * 0.20f, h * 0.40f), cornerRadius = CornerRadius(w * 0.04f))
                }
                else -> {
                    // a phone
                    drawRoundRect(fill, size = Size(w * 0.72f, h), topLeft = Offset(w * 0.14f, 0f), cornerRadius = CornerRadius(w * 0.14f))
                    drawRoundRect(line, size = Size(w * 0.2f, 3.dp.toPx()), topLeft = Offset(w * 0.40f, h * 0.05f), cornerRadius = CornerRadius(3.dp.toPx()))
                    val card = Offset(w * 0.22f, h * 0.17f)
                    drawRoundRect(Brand.frame.copy(alpha = 0.18f), topLeft = card, size = Size(w * 0.56f, h * 0.24f), cornerRadius = CornerRadius(w * 0.06f))
                    drawCircle(Brand.frame, radius = w * 0.05f, center = Offset(card.x + w * 0.09f, card.y + h * 0.07f))
                    drawRoundRect(line, topLeft = Offset(card.x + w * 0.18f, card.y + h * 0.045f), size = Size(w * 0.30f, 3.dp.toPx()), cornerRadius = CornerRadius(3.dp.toPx()))
                    drawRoundRect(line.copy(alpha = 0.5f), topLeft = Offset(card.x + w * 0.18f, card.y + h * 0.085f), size = Size(w * 0.22f, 3.dp.toPx()), cornerRadius = CornerRadius(3.dp.toPx()))
                    if (stepIndex == 2) {
                        // the two answers
                        val y = h * 0.56f
                        drawCircle(Brand.frame, radius = w * 0.13f, center = Offset(w * 0.36f, y))
                        val tick = Path().apply {
                            moveTo(w * 0.30f, y); lineTo(w * 0.345f, y + w * 0.045f); lineTo(w * 0.42f, y - w * 0.05f)
                        }
                        drawPath(tick, Color.White, style = Stroke(2.5.dp.toPx(), cap = StrokeCap.Round))
                        drawCircle(error, radius = w * 0.13f, center = Offset(w * 0.64f, y))
                        drawLine(Color.White, Offset(w * 0.595f, y - w * 0.045f), Offset(w * 0.685f, y + w * 0.045f), 2.5.dp.toPx(), StrokeCap.Round)
                        drawLine(Color.White, Offset(w * 0.685f, y - w * 0.045f), Offset(w * 0.595f, y + w * 0.045f), 2.5.dp.toPx(), StrokeCap.Round)
                    }
                }
            }
        }
        Text(caption, style = MaterialTheme.typography.labelLarge, textAlign = TextAlign.Center, color = MaterialTheme.colorScheme.onSurface)
    }
}

@Composable
private fun HowArrow() {
    val color = MaterialTheme.colorScheme.outline
    Canvas(Modifier.size(width = 24.dp, height = 112.dp).clearAndSetSemantics {}) {
        val y = size.height * 0.5f - 14.dp.toPx()
        val path = Path().apply {
            moveTo(size.width * 0.15f, y - 8.dp.toPx()); lineTo(size.width * 0.85f, y); lineTo(size.width * 0.15f, y + 8.dp.toPx())
        }
        drawPath(path, color, style = Stroke(2.dp.toPx(), cap = StrokeCap.Round))
    }
}

/** A notification as it arrives on the lock screen, with its two answers. */
@Composable
fun NotificationIllustration(modifier: Modifier = Modifier) {
    val card = MaterialTheme.colorScheme.surfaceContainerHighest
    val line = MaterialTheme.colorScheme.outline
    val error = MaterialTheme.colorScheme.error
    Canvas(modifier.size(width = 280.dp, height = 168.dp).clearAndSetSemantics {}) {
        val w = size.width
        val h = size.height
        // two cards stacked behind, as notifications pile up
        drawRoundRect(card.copy(alpha = 0.5f), topLeft = Offset(w * 0.10f, 0f), size = Size(w * 0.80f, h * 0.30f), cornerRadius = CornerRadius(20.dp.toPx()))
        drawRoundRect(card.copy(alpha = 0.8f), topLeft = Offset(w * 0.05f, h * 0.06f), size = Size(w * 0.90f, h * 0.30f), cornerRadius = CornerRadius(20.dp.toPx()))
        drawRoundRect(card, topLeft = Offset(0f, h * 0.14f), size = Size(w, h * 0.86f), cornerRadius = CornerRadius(24.dp.toPx()))
        // the app mark and the text of the knock
        drawRoundRect(Brand.frame, topLeft = Offset(w * 0.06f, h * 0.27f), size = Size(w * 0.11f, w * 0.11f), cornerRadius = CornerRadius(8.dp.toPx()))
        drawRoundRect(Brand.eyes, topLeft = Offset(w * 0.095f, h * 0.345f), size = Size(w * 0.018f, w * 0.036f), cornerRadius = CornerRadius(w * 0.009f))
        drawRoundRect(Brand.eyes, topLeft = Offset(w * 0.125f, h * 0.345f), size = Size(w * 0.018f, w * 0.036f), cornerRadius = CornerRadius(w * 0.009f))
        drawRoundRect(line, topLeft = Offset(w * 0.22f, h * 0.28f), size = Size(w * 0.50f, 6.dp.toPx()), cornerRadius = CornerRadius(3.dp.toPx()))
        drawRoundRect(line.copy(alpha = 0.55f), topLeft = Offset(w * 0.22f, h * 0.28f + 16.dp.toPx()), size = Size(w * 0.62f, 5.dp.toPx()), cornerRadius = CornerRadius(3.dp.toPx()))
        // the two answers
        val y = h * 0.68f
        drawRoundRect(Brand.frame, topLeft = Offset(w * 0.06f, y), size = Size(w * 0.40f, h * 0.20f), cornerRadius = CornerRadius(h * 0.10f))
        drawRoundRect(Color.White, topLeft = Offset(w * 0.15f, y + h * 0.085f), size = Size(w * 0.22f, 5.dp.toPx()), cornerRadius = CornerRadius(3.dp.toPx()))
        drawRoundRect(error.copy(alpha = 0.16f), topLeft = Offset(w * 0.54f, y), size = Size(w * 0.40f, h * 0.20f), cornerRadius = CornerRadius(h * 0.10f))
        drawRoundRect(error, topLeft = Offset(w * 0.63f, y + h * 0.085f), size = Size(w * 0.22f, 5.dp.toPx()), cornerRadius = CornerRadius(3.dp.toPx()))
    }
}

/** A fingerprint in a ring: your face, fingerprint or screen lock decides. */
@Composable
fun BiometricIllustration(modifier: Modifier = Modifier) {
    val soft = Brand.frame.copy(alpha = 0.12f)
    Canvas(modifier.size(200.dp).clearAndSetSemantics {}) {
        val c = Offset(size.width / 2, size.height / 2)
        drawCircle(soft, radius = size.minDimension * 0.5f, center = c)
        // fingerprint ridges: nested arcs of growing radius, each open at a different place
        val ridge = Stroke(width = 4.dp.toPx(), cap = StrokeCap.Round)
        val radii = listOf(0.07f, 0.13f, 0.19f, 0.25f, 0.31f)
        val starts = listOf(200f, 150f, 160f, 140f, 130f)
        val sweeps = listOf(250f, 240f, 220f, 250f, 230f)
        radii.forEachIndexed { i, r ->
            val d = size.minDimension * r * 2
            drawArc(
                if (i % 2 == 0) Brand.frame else Brand.doorTo,
                startAngle = starts[i],
                sweepAngle = sweeps[i],
                useCenter = false,
                topLeft = Offset(c.x - d / 2, c.y - d / 2 + size.minDimension * 0.03f),
                size = Size(d, d),
                style = ridge,
            )
        }
        drawCircle(Brand.frame, radius = 3.dp.toPx(), center = Offset(c.x, c.y + size.minDimension * 0.03f))
    }
}
