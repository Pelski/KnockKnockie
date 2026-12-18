import Foundation
import Security
import Synchronization

/// What the app asks of one server. Implemented by the real client and by whatever stands in for it.
public protocol KnockBackend: Sendable {
    func state() async throws -> ServerState
    func decide(_ input: DecisionInput) async throws -> KnockRequest
    func end(_ input: EndingInput) async throws -> [KnockSession]
    func undo(_ input: UndoInput) async throws -> KnockRequest
    func registerPush(_ registration: PushRegistration) async throws
    func removePush() async throws
    func removeDevice() async throws
    /// Opens the event stream and returns once it is open; one element per `change`. It ends when the connection does.
    func events() async throws -> AsyncThrowingStream<Void, any Error>
}

/// The client of one server's app API: every call signed with that server's key (`X-KK-Auth`).
public struct KnockAPI: KnockBackend {
    private let base: URL
    private let key: any SigningKey
    private let transport: any HTTPTransport
    private let now: @Sendable () -> Date
    private let nonce: @Sendable () -> String

    public init(base: URL, key: any SigningKey, transport: any HTTPTransport = URLSessionTransport(), now: @escaping @Sendable () -> Date = { Date() },
                nonce: @escaping @Sendable () -> String = KnockAPI.randomNonce) {
        self.base = base
        self.key = key
        self.transport = transport
        self.now = now
        self.nonce = nonce
    }

    /// 16 random bytes, base64url.
    public static func randomNonce() -> String {
        var bytes = [UInt8](repeating: 0, count: 16)
        let status = SecRandomCopyBytes(kSecRandomDefault, bytes.count, &bytes)
        precondition(status == errSecSuccess, "no randomness")
        return Base64URL.encode(bytes)
    }

    // MARK: Calls

    public func state() async throws -> ServerState {
        try await call("GET", "/v1/state", as: ServerState.self)
    }

    public func decide(_ input: DecisionInput) async throws -> KnockRequest {
        try await call("POST", "/v1/decisions", body: input, as: DecisionAnswer.self).request
    }

    public func end(_ input: EndingInput) async throws -> [KnockSession] {
        try await call("POST", "/v1/endings", body: input, as: EndingAnswer.self).sessions
    }

    public func undo(_ input: UndoInput) async throws -> KnockRequest {
        try await call("POST", "/v1/undo", body: input, as: DecisionAnswer.self).request
    }

    public func registerPush(_ registration: PushRegistration) async throws {
        _ = try await call("PUT", "/v1/push", body: registration, as: EmptyAnswer.self)
    }

    public func removePush() async throws {
        _ = try await call("DELETE", "/v1/push", as: EmptyAnswer.self)
    }

    public func removeDevice() async throws {
        _ = try await call("DELETE", "/v1/device", as: EmptyAnswer.self)
    }

    public func events() async throws -> AsyncThrowingStream<Void, any Error> {
        var request = try signedRequest("GET", "/v1/events", body: nil)
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        // The server speaks at least every 25 seconds; a stream silent for longer is dead.
        request.timeoutInterval = 70
        let (status, lines) = try await transport.stream(request)
        guard status == 200 else { throw APIError(status: status) }
        return AsyncThrowingStream(bufferingPolicy: .bufferingNewest(1)) { continuation in
            let task = Task {
                var parser = ServerSentEventParser()
                do {
                    for try await line in lines {
                        for event in parser.feed(line) where event.event == "change" { continuation.yield() }
                    }
                    continuation.finish()
                } catch {
                    continuation.finish(throwing: error)
                }
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }

    // MARK: Plumbing

    private func call<Answer: Decodable>(_ method: String, _ path: String, as answer: Answer.Type) async throws -> Answer {
        try await call(method, path, body: Optional<EmptyAnswer>.none, as: answer)
    }

    private func call<Body: Encodable, Answer: Decodable>(_ method: String, _ path: String, body: Body?, as answer: Answer.Type) async throws -> Answer {
        let data = try body.map { try WireCoding.encoder().encode($0) }
        let result = try await transport.send(try signedRequest(method, path, body: data))
        return try Self.answer(result, as: answer)
    }

    static func answer<Answer: Decodable>(_ result: HTTPResult, as answer: Answer.Type) throws -> Answer {
        guard (200..<300).contains(result.status) else { throw error(from: result) }
        if result.body.isEmpty, let empty = EmptyAnswer() as? Answer { return empty }
        return try WireCoding.decoder().decode(answer, from: result.body)
    }

    static func error(from result: HTTPResult) -> APIError {
        APIError(status: result.status, code: (try? JSONDecoder().decode(ErrorAnswer.self, from: result.body))?.error)
    }

    /// The request with its `X-KK-Auth`. `path` is what goes on the request line, query included.
    func signedRequest(_ method: String, _ path: String, body: Data?) throws -> URLRequest {
        guard let url = URL(string: path, relativeTo: base)?.absoluteURL else { throw URLError(.badURL) }
        var request = URLRequest(url: url)
        request.httpMethod = method
        request.httpBody = body
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if body != nil { request.setValue("application/json", forHTTPHeaderField: "Content-Type") }
        let seconds = Int(now().timeIntervalSince1970)
        let nonce = nonce()
        guard KnockMessage.isSignable(method, path, nonce) else { throw KnockFailure.other }
        let message = KnockMessage.api(keyID: key.keyID, timestamp: seconds, nonce: nonce, method: method, pathWithQuery: path, body: body ?? Data())
        let signature: String
        do { signature = try key.signature(of: message) } catch { throw KnockFailure.noKey }
        request.setValue("v1.\(key.keyID).\(seconds).\(nonce).\(signature)", forHTTPHeaderField: "X-KK-Auth")
        return request
    }
}
