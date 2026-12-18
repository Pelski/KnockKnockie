package media.togi.knockknockie.model

import java.util.Locale
import media.togi.knockknockie.api.EntryKind
import media.togi.knockknockie.api.GateEntry

/** What became of an attempt, in plain words. */
enum class Outcome(val wire: String) {
    LetIn("let_in"),
    Denied("denied"),
    Expired("expired"),
    Withdrawn("withdrawn"),

    /** A visitor was turned away without a knock (landing page, failed pass). */
    Refused("refused"),

    /** A block rule turned the request away. */
    Blocked("blocked"),
}

/** The server's `outcome`, or, from an older server that does not send it, what `kind` says. */
val GateEntry.outcomeOrDerived: Outcome
    get() = Outcome.entries.firstOrNull { it.wire == outcome } ?: when (kind) {
        EntryKind.Approved -> Outcome.LetIn
        EntryKind.Denied -> Outcome.Denied
        EntryKind.Expired -> Outcome.Expired
        EntryKind.Page, EntryKind.Other, EntryKind.Pass -> Outcome.Refused
    }

/** Which attempts the history sheet lists. */
enum class AttemptsFilter {
    /** The default: only the ones that were let in. */
    LetIn,

    /** Turned away: refused by the owner, by a rule, or without a knock. */
    Refused,
    All,
}

object Attempts {
    fun matches(entry: GateEntry, filter: AttemptsFilter): Boolean = when (filter) {
        AttemptsFilter.All -> true
        AttemptsFilter.LetIn -> entry.outcomeOrDerived == Outcome.LetIn
        AttemptsFilter.Refused -> entry.outcomeOrDerived.let { it == Outcome.Denied || it == Outcome.Refused || it == Outcome.Blocked }
    }

    /** The entries that pass [filter] and whose host, application, path, address, country, client or decider contain [query]. */
    fun filter(entries: List<GateEntry>, filter: AttemptsFilter, query: String): List<GateEntry> {
        val needle = query.trim().lowercase(Locale.ROOT)
        return entries.filter { matches(it, filter) && (needle.isEmpty() || haystack(it).any { text -> needle in text }) }
    }

    private fun haystack(entry: GateEntry): List<String> = listOfNotNull(
        entry.host, entry.app?.name, entry.app?.id, entry.path, entry.ip, entry.country,
        entry.client?.browser, entry.client?.system, entry.client?.device, entry.decidedBy,
    ).map { it.lowercase(Locale.ROOT) }

    /** How many entries each filter would show (for the count in the sheet's header and on the chips). */
    fun count(entries: List<GateEntry>, filter: AttemptsFilter): Int = entries.count { matches(it, filter) }
}

/** The small facts that make the empty home screen feel alive; each is absent when the server did not send what it needs. */
object EmptyFacts {
    /** When somebody last knocked: the newest attempt that was a knock (decided, expired or taken back), not a refused visitor. */
    fun lastKnock(entries: List<GateEntry>): java.time.Instant? =
        entries.filter { it.outcomeOrDerived.let { o -> o == Outcome.LetIn || o == Outcome.Denied || o == Outcome.Expired || o == Outcome.Withdrawn } }
            .maxOfOrNull { it.at }
}
