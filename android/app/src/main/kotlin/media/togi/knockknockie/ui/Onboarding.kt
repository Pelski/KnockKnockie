package media.togi.knockknockie.ui

import androidx.compose.animation.Crossfade
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import kotlin.math.abs
import kotlinx.coroutines.launch
import media.togi.knockknockie.R

private const val PAGES = 4
private const val NOTIFICATIONS_PAGE = 2

/**
 * The first-launch introduction: what this is, how it works, why notifications, and that your face, fingerprint or
 * screen lock decides. One fixed layout ([StepFrame]) for every page: only the page content slides, with its picture
 * moving a little slower than the text; the primary button stays where it is and advances the pager with the same
 * motion as a swipe. On the notifications page the button asks for the permission and then moves on, whatever the
 * answer. With animations turned off the pages cross-fade in place.
 */
@Composable
fun OnboardingContent(
    pushAvailable: Boolean,
    notificationsAllowed: Boolean,
    onAllowNotifications: (then: () -> Unit) -> Unit,
    onFinish: () -> Unit,
    modifier: Modifier = Modifier,
    initialPage: Int = 0,
) {
    val pager = rememberPagerState(initialPage = initialPage) { PAGES }
    val scope = rememberCoroutineScope()
    val reduceMotion = rememberReduceMotion()
    val current = pager.currentPage
    val last = current == PAGES - 1
    val asks = pushAvailable && !notificationsAllowed

    fun advance() {
        scope.launch {
            val next = pager.currentPage + 1
            if (next < PAGES) {
                if (reduceMotion) pager.scrollToPage(next) else pager.animateScrollToPage(next, animationSpec = spring(stiffness = Spring.StiffnessMediumLow))
            }
        }
    }

    StepFrame(
        modifier = modifier,
        primaryLabel = {
            val label = when {
                last -> R.string.onb_start
                current == NOTIFICATIONS_PAGE && asks -> R.string.action_allow_notifications
                else -> R.string.onb_next
            }
            Crossfade(label, animationSpec = tween(if (reduceMotion) 0 else 150), label = "primary") { Text(stringResource(it)) }
        },
        onPrimary = {
            when {
                last -> onFinish()
                current == NOTIFICATIONS_PAGE && asks -> onAllowNotifications { advance() }
                else -> advance()
            }
        },
        topAction = if (last) null else ({ TextButton(onClick = onFinish) { Text(stringResource(R.string.onb_skip)) } }),
        indicator = { PageDots(PAGES, current) },
    ) {
        HorizontalPager(pager, Modifier.fillMaxSize(), beyondViewportPageCount = 1) { index ->
            // 0 on the page in the middle, -1 / 1 one page to the right / left of it; read while drawing, not while composing
            fun offset() = (pager.currentPage - index) + pager.currentPageOffsetFraction
            StepContent(
                title = stringResource(
                    when (index) {
                        0 -> R.string.onb_1_title
                        1 -> R.string.onb_2_title
                        NOTIFICATIONS_PAGE -> R.string.onb_3_title
                        else -> R.string.onb_4_title
                    },
                ),
                illustrationModifier = Modifier.graphicsLayer {
                    val offset = offset()
                    val away = abs(offset).coerceIn(0f, 1f)
                    alpha = 1f - away
                    if (reduceMotion) {
                        translationX = offset * size.width
                    } else {
                        translationX = offset * size.width * 0.35f
                        val scale = 0.86f + 0.14f * (1f - away)
                        scaleX = scale
                        scaleY = scale
                    }
                },
                textModifier = Modifier.graphicsLayer {
                    val offset = offset()
                    alpha = 1f - abs(offset).coerceIn(0f, 1f)
                    if (reduceMotion) translationX = offset * size.width
                },
                illustration = {
                    when (index) {
                        0 -> DoorIllustration(size = 260.dp)
                        1 -> HowItWorksIllustration()
                        NOTIFICATIONS_PAGE -> NotificationIllustration()
                        else -> BiometricIllustration()
                    }
                },
                body = {
                    when (index) {
                        0 -> StepBody(stringResource(R.string.onb_1_body), minLines = 4)
                        1 -> StepBody(stringResource(R.string.onb_2_body), minLines = 4)
                        NOTIFICATIONS_PAGE -> StepBody(
                            minLines = 4,
                            text = stringResource(
                                when {
                                    !pushAvailable -> R.string.onb_3_no_push
                                    notificationsAllowed -> R.string.onb_3_on
                                    else -> R.string.onb_3_body
                                },
                            ),
                        )
                        else -> StepBody(stringResource(R.string.onb_4_body), minLines = 4)
                    }
                },
            )
        }
    }
}
