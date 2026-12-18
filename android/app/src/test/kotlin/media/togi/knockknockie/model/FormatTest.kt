package media.togi.knockknockie.model

import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import media.togi.knockknockie.api.EntryKind
import media.togi.knockknockie.api.GateEntry

class FormatTest {
    private val zone = ZoneId.of("Europe/Warsaw")

    private fun entry(id: String, at: String) = GateEntry(id, EntryKind.Page, "h.example.com", at = Instant.parse(at))

    @Test
    fun entriesAreGroupedByLocalDayNewestFirst() {
        val days = GateFormat.groupByDay(
            listOf(
                entry("a", "2026-12-13T08:00:00Z"),
                entry("b", "2026-12-14T09:00:00Z"),
                entry("c", "2026-12-14T21:30:00Z"), // 22:30 in Warsaw, still the 14th
                entry("d", "2026-12-14T23:30:00Z"), // 00:30 on the 15th in Warsaw
            ),
            zone,
        )
        assertEquals(listOf(LocalDate.of(2026, 12, 15), LocalDate.of(2026, 12, 14), LocalDate.of(2026, 12, 13)), days.map { it.day })
        assertEquals(listOf("c", "b"), days[1].entries.map { it.id })
    }

    @Test
    fun aFlagIsMadeOfTheTwoLetters() {
        assertEquals("\uD83C\uDDF5\uD83C\uDDF1", GateFormat.flag("PL"))
        assertEquals("\uD83C\uDDF5\uD83C\uDDF1", GateFormat.flag("pl"))
        assertNull(GateFormat.flag(null))
        assertNull(GateFormat.flag("POL"))
        assertNull(GateFormat.flag("P1"))
    }

    @Test
    fun theWhereLineNeedsOnlyWhatIsKnown() {
        assertEquals("\uD83C\uDDF5\uD83C\uDDF1 198.51.100.7", GateFormat.place("198.51.100.7", "PL"))
        assertEquals("198.51.100.7", GateFormat.place("198.51.100.7", null))
        assertNull(GateFormat.place("", null))
    }

    @Test
    fun theFingerprintIsInTwoGroups() {
        assertEquals("010687e0 1558dc21", GateFormat.fingerprint("010687e01558dc21"))
        assertEquals("short", GateFormat.fingerprint("short"))
    }

    @Test
    fun timeLeftSpeaksInTheUnitThatFits() {
        val now = Instant.parse("2026-12-14T10:00:00Z")
        assertEquals(GateFormat.Remaining.Ending, GateFormat.remaining(now.plusSeconds(30), now))
        assertEquals(GateFormat.Remaining.Ending, GateFormat.remaining(now.minusSeconds(5), now))
        assertEquals(GateFormat.Remaining.Minutes(25), GateFormat.remaining(now.plusSeconds(25 * 60 + 5), now))
        assertEquals(GateFormat.Remaining.Hours(7), GateFormat.remaining(now.plusSeconds(7 * 3600 + 100), now))
        assertEquals(GateFormat.Remaining.Days(28), GateFormat.remaining(now.plusSeconds(28 * 86400 + 100), now))
    }

    @Test
    fun theNineDurationsAreTheOnesOfTheSpec() {
        assertEquals(listOf(900, 3600, 10800, 28800, 86400, 259200, 604800, 1209600, 2592000), LetInDuration.entries.map { it.seconds })
    }

    @Test
    fun aCodeThatIsNoDigitLightsNoDot() {
        assertEquals(listOf(emptyList<Int>()), CodeDots.cells("r", "x"))
        assertEquals(9, CodeDots.cells("r", "9").single().toSet().size)
        assertEquals(0, CodeDots.cells("r", "0").single().size)
    }

    @Test
    fun theApplicationIdIsShownOnlyWhenItAddsSomething() {
        assertEquals("grafana-prod", AppLabel.idToShow("grafana-prod", "Grafana", "stats.example.com"))
        assertNull(AppLabel.idToShow("stats.example.com", "stats.example.com", "stats.example.com"))
        assertNull(AppLabel.idToShow("Grafana", "Grafana", "stats.example.com"))
        assertNull(AppLabel.idToShow("stats.example.com", "Grafana", "stats.example.com"))
    }

    @Test
    fun aNameThatImpersonatesAnotherApplicationCannotHideTheIdThatIsSigned() {
        // The server calls its app "Grafana" but the id that will be signed is "admin-panel".
        assertEquals("Grafana (admin-panel)", AppLabel.text("admin-panel", "Grafana", "stats.example.com"))
        assertEquals("Grafana", AppLabel.text("stats.example.com", "Grafana", "stats.example.com"))
    }
}
