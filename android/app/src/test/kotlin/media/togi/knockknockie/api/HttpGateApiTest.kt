package media.togi.knockknockie.api

import com.sun.net.httpserver.HttpExchange
import com.sun.net.httpserver.HttpServer
import java.net.InetAddress
import java.net.InetSocketAddress
import java.time.ZoneOffset
import java.time.ZonedDateTime
import java.time.format.DateTimeFormatter
import java.util.concurrent.CopyOnWriteArrayList
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test
import media.togi.knockknockie.crypto.Messages
import media.togi.knockknockie.crypto.SoftwareKey
import media.togi.knockknockie.crypto.Verify
import media.togi.knockknockie.crypto.keyId

/** The signed client against a real local HTTP server that checks the signature the way the real server does. */
class HttpGateApiTest {
    private data class Seen(val method: String, val path: String, val body: ByteArray, val auth: String?)

    private val key = SoftwareKey.generate()
    private val seen = CopyOnWriteArrayList<Seen>()
    private lateinit var server: HttpServer
    private lateinit var base: String
    private var handler: (HttpExchange, Seen) -> Unit = { exchange, _ -> reply(exchange, 200, "{}") }

    private fun reply(exchange: HttpExchange, status: Int, body: String, headers: Map<String, String> = emptyMap()) {
        val bytes = body.toByteArray()
        headers.forEach { (k, v) -> exchange.responseHeaders.add(k, v) }
        exchange.responseHeaders.add("Content-Type", "application/json")
        exchange.sendResponseHeaders(status, if (bytes.isEmpty()) -1 else bytes.size.toLong())
        if (bytes.isNotEmpty()) exchange.responseBody.use { it.write(bytes) } else exchange.close()
    }

    @Before
    fun start() {
        server = HttpServer.create(InetSocketAddress(InetAddress.getLoopbackAddress(), 0), 0)
        server.createContext("/") { exchange ->
            val record = Seen(
                exchange.requestMethod,
                exchange.requestURI.rawPath + (exchange.requestURI.rawQuery?.let { "?$it" } ?: ""),
                exchange.requestBody.readBytes(),
                exchange.requestHeaders.getFirst("X-KK-Auth"),
            )
            seen += record
            handler(exchange, record)
        }
        server.start()
        base = "http://127.0.0.1:${server.address.port}"
    }

    @After
    fun stop() = server.stop(0)

    /** The server's check: the header's fields, the signature over the canonical string of what was actually received. */
    private fun assertSigned(call: Seen, nowSeconds: Long = System.currentTimeMillis() / 1000) {
        val fields = call.auth!!.split(".")
        assertEquals(5, fields.size)
        assertEquals("v1", fields[0])
        assertEquals(key.keyId, fields[1])
        assertTrue(Math.abs(fields[2].toLong() - nowSeconds) <= 5)
        val message = Messages.api(fields[1], fields[2].toLong(), fields[3], call.method, call.path, call.body)
        assertTrue("signature over $message", Verify.signature(fields[4], message, key.publicKey))
    }

    @Test
    fun stateIsASignedGetWithAFreshNonceEveryTime() = runBlocking {
        handler = { exchange, _ -> reply(exchange, 200, """{"serverName":"Home","device":{"name":"P","approve":true},"pending":[],"sessions":[],"entries":[]}""") }
        val api = HttpGateApi(base, key)
        val state = api.state()
        api.state()
        assertEquals("Home", state.serverName)
        assertEquals(2, seen.size)
        seen.forEach { assertEquals("GET", it.method); assertEquals("/v1/state", it.path); assertSigned(it) }
        assertNotEquals(seen[0].auth!!.split(".")[3], seen[1].auth!!.split(".")[3])
        assertEquals(22, seen[0].auth!!.split(".")[3].length) // 16 random bytes, base64url without padding
    }

    @Test
    fun anApprovalAnswerCarriesTheDurationTheServerGave() = runBlocking {
        handler = { exchange, _ ->
            reply(
                exchange, 200,
                """{"request":{"id":"r1","challenge":"c","code":"47","state":"approved","host":"h.example.com","app":{"id":"h.example.com","name":"h.example.com"},"scope":"app","createdAt":"2026-12-14T10:00:00Z","expiresAt":"2026-12-14T10:05:00Z"},"ttlSeconds":300}""",
            )
        }
        val answer = HttpGateApi(base, key).decide(DecisionBody("r1", "approve", 60, "app", "sig"))
        assertEquals(300, answer.ttlSeconds)
        assertEquals(RequestState.Approved, answer.request.state)
    }

    @Test
    fun aDecisionIsPostedWithTheBodyHashedIntoTheSignature() = runBlocking {
        handler = { exchange, _ ->
            reply(
                exchange, 200,
                """{"request":{"id":"r1","challenge":"c","code":"47","state":"approved","host":"h.example.com","app":{"id":"h.example.com","name":"h.example.com"},"scope":"app","createdAt":"2026-12-14T10:00:00Z","expiresAt":"2026-12-14T10:05:00Z"}}""",
            )
        }
        val answer = HttpGateApi(base, key).decide(DecisionBody("r1", "approve", 3600, "app", "sig"))
        assertNull(answer.ttlSeconds)
        val decided = answer.request
        assertEquals(RequestState.Approved, decided.state)
        assertEquals("app", decided.scope)
        assertEquals("h.example.com", decided.app.id)
        val call = seen.single()
        assertEquals("POST", call.method)
        assertEquals("/v1/decisions", call.path)
        assertEquals("""{"requestId":"r1","decision":"approve","ttlSeconds":3600,"scope":"app","signature":"sig"}""", call.body.decodeToString())
        assertSigned(call)
    }

    @Test
    fun endingsPushAndUnpairingUseTheirVerbsAndPaths() = runBlocking {
        handler = { exchange, _ -> reply(exchange, 200, if (exchange.requestURI.path == "/v1/endings") """{"sessions":[]}""" else "{}") }
        val api = HttpGateApi(base, key)
        assertEquals(emptyList<GateSession>(), api.end(EndingBody(all = true, timestamp = 1765740000, signature = "s")))
        api.putPush("fcm", "token-1")
        api.deletePush()
        api.deleteDevice()
        assertEquals(
            listOf("POST /v1/endings", "PUT /v1/push", "DELETE /v1/push", "DELETE /v1/device"),
            seen.map { "${it.method} ${it.path}" },
        )
        assertEquals("""{"provider":"fcm","token":"token-1"}""", seen[1].body.decodeToString())
        seen.forEach { assertSigned(it) }
    }

    @Test
    fun anErrorAnswerBecomesAnApiErrorWithItsCode() = runBlocking {
        handler = { exchange, _ -> reply(exchange, 409, """{"error":"already_decided"}""") }
        try {
            HttpGateApi(base, key).decide(DecisionBody("r1", "approve", 3600, "app", "sig"))
            fail()
        } catch (e: ApiError) {
            assertEquals(409, e.status)
            assertEquals("already_decided", e.code)
        }
    }

    @Test
    fun anAnswerThatIsNotJsonIsABadAnswer() = runBlocking {
        handler = { exchange, _ -> reply(exchange, 200, "<html>") }
        try {
            HttpGateApi(base, key).state()
            fail()
        } catch (_: BadAnswer) {
        }
    }

    @Test
    fun aServerThatIsNotThereIsATransportError() = runBlocking {
        val port = server.address.port
        server.stop(0)
        try {
            HttpGateApi("http://127.0.0.1:$port", key).state()
            fail()
        } catch (_: TransportError) {
        }
    }

    @Test
    fun aClockThatIsOffIsCorrectedFromTheDateHeaderAndTheCallRepeatedOnce() = runBlocking {
        val serverNow = ZonedDateTime.now(ZoneOffset.UTC)
        val date = DateTimeFormatter.RFC_1123_DATE_TIME.format(serverNow)
        handler = { exchange, call ->
            val stamp = call.auth!!.split(".")[2].toLong()
            if (Math.abs(stamp - serverNow.toEpochSecond()) > 60) reply(exchange, 401, """{"error":"unauthorized"}""", mapOf("Date" to date))
            else reply(exchange, 200, """{"serverName":"Home"}""", mapOf("Date" to date))
        }
        // A phone whose clock is ten minutes slow.
        val api = HttpGateApi(base, key, nowMillis = { System.currentTimeMillis() - 600_000 })
        assertEquals("Home", api.state().serverName)
        assertEquals(2, seen.size)
        assertSigned(seen[1])
    }

    @Test
    fun aGenuine401IsNotRepeated() = runBlocking {
        handler = { exchange, _ -> reply(exchange, 401, """{"error":"unauthorized"}""", mapOf("Date" to DateTimeFormatter.RFC_1123_DATE_TIME.format(ZonedDateTime.now(ZoneOffset.UTC)))) }
        try {
            HttpGateApi(base, key).state()
            fail()
        } catch (e: ApiError) {
            assertEquals(401, e.status)
        }
        assertEquals(1, seen.size)
    }

    @Test
    fun theEventStreamIsSignedAndReportsConnectionAndChanges() = runBlocking {
        handler = { exchange, _ ->
            exchange.responseHeaders.add("Content-Type", "text/event-stream")
            exchange.sendResponseHeaders(200, 0)
            exchange.responseBody.use {
                it.write(": connected\n\nevent: change\ndata: {}\n\n: \n\nevent: change\ndata: {}\n\n".toByteArray())
            }
        }
        val events = HttpGateApi(base, key).events().toList()
        assertEquals(listOf(StreamEvent.Connected, StreamEvent.Change, StreamEvent.Change), events)
        assertEquals("/v1/events", seen.single().path)
        assertSigned(seen.single())
    }

    @Test
    fun anEventStreamRefusedWith401Fails() = runBlocking {
        handler = { exchange, _ -> reply(exchange, 401, """{"error":"unauthorized"}""") }
        try {
            HttpGateApi(base, key).events().toList()
            fail()
        } catch (e: ApiError) {
            assertEquals(401, e.status)
        }
    }

    @Test
    fun pairingSendsTheBodyWithoutAnAuthHeader() = runBlocking {
        handler = { exchange, _ -> reply(exchange, 200, """{"deviceId":"d1","keyId":"${key.keyId}","approve":true,"serverName":"Home"}""") }
        val answer = HttpPairing.pair(base, PairBody("TOKEN", "Pixel", "android", "pk", "proof"))
        assertEquals("d1", answer.deviceId)
        assertEquals(true, answer.approve)
        val call = seen.single()
        assertEquals("POST /v1/pair", "${call.method} ${call.path}")
        assertEquals(null, call.auth)
        assertTrue(call.body.decodeToString().contains(""""platform":"android""""))
    }

    @Test
    fun pairingRefusedByTheServerCarriesTheStatus() = runBlocking {
        handler = { exchange, _ -> reply(exchange, 429, """{"error":"rate_limited"}""") }
        try {
            HttpPairing.pair(base, PairBody("TOKEN", "Pixel", "android", "pk", "proof"))
            fail()
        } catch (e: ApiError) {
            assertEquals(429, e.status)
        }
    }

    @Test
    fun aDateHeaderOnASuccessfulAnswerNeverMovesTheSigningClock() = runBlocking {
        val future = DateTimeFormatter.RFC_1123_DATE_TIME.format(ZonedDateTime.now(ZoneOffset.UTC).plusMinutes(5))
        handler = { exchange, _ -> reply(exchange, 200, """{"serverName":"Home"}""", mapOf("Date" to future)) }
        val api = HttpGateApi(base, key)
        api.state()
        api.state()
        // Both signed with the phone's own clock: a server cannot collect signatures for the future this way.
        seen.forEach { assertSigned(it) }
    }

    @Test
    fun aClaimedTimeFarFromThePhonesIsNotBelievedEvenOn401() = runBlocking {
        val farFuture = DateTimeFormatter.RFC_1123_DATE_TIME.format(ZonedDateTime.now(ZoneOffset.UTC).plusHours(3))
        handler = { exchange, _ -> reply(exchange, 401, """{"error":"unauthorized"}""", mapOf("Date" to farFuture)) }
        val api = HttpGateApi(base, key)
        try {
            api.state()
            fail()
        } catch (e: ApiError) {
            assertEquals(401, e.status)
        }
        assertEquals(1, seen.size) // not repeated: the claim was ignored
        try {
            api.state()
        } catch (_: ApiError) {
        }
        seen.forEach { assertSigned(it) }
    }

    @Test
    fun anAnswerBeyondTheLimitIsRefusedInsteadOfBuffered() {
        val big = java.io.ByteArrayInputStream(ByteArray(10_000) { 'x'.code.toByte() })
        try {
            readLimitedText(big, limit = 4096)
            fail()
        } catch (_: BadAnswer) {
        }
        assertEquals("abc", readLimitedText(java.io.ByteArrayInputStream("abc".toByteArray()), limit = 4096))
    }

    @Test
    fun anOversizedPairingAnswerIsRefused() = runBlocking {
        handler = { exchange, _ -> reply(exchange, 200, "x".repeat(5 * 1024 * 1024)) }
        try {
            HttpPairing.pair(base, PairBody("TOKEN", "Pixel", "android", "pk", "proof"))
            fail()
        } catch (_: BadAnswer) {
        }
    }
}
