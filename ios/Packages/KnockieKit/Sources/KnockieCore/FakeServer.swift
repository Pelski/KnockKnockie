import CryptoKit
import Foundation
import Synchronization

/// An in-memory stand-in for a KnockKnockie server's app API, speaking the real wire: it checks `X-KK-Auth` (window, nonce, signature over the body hash) and
/// every decision and ending signature the way the real one does. Used by the tests and by the app's demo mode.
public final class FakeServer: HTTPTransport, Sendable {
    public struct Device: Sendable {
        public var id: String
        public var name: String
        public var publicKey: String
        public var keyID: String
        public var approve: Bool
        public var passHosts: [String]
    }

    /// What a decision that went through said.
    public struct Decision: Sendable, Hashable {
        public var requestID: String
        public var approve: Bool
        public var ttlSeconds: Int
        public var scope: ApprovalScope = .app
    }

    private struct Registered {
        var token: String
        var approve: Bool
    }

    private struct Storage {
        var serverName: String
        var tokens: [String: Registered] = [:]
        var devices: [String: Device] = [:]
        var requests: [KnockRequest] = []
        var sessions: [KnockSession] = []
        var entries: [LogEntry] = []
        var nonces: Set<String> = []
        var lastEndAll: [String: Int] = [:]
        var decisions: [Decision] = []
        var blocks: [BlockedAddress] = []
        var undos: [String] = []
        var pushes: [String: PushRegistration] = [:]
        var watchers: [UUID: AsyncThrowingStream<Data, any Error>.Continuation] = [:]
        var calls: [String] = []
        var failNext: Int?
        var failCode = "failure"
        var failPath: String?
        var unreachable = false
        var counter = 0
        var sessionBounds: ClosedRange<Int>?
        /// What the state says as `sessionBind`; nil plays a server from before session binding, which refuses `bind` like the real one did
        var sessionBind: SessionBind? = .off
    }

    private let storage: Mutex<Storage>
    private let now: @Sendable () -> Date

    public init(serverName: String = "Home", now: @escaping @Sendable () -> Date = { Date() }) {
        storage = Mutex(Storage(serverName: serverName))
        self.now = now
    }

    // MARK: Script

    /// Makes a pairing token, as `knockknockie pair` does.
    @discardableResult
    public func makeToken(_ token: String = "7WQ3H6N2K9XTA4B8VYZ0C1DFGM", approve: Bool = true) -> String {
        storage.withLock { $0.tokens[token] = Registered(token: token, approve: approve) }
        return token
    }

    /// Somebody presses Space on the gate's page.
    @discardableResult
    public func knock(host: String = "app.example.com", app: AppRef? = nil, ip: String = "198.51.100.7", country: String? = "PL", code: String = "47", client: Client? = Client(browser: "Safari", system: "iPhone"),
                      lifetime: TimeInterval = 120) -> KnockRequest {
        let request = storage.withLock { storage -> KnockRequest in
            storage.counter += 1
            let request = KnockRequest(id: UUID().uuidString.lowercased(), challenge: Base64URL.encode(Data((0..<16).map { _ in UInt8.random(in: 0...255) })), code: code,
                                       host: host, app: app, path: "/", ip: ip, country: country, client: client, createdAt: now(), expiresAt: now().addingTimeInterval(lifetime))
            storage.requests.append(request)
            return request
        }
        changed()
        return request
    }

    /// Sets what the next call to `path` (method and path, e.g. "POST /v1/decisions") answers with an error status instead of its work.
    /// - Parameter path: only a call to this path fails (the next call of any path when nil)
    public func failNext(status: Int, code: String = "failure", path: String? = nil) { storage.withLock { $0.failNext = status; $0.failCode = code; $0.failPath = path } }
    public func setUnreachable(_ value: Bool) { storage.withLock { $0.unreachable = value } }

    /// Makes the server hold every approval to these seconds (its `min_session` and `max_session`) and say what it gave, as a current server does.
    /// Without bounds it gives what was asked and says nothing, as a server that predates the answer does.
    public func setSessionBounds(_ bounds: ClosedRange<Int>?) { storage.withLock { $0.sessionBounds = bounds } }

    public func addSession(_ session: KnockSession) {
        storage.withLock { $0.sessions.append(session) }
        changed()
    }

    public func setApprove(_ approve: Bool) {
        storage.withLock { storage in storage.devices = storage.devices.mapValues { var device = $0; device.approve = approve; return device } }
        changed()
    }

    /// The server forgets every device, as `knockknockie devices remove` does.
    public func removeAllDevices() { storage.withLock { $0.devices = [:] } }

    /// Puts ready-made records on the server (demo mode, screenshots).
    public func seed(requests: [KnockRequest] = [], sessions: [KnockSession] = [], entries: [LogEntry] = []) {
        storage.withLock { storage in
            storage.requests += requests
            storage.sessions += sessions
            storage.entries += entries
        }
        changed()
    }

    /// Somebody else (another phone) decides a request.
    public func settle(requestID: String, as state: KnockRequest.State) {
        storage.withLock { storage in
            guard let index = storage.requests.firstIndex(where: { $0.id == requestID }) else { return }
            storage.requests[index].state = state
            storage.requests[index].decidedAt = now()
        }
        changed()
    }

    /// Ends all event streams, as a restarting server does.
    public func dropStreams() {
        let watchers = storage.withLock { storage in defer { storage.watchers = [:] }; return Array(storage.watchers.values) }
        for watcher in watchers { watcher.finish() }
    }

    /// The owner's session binding the server reports; nil plays a server without session binding.
    public var sessionBind: SessionBind? {
        get { storage.withLock { $0.sessionBind } }
        set { storage.withLock { $0.sessionBind = newValue } }
    }
    public var devices: [Device] { storage.withLock { Array($0.devices.values) } }
    public var decisions: [Decision] { storage.withLock { $0.decisions } }
    public var blocks: [BlockedAddress] { storage.withLock { $0.blocks } }
    /// The refusals that were taken back, oldest first
    public var undos: [String] { storage.withLock { $0.undos } }
    public var requests: [KnockRequest] { storage.withLock { $0.requests } }
    public var sessions: [KnockSession] { storage.withLock { $0.sessions } }
    public var pushes: [PushRegistration] { storage.withLock { Array($0.pushes.values) } }
    /// "METHOD path" of every call so far
    public var calls: [String] { storage.withLock { $0.calls } }
    public var watcherCount: Int { storage.withLock { $0.watchers.count } }

    private func changed() {
        let watchers = storage.withLock { Array($0.watchers.values) }
        for watcher in watchers { watcher.yield(Data("event: change\n".utf8)); watcher.yield(Data("\n".utf8)) }
    }

    // MARK: Transport

    public func send(_ request: URLRequest) async throws -> HTTPResult {
        if storage.withLock({ $0.unreachable }) { throw URLError(.cannotConnectToHost) }
        return handle(request)
    }

    public func stream(_ request: URLRequest) async throws -> (status: Int, lines: AsyncThrowingStream<Data, any Error>) {
        if storage.withLock({ $0.unreachable }) { throw URLError(.cannotConnectToHost) }
        guard let url = request.url, request.httpMethod == "GET", url.path == "/v1/events" else { return (404, AsyncThrowingStream { $0.finish() }) }
        if case .failure(let status) = authenticate(request) { return (status, AsyncThrowingStream { $0.finish() }) }
        storage.withLock { $0.calls.append("GET /v1/events") }
        let id = UUID()
        let (lines, continuation) = AsyncThrowingStream<Data, any Error>.makeStream()
        storage.withLock { $0.watchers[id] = continuation }
        continuation.onTermination = { [weak self] _ in self?.storage.withLock { _ = $0.watchers.removeValue(forKey: id) } }
        continuation.yield(Data(": connected\n".utf8))
        continuation.yield(Data("\n".utf8))
        return (200, lines)
    }

    private enum Auth {
        case device(Device)
        case failure(Int)
    }

    private func respond(_ status: Int, _ value: some Encodable) -> HTTPResult {
        HTTPResult(status: status, body: (try? WireCoding.encoder().encode(value)) ?? Data())
    }

    private func error(_ status: Int, _ code: String) -> HTTPResult {
        HTTPResult(status: status, body: Data("{\"error\":\"\(code)\"}".utf8))
    }

    /// Checks `X-KK-Auth` the way the real server does: shape, ±60 s, known key, signature, nonce not seen.
    private func authenticate(_ request: URLRequest) -> Auth {
        guard let header = request.value(forHTTPHeaderField: "X-KK-Auth"), let url = request.url else { return .failure(401) }
        let parts = header.split(separator: ".", omittingEmptySubsequences: false).map(String.init)
        guard parts.count == 5, parts[0] == "v1", let seconds = Int(parts[2]), abs(seconds - Int(now().timeIntervalSince1970)) <= 60 else { return .failure(401) }
        let keyID = parts[1], nonce = parts[3], signature = parts[4]
        let path = url.path + (url.query.map { "?" + $0 } ?? "")
        let message = KnockMessage.api(keyID: keyID, timestamp: seconds, nonce: nonce, method: request.httpMethod ?? "GET", pathWithQuery: path, body: request.httpBody ?? Data())
        return storage.withLock { storage in
            guard let device = storage.devices.values.first(where: { $0.keyID == keyID }),
                  SignatureCheck.verify(signature, of: message, publicKey: device.publicKey) else { return .failure(401) }
            guard storage.nonces.insert("\(keyID).\(nonce)").inserted else { return .failure(401) }
            return .device(device)
        }
    }

    private func handle(_ request: URLRequest) -> HTTPResult {
        guard let url = request.url, let method = request.httpMethod else { return error(400, "bad_request") }
        let path = url.path
        storage.withLock { $0.calls.append("\(method) \(path)") }
        if let (status, code) = storage.withLock({ storage -> (Int, String)? in
            guard let status = storage.failNext, storage.failPath == nil || storage.failPath == path else { return nil }
            storage.failNext = nil
            return (status, storage.failCode)
        }) { return error(status, code) }
        if method == "POST", path == "/v1/pair" { return pair(request) }
        let device: Device
        switch authenticate(request) {
        case .failure(let status): return error(status, "unauthorized")
        case .device(let found): device = found
        }
        let body = request.httpBody ?? Data()
        switch (method, path) {
        case ("GET", "/v1/state"): return state(device)
        case ("POST", "/v1/decisions"): return decide(body, device: device)
        case ("POST", "/v1/endings"): return end(body, device: device)
        case ("POST", "/v1/undo"): return undo(body, device: device)
        case ("PUT", "/v1/push"):
            guard let registration = try? WireCoding.decoder().decode(PushRegistration.self, from: body) else { return error(400, "bad_request") }
            storage.withLock { $0.pushes[device.id] = registration }
            return respond(200, EmptyAnswer())
        case ("DELETE", "/v1/push"):
            storage.withLock { _ = $0.pushes.removeValue(forKey: device.id) }
            return respond(200, EmptyAnswer())
        case ("DELETE", "/v1/device"):
            storage.withLock { _ = $0.devices.removeValue(forKey: device.id); _ = $0.pushes.removeValue(forKey: device.id) }
            return respond(200, EmptyAnswer())
        default: return error(404, "not_found")
        }
    }

    private func pair(_ request: URLRequest) -> HTTPResult {
        guard let body = try? WireCoding.decoder().decode(PairRequest.self, from: request.httpBody ?? Data()), let key = Base64URL.decode(body.publicKey),
              let point = try? P256.Signing.PublicKey(x963Representation: key) else { return error(400, "bad_request") }
        let keyID = SHA256.hash(data: point.x963Representation).prefix(8).map { String(format: "%02x", $0) }.joined()
        let message = KnockMessage.pair(keyID: keyID, token: body.token)
        guard SignatureCheck.verify(body.proof, of: message, publicKey: body.publicKey) else { return error(400, "bad_proof") }
        return storage.withLock { storage in
            guard let registered = storage.tokens.removeValue(forKey: body.token) else { return error(403, "invalid_token") }
            let device = Device(id: UUID().uuidString.lowercased(), name: body.name, publicKey: body.publicKey, keyID: keyID, approve: registered.approve, passHosts: [])
            storage.devices[device.id] = device
            return respond(200, PairAnswer(deviceID: device.id, keyID: keyID, approve: device.approve, serverName: storage.serverName))
        }
    }

    private func state(_ device: Device) -> HTTPResult {
        storage.withLock { storage in
            let moment = now()
            let pending = storage.requests.filter { $0.state == .pending && $0.expiresAt > moment }
            let sessions = storage.sessions.filter { $0.expiresAt > moment }.map { session -> KnockSession in
                var session = session
                session.grants.removeAll { $0.expiresAt <= moment }
                return session
            }
            let blocked = storage.blocks.filter { $0.until > moment }.sorted { $0.since > $1.since }
            return respond(200, ServerState(serverName: storage.serverName, device: DeviceInfo(name: device.name, approve: device.approve, passHosts: device.passHosts),
                                            pending: pending, sessions: sessions, entries: storage.entries, blocked: blocked, sessionBind: storage.sessionBind))
        }
    }

    private func decide(_ body: Data, device: Device) -> HTTPResult {
        guard let input = try? WireCoding.decoder().decode(DecisionInput.self, from: body) else { return error(400, "bad_request") }
        let outcome = storage.withLock { storage -> HTTPResult in
            guard device.approve else { return error(403, "not_approver") }
            // A server from before session binding rejects the unknown field.
            if input.bind != nil, storage.sessionBind == nil { return error(400, "bad_request") }
            guard let index = storage.requests.firstIndex(where: { $0.id == input.requestID }) else { return error(404, "unknown_request") }
            var request = storage.requests[index]
            guard request.state == .pending else { return error(409, "already_decided") }
            guard request.expiresAt > now() else { return error(410, "expired") }
            let message = KnockMessage.decision(requestID: request.id, challenge: request.challenge, approve: input.approve, ttlSeconds: input.approve ? input.ttlSeconds : 0,
                                                scope: input.scope, appID: request.app.id, host: request.host, ip: request.ip ?? "", code: request.code, bind: input.bind)
            guard SignatureCheck.verify(input.signature, of: message, publicKey: device.publicKey) else { return error(403, "bad_signature") }
            request.state = input.approve ? .approved : .denied
            request.decidedAt = now()
            request.decidedBy = device.name
            if input.approve { request.bind = input.bind }
            storage.requests[index] = request
            storage.decisions.append(Decision(requestID: request.id, approve: input.approve, ttlSeconds: input.ttlSeconds, scope: input.scope))
            if !input.approve {
                // A refusal blocks the address from asking again for 30 minutes, and goes into the history as one that can be taken back.
                let until = now().addingTimeInterval(30 * 60)
                storage.blocks.removeAll { $0.ip == request.ip && request.ip != nil }
                storage.blocks.append(BlockedAddress(requestID: request.id, challenge: request.challenge, ip: request.ip, country: request.country, host: request.host,
                                                     path: request.path, client: request.client, app: request.app, since: now(), until: until))
                storage.entries.insert(LogEntry(id: request.id, kind: .denied, host: request.host, app: request.app, path: request.path, ip: request.ip, country: request.country,
                                                client: request.client, at: request.createdAt, outcome: .denied, decidedBy: device.name, decidedAt: now(), requestID: request.id,
                                                undoable: true, blockedUntil: until, challenge: request.challenge), at: 0)
            }
            var granted: Int?
            if input.approve {
                let seconds = storage.sessionBounds.map { min(max(input.ttlSeconds, $0.lowerBound), $0.upperBound) } ?? input.ttlSeconds
                if storage.sessionBounds != nil { granted = seconds }
                let expires = now().addingTimeInterval(TimeInterval(seconds))
                let grant = Grant(app: input.scope == .all ? Grant.everything : request.app.id, appName: input.scope == .all ? nil : request.app.name, expiresAt: expires,
                                  requestID: request.id, approvedBy: device.name)
                // A browser that is let in again keeps its session: the new approval adds a grant (or renews the one it has).
                if let index = storage.sessions.firstIndex(where: { $0.host == request.host && $0.ip == request.ip }) {
                    storage.sessions[index].grants.removeAll { $0.app == grant.app }
                    storage.sessions[index].grants.append(grant)
                    if input.bind == .address { storage.sessions[index].bind = .address; storage.sessions[index].bindIP = request.ip }
                    storage.sessions[index].challenge = Base64URL.encode(Data((0..<16).map { _ in UInt8.random(in: 0...255) }))
                } else {
                    storage.sessions.append(KnockSession(id: UUID().uuidString.lowercased(), challenge: Base64URL.encode(Data((0..<16).map { _ in UInt8.random(in: 0...255) })),
                                                         requestID: request.id, host: request.host, ip: request.ip, country: request.country, client: request.client,
                                                         createdAt: now(), grants: [grant], bind: input.bind == .address ? .address : nil,
                                                         bindIP: input.bind == .address ? request.ip : nil))
                }
            }
            return respond(200, DecisionAnswer(request: request, ttlSeconds: granted))
        }
        if outcome.status == 200 { changed() }
        return outcome
    }

    private func undo(_ body: Data, device: Device) -> HTTPResult {
        guard let input = try? WireCoding.decoder().decode(UndoInput.self, from: body) else { return error(400, "bad_request") }
        let outcome = storage.withLock { storage -> HTTPResult in
            guard device.approve else { return error(403, "not_approver") }
            guard let index = storage.requests.firstIndex(where: { $0.id == input.requestID }) else { return error(404, "unknown_request") }
            var request = storage.requests[index]
            guard SignatureCheck.verify(input.signature, of: KnockMessage.undo(requestID: request.id, challenge: request.challenge), publicKey: device.publicKey) else {
                return error(403, "bad_signature")
            }
            // Repeating a successful undo answers the same again and changes nothing.
            if request.undone == true { return respond(200, DecisionAnswer(request: request)) }
            guard request.state == .denied, storage.blocks.contains(where: { $0.requestID == request.id && $0.until > now() }) else { return error(409, "nothing_to_undo") }
            storage.blocks.removeAll { $0.requestID == request.id }
            request.undone = true
            storage.requests[index] = request
            if let entry = storage.entries.firstIndex(where: { $0.requestID == request.id }) {
                storage.entries[entry].undoable = nil
                storage.entries[entry].blockedUntil = nil
                storage.entries[entry].challenge = nil
                storage.entries[entry].undone = true
                storage.entries[entry].undoneAt = now()
                storage.entries[entry].undoneBy = device.name
            }
            storage.undos.append(request.id)
            return respond(200, DecisionAnswer(request: request))
        }
        if outcome.status == 200 { changed() }
        return outcome
    }

    private func end(_ body: Data, device: Device) -> HTTPResult {
        guard let input = try? WireCoding.decoder().decode(EndingInput.self, from: body) else { return error(400, "bad_request") }
        let outcome = storage.withLock { storage -> HTTPResult in
            guard device.approve else { return error(403, "not_approver") }
            if input.all {
                guard let timestamp = input.timestamp, abs(timestamp - Int(now().timeIntervalSince1970)) <= 120, timestamp > (storage.lastEndAll[device.id] ?? 0),
                      SignatureCheck.verify(input.signature, of: KnockMessage.endAll(timestamp: timestamp), publicKey: device.publicKey) else { return error(403, "bad_signature") }
                storage.lastEndAll[device.id] = timestamp
                storage.sessions = []
            } else {
                guard let id = input.sessionID, let session = storage.sessions.first(where: { $0.id == id }) else { return error(404, "unknown_session") }
                if let grant = input.appID {
                    guard session.grants.contains(where: { $0.app == grant }) else { return error(404, "unknown_session") }
                    guard SignatureCheck.verify(input.signature, of: KnockMessage.endGrant(sessionID: id, challenge: session.challenge, appID: grant), publicKey: device.publicKey) else {
                        return error(403, "bad_signature")
                    }
                    storage.sessions = storage.sessions.compactMap { session in
                        guard session.id == id else { return session }
                        var session = session
                        session.grants.removeAll { $0.app == grant }
                        session.challenge = Base64URL.encode(Data((0..<16).map { _ in UInt8.random(in: 0...255) }))
                        return session.grants.isEmpty ? nil : session
                    }
                } else {
                    guard SignatureCheck.verify(input.signature, of: KnockMessage.end(sessionID: id, challenge: session.challenge), publicKey: device.publicKey) else {
                        return error(403, "bad_signature")
                    }
                    storage.sessions.removeAll { $0.id == id }
                }
            }
            return respond(200, EndingAnswer(sessions: storage.sessions))
        }
        if outcome.status == 200 { changed() }
        return outcome
    }
}
