import CryptoKit
import Foundation

/// The texts the phone signs: lines joined with `\n`, no trailing newline. They must match the server byte for byte.
public enum KnockMessage {
    /// `kk-api-v1`: one per API request. `pathWithQuery` is exactly what goes on the request line.
    public static func api(keyID: String, timestamp: Int, nonce: String, method: String, pathWithQuery: String, body: Data) -> String {
        ["kk-api-v1", keyID, String(timestamp), nonce, method.uppercased(), pathWithQuery, sha256Hex(body)].joined(separator: "\n")
    }

    /// `kk-pair-v1`: proves the phone holds the key it offers.
    public static func pair(keyID: String, token: String) -> String {
        ["kk-pair-v1", keyID, token].joined(separator: "\n")
    }

    /// `kk-decision-v1`: covers what the owner sees (application, scope, host, address, code); the server rebuilds it from its own record.
    /// With a `bind` it is `kk-decision-v2`, which has the binding as its last line; without, exactly v1.
    public static func decision(requestID: String, challenge: String, approve: Bool, ttlSeconds: Int, scope: ApprovalScope, appID: String, host: String, ip: String,
                                code: String, bind: SessionBind? = nil) -> String {
        var lines = [bind == nil ? "kk-decision-v1" : "kk-decision-v2", requestID, challenge, approve ? "approve" : "deny", String(ttlSeconds), scope.rawValue, appID, host, ip, code]
        if let bind { lines.append(bind.rawValue) }
        return lines.joined(separator: "\n")
    }

    /// `kk-end-v1`: ends one session.
    public static func end(sessionID: String, challenge: String) -> String {
        ["kk-end-v1", sessionID, challenge].joined(separator: "\n")
    }

    /// `kk-end-grant-v1`: ends one grant of a session (`appID` is an application id, or `*` for the grant that covers everything).
    public static func endGrant(sessionID: String, challenge: String, appID: String) -> String {
        ["kk-end-grant-v1", sessionID, challenge, appID].joined(separator: "\n")
    }

    /// `kk-end-all-v1`: ends every session; the timestamp must be strictly greater than the last one the server accepted from this key.
    public static func endAll(timestamp: Int) -> String {
        ["kk-end-all-v1", String(timestamp)].joined(separator: "\n")
    }

    /// `kk-undo-v1`: takes a refusal back; `challenge` is the one of the refused request.
    public static func undo(requestID: String, challenge: String) -> String {
        ["kk-undo-v1", requestID, challenge].joined(separator: "\n")
    }

    /// `kk-pass-v1`: the pass of a client's own requests through the gate (for the apps' own use; not used by Knockie itself).
    public static func pass(keyID: String, timestamp: Int, host: String) -> String {
        ["kk-pass-v1", keyID, String(timestamp), host].joined(separator: "\n")
    }

    /// Whether every field can be joined into a message: none holds a control character (a newline in a field would let it pose as the next line).
    public static func isSignable(_ fields: String...) -> Bool {
        fields.allSatisfy { field in !field.unicodeScalars.contains { CharacterSet.controlCharacters.contains($0) || $0.properties.generalCategory == .format } }
    }

    public static func sha256Hex(_ data: Data) -> String {
        SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
    }
}
