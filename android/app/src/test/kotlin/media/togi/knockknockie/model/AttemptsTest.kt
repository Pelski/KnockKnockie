package media.togi.knockknockie.model

import java.time.Instant
import media.togi.knockknockie.api.AppRef
import media.togi.knockknockie.api.ClientInfo
import media.togi.knockknockie.api.EntryKind
import media.togi.knockknockie.api.GateEntry
import org.junit.Assert.assertEquals
import org.junit.Test

class AttemptsTest {
    private val at = Instant.parse("2026-12-14T10:00:00Z")

    private fun entry(id: String, kind: EntryKind, outcome: String? = null, host: String = "stats.example.com", ip: String? = "198.51.100.7", app: AppRef? = null, path: String? = null, country: String? = null, client: ClientInfo? = null, decidedBy: String? = null) =
        GateEntry(id = id, kind = kind, host = host, path = path, ip = ip, country = country, client = client, at = at, app = app, outcome = outcome, decidedBy = decidedBy)

    private val all = listOf(
        entry("a", EntryKind.Approved, "let_in", app = AppRef("grafana", "Grafana"), decidedBy = "Pixel 9"),
        entry("b", EntryKind.Denied, "denied", host = "files.example.com"),
        entry("c", EntryKind.Expired, "expired"),
        entry("d", EntryKind.Page, "refused", ip = "203.0.113.77", country = "DE", client = ClientInfo("Firefox", "Linux")),
        entry("e", EntryKind.Other, "blocked", path = "/wp-login.php"),
        entry("f", EntryKind.Approved, "withdrawn"),
    )

    @Test
    fun byDefaultOnlyTheOnesThatWereLetInAreListed() {
        assertEquals(listOf("a"), Attempts.filter(all, AttemptsFilter.LetIn, "").map { it.id })
    }

    @Test
    fun refusedMeansRefusedByTheOwnerTurnedAwayOrBlocked() {
        assertEquals(listOf("b", "d", "e"), Attempts.filter(all, AttemptsFilter.Refused, "").map { it.id })
    }

    @Test
    fun allListsEverythingIncludingWhatExpiredOrWasTakenBack() {
        assertEquals(all.map { it.id }, Attempts.filter(all, AttemptsFilter.All, "").map { it.id })
    }

    @Test
    fun anOlderServerWithoutOutcomeIsReadFromTheKind() {
        val old = listOf(
            entry("1", EntryKind.Approved), entry("2", EntryKind.Denied), entry("3", EntryKind.Expired),
            entry("4", EntryKind.Page), entry("5", EntryKind.Other), entry("6", EntryKind.Pass),
        )
        assertEquals(
            listOf(Outcome.LetIn, Outcome.Denied, Outcome.Expired, Outcome.Refused, Outcome.Refused, Outcome.Refused),
            old.map { it.outcomeOrDerived },
        )
        assertEquals(listOf("1"), Attempts.filter(old, AttemptsFilter.LetIn, "").map { it.id })
    }

    @Test
    fun anUnknownOutcomeFallsBackToTheKind() {
        assertEquals(Outcome.LetIn, entry("x", EntryKind.Approved, "something_new").outcomeOrDerived)
    }

    @Test
    fun searchLooksAtHostApplicationAddressPathCountryClientAndDecider() {
        fun ids(query: String) = Attempts.filter(all, AttemptsFilter.All, query).map { it.id }
        assertEquals(listOf("b"), ids("FILES"))
        assertEquals(listOf("a"), ids("grafana"))
        assertEquals(listOf("d"), ids("203.0.113"))
        assertEquals(listOf("e"), ids("wp-login"))
        assertEquals(listOf("d"), ids("de"))
        assertEquals(listOf("d"), ids("firefox"))
        assertEquals(listOf("a"), ids("pixel"))
        assertEquals(emptyList<String>(), ids("nothing like this"))
        assertEquals(all.size, ids("  ").size)
    }

    @Test
    fun theSearchRespectsTheFilter() {
        assertEquals(emptyList<String>(), Attempts.filter(all, AttemptsFilter.LetIn, "files").map { it.id })
        assertEquals(listOf("b"), Attempts.filter(all, AttemptsFilter.Refused, "files").map { it.id })
    }

    @Test
    fun theCountsMatchWhatEachFilterShows() {
        assertEquals(1, Attempts.count(all, AttemptsFilter.LetIn))
        assertEquals(3, Attempts.count(all, AttemptsFilter.Refused))
        assertEquals(6, Attempts.count(all, AttemptsFilter.All))
    }

    @Test
    fun theLastKnockIsTheNewestOneThatWasDecidedNotAVisitorTurnedAway() {
        val older = entry("1", EntryKind.Approved, "let_in").copy(at = Instant.parse("2026-12-13T10:00:00Z"))
        val newer = entry("2", EntryKind.Denied, "denied").copy(at = Instant.parse("2026-12-14T13:18:00Z"))
        val turnedAway = entry("3", EntryKind.Page, "refused").copy(at = Instant.parse("2026-12-15T01:00:00Z"))
        assertEquals(Instant.parse("2026-12-14T13:18:00Z"), EmptyFacts.lastKnock(listOf(turnedAway, older, newer)))
    }

    @Test
    fun withNoKnockThereIsNoLastKnock() {
        assertEquals(null, EmptyFacts.lastKnock(emptyList()))
        assertEquals(null, EmptyFacts.lastKnock(listOf(entry("1", EntryKind.Page, "refused"), entry("2", EntryKind.Other, "blocked"))))
    }
}
