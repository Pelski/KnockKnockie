package media.togi.knockknockie.ui

import androidx.compose.animation.AnimatedContentTransitionScope
import androidx.compose.animation.ContentTransform
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.togetherWith

/** Strong ease-out: entrances settle quickly instead of drifting in. */
val EaseOutStrong = CubicBezierEasing(0.23f, 1f, 0.32f, 1f)

private const val ENTER_MS = 200
private const val EXIT_MS = 90

/**
 * A tab coming into view: it fades in and rises a few dp, the old one fades out quickly. Tabs switch often, so this
 * stays short. With animations turned off in the system settings Compose skips it.
 */
fun <T> AnimatedContentTransitionScope<T>.tabTransition(): ContentTransform =
    (fadeIn(tween(ENTER_MS, easing = EaseOutStrong)) + slideInVertically(tween(ENTER_MS, easing = EaseOutStrong)) { it / 48 }) togetherWith
        fadeOut(tween(EXIT_MS))

/** A screen pushed on top (forward) comes in from the right; going back, the earlier screen comes in from the left. */
fun <T> AnimatedContentTransitionScope<T>.screenTransition(forward: Boolean): ContentTransform =
    (fadeIn(tween(ENTER_MS + 50, easing = EaseOutStrong)) + slideInHorizontally(tween(ENTER_MS + 50, easing = EaseOutStrong)) { if (forward) it / 10 else -it / 10 }) togetherWith
        fadeOut(tween(EXIT_MS))
