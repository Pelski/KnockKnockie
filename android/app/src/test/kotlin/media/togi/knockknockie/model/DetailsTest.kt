package media.togi.knockknockie.model

import java.time.Instant
import media.togi.knockknockie.api.AppRef
import media.togi.knockknockie.api.ClientInfo
import media.togi.knockknockie.api.EntryKind
import media.togi.knockknockie.api.GateEntry
import media.togi.knockknockie.api.Grant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class DetailsTest {
    private fun kinds(fields: List<DetailField>) = fields.map { it.kind }
    private fun value(fields: List<DetailField>, kind: FieldKind) = fields.first { it.kind == kind }.value

    @Test
    fun aBoundSessionShowsOneBindingRowAndAnUnboundOneNone() {
        assertFalse(FieldKind.Binding in kinds(Details.session(session())))
        assertEquals(FieldValue.Bound(true, "198.51.100.7"), value(Details.session(session().copy(bind = "address", bindIp = "198.51.100.7")), FieldKind.Binding))
        assertEquals(FieldValue.Bound(false, "198.51.100.0/24"), value(Details.session(session().copy(bind = "network", bindIp = "198.51.100.7")), FieldKind.Binding))
        assertEquals(FieldValue.Bound(false, "2001:db8:1:2::/64"), value(Details.session(session().copy(bind = "network", bindIp = "2001:db8:1:2:aaaa:bbbb:cccc:dddd")), FieldKind.Binding))
        assertEquals("2001:db8:0:0::/64", Details.network("2001:db8::1"))
        assertFalse(FieldKind.Binding in kinds(Details.session(session().copy(bind = "network", bindIp = null))))
    }

    @Test
    fun aKnockFromAnOlderServerShowsOnlyWhatItSent() {
        val fields = Details.knock(request(ip = null).copy(path = null, country = null))
        assertEquals(setOf(FieldKind.Code, FieldKind.Application, FieldKind.Host, FieldKind.Created, FieldKind.Expires, FieldKind.Id), kinds(fields).toSet())
        assertFalse(FieldKind.Attempts in kinds(fields))
        assertFalse(FieldKind.LetInBefore in kinds(fields))
    }

    @Test
    fun aKnockShowsEverythingTheServerKnows() {
        val knock = request(app = AppRef("grafana-prod", "Grafana")).copy(
            path = "/d/abc", country = "PL", client = ClientInfo("Safari", "iOS", "iPhone"), userAgent = "Mozilla/5.0",
            attemptsFromAddress = 3, letInBefore = true,
        )
        val fields = Details.knock(knock)
        assertEquals(FieldValue.Text("grafana-prod"), value(fields, FieldKind.ApplicationId))
        assertEquals(FieldValue.Text("/d/abc"), value(fields, FieldKind.Path))
        assertEquals(FieldValue.CountryCode("PL"), value(fields, FieldKind.Country))
        assertEquals(FieldValue.Text("Safari, iOS"), value(fields, FieldKind.Client))
        assertEquals(FieldValue.Text("Mozilla/5.0"), value(fields, FieldKind.UserAgent))
        assertEquals(FieldValue.Number(3), value(fields, FieldKind.Attempts))
        assertEquals(FieldValue.Flag(true), value(fields, FieldKind.LetInBefore))
    }

    @Test
    fun theApplicationIdIsOnlyThereWhenItAddsSomething() {
        assertFalse(FieldKind.ApplicationId in kinds(Details.knock(request())))
    }

    @Test
    fun valuesThatCanBeCopiedCarryTheirText() {
        val fields = Details.knock(request())
        assertEquals("198.51.100.7", fields.first { it.kind == FieldKind.Address }.copy)
        assertEquals("47", fields.first { it.kind == FieldKind.Code }.copy)
        assertEquals(null, fields.first { it.kind == FieldKind.Created }.copy)
    }

    @Test
    fun aSessionShowsWhereItWasLastAndHowOftenAndWhoApprovedIt() {
        val s = session().copy(lastHost = "stats.example.com", lastPath = "/d/abc", requests = 218, approvedBy = "Pixel 9", lastIp = "198.51.100.8", country = "PL")
        val fields = Details.session(s)
        assertEquals(FieldValue.Text("stats.example.com/d/abc"), value(fields, FieldKind.LastRequest))
        assertEquals(FieldValue.Number(218), value(fields, FieldKind.Requests))
        assertEquals(FieldValue.Text("Pixel 9"), value(fields, FieldKind.ApprovedBy))
        assertEquals(FieldValue.Text("198.51.100.8"), value(fields, FieldKind.LastAddress))
        assertTrue(FieldKind.Expires in kinds(fields))
    }

    @Test
    fun aSessionFromAnOlderServerHasNoLastRequestOrCounts() {
        val fields = Details.session(session())
        assertFalse(FieldKind.LastRequest in kinds(fields))
        assertFalse(FieldKind.Requests in kinds(fields))
        assertFalse(FieldKind.ApprovedBy in kinds(fields))
        assertFalse(FieldKind.LastAddress in kinds(fields))
    }

    @Test
    fun anAttemptShowsOutcomeDeciderScopeAndForHowLongOnlyForLetIn() {
        val letIn = GateEntry(
            id = "e1", kind = EntryKind.Approved, host = "stats.example.com", ip = "198.51.100.7", at = T0, app = AppRef("grafana", "Grafana"),
            outcome = "let_in", decidedBy = "Pixel 9", decidedAt = T0.plusSeconds(20), ttlSeconds = 28_800, scope = "all", requestId = "e1",
        )
        val fields = Details.entry(letIn)
        assertEquals(FieldValue.OutcomeValue(Outcome.LetIn), value(fields, FieldKind.Outcome))
        assertEquals(FieldValue.Seconds(28_800), value(fields, FieldKind.Duration))
        assertEquals(FieldValue.ScopeValue(true), value(fields, FieldKind.Scope))
        assertEquals(FieldValue.Text("Pixel 9"), value(fields, FieldKind.DecidedBy))

        val refused = GateEntry(id = "e2", kind = EntryKind.Page, host = "id.example.com", at = T0, count = 3, outcome = "refused")
        val fields2 = Details.entry(refused)
        assertFalse(FieldKind.Duration in kinds(fields2))
        assertEquals(FieldValue.Number(3), value(fields2, FieldKind.Count))
        assertFalse(FieldKind.Id in kinds(fields2))
    }

    @Test
    fun grantsKeepTheirOwnNames() {
        val g = Grant("grafana", "Grafana", Instant.parse("2026-12-14T11:00:00Z"), "r", "010687e01558dc21", approvedByName = "Pixel 9")
        assertEquals("Pixel 9", g.approvedByName)
    }

    @Test
    fun aRefusalThatCanBeTakenBackShowsUntilWhenAndOnceTakenBackWhoDidIt() {
        val refused = GateEntry(id = "r1", kind = media.togi.knockknockie.api.EntryKind.Denied, host = "h.example.com", at = T0, outcome = "denied", requestId = "r1")
        val open = refused.copy(undoable = true, blockedUntil = T0.plusSeconds(1800), challenge = "c")
        assertEquals(FieldValue.Time(T0.plusSeconds(1800)), value(Details.entry(open), FieldKind.BlockedUntil))
        assertFalse(FieldKind.UndoneAt in kinds(Details.entry(open)))
        val taken = refused.copy(undone = true, undoneAt = T0.plusSeconds(60), undoneBy = "Pixel 9")
        val fields = Details.entry(taken)
        assertEquals(FieldValue.Time(T0.plusSeconds(60)), value(fields, FieldKind.UndoneAt))
        assertEquals(FieldValue.Text("Pixel 9"), value(fields, FieldKind.UndoneBy))
        assertFalse(FieldKind.BlockedUntil in kinds(fields))
    }
}
