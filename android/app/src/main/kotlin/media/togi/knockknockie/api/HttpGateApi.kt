package media.togi.knockknockie.api

import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.URL
import java.security.SecureRandom
import java.time.ZonedDateTime
import java.time.format.DateTimeFormatter
import kotlin.math.abs
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.KSerializer
import media.togi.knockknockie.crypto.Base64Url
import media.togi.knockknockie.crypto.DeviceKey
import media.togi.knockknockie.crypto.Messages
import media.togi.knockknockie.crypto.keyId
import media.togi.knockknockie.crypto.signature

/**
 * The signed client: every call carries `X-KK-Auth: v1.<keyId>.<unixSeconds>.<nonce>.<signature>` over the canonical
 * string of [Messages.api]. [baseUrl] is an origin (`https://knock.example.com`), never a path: the path that is signed
 * is the one the server sees.
 *
 * The phone's clock may be off by more than the ±60 s the server accepts. The `Date` header of any answer (also the
 * `401`) tells the server's time; when the clocks differ by more than half the window, the offset is remembered and the
 * call is repeated once.
 */
class HttpGateApi(
    private val baseUrl: String,
    private val key: DeviceKey,
    private val nowMillis: () -> Long = System::currentTimeMillis,
    private val dispatcher: CoroutineDispatcher = Dispatchers.IO,
    private val random: SecureRandom = SecureRandom(),
) : GateApi {
    @Volatile
    private var offsetSeconds = 0L

    override suspend fun state(): GateState = call("GET", "/v1/state", null, GateState.serializer())

    override suspend fun decide(body: DecisionBody): GateRequest =
        call("POST", "/v1/decisions", WireJson.encodeToString(DecisionBody.serializer(), body), DecisionAnswer.serializer()).request

    override suspend fun undo(body: UndoBody): GateRequest =
        call("POST", "/v1/undo", WireJson.encodeToString(UndoBody.serializer(), body), DecisionAnswer.serializer()).request

    override suspend fun end(body: EndingBody): List<GateSession> =
        call("POST", "/v1/endings", WireJson.encodeToString(EndingBody.serializer(), body), EndingAnswer.serializer()).sessions

    override suspend fun putPush(provider: String, token: String) {
        call<Unit>("PUT", "/v1/push", WireJson.encodeToString(PushBody.serializer(), PushBody(provider, token)), null)
    }

    override suspend fun deletePush() {
        call<Unit>("DELETE", "/v1/push", null, null)
    }

    override suspend fun deleteDevice() {
        call<Unit>("DELETE", "/v1/device", null, null)
    }

    override fun events(): Flow<StreamEvent> = callbackFlow {
        var connection: HttpURLConnection? = null
        val reader = launch(dispatcher) {
            try {
                val opened = open("GET", "/v1/events", null).apply {
                    readTimeout = EVENTS_READ_TIMEOUT_MS
                    setRequestProperty("Accept", "text/event-stream")
                }
                connection = opened
                val status = opened.responseCode
                if (status != 200) throw errorOf(opened, status)
                trySend(StreamEvent.Connected)
                opened.inputStream.bufferedReader().use { input ->
                    SseReader.read(input) { name -> if (name == "change") trySend(StreamEvent.Change) }
                }
                close()
            } catch (e: ApiException) {
                close(e)
            } catch (e: IOException) {
                close(TransportError(e))
            }
        }
        awaitClose {
            // Closing the connection is what ends the blocking read.
            connection?.disconnect()
            reader.cancel()
        }
    }

    private suspend fun <T> call(method: String, path: String, body: String?, answer: KSerializer<T>?): T = withContext(dispatcher) {
        val before = offsetSeconds
        try {
            attempt(method, path, body, answer)
        } catch (e: ApiError) {
            // A 401 may be a clock too far off; the call is repeated once, and only when the server's clock said so.
            if (e.status == 401 && offsetSeconds != before) attempt(method, path, body, answer) else throw e
        }
    }

    private fun <T> attempt(method: String, path: String, body: String?, answer: KSerializer<T>?): T {
        val connection = open(method, path, body)
        try {
            val status = connection.responseCode
            if (status !in 200..299) throw errorOf(connection, status)
            if (answer == null) return unit()
            val text = connection.inputStream.use { readLimited(it) }
            return try {
                WireJson.decodeFromString(answer, text)
            } catch (e: Exception) {
                throw BadAnswer(e)
            }
        } catch (e: IOException) {
            throw TransportError(e)
        } finally {
            connection.disconnect()
        }
    }

    @Suppress("UNCHECKED_CAST")
    private fun <T> unit(): T = Unit as T

    private fun open(method: String, path: String, body: String?): HttpURLConnection {
        val bytes = body?.toByteArray(Charsets.UTF_8) ?: ByteArray(0)
        val connection = URL(baseUrl + path).openConnection() as HttpURLConnection
        connection.requestMethod = method
        connection.connectTimeout = CONNECT_TIMEOUT_MS
        connection.readTimeout = READ_TIMEOUT_MS
        connection.instanceFollowRedirects = false
        connection.useCaches = false
        connection.setRequestProperty("Accept", "application/json")
        connection.setRequestProperty("X-KK-Auth", authHeader(method, path, bytes))
        if (body != null) {
            connection.doOutput = true
            connection.setRequestProperty("Content-Type", "application/json")
            connection.setFixedLengthStreamingMode(bytes.size)
            connection.outputStream.use { it.write(bytes) }
        }
        return connection
    }

    /** The value of `X-KK-Auth`. [pathAndQuery] is exactly what goes on the request line. */
    internal fun authHeader(method: String, pathAndQuery: String, body: ByteArray, nonce: String = newNonce(), unixSeconds: Long = now()): String {
        val keyId = key.keyId
        val signature = key.signature(Messages.api(keyId, unixSeconds, nonce, method, pathAndQuery, body))
        return "v1.$keyId.$unixSeconds.$nonce.$signature"
    }

    private fun now(): Long = nowMillis() / 1000 + offsetSeconds

    private fun newNonce(): String = Base64Url.encode(ByteArray(16).also(random::nextBytes))

    /**
     * Called for a 401 only. A server can say anything in a `Date` header, so it is never believed by more than
     * [MAX_CLOCK_OFFSET_SECONDS]: a hostile server cannot make the phone sign timestamps far in the future.
     */
    private fun learnClock(connection: HttpURLConnection) {
        val date = connection.getHeaderField("Date") ?: return
        val server = runCatching { ZonedDateTime.parse(date, DateTimeFormatter.RFC_1123_DATE_TIME).toEpochSecond() }.getOrNull() ?: return
        val local = nowMillis() / 1000
        val difference = server - local
        if (abs(difference) > MAX_CLOCK_OFFSET_SECONDS) return
        if (abs(difference - offsetSeconds) > CLOCK_TOLERANCE_SECONDS) {
            offsetSeconds = difference
        }
    }

    private fun errorOf(connection: HttpURLConnection, status: Int): ApiException {
        if (status == 401) learnClock(connection)
        val text = runCatching { (connection.errorStream ?: return ApiError(status, "")).use { readLimited(it) } }.getOrDefault("")
        val code = runCatching { WireJson.decodeFromString(ErrorBody.serializer(), text).error }.getOrDefault("")
        return ApiError(status, code)
    }

    private fun readLimited(input: InputStream): String = readLimitedText(input)

    companion object {
        private const val CONNECT_TIMEOUT_MS = 15_000
        private const val READ_TIMEOUT_MS = 20_000

        /** The server sends a keepalive every 25 s: silence for much longer than that is a dead connection. */
        private const val EVENTS_READ_TIMEOUT_MS = 70_000
        private const val CLOCK_TOLERANCE_SECONDS = 30L

        /** A phone's clock is never more than this far off in practice; a larger claim is ignored. */
        const val MAX_CLOCK_OFFSET_SECONDS = 15 * 60L
    }
}

private const val MAX_ANSWER_BYTES = 4 * 1024 * 1024

/** Reads an answer in full, but never more than 4 MiB: a hostile server cannot exhaust memory. */
internal fun readLimitedText(input: InputStream, limit: Int = MAX_ANSWER_BYTES): String {
    val out = java.io.ByteArrayOutputStream()
    val buffer = ByteArray(8192)
    while (true) {
        val n = input.read(buffer)
        if (n < 0) break
        out.write(buffer, 0, n)
        if (out.size() > limit) throw BadAnswer()
    }
    return out.toByteArray().decodeToString()
}

/** `POST /v1/pair`: the one call that is not signed in the header (the proof is in the body). */
object HttpPairing {
    suspend fun pair(baseUrl: String, body: PairBody, dispatcher: CoroutineDispatcher = Dispatchers.IO): PairAnswer = withContext(dispatcher) {
        val bytes = WireJson.encodeToString(PairBody.serializer(), body).toByteArray(Charsets.UTF_8)
        val connection = URL("$baseUrl/v1/pair").openConnection() as HttpURLConnection
        try {
            connection.requestMethod = "POST"
            connection.connectTimeout = 15_000
            connection.readTimeout = 20_000
            connection.instanceFollowRedirects = false
            connection.useCaches = false
            connection.doOutput = true
            connection.setRequestProperty("Content-Type", "application/json")
            connection.setRequestProperty("Accept", "application/json")
            connection.setFixedLengthStreamingMode(bytes.size)
            connection.outputStream.use { it.write(bytes) }
            val status = connection.responseCode
            if (status !in 200..299) {
                val text = runCatching { connection.errorStream?.use { readLimitedText(it) } }.getOrNull().orEmpty()
                val code = runCatching { WireJson.decodeFromString(ErrorBody.serializer(), text).error }.getOrDefault("")
                throw ApiError(status, code)
            }
            val text = connection.inputStream.use { readLimitedText(it) }
            try {
                WireJson.decodeFromString(PairAnswer.serializer(), text)
            } catch (e: Exception) {
                throw BadAnswer(e)
            }
        } catch (e: IOException) {
            throw TransportError(e)
        } finally {
            connection.disconnect()
        }
    }
}
