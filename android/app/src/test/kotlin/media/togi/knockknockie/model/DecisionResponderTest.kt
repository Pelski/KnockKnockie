package media.togi.knockknockie.model

import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import media.togi.knockknockie.api.ApprovalScope
import media.togi.knockknockie.api.TransportError
import media.togi.knockknockie.crypto.Messages
import media.togi.knockknockie.crypto.Verify

class DecisionResponderTest {
    private val a = server(id = "a", url = "https://a.example.com", deviceId = "dev-a")
    private val b = server(id = "b", url = "https://b.example.com", deviceId = "dev-b")

    private fun payload(
        deviceId: String? = null,
        server: String? = null,
        host: String? = "stats.example.com",
        ip: String? = "198.51.100.7",
        code: String? = "47",
        appId: String? = "grafana",
    ) = KnockPayload.parse(
        buildMap {
            put("requestId", "r1")
            appId?.let { put("appId", it) }
            put("appName", "Grafana")
            put("challenge", "challenge-r1")
            code?.let { put("code", it) }
            host?.let { put("host", it) }
            ip?.let { put("ip", it) }
            put("expiresAt", "2026-12-14T10:05:00Z")
            deviceId?.let { put("deviceId", it) }
            server?.let { put("server", it) }
        },
    )!!

    private fun env(vararg servers: media.togi.knockknockie.data.PairedServer): FakeEnv {
        val env = FakeEnv(store = FakeStore(servers.toList()))
        servers.forEach { env.keys.create(it.keyAlias) }
        servers.forEach { env.apis[it.id] = FakeApi().apply { state = state.copy(pending = listOf(request())) } }
        return env
    }

    private fun responder(env: FakeEnv) = DecisionResponder(env.store, env.keys, env::api, env::nowSeconds)

    @Test
    fun letInFromTheNotificationIsAnHourSignedWithTheKeyOfTheServer() = runTest {
        val env = env(a)
        val result = responder(env).respond(payload(), approve = true)
        assertEquals(Responded.Done(a), result)
        val body = env.apis["a"]!!.decisions.single()
        assertEquals(3600, body.ttlSeconds)
        val message = Messages.decision("r1", "challenge-r1", true, 3600, ApprovalScope.App, "grafana", "stats.example.com", "198.51.100.7", "47")
        assertTrue(Verify.signature(body.signature, message, env.keys.keys.getValue(a.keyAlias).publicKey))
    }

    @Test
    fun letInFromTheNotificationIsForThisApplicationOnlyNeverEverything() = runTest {
        val env = env(a)
        responder(env).respond(payload(appId = "files"), approve = true)
        val body = env.apis["a"]!!.decisions.single()
        assertEquals("app", body.scope)
        val message = Messages.decision("r1", "challenge-r1", true, 3600, ApprovalScope.App, "files", "stats.example.com", "198.51.100.7", "47")
        assertTrue(Verify.signature(body.signature, message, env.keys.keys.getValue(a.keyAlias).publicKey))
    }

    @Test
    fun refuseFromTheNotificationIsSignedWithTtlZero() = runTest {
        val env = env(a)
        responder(env).respond(payload(), approve = false)
        val body = env.apis["a"]!!.decisions.single()
        assertEquals("deny", body.decision)
        assertEquals(0, body.ttlSeconds)
    }

    @Test
    fun theDeviceIdPicksTheServerAmongSeveral() = runTest {
        val env = env(a, b)
        val result = responder(env).respond(payload(deviceId = "dev-b"), approve = true)
        assertEquals(Responded.Done(b), result)
        assertTrue(env.apis["a"]!!.decisions.isEmpty())
    }

    @Test
    fun withoutADeviceIdOnlyASingleServerCanBeMeant() = runTest {
        val env = env(a)
        assertEquals(Responded.Done(a), responder(env).respond(payload(), approve = true))
    }

    @Test
    fun aPushThatCannotBePinnedToOneServerIsSignedAndPostedNowhere() = runTest {
        val env = env(a, b)
        // No device id among several servers, and a device id nobody has: neither may reach any server.
        for (unpinned in listOf(payload(), payload(deviceId = "dev-unknown"))) {
            assertEquals(Responded.Failed(GateFailure.UnknownRequest), responder(env).respond(unpinned, approve = true))
        }
        assertTrue(env.apis.values.all { it.decisions.isEmpty() })
    }

    @Test
    fun anUnknownDeviceIdIsNotRescuedByASingleServer() = runTest {
        val env = env(a)
        assertEquals(Responded.Failed(GateFailure.UnknownRequest), responder(env).respond(payload(deviceId = "dev-other"), approve = true))
        assertTrue(env.apis["a"]!!.decisions.isEmpty())
    }

    @Test
    fun aPushNamingAnotherServerAddressThanTheOneItsDeviceIdPointsToIsRefused() = runTest {
        val env = env(a, b)
        assertEquals(
            Responded.Failed(GateFailure.UnknownRequest),
            responder(env).respond(payload(deviceId = "dev-a", server = "https://b.example.com"), approve = true),
        )
        assertEquals(Responded.Done(a), responder(env).respond(payload(deviceId = "dev-a", server = "https://a.example.com/"), approve = true))
    }

    @Test
    fun aServerThatCannotAnswerLeavesTheOthersAlone() = runTest {
        val env = env(a, b)
        env.apis["a"]!!.decideFailure = TransportError(java.io.IOException("down"))
        val result = responder(env).respond(payload(deviceId = "dev-a"), approve = true)
        assertEquals(Responded.Failed(GateFailure.Offline), result)
        assertTrue(env.apis["b"]!!.decisions.isEmpty())
    }

    @Test
    fun aDecisionThatSomebodyElseMadeFirstIsReportedAsSuch() = runTest {
        val env = env(a)
        env.apis["a"]!!.decideFailure = apiError(409, "already_decided")
        assertEquals(Responded.Failed(GateFailure.AlreadyDecided), responder(env).respond(payload(), approve = true))
    }

    @Test
    fun withoutWhatTheDecisionIsSignedOverTheAppMustBeOpened() = runTest {
        val env = env(a)
        for (incomplete in listOf(payload(host = null), payload(ip = null), payload(code = null), payload(appId = null))) {
            assertEquals(Responded.Failed(GateFailure.NeedsApp), responder(env).respond(incomplete, approve = true))
        }
        assertTrue(env.apis["a"]!!.decisions.isEmpty())
    }

    @Test
    fun anEmptyAddressIsASignableAddress() = runTest {
        val env = env(a)
        assertEquals(Responded.Done(a), responder(env).respond(payload(ip = ""), approve = false))
    }

    @Test
    fun aPhoneThatMayNotApproveDoesNotSignAnApproval() = runTest {
        val viewer = server(id = "v", approve = false)
        val env = env(viewer)
        assertEquals(Responded.Failed(GateFailure.NotApprover), responder(env).respond(payload(), approve = true))
        assertTrue(env.apis["v"]!!.decisions.isEmpty())
    }

    @Test
    fun aMissingKeyIsToldAndNothingIsSent() = runTest {
        val env = env(a)
        env.keys.delete(a.keyAlias)
        assertEquals(Responded.Failed(GateFailure.NoKey), responder(env).respond(payload(), approve = true))
    }

    @Test
    fun withNoPairedServerThereIsNothingToAnswer() = runTest {
        assertEquals(Responded.Failed(GateFailure.UnknownRequest), responder(FakeEnv()).respond(payload(), approve = true))
    }

    @Test
    fun thePushDataOfTheServerIsParsed() {
        val parsed = KnockPayload.parse(
            mapOf(
                "requestId" to "r1", "challenge" to "c", "code" to "47", "host" to "h.example.com", "ip" to "198.51.100.7",
                "expiresAt" to "2026-12-14T10:05:00Z", "deviceId" to "d", "server" to "https://knock.example.com",
                "title" to "Someone is knocking: h.example.com", "body" to "Code 47", "appId" to "grafana", "appName" to "Grafana",
            ),
        )!!
        assertEquals("d", parsed.deviceId)
        assertEquals("Code 47", parsed.body)
        assertEquals("grafana", parsed.appId)
        assertEquals("Grafana", parsed.appName)
        assertTrue(parsed.canDecide)
        assertEquals(null, KnockPayload.parse(mapOf("challenge" to "c")))
        assertEquals(null, KnockPayload.parse(mapOf("requestId" to "r", "challenge" to "")))
    }
}
