import Foundation

/// The knock notification: its category, its two actions and the payload that lets the phone sign a decision without opening the app.
public enum KnockNotification {
    public static let category = "knock"
    public static let approveAction = "knock.approve"
    public static let denyAction = "knock.deny"
    /// The key of the local notification that sends the person to a knock when the action could not be carried out.
    public static let openKey = "knockRequestId"
    /// "Let in" in the notification lets a browser in for an hour, for the application it asked for only.
    public static let approveSeconds = 3600

    /// The custom key beside `aps`: `"knock": { "requestId", "challenge", "code", "host", "ip", "expiresAt", "deviceId", "appId", "appName" }`. A decision is
    /// signed over application, host, ip and code, so a payload without them cannot be answered from the notification.
    public struct Payload: Sendable, Hashable {
        public var requestID: String
        public var challenge: String
        public var code: String?
        public var host: String?
        public var appID: String?
        public var appName: String?
        public var ip: String?
        public var expiresAt: Date?
        /// The device id the server knows this phone by; says which paired server sent it
        public var deviceID: String?

        public init(requestID: String, challenge: String, code: String? = nil, host: String? = nil, appID: String? = nil, appName: String? = nil, ip: String? = nil,
                    expiresAt: Date? = nil, deviceID: String? = nil) {
            self.requestID = requestID
            self.challenge = challenge
            self.code = code
            self.host = host
            self.appID = appID
            self.appName = appName
            self.ip = ip
            self.expiresAt = expiresAt
            self.deviceID = deviceID
        }

        /// Nil when the notification is not a knock or lacks the ids.
        public init?(userInfo: [AnyHashable: Any]) {
            guard let knock = userInfo["knock"] as? [String: Any], let id = knock["requestId"] as? String, !id.isEmpty,
                  let challenge = knock["challenge"] as? String, !challenge.isEmpty else { return nil }
            self.init(requestID: id, challenge: challenge, code: knock["code"] as? String, host: knock["host"] as? String, appID: knock["appId"] as? String,
                      appName: knock["appName"] as? String, ip: knock["ip"] as? String,
                      expiresAt: (knock["expiresAt"] as? String).flatMap(WireDate.parse), deviceID: knock["deviceId"] as? String)
        }
    }

    /// Answers a notification action: signs the decision from the payload with the key of the server it came from and posts it.
    public struct Responder: Sendable {
        private let servers: any ServerStore
        private let keys: any KeyStore
        private let backend: @Sendable (PairedServer, any SigningKey) -> any KnockBackend
        private let canApproveHere: @Sendable () -> Bool
        private let now: @Sendable () -> Date

        /// - Parameter canApproveHere: whether this phone can prove its owner is present (a screen lock is set and its data is readable). The notification's
        ///   "authentication required" option does nothing on a phone without a lock, so "Let in" is refused here instead. "Refuse" is always allowed.
        public init(servers: any ServerStore, keys: any KeyStore, canApproveHere: @escaping @Sendable () -> Bool,
                    backend: @escaping @Sendable (PairedServer, any SigningKey) -> any KnockBackend, now: @escaping @Sendable () -> Date = { Date() }) {
            self.servers = servers
            self.keys = keys
            self.canApproveHere = canApproveHere
            self.backend = backend
            self.now = now
        }

        /// - Returns: false when `actionID` is not one of the knock actions
        /// - Throws: a `KnockFailure` when the decision did not go through
        @discardableResult
        public func respond(actionID: String, payload: Payload) async throws -> Bool {
            let approve: Bool
            switch actionID {
            case approveAction: approve = true
            case denyAction: approve = false
            default: return false
            }
            guard let host = payload.host, let appID = payload.appID, let ip = payload.ip, let code = payload.code else { throw KnockFailure.needsApp }
            if approve, !canApproveHere() { throw KnockFailure.needsApp }
            if let expiresAt = payload.expiresAt, expiresAt <= now() { throw KnockFailure.expired }
            // The server it came from is the one whose device id the push names, exactly. A push that does not say, or names a server this phone is not paired
            // with, is not answered from the notification: the request id and challenge are not sent to servers that did not ask for the decision.
            guard let deviceID = payload.deviceID, let server = servers.load().first(where: { $0.deviceID == deviceID && $0.approve }) else { throw KnockFailure.needsApp }
            let key: any SigningKey
            do { key = try keys.key(for: server.id) } catch { throw KnockFailure.noKey }
            let input = try KnockSigner(key: key, now: now).decision(requestID: payload.requestID, challenge: payload.challenge, approve: approve,
                                                                    ttlSeconds: approveSeconds, scope: .app, appID: appID, host: host, ip: ip, code: code)
            do { _ = try await backend(server, key).decide(input) } catch { throw KnockFailure(error) }
            return true
        }
    }
}
