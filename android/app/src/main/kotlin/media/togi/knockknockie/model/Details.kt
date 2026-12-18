package media.togi.knockknockie.model

import java.time.Instant
import media.togi.knockknockie.api.GateEntry
import media.togi.knockknockie.api.GateRequest
import media.togi.knockknockie.api.GateSession

/** What a labelled row of a detail screen is about; the screen turns it into a translated label. */
enum class FieldKind {
    Code, Application, ApplicationId, Host, Path, Address, LastAddress, Country, Client, UserAgent,
    Attempts, LetInBefore, Outcome, Scope, Duration, DecidedBy, ApprovedBy, When, Created, Expires, DecidedAt, LastSeen,
    LastRequest, Requests, Count, Id,
    BlockedUntil, UndoneAt, UndoneBy,
}

/** The value of a row, still unformatted: texts are shown as they are, times as relative and absolute, and so on. */
sealed interface FieldValue {
    data class Text(val text: String) : FieldValue
    data class Time(val at: Instant) : FieldValue
    data class Seconds(val seconds: Long) : FieldValue
    data class Number(val value: Int) : FieldValue
    data class Flag(val value: Boolean) : FieldValue
    data class OutcomeValue(val outcome: media.togi.knockknockie.model.Outcome) : FieldValue
    data class ScopeValue(val everything: Boolean) : FieldValue

    /** A country code; the screen writes the flag and the country's name. */
    data class CountryCode(val code: String) : FieldValue
}

data class DetailField(val kind: FieldKind, val value: FieldValue, val copy: String? = null)

/**
 * Everything the server told about a knock, a session or an attempt, as rows. A field the server does not send (an older
 * server, an unknown value) is simply not there.
 */
object Details {
    fun knock(request: GateRequest): List<DetailField> = buildList {
        add(DetailField(FieldKind.Code, FieldValue.Text(request.code), request.code))
        add(DetailField(FieldKind.Application, FieldValue.Text(request.app.name)))
        AppLabel.idToShow(request.app.id, request.app.name, request.host)?.let { add(DetailField(FieldKind.ApplicationId, FieldValue.Text(it), it)) }
        add(DetailField(FieldKind.Host, FieldValue.Text(request.host), request.host))
        request.path.nonEmpty()?.let { add(DetailField(FieldKind.Path, FieldValue.Text(it), it)) }
        request.ip.nonEmpty()?.let { add(DetailField(FieldKind.Address, FieldValue.Text(it), it)) }
        request.country.nonEmpty()?.let { add(DetailField(FieldKind.Country, FieldValue.CountryCode(it), it)) }
        request.client.summaryText()?.let { add(DetailField(FieldKind.Client, FieldValue.Text(it), it)) }
        request.userAgent.nonEmpty()?.let { add(DetailField(FieldKind.UserAgent, FieldValue.Text(it), it)) }
        request.attemptsFromAddress?.let { add(DetailField(FieldKind.Attempts, FieldValue.Number(it))) }
        request.letInBefore?.let { add(DetailField(FieldKind.LetInBefore, FieldValue.Flag(it))) }
        add(DetailField(FieldKind.Created, FieldValue.Time(request.createdAt)))
        add(DetailField(FieldKind.Expires, FieldValue.Time(request.expiresAt)))
        request.decidedBy.nonEmpty()?.let { add(DetailField(FieldKind.DecidedBy, FieldValue.Text(it))) }
        request.decidedAt?.let { add(DetailField(FieldKind.DecidedAt, FieldValue.Time(it))) }
        request.scope?.let { add(DetailField(FieldKind.Scope, FieldValue.ScopeValue(it == "all"))) }
        add(DetailField(FieldKind.Id, FieldValue.Text(request.id), request.id))
    }

    fun session(session: GateSession): List<DetailField> = buildList {
        add(DetailField(FieldKind.Host, FieldValue.Text(session.host), session.host))
        session.ip.nonEmpty()?.let { add(DetailField(FieldKind.Address, FieldValue.Text(it), it)) }
        session.lastIp.nonEmpty()?.takeIf { it != session.ip }?.let { add(DetailField(FieldKind.LastAddress, FieldValue.Text(it), it)) }
        session.country.nonEmpty()?.let { add(DetailField(FieldKind.Country, FieldValue.CountryCode(it), it)) }
        session.client.summaryText()?.let { add(DetailField(FieldKind.Client, FieldValue.Text(it), it)) }
        session.approvedBy.nonEmpty()?.let { add(DetailField(FieldKind.ApprovedBy, FieldValue.Text(it))) }
        add(DetailField(FieldKind.Created, FieldValue.Time(session.createdAt)))
        session.lastSeenAt?.let { add(DetailField(FieldKind.LastSeen, FieldValue.Time(it))) }
        session.lastHost.nonEmpty()?.let { host ->
            val where = host + session.lastPath.nonEmpty().orEmpty()
            add(DetailField(FieldKind.LastRequest, FieldValue.Text(where), where))
        }
        session.requests?.let { add(DetailField(FieldKind.Requests, FieldValue.Number(it))) }
        add(DetailField(FieldKind.Expires, FieldValue.Time(session.expiresAt)))
        add(DetailField(FieldKind.Id, FieldValue.Text(session.id), session.id))
    }

    fun entry(entry: GateEntry): List<DetailField> = buildList {
        add(DetailField(FieldKind.Outcome, FieldValue.OutcomeValue(entry.outcomeOrDerived)))
        add(DetailField(FieldKind.When, FieldValue.Time(entry.at)))
        entry.app?.let { app ->
            add(DetailField(FieldKind.Application, FieldValue.Text(app.name)))
            AppLabel.idToShow(app.id, app.name, entry.host)?.let { add(DetailField(FieldKind.ApplicationId, FieldValue.Text(it), it)) }
        }
        add(DetailField(FieldKind.Host, FieldValue.Text(entry.host), entry.host))
        entry.path.nonEmpty()?.let { add(DetailField(FieldKind.Path, FieldValue.Text(it), it)) }
        entry.ip.nonEmpty()?.let { add(DetailField(FieldKind.Address, FieldValue.Text(it), it)) }
        entry.country.nonEmpty()?.let { add(DetailField(FieldKind.Country, FieldValue.CountryCode(it), it)) }
        entry.client.summaryText()?.let { add(DetailField(FieldKind.Client, FieldValue.Text(it), it)) }
        entry.decidedBy.nonEmpty()?.let { add(DetailField(FieldKind.DecidedBy, FieldValue.Text(it))) }
        entry.decidedAt?.let { add(DetailField(FieldKind.DecidedAt, FieldValue.Time(it))) }
        if (entry.undoable) entry.blockedUntil?.let { add(DetailField(FieldKind.BlockedUntil, FieldValue.Time(it))) }
        if (entry.undone) {
            entry.undoneAt?.let { add(DetailField(FieldKind.UndoneAt, FieldValue.Time(it))) }
            entry.undoneBy.nonEmpty()?.let { add(DetailField(FieldKind.UndoneBy, FieldValue.Text(it))) }
        }
        entry.scope?.let { add(DetailField(FieldKind.Scope, FieldValue.ScopeValue(it == "all"))) }
        entry.ttlSeconds?.takeIf { it > 0 }?.let { add(DetailField(FieldKind.Duration, FieldValue.Seconds(it))) }
        if (entry.count > 1) add(DetailField(FieldKind.Count, FieldValue.Number(entry.count)))
        (entry.requestId ?: entry.id.takeIf { entry.outcomeOrDerived != Outcome.Refused && entry.outcomeOrDerived != Outcome.Blocked })
            ?.let { add(DetailField(FieldKind.Id, FieldValue.Text(it), it)) }
    }

    private fun String?.nonEmpty(): String? = this?.takeIf { it.isNotEmpty() }
    private fun media.togi.knockknockie.api.ClientInfo?.summaryText(): String? = this?.summary?.takeIf { it.isNotEmpty() }
}
