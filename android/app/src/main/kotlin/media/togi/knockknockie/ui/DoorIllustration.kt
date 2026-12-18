package media.togi.knockknockie.ui

import android.provider.Settings
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.size
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.State
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.withTransform
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalInspectionMode
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import kotlin.random.Random
import kotlinx.coroutines.delay

/** True when the person turned animations off (Settings, Accessibility, Remove animations): then nothing moves. */
@Composable
fun rememberReduceMotion(): Boolean {
    val context = LocalContext.current
    return remember { Settings.Global.getFloat(context.contentResolver, Settings.Global.ANIMATOR_DURATION_SCALE, 1f) == 0f }
}

// The logo's geometry (brand/mark.svg), in the logo's own units.
private const val FRAME_LEFT = 600f
private const val FRAME_RIGHT = 985f
private const val FRAME_TOP = 185f
private const val FRAME_BOTTOM = 1020f
private const val DOORWAY_LEFT = 655f
private val EYE_LEFTS = floatArrayOf(695f, 806f)
private const val EYE_TOP = 493f
private const val EYE_H = 106f
private const val EYE_W = 55f
private const val DOOR_STROKE = 92f

/**
 * The mark's motif drawn natively: a door ajar, two eyes peeking from the dark doorway, a soft shadow on the floor and a
 * quiet shape behind it. Colours come from the theme (the door in the accent, the doorway in a dark neutral, the eyes
 * light), so it works in light and dark. When [animated] (and the phone allows animation) the door breathes a few
 * degrees, the eyes blink every few seconds and glance sideways now and then. Purely decorative: the text next to it
 * carries the meaning.
 */
@Composable
fun DoorIllustration(modifier: Modifier = Modifier, size: Dp = 240.dp, animated: Boolean = true) {
    val live = animated && !LocalInspectionMode.current && !rememberReduceMotion()
    val breathe: State<Float> = if (live) {
        rememberInfiniteTransition(label = "door").animateFloat(
            initialValue = 0f,
            targetValue = 1f,
            animationSpec = infiniteRepeatable(tween(3800, easing = FastOutSlowInEasing), RepeatMode.Reverse),
            label = "breathe",
        )
    } else remember { object : State<Float> { override val value = 0f } }
    val blink = remember { Animatable(1f) }
    val glance = remember { Animatable(0f) }
    LaunchedEffect(live) {
        if (!live) return@LaunchedEffect
        val random = Random(System.nanoTime())
        var rounds = 0
        while (true) {
            delay(random.nextLong(2600, 4800))
            blink.animateTo(0.08f, tween(70, easing = LinearEasing))
            blink.animateTo(1f, tween(120, easing = LinearEasing))
            if (random.nextInt(4) == 0) {
                // now and then a quick second blink
                delay(160)
                blink.animateTo(0.08f, tween(70, easing = LinearEasing))
                blink.animateTo(1f, tween(120, easing = LinearEasing))
            }
            if (++rounds % 2 == 0) {
                val side = if (random.nextBoolean()) 1f else -1f
                glance.animateTo(side, tween(280, easing = FastOutSlowInEasing))
                delay(random.nextLong(900, 1600))
                glance.animateTo(0f, tween(340, easing = FastOutSlowInEasing))
            }
        }
    }

    val shadow = MaterialTheme.colorScheme.onSurface

    Canvas(modifier.size(size).clearAndSetSemantics {}) {
        val w = this.size.width
        val h = this.size.height
        // a quiet shape behind: a soft glow with a disc in it, and a few small stars
        val middle = Offset(w / 2, h * 0.47f)
        drawCircle(
            Brush.radialGradient(listOf(Brand.frame.copy(alpha = 0.22f), Brand.frame.copy(alpha = 0f)), center = middle, radius = w * 0.54f),
            radius = w * 0.54f,
            center = middle,
        )
        drawCircle(Brand.frame.copy(alpha = 0.10f), radius = w * 0.37f, center = middle)
        for ((dx, dy, r) in listOf(Triple(-0.40f, -0.30f, 0.012f), Triple(0.43f, -0.20f, 0.016f), Triple(0.36f, 0.30f, 0.010f), Triple(-0.44f, 0.18f, 0.009f))) {
            drawCircle(Brand.frame.copy(alpha = 0.35f), radius = w * r, center = Offset(w / 2 + w * dx, h * 0.47f + w * dy))
        }
        // the floor shadow: a few stacked ellipses make it soft
        val floorY = h * 0.885f
        for (i in 0 until 5) {
            val grow = 1f + i * 0.09f
            drawOval(
                shadow.copy(alpha = 0.045f),
                topLeft = Offset(w / 2 - w * 0.33f * grow, floorY - h * 0.028f * grow),
                size = Size(w * 0.66f * grow, h * 0.056f * grow),
            )
        }
        // the logo's units: door and doorway together are about 770 wide and 1050 tall
        val k = h * 0.74f / (1140f - 100f)
        val cx = (269f + FRAME_RIGHT) / 2
        val cy = (100f + 1140f) / 2
        withTransform({
            translate(w / 2 - cx * k, h * 0.46f - cy * k)
            scale(k, k, pivot = Offset.Zero)
        }) {
            drawDoorway()
            drawEyes(blink.value, glance.value)
            drawLeaf(breathe.value)
        }
    }
}

private fun DrawScope.drawDoorway() {
    drawRoundRect(Brand.frame, topLeft = Offset(FRAME_LEFT, FRAME_TOP), size = Size(FRAME_RIGHT - FRAME_LEFT, FRAME_BOTTOM - FRAME_TOP), cornerRadius = CornerRadius(62f))
    val doorway = Path().apply {
        moveTo(DOORWAY_LEFT, 258f)
        lineTo(885f, 258f)
        arcTo(androidx.compose.ui.geometry.Rect(885f - 31f, 258f, 885f + 31f, 258f + 62f), -90f, 90f, false)
        lineTo(916f, 917f)
        arcTo(androidx.compose.ui.geometry.Rect(885f - 31f, 917f - 31f, 885f + 31f, 917f + 31f), 0f, 90f, false)
        lineTo(DOORWAY_LEFT, 948f)
        close()
    }
    drawPath(doorway, Brand.doorway)
}

private fun DrawScope.drawEyes(blink: Float, glance: Float) {
    val shift = glance * 24f
    val centerY = EYE_TOP + EYE_H / 2
    for (left in EYE_LEFTS) {
        val half = EYE_H / 2 * blink
        drawRoundRect(
            Brand.eyes,
            topLeft = Offset(left + shift, centerY - half),
            size = Size(EYE_W, half * 2),
            cornerRadius = CornerRadius(EYE_W / 2, minOf(EYE_W / 2, half)),
        )
    }
}

/** The door leaf, hinged at the doorway; [t] (0..1) opens its free edge by a few degrees. Fill and round-joined stroke, both with the door gradient. */
private fun DrawScope.drawLeaf(t: Float) {
    val free = 315f + 22f * t
    val path = Path().apply {
        moveTo(free, 262f - 8f * t)
        lineTo(610f, 146f)
        lineTo(610f, 1094f)
        lineTo(free, 978f + 8f * t)
        close()
    }
    val brush = Brush.horizontalGradient(listOf(Brand.doorFrom, Brand.doorTo), startX = 270f, endX = 655f)
    drawPath(path, brush)
    drawPath(path, brush, style = Stroke(width = DOOR_STROKE, join = StrokeJoin.Round))
}
