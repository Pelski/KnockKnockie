package media.togi.knockknockie.ui

import androidx.annotation.StringRes
import androidx.compose.runtime.Composable
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import android.text.format.DateUtils
import java.util.Locale
import media.togi.knockknockie.R
import media.togi.knockknockie.api.ClientInfo
import media.togi.knockknockie.model.AttemptsFilter
import media.togi.knockknockie.model.FieldKind
import media.togi.knockknockie.model.GateFailure
import media.togi.knockknockie.model.GateFormat
import media.togi.knockknockie.model.HomeTab
import media.togi.knockknockie.model.LetInDuration
import media.togi.knockknockie.model.Outcome
import media.togi.knockknockie.model.PairFailure
import media.togi.knockknockie.model.UnpairFailure

@get:StringRes
val GateFailure.messageRes: Int
    get() = when (this) {
        GateFailure.AlreadyDecided -> R.string.failure_already_decided
        GateFailure.Expired -> R.string.failure_expired
        GateFailure.UnknownRequest -> R.string.failure_unknown_request
        GateFailure.NothingToUndo -> R.string.failure_nothing_to_undo
        GateFailure.NotApprover -> R.string.failure_not_approver
        GateFailure.BadSignature -> R.string.failure_bad_signature
        GateFailure.Unpaired -> R.string.failure_unpaired
        GateFailure.StorageError -> R.string.failure_storage_error
        GateFailure.Offline, GateFailure.TooManyRequests, GateFailure.ServerError -> R.string.failure_offline
        GateFailure.NoKey -> R.string.failure_no_key
        GateFailure.NoScreenLock -> R.string.failure_no_screen_lock
        GateFailure.NeedsApp -> R.string.failure_needs_app
        GateFailure.Unknown -> R.string.failure_unknown
    }

@get:StringRes
val PairFailure.messageRes: Int
    get() = when (this) {
        PairFailure.BadAddress -> R.string.pair_failure_address
        PairFailure.InsecureAddress -> R.string.pair_failure_insecure
        PairFailure.NotAnOrigin -> R.string.pair_failure_origin
        PairFailure.BadCode -> R.string.pair_failure_code
        PairFailure.TooManyAttempts -> R.string.pair_failure_attempts
        PairFailure.AlreadyPaired -> R.string.pair_failure_already_paired
        PairFailure.TooManyDevices -> R.string.pair_failure_too_many_devices
        PairFailure.KeyMismatch -> R.string.pair_failure_key_mismatch
        PairFailure.Unreachable -> R.string.pair_failure_unreachable
        PairFailure.ServerError -> R.string.pair_failure_server
        PairFailure.KeyFailed -> R.string.pair_failure_key
        PairFailure.Unknown -> R.string.pair_failure_unknown
    }

@get:StringRes
val UnpairFailure.messageRes: Int
    get() = when (this) {
        UnpairFailure.Unreachable -> R.string.unpair_failure_unreachable
        UnpairFailure.StorageError -> R.string.failure_storage_error
        UnpairFailure.Unknown -> R.string.unpair_failure_unknown
    }

@get:StringRes
val LetInDuration.labelRes: Int
    get() = when (this) {
        LetInDuration.Minutes15 -> R.string.duration_15_minutes
        LetInDuration.Hour1 -> R.string.duration_1_hour
        LetInDuration.Hours3 -> R.string.duration_3_hours
        LetInDuration.Hours8 -> R.string.duration_8_hours
        LetInDuration.Hours24 -> R.string.duration_24_hours
        LetInDuration.Days3 -> R.string.duration_3_days
        LetInDuration.Days7 -> R.string.duration_7_days
        LetInDuration.Days14 -> R.string.duration_14_days
        LetInDuration.Days30 -> R.string.duration_30_days
    }

/** "Safari, iOS"; null when nothing is known. */
fun ClientInfo?.summaryOrNull(): String? = this?.summary?.takeIf { it.isNotEmpty() }

@Composable
fun remainingText(until: Instant, now: Instant): String = when (val left = GateFormat.remaining(until, now)) {
    GateFormat.Remaining.Ending -> stringResource(R.string.remaining_ending)
    is GateFormat.Remaining.Minutes -> stringResource(R.string.remaining_minutes, left.value)
    is GateFormat.Remaining.Hours -> stringResource(R.string.remaining_hours, left.value)
    is GateFormat.Remaining.Days -> pluralStringResource(R.plurals.remaining_days, left.value, left.value)
}

private fun locale(): Locale = Locale.getDefault()

/** "14:32" in the phone's own style. */
fun formatTime(at: Instant, zone: ZoneId = ZoneId.systemDefault()): String =
    DateTimeFormatter.ofLocalizedTime(FormatStyle.SHORT).withLocale(locale()).format(at.atZone(zone))

/** "Today", "Yesterday", or "Tuesday, 9 December". */
@Composable
fun dayTitle(day: LocalDate, today: LocalDate): String = when (day) {
    today -> stringResource(R.string.day_today)
    today.minusDays(1) -> stringResource(R.string.day_yesterday)
    else -> DateTimeFormatter.ofPattern("EEEE, d MMMM", locale()).format(day)
}

@get:StringRes
val Outcome.labelRes: Int
    get() = when (this) {
        Outcome.LetIn -> R.string.outcome_let_in
        Outcome.Denied -> R.string.outcome_denied
        Outcome.Expired -> R.string.outcome_expired
        Outcome.Withdrawn -> R.string.outcome_withdrawn
        Outcome.Refused -> R.string.outcome_refused
        Outcome.Blocked -> R.string.outcome_blocked
    }

@get:StringRes
val HomeTab.labelRes: Int
    get() = when (this) {
        HomeTab.Access -> R.string.tab_access
        HomeTab.History -> R.string.tab_history
        HomeTab.Settings -> R.string.tab_settings
    }

@get:StringRes
val AttemptsFilter.labelRes: Int
    get() = when (this) {
        AttemptsFilter.LetIn -> R.string.filter_let_in
        AttemptsFilter.Refused -> R.string.filter_refused
        AttemptsFilter.All -> R.string.filter_all
    }

@get:StringRes
val FieldKind.labelRes: Int
    get() = when (this) {
        FieldKind.Binding -> R.string.field_binding
        FieldKind.Code -> R.string.field_code
        FieldKind.Application -> R.string.field_application
        FieldKind.ApplicationId -> R.string.field_application_id
        FieldKind.Host -> R.string.field_host
        FieldKind.Path -> R.string.field_path
        FieldKind.Address -> R.string.field_address
        FieldKind.LastAddress -> R.string.field_last_address
        FieldKind.Country -> R.string.field_country
        FieldKind.Client -> R.string.field_client
        FieldKind.UserAgent -> R.string.field_user_agent
        FieldKind.Attempts -> R.string.field_attempts
        FieldKind.LetInBefore -> R.string.field_let_in_before
        FieldKind.Outcome -> R.string.field_outcome
        FieldKind.Scope -> R.string.field_scope
        FieldKind.Duration -> R.string.field_duration
        FieldKind.DecidedBy -> R.string.field_decided_by
        FieldKind.ApprovedBy -> R.string.field_approved_by
        FieldKind.When -> R.string.field_when
        FieldKind.Created -> R.string.field_created
        FieldKind.Expires -> R.string.field_expires
        FieldKind.DecidedAt -> R.string.field_decided_at
        FieldKind.LastSeen -> R.string.field_last_seen
        FieldKind.LastRequest -> R.string.field_last_request
        FieldKind.Requests -> R.string.field_requests
        FieldKind.Count -> R.string.field_count
        FieldKind.Id -> R.string.field_id
        FieldKind.BlockedUntil -> R.string.field_blocked_until
        FieldKind.UndoneAt -> R.string.field_undone_at
        FieldKind.UndoneBy -> R.string.field_undone_by
    }

/** "5 minutes ago", "in 2 hours": relative to [now], in the phone's language. */
fun relativeTime(at: Instant, now: Instant): String =
    DateUtils.getRelativeTimeSpanString(at.toEpochMilli(), now.toEpochMilli(), DateUtils.MINUTE_IN_MILLIS, DateUtils.FORMAT_ABBREV_RELATIVE).toString()

/** "9 Dec 2026, 14:32:05". */
fun absoluteTime(at: Instant, zone: ZoneId = ZoneId.systemDefault()): String =
    DateTimeFormatter.ofLocalizedDateTime(FormatStyle.MEDIUM).withLocale(Locale.getDefault()).format(at.atZone(zone))

/** The country's name in the phone's language, from its two-letter code; the code itself when it is not one. */
fun countryName(code: String): String =
    Locale.Builder().setRegion(code.uppercase(Locale.ROOT)).build().getDisplayCountry(Locale.getDefault()).ifEmpty { code }

/** "2 hours", "7 days": a span of [seconds] in the largest unit that is a whole number of them, else the nearest. */
@Composable
fun durationText(seconds: Long): String = when {
    seconds % 86_400 == 0L -> pluralStringResource(R.plurals.span_days, (seconds / 86_400).toInt(), (seconds / 86_400).toInt())
    seconds % 3_600 == 0L -> pluralStringResource(R.plurals.span_hours, (seconds / 3_600).toInt(), (seconds / 3_600).toInt())
    else -> pluralStringResource(R.plurals.span_minutes, (seconds / 60).toInt().coerceAtLeast(1), (seconds / 60).toInt().coerceAtLeast(1))
}
