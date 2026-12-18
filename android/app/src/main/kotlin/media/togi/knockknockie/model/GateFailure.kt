package media.togi.knockknockie.model

import media.togi.knockknockie.api.ApiError
import media.togi.knockknockie.api.ApiException
import media.togi.knockknockie.api.TransportError

/** Why a decision, an ending or a read did not go through, in the cases the screen tells apart. */
enum class GateFailure {
    AlreadyDecided,
    Expired,
    UnknownRequest,

    /** Taking a refusal back: its block has run out already, or a newer refusal replaced it. */
    NothingToUndo,
    NotApprover,
    BadSignature,

    /** The server does not know this phone's key any more (it was removed there). */
    Unpaired,
    TooManyRequests,

    /** The server could not save the change (its disk failed): nothing is done yet, trying again is right. */
    StorageError,
    Offline,
    ServerError,
    NoKey,

    /** The phone has no screen lock, so presence cannot be asked. */
    NoScreenLock,

    /** A notification lacked what a decision is signed over: the person decides in the app. */
    NeedsApp,

    Unknown,
    ;

    /** The request or the session is no longer there to be decided: what is on screen is out of date. */
    val isFinal: Boolean get() = this == AlreadyDecided || this == Expired || this == UnknownRequest

    /** Trying again later may work. */
    val isTransient: Boolean get() = this == Offline || this == ServerError || this == TooManyRequests

    companion object {
        fun of(error: Throwable): GateFailure = when (error) {
            is TransportError -> Offline
            is ApiError -> when {
                // Before every status rule: a 500 that says "storage_error" is not just "the server is down".
                error.code == "storage_error" -> StorageError
                error.code == "nothing_to_undo" -> NothingToUndo
                error.code == "already_decided" || error.status == 409 -> AlreadyDecided
                error.code == "expired" || error.status == 410 -> Expired
                error.code == "unknown_request" || error.code == "unknown_session" || error.status == 404 -> UnknownRequest
                error.code == "not_approver" -> NotApprover
                error.code == "bad_signature" -> BadSignature
                error.status == 401 -> Unpaired
                error.status == 429 -> TooManyRequests
                error.status >= 500 -> ServerError
                else -> Unknown
            }
            is ApiException -> Unknown
            else -> Unknown
        }
    }
}
