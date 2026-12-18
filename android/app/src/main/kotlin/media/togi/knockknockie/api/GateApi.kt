package media.togi.knockknockie.api

import kotlinx.coroutines.flow.Flow

/** Why a call did not go through. */
sealed class ApiException(message: String, cause: Throwable? = null) : Exception(message, cause)

/** The server answered with an error: [status] and the short machine [code] of its `{"error": "…"}`. */
class ApiError(val status: Int, val code: String) : ApiException("HTTP $status $code")

/** The server could not be reached, or the connection broke. */
class TransportError(cause: Throwable) : ApiException(cause.message ?: "transport error", cause)

/** The server answered, but not with something this app understands. */
class BadAnswer(cause: Throwable? = null) : ApiException("unreadable answer", cause)

/** What the event stream tells. */
enum class StreamEvent {
    /** The stream is open: whatever changed before is read with a fresh `state`. */
    Connected,

    /** Something changed on the server. */
    Change,
}

/** The signed app API of one paired server (spec §3). */
interface GateApi {
    suspend fun state(): GateState

    suspend fun decide(body: DecisionBody): DecisionAnswer

    /** Takes a refusal back; the block on its address is lifted and nothing is let in. */
    suspend fun undo(body: UndoBody): GateRequest

    suspend fun end(body: EndingBody): List<GateSession>

    suspend fun putPush(provider: String, token: String)

    suspend fun deletePush()

    /** The device unpairs itself. */
    suspend fun deleteDevice()

    /** One connection of `GET /v1/events`; completes when the server closes it and throws when it breaks. */
    fun events(): Flow<StreamEvent>
}
