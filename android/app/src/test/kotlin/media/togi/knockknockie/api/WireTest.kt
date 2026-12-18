package media.togi.knockknockie.api

import java.time.Instant
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Test

class WireTest {
    private val state = """
        {
          "serverName": "Home",
          "device": { "name": "Pixel", "approve": true, "passHosts": ["api.example.com"] },
          "pending": [
            { "id": "r1", "challenge": "c1", "code": "47", "state": "pending", "host": "stats.example.com", "path": "/", "ip": "198.51.100.7",
              "country": "PL", "userAgent": "UA", "client": { "browser": "Safari", "system": "iOS", "device": "iPhone" },
              "createdAt": "2026-12-14T10:00:00Z", "expiresAt": "2026-12-14T10:05:00Z", "decidedAt": null, "decidedBy": null,
              "app": { "id": "grafana", "name": "Grafana" }, "scope": null },
            { "id": "broken" },
            { "id": "r2", "challenge": "c2", "code": "08", "state": "mystery", "host": "id.example.com", "ip": "", "country": null,
              "createdAt": "2026-12-14T10:01:00Z", "expiresAt": "2026-12-14T10:06:00Z", "decidedAt": "",
              "app": { "id": "id.example.com", "name": "id.example.com" }, "scope": "all" }
          ],
          "sessions": [
            { "id": "s1", "challenge": "sc", "requestId": "r0", "host": "stats.example.com", "ip": "198.51.100.7", "country": "PL",
              "client": { "browser": "Firefox" }, "createdAt": "2026-12-14T09:00:00Z", "expiresAt": "2026-12-14T17:00:00Z",
              "lastSeenAt": "2026-12-14T09:30:00Z", "lastIp": "198.51.100.8",
              "grants": [
                { "app": "*", "appName": null, "expiresAt": "2026-12-14T17:00:00Z", "requestId": "r0", "approvedBy": "010687e01558dc21" },
                { "app": "grafana", "appName": "Grafana", "expiresAt": "2026-12-14T10:30:00Z", "requestId": "r5", "approvedBy": "key:ab12cd34ef56" }
              ] }
          ],
          "entries": [
            { "id": "e1", "kind": "approved", "host": "stats.example.com", "path": "/", "ip": "198.51.100.7", "country": "PL",
              "client": {}, "count": 3, "at": "2026-12-14T09:00:00Z", "app": { "id": "grafana", "name": "Grafana" } },
            { "id": "e2", "kind": "newkind", "host": "x.example.com", "at": "2026-12-14T08:00:00Z", "future": true }
          ],
          "somethingNew": 1
        }
    """.trimIndent()

    @Test
    fun theStateOfTheSpecIsRead() {
        val read = WireJson.decodeFromString(GateState.serializer(), state)
        assertEquals("Home", read.serverName)
        assertEquals(true, read.device.approve)
        assertEquals(listOf("api.example.com"), read.device.passHosts)
        val first = read.pending.first()
        assertEquals("47", first.code)
        assertEquals(RequestState.Pending, first.state)
        assertEquals(Instant.parse("2026-12-14T10:05:00Z"), first.expiresAt)
        assertNull(first.decidedAt)
        assertEquals("Safari, iOS", first.client?.summary)
        assertEquals("Firefox", read.sessions.single().client?.summary)
        assertEquals("198.51.100.8", read.sessions.single().lastIp)
        assertEquals(3, read.entries.first().count)
    }

    @Test
    fun aRequestCarriesItsApplicationAndTheScopeOnceDecided() {
        val read = WireJson.decodeFromString(GateState.serializer(), state)
        assertEquals(AppRef("grafana", "Grafana"), read.pending.first().app)
        assertNull(read.pending.first().scope)
        assertEquals("all", read.pending.last().scope)
        assertEquals(AppRef("grafana", "Grafana"), read.entries.first().app)
    }

    @Test
    fun aSessionListsItsGrantsWithEverythingHavingNoName() {
        val session = WireJson.decodeFromString(GateState.serializer(), state).sessions.single()
        assertEquals(listOf("*", "grafana"), session.grants.map { it.app })
        assertEquals(true, session.grants[0].isEverything)
        assertNull(session.grants[0].appName)
        assertEquals("Grafana", session.grants[1].appName)
        assertEquals(Instant.parse("2026-12-14T10:30:00Z"), session.grants[1].expiresAt)
        assertEquals("key:ab12cd34ef56", session.grants[1].approvedBy)
        assertEquals("r5", session.grants[1].requestId)
    }

    @Test
    fun aRequestWithoutAnApplicationIsDroppedBecauseTheServerAlwaysSendsOne() {
        val json = state.replace(""""app": { "id": "grafana", "name": "Grafana" }, "scope": null""", """"scope": null""")
        assertEquals(listOf("r2"), WireJson.decodeFromString(GateState.serializer(), json).pending.map { it.id })
    }

    @Test
    fun theEndingBodyForOneGrantCarriesTheSessionAndTheAppId() {
        val grant = Json.parseToJsonElement(WireJson.encodeToString(EndingBody.serializer(), EndingBody(sessionId = "s1", appId = "grafana", signature = "sig"))).jsonObject
        assertEquals(setOf("sessionId", "appId", "signature"), grant.keys)
        val everything = Json.parseToJsonElement(WireJson.encodeToString(EndingBody.serializer(), EndingBody(sessionId = "s1", appId = "*", signature = "sig"))).jsonObject
        assertEquals("*", everything["appId"]!!.toString().trim('"'))
    }

    @Test
    fun anElementTheAppCannotReadIsDroppedNotFatal() {
        val read = WireJson.decodeFromString(GateState.serializer(), state)
        assertEquals(listOf("r1", "r2"), read.pending.map { it.id })
    }

    @Test
    fun anUnknownStateOrKindReadsAsTheCautiousOne() {
        val read = WireJson.decodeFromString(GateState.serializer(), state)
        assertEquals(RequestState.Expired, read.pending.last().state)
        assertEquals(EntryKind.Other, read.entries.last().kind)
        assertNull(read.pending.last().decidedAt)
    }

    @Test
    fun theClientSummaryUsesTheDeviceWhenThereIsNoSystem() {
        assertEquals("Safari, iPhone", ClientInfo("Safari", null, "iPhone").summary)
        assertEquals("", ClientInfo().summary)
    }

    @Test
    fun theDecisionBodyHasExactlyTheFieldsOfTheSpec() {
        val json = WireJson.encodeToString(DecisionBody.serializer(), DecisionBody("r1", "approve", 3600, "all", "sig"))
        assertEquals(setOf("requestId", "decision", "ttlSeconds", "scope", "signature"), Json.parseToJsonElement(json).jsonObject.keys)
    }

    @Test
    fun theEndingBodyOmitsWhatItDoesNotUse() {
        val one = Json.parseToJsonElement(WireJson.encodeToString(EndingBody.serializer(), EndingBody(sessionId = "s1", signature = "sig"))).jsonObject
        assertEquals(setOf("sessionId", "signature"), one.keys)
        val all = Json.parseToJsonElement(WireJson.encodeToString(EndingBody.serializer(), EndingBody(all = true, timestamp = 1765740000, signature = "sig"))).jsonObject
        assertEquals(setOf("all", "timestamp", "signature"), all.keys)
        assertFalse("sessionId" in all)
    }

    @Test
    fun thePairBodyHasExactlyTheFieldsOfTheSpec() {
        val json = WireJson.encodeToString(PairBody.serializer(), PairBody("t", "Pixel", "android", "pk", "proof"))
        assertEquals(setOf("token", "name", "platform", "publicKey", "proof"), Json.parseToJsonElement(json).jsonObject.keys)
    }

    @Test
    fun thePushBodyOmitsTheEnvironmentForFcm() {
        val json = WireJson.encodeToString(PushBody.serializer(), PushBody("fcm", "token"))
        assertEquals(setOf("provider", "token"), Json.parseToJsonElement(json).jsonObject.keys)
    }

    @Test
    fun theOptionalFieldsOfThisRoundAreReadWhenTheServerSendsThem() {
        val json = """
            {"pending":[{"id":"r1","challenge":"c","code":"47","state":"pending","host":"h.example.com","createdAt":"2026-12-14T10:00:00Z","expiresAt":"2026-12-14T10:05:00Z",
              "app":{"id":"h.example.com","name":"h.example.com"},"attemptsFromAddress":3,"letInBefore":true}],
             "sessions":[{"id":"s1","challenge":"c","host":"h.example.com","createdAt":"2026-12-14T09:00:00Z","expiresAt":"2026-12-14T17:00:00Z",
              "lastHost":"h.example.com","lastPath":"/d/1","requests":218,"approvedBy":"Pixel 9",
              "grants":[{"app":"*","appName":null,"expiresAt":"2026-12-14T17:00:00Z","approvedBy":"010687e01558dc21","approvedByName":"Pixel 9"}]}],
             "entries":[{"id":"e1","kind":"approved","host":"h.example.com","at":"2026-12-14T09:00:00Z","outcome":"let_in","decidedBy":"Pixel 9",
              "decidedAt":"2026-12-14T09:00:20Z","ttlSeconds":28800,"scope":"all","requestId":"e1"}]}
        """.trimIndent()
        val read = WireJson.decodeFromString(GateState.serializer(), json)
        assertEquals(3, read.pending.single().attemptsFromAddress)
        assertEquals(true, read.pending.single().letInBefore)
        val session = read.sessions.single()
        assertEquals("/d/1", session.lastPath)
        assertEquals(218, session.requests)
        assertEquals("Pixel 9", session.approvedBy)
        assertEquals("Pixel 9", session.grants.single().approvedByName)
        val entry = read.entries.single()
        assertEquals("let_in", entry.outcome)
        assertEquals(28_800L, entry.ttlSeconds)
        assertEquals(Instant.parse("2026-12-14T09:00:20Z"), entry.decidedAt)
        assertEquals("all", entry.scope)
    }

    @Test
    fun aRefusalThatCanBeTakenBackAndTheBlockedAddressesAreRead() {
        val json = """
            {"entries":[
              {"id":"e1","kind":"denied","host":"h.example.com","at":"2026-12-14T09:00:00Z","outcome":"denied","requestId":"r1",
               "undoable":true,"blockedUntil":"2026-12-14T09:30:00Z","challenge":"ch1"},
              {"id":"e2","kind":"denied","host":"h.example.com","at":"2026-12-14T08:00:00Z","outcome":"denied","requestId":"r0",
               "undone":true,"undoneAt":"2026-12-14T08:05:00Z","undoneBy":"Pixel 9"}],
             "blocked":[{"requestId":"r1","challenge":"ch1","ip":"198.51.100.7","country":"PL","host":"h.example.com","path":"/",
               "client":{"browser":"Safari"},"app":{"id":"grafana","name":"Grafana"},"since":"2026-12-14T09:00:00Z","until":"2026-12-14T09:30:00Z"},{"nonsense":1}]}
        """.trimIndent()
        val read = WireJson.decodeFromString(GateState.serializer(), json)
        val open = read.entries.first()
        assertEquals(true, open.undoable)
        assertEquals(Instant.parse("2026-12-14T09:30:00Z"), open.blockedUntil)
        assertEquals("ch1", open.challenge)
        assertFalse(open.undone)
        val taken = read.entries.last()
        assertEquals(true, taken.undone)
        assertEquals("Pixel 9", taken.undoneBy)
        assertEquals(Instant.parse("2026-12-14T08:05:00Z"), taken.undoneAt)
        // a blocked address that cannot be read is dropped, the others stay
        val blocked = read.blocked.single()
        assertEquals("r1", blocked.requestId)
        assertEquals("198.51.100.7", blocked.ip)
        assertEquals(Instant.parse("2026-12-14T09:30:00Z"), blocked.until)
    }

    @Test
    fun anOlderServerWithoutTheNewFieldsStillDecodes() {
        assertEquals(emptyList<BlockedAddress>(), WireJson.decodeFromString(GateState.serializer(), state).blocked)
        assertFalse(WireJson.decodeFromString(GateState.serializer(), state).entries.first().undoable)
        val read = WireJson.decodeFromString(GateState.serializer(), state)
        assertNull(read.pending.first().attemptsFromAddress)
        assertNull(read.pending.first().letInBefore)
        assertNull(read.sessions.single().lastHost)
        assertNull(read.sessions.single().requests)
        assertNull(read.entries.first().outcome)
        assertNull(read.entries.first().decidedBy)
        assertNull(read.entries.first().ttlSeconds)
    }
}
