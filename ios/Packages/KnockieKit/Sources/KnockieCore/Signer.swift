import Foundation

/// Builds the signed bodies of the decisions and endings the phone sends, with the key of one server.
public struct KnockSigner: Sendable {
    private let key: any SigningKey
    private let now: @Sendable () -> Date

    public init(key: any SigningKey, now: @escaping @Sendable () -> Date = { Date() }) {
        self.key = key
        self.now = now
    }

    public var keyID: String { key.keyID }

    /// `ip` is what the person saw; an unknown address is the empty string, as the server signs it.
    /// `appID` is the application of the request, whatever the scope: the owner signs the application they saw, and `scope` says how far the approval goes. A
    /// refusal is always signed with scope `app`. `bind` is what the person chose for the approval; nil signs the v1 message.
    public func decision(requestID: String, challenge: String, approve: Bool, ttlSeconds: Int, scope: ApprovalScope = .app, appID: String, host: String, ip: String,
                         code: String, bind: SessionBind? = nil) throws -> DecisionInput {
        guard KnockMessage.isSignable(requestID, challenge, appID, host, ip, code) else { throw KnockFailure.other }
        let ttl = approve ? ttlSeconds : 0
        let scope = approve ? scope : .app
        // A refusal never carries a binding.
        let bind = approve ? bind : nil
        let message = KnockMessage.decision(requestID: requestID, challenge: challenge, approve: approve, ttlSeconds: ttl, scope: scope, appID: appID, host: host, ip: ip,
                                            code: code, bind: bind)
        return DecisionInput(requestID: requestID, approve: approve, ttlSeconds: ttl, scope: scope, signature: try key.signature(of: message), bind: bind)
    }

    public func ending(sessionID: String, challenge: String) throws -> EndingInput {
        guard KnockMessage.isSignable(sessionID, challenge) else { throw KnockFailure.other }
        return EndingInput(sessionID: sessionID, all: false, timestamp: nil, signature: try key.signature(of: KnockMessage.end(sessionID: sessionID, challenge: challenge)))
    }

    /// Ends one grant of a session; `appID` is an application id or `*`.
    public func endingGrant(sessionID: String, challenge: String, appID: String) throws -> EndingInput {
        guard KnockMessage.isSignable(sessionID, challenge, appID) else { throw KnockFailure.other }
        return EndingInput(sessionID: sessionID, appID: appID, all: false, timestamp: nil,
                           signature: try key.signature(of: KnockMessage.endGrant(sessionID: sessionID, challenge: challenge, appID: appID)))
    }

    /// - Parameter last: the timestamp of the previous "end all" sent; the server wants a strictly greater one, so this one is later
    public func endingAll(after last: Int? = nil) throws -> EndingInput {
        let seconds = max(Int(now().timeIntervalSince1970), (last ?? 0) + 1)
        return EndingInput(sessionID: nil, all: true, timestamp: seconds, signature: try key.signature(of: KnockMessage.endAll(timestamp: seconds)))
    }

    /// Takes a refusal back. Nothing is let in by it, so it needs no more than the key.
    public func undo(requestID: String, challenge: String) throws -> UndoInput {
        guard KnockMessage.isSignable(requestID, challenge) else { throw KnockFailure.other }
        return UndoInput(requestID: requestID, signature: try key.signature(of: KnockMessage.undo(requestID: requestID, challenge: challenge)))
    }

    public func pairingProof(token: String) throws -> String {
        guard KnockMessage.isSignable(token) else { throw KnockFailure.other }
        return try key.signature(of: KnockMessage.pair(keyID: key.keyID, token: token))
    }
}
