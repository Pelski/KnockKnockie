import Foundation

/// An answer of the server that is an error: its status and its short machine code.
public struct APIError: Error, Sendable, Hashable {
    public var status: Int
    public var code: String?

    public init(status: Int, code: String? = nil) {
        self.status = status
        self.code = code
    }
}

/// Why something did not go through, in the cases the screens tell apart. Carries no text: the screens write it, in the person's language.
public enum KnockFailure: Error, Sendable, Hashable {
    case alreadyDecided
    case expired
    case unknownRequest
    /// A refusal that cannot be taken back any more: its block ran out, or it was already taken back by a newer one
    case nothingToUndo
    case notApprover
    case badSignature
    /// The server does not know this phone's key (or the clock is far off)
    case unauthorized
    case rateLimited
    /// The server could not save the change (its disk failed): nothing is done, and trying again is right. Never to be read as "already gone".
    case storageError
    /// No answer from the server
    case offline
    /// The key could not sign
    case noKey
    /// The notification lacks what the decision is signed over: the person decides in the app
    case needsApp
    case other

    public init(_ error: any Error) {
        if let failure = error as? KnockFailure {
            self = failure
        } else if let error = error as? APIError {
            switch (error.code, error.status) {
            case ("storage_error", _): self = .storageError
            case ("nothing_to_undo", _): self = .nothingToUndo
            case ("already_decided", _), (_, 409): self = .alreadyDecided
            case ("expired", _), (_, 410): self = .expired
            case ("unknown_request", _), ("unknown_session", _), (_, 404): self = .unknownRequest
            case ("not_approver", _): self = .notApprover
            case ("bad_signature", _): self = .badSignature
            case (_, 401): self = .unauthorized
            case (_, 429): self = .rateLimited
            case (_, 502), (_, 503), (_, 504): self = .offline
            default: self = .other
            }
        } else if error is URLError {
            self = .offline
        } else {
            self = .other
        }
    }

    /// The request or the session is no longer there to be decided: what is on screen is out of date.
    public var isFinal: Bool {
        switch self {
        case .alreadyDecided, .expired, .unknownRequest, .nothingToUndo: true
        default: false
        }
    }
}
