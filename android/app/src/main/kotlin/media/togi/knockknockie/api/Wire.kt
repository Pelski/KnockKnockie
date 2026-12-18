package media.togi.knockknockie.api

import java.time.Instant
import kotlinx.serialization.KSerializer
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonDecoder
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonPrimitive

/** How the app reads and writes JSON: unknown keys are ignored (a newer server may say more), nothing is guessed. */
val WireJson = Json {
    ignoreUnknownKeys = true
    explicitNulls = false
    encodeDefaults = true
}

/** RFC 3339 times; an empty string reads as absent, so an undecided request may say `"decidedAt": ""` or null. */
object InstantSerializer : KSerializer<Instant> {
    override val descriptor: SerialDescriptor = PrimitiveSerialDescriptor("Instant", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): Instant = Instant.parse(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: Instant) = encoder.encodeString(value.toString())
}

object OptionalInstantSerializer : KSerializer<Instant?> {
    override val descriptor: SerialDescriptor = PrimitiveSerialDescriptor("OptionalInstant", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): Instant? {
        val json = (decoder as JsonDecoder).decodeJsonElement()
        if (json is JsonNull) return null
        val text = (json as? JsonPrimitive)?.content ?: return null
        return if (text.isEmpty()) null else runCatching { Instant.parse(text) }.getOrNull()
    }
    override fun serialize(encoder: Encoder, value: Instant?) {
        if (value == null) encoder.encodeString("") else encoder.encodeString(value.toString())
    }
}

/** A list in which an element the app cannot read is dropped instead of failing the whole screen. */
open class LossyListSerializer<T>(private val element: KSerializer<T>) : KSerializer<List<T>> {
    override val descriptor: SerialDescriptor = ListSerializer(element).descriptor
    override fun deserialize(decoder: Decoder): List<T> {
        val json = (decoder as JsonDecoder)
        val array = json.decodeJsonElement().let { it as? JsonArray ?: return emptyList() }
        return array.mapNotNull { runCatching { json.json.decodeFromJsonElement(element, it) }.getOrNull() }
    }
    override fun serialize(encoder: Encoder, value: List<T>) = ListSerializer(element).serialize(encoder, value)
}

object LossyRequests : LossyListSerializer<GateRequest>(GateRequest.serializer())
object LossySessions : LossyListSerializer<GateSession>(GateSession.serializer())
object LossyEntries : LossyListSerializer<GateEntry>(GateEntry.serializer())
object LossyBlocked : LossyListSerializer<BlockedAddress>(BlockedAddress.serializer())

/** An enum that reads an unknown value as [fallback] rather than failing. */
abstract class FallbackEnumSerializer<E : Enum<E>>(
    name: String,
    private val values: List<E>,
    private val wireName: (E) -> String,
    private val fallback: E,
) : KSerializer<E> {
    override val descriptor: SerialDescriptor = PrimitiveSerialDescriptor(name, PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): E {
        val text = decoder.decodeString()
        return values.firstOrNull { wireName(it) == text } ?: fallback
    }
    override fun serialize(encoder: Encoder, value: E) = encoder.encodeString(wireName(value))
}

object RequestStateSerializer : FallbackEnumSerializer<RequestState>("RequestState", RequestState.entries, { it.name.lowercase() }, RequestState.Expired)
object EntryKindSerializer : FallbackEnumSerializer<EntryKind>("EntryKind", EntryKind.entries, { it.name.lowercase() }, EntryKind.Other)

@Serializable(with = RequestStateSerializer::class)
enum class RequestState { Pending, Approved, Denied, Expired }

@Serializable(with = EntryKindSerializer::class)
enum class EntryKind { Approved, Denied, Expired, Page, Other, Pass }

/** The application a request was for: what the owner sees and what an approval can be limited to. */
@Serializable
data class AppRef(val id: String, val name: String)

/** What an approval covers. */
enum class ApprovalScope(val wire: String) {
    /** Only the application the request was for. */
    App("app"),

    /** Every gated application. */
    All("all"),
}

/** What the server derived from a user agent; any part may be missing. */
@Serializable
data class ClientInfo(val browser: String? = null, val system: String? = null, val device: String? = null) {
    /** "Safari, iOS": the parts that are known. */
    val summary: String
        get() = listOfNotNull(browser, system ?: device).filter { it.isNotEmpty() }.joinToString(", ")
}

/** A knock: somebody pressed Space on the gate's page and waits to be let in. */
@Serializable
data class GateRequest(
    val id: String,
    val challenge: String,
    val code: String,
    val state: RequestState = RequestState.Pending,
    val host: String,
    val path: String? = null,
    val ip: String? = null,
    val country: String? = null,
    val userAgent: String? = null,
    val client: ClientInfo? = null,
    @Serializable(with = InstantSerializer::class) val createdAt: Instant,
    @Serializable(with = InstantSerializer::class) val expiresAt: Instant,
    @Serializable(with = OptionalInstantSerializer::class) val decidedAt: Instant? = null,
    val decidedBy: String? = null,
    /** Always present: the application this request is for (an implicit one is named like its host). */
    val app: AppRef,
    /** `"app"` or `"all"` once decided, else null. */
    val scope: String? = null,
    /** Knocks from this address in the last 24 hours, this one included; null when the server does not say. */
    val attemptsFromAddress: Int? = null,
    /** An earlier request from this address was approved; null when the server does not say. */
    val letInBefore: Boolean? = null,
    /** The refusal of this request was taken back. */
    val undone: Boolean = false,
    /** What an approval asked for: `"network"` or `"address"`; null when unbound or the server does not say. */
    val bind: String? = null,
)

/** One approval inside a session: for one application, or (`app == "*"`) for everything. */
@Serializable
data class Grant(
    /** An application id, or `"*"` for everything. */
    val app: String,
    /** The application's name; null for `"*"` (the apps say their own word for it). */
    val appName: String? = null,
    @Serializable(with = InstantSerializer::class) val expiresAt: Instant,
    val requestId: String? = null,
    val approvedBy: String? = null,
    /** The name of the device or key behind [approvedBy]; null when it was removed or the server does not say. */
    val approvedByName: String? = null,
) {
    val isEverything: Boolean get() = app == EVERYTHING

    companion object {
        const val EVERYTHING = "*"
    }
}

/** A browser that was let in. */
@Serializable
data class GateSession(
    val id: String,
    val challenge: String,
    val requestId: String? = null,
    val host: String,
    val ip: String? = null,
    val country: String? = null,
    val client: ClientInfo? = null,
    @Serializable(with = InstantSerializer::class) val createdAt: Instant,
    @Serializable(with = InstantSerializer::class) val expiresAt: Instant,
    @Serializable(with = OptionalInstantSerializer::class) val lastSeenAt: Instant? = null,
    val lastIp: String? = null,
    /** What this browser is let in for; the session is listed while at least one grant is live. */
    val grants: List<Grant> = emptyList(),
    /** The host and path of the last request this session let through (never a query). */
    val lastHost: String? = null,
    val lastPath: String? = null,
    /** How many gated requests the session has let through. */
    val requests: Int? = null,
    /** The name of the device or key that approved the latest grant. */
    val approvedBy: String? = null,
    /** What is in force for this session: `"network"` or `"address"`; null when not bound. */
    val bind: String? = null,
    /** The address the session is bound to; present when [bind] is. */
    val bindIp: String? = null,
)

/** One line of the log of attempts (newest first). */
@Serializable
data class GateEntry(
    val id: String,
    val kind: EntryKind,
    val host: String,
    val path: String? = null,
    val ip: String? = null,
    val country: String? = null,
    val client: ClientInfo? = null,
    val count: Int = 1,
    @Serializable(with = InstantSerializer::class) val at: Instant,
    val app: AppRef? = null,
    /** `let_in`, `denied`, `expired`, `withdrawn`, `refused` or `blocked`: the outcome in plain words (see `Outcome`). */
    val outcome: String? = null,
    /** The name of the device or key that decided (knocks only). */
    val decidedBy: String? = null,
    @Serializable(with = OptionalInstantSerializer::class) val decidedAt: Instant? = null,
    /** How long the approval was for (let in only). */
    val ttlSeconds: Long? = null,
    val scope: String? = null,
    val requestId: String? = null,
    /** A refusal that can still be taken back (its block is in force); then [blockedUntil] and [challenge] are there too. */
    val undoable: Boolean = false,
    @Serializable(with = OptionalInstantSerializer::class) val blockedUntil: Instant? = null,
    /** The refused request's challenge: what `kk-undo-v1` is signed over. */
    val challenge: String? = null,
    /** The refusal was taken back, when and by whom. */
    val undone: Boolean = false,
    @Serializable(with = OptionalInstantSerializer::class) val undoneAt: Instant? = null,
    val undoneBy: String? = null,
)

@Serializable
data class DeviceInfo(val name: String = "", val approve: Boolean = false, val passHosts: List<String> = emptyList())

/** `GET /v1/state`: everything the screen shows. */
@Serializable
data class GateState(
    val serverName: String = "",
    val device: DeviceInfo = DeviceInfo(),
    @Serializable(with = LossyRequests::class) val pending: List<GateRequest> = emptyList(),
    @Serializable(with = LossySessions::class) val sessions: List<GateSession> = emptyList(),
    @Serializable(with = LossyEntries::class) val entries: List<GateEntry> = emptyList(),
    /** The addresses that cannot ask right now because their request was refused; each refusal can be taken back. */
    @Serializable(with = LossyBlocked::class) val blocked: List<BlockedAddress> = emptyList(),
    /** The binding the server applies to every session: `"off"`, `"network"` or `"address"`; null from an older server. */
    val sessionBind: String? = null,
)

/** An address that is blocked from asking after a refusal, until [until] or until the refusal is taken back. */
@Serializable
data class BlockedAddress(
    val requestId: String,
    /** What `kk-undo-v1` is signed over. */
    val challenge: String,
    val ip: String? = null,
    val country: String? = null,
    val host: String,
    val path: String? = null,
    val client: ClientInfo? = null,
    val app: AppRef? = null,
    @Serializable(with = InstantSerializer::class) val since: Instant,
    @Serializable(with = InstantSerializer::class) val until: Instant,
)

@Serializable
data class PairBody(val token: String, val name: String, val platform: String, val publicKey: String, val proof: String)

@Serializable
data class PairAnswer(val deviceId: String, val keyId: String, val approve: Boolean = false, val serverName: String = "")

@Serializable
data class DecisionBody(val requestId: String, val decision: String, val ttlSeconds: Int, val scope: String, val signature: String, val bind: String? = null)

/** `POST /v1/undo`: takes a refusal back; answers with the request like a decision does ([DecisionAnswer]). */
@Serializable
data class UndoBody(val requestId: String, val signature: String)

@Serializable
data class DecisionAnswer(
    val request: GateRequest,
    /** For an approval, the seconds the server really gave (it holds the asked time to its shortest and longest session); null from a server that does not say, and for a refusal. */
    val ttlSeconds: Int? = null,
)

/** `POST /v1/endings`: one session, or all of them. */
@Serializable
data class EndingBody(
    val sessionId: String? = null,
    /** With [sessionId]: ends one grant (an application id or `"*"`) instead of the whole session. */
    val appId: String? = null,
    val all: Boolean? = null,
    val timestamp: Long? = null,
    val signature: String,
)

@Serializable
data class EndingAnswer(@Serializable(with = LossySessions::class) val sessions: List<GateSession> = emptyList())

@Serializable
data class PushBody(val provider: String, val token: String, val environment: String? = null)

@Serializable
data class ErrorBody(val error: String = "")
