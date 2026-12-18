import Foundation
import Testing
@testable import KnockieCore

@MainActor
struct APITests {
    private func api(_ world: World, now: @escaping @Sendable () -> Date = { Date() }, nonce: (@Sendable () -> String)? = nil) throws -> KnockAPI {
        let server = world.model.server
        let key = try world.keys.key(for: server.id)
        return KnockAPI(base: server.address.url, key: key, transport: world.server, now: now, nonce: nonce ?? KnockAPI.randomNonce)
    }

    @Test func signedStateCallWorks() async throws {
        let world = await World.paired()
        world.server.knock()
        let state = try await api(world).state()
        #expect(state.serverName == "Home" && state.device.approve && state.pending.count == 1)
    }

    @Test func requestCarriesTheDocumentedHeaderAndBodyHash() throws {
        let key = SoftwareKey()
        let api = KnockAPI(base: URL(string: "https://knock.example.com")!, key: key, transport: FakeServer(), now: { Date(timeIntervalSince1970: 1_765_740_000) }, nonce: { "NONCE" })
        let body = Data(#"{"a":1}"#.utf8)
        let request = try api.signedRequest("POST", "/v1/decisions?x=1", body: body)
        let parts = try #require(request.value(forHTTPHeaderField: "X-KK-Auth")).split(separator: ".").map(String.init)
        #expect(Array(parts.prefix(4)) == ["v1", key.keyID, "1765740000", "NONCE"])
        let message = "kk-api-v1\n\(key.keyID)\n1765740000\nNONCE\nPOST\n/v1/decisions?x=1\n" + KnockMessage.sha256Hex(body)
        #expect(SignatureCheck.verify(parts[4], of: message, publicKey: key.publicKeyText))
        #expect(KnockMessage.sha256Hex(Data()) == "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")
        #expect(request.url?.absoluteString == "https://knock.example.com/v1/decisions?x=1")
    }

    @Test func nonceIsFreshEveryTimeAndSixteenBytes() {
        let nonces = Set((0..<50).map { _ in KnockAPI.randomNonce() })
        #expect(nonces.count == 50)
        #expect(nonces.allSatisfy { Base64URL.decode($0)?.count == 16 && !$0.contains("=") })
    }

    @Test func aReplayedRequestIsRefused() async throws {
        let world = await World.paired()
        let api = try api(world, nonce: { "same-nonce-every-time" })
        _ = try await api.state()
        await #expect(throws: APIError.self) { try await api.state() }
    }

    @Test func aStaleClockIsRefusedAsUnauthorized() async throws {
        let world = await World.paired()
        let api = try api(world, now: { Date().addingTimeInterval(-300) })
        do { _ = try await api.state(); Issue.record("accepted") } catch { #expect(KnockFailure(error) == .unauthorized) }
    }

    @Test func approvalIsSignedOverWhatTheOwnerSawAndMakesASession() async throws {
        let world = await World.paired()
        let request = world.server.knock(host: "stats.example.com", ip: "198.51.100.7", code: "47")
        await world.model.refresh()
        await world.model.approve(world.model.pending[0], for: .eightHours)
        #expect(world.server.decisions == [.init(requestID: request.id, approve: true, ttlSeconds: 28800, scope: .app)])
        #expect(world.model.pending.isEmpty)
        #expect(world.model.sessions.count == 1 && world.model.sessions[0].host == "stats.example.com")
        #expect(world.presence.asked == ["stats.example.com"])
    }

    @Test func eventsStreamYieldsOneElementPerChange() async throws {
        let world = await World.paired()
        let stream = try await api(world).events()
        var iterator = stream.makeAsyncIterator()
        world.server.knock()
        try await iterator.next()
        world.server.knock()
        try await iterator.next()
        #expect(world.server.watcherCount == 1)
    }

    @Test func errorsMapToFailures() {
        #expect(KnockFailure(APIError(status: 404, code: "unknown_request")) == .unknownRequest)
        #expect(KnockFailure(APIError(status: 409, code: "already_decided")) == .alreadyDecided)
        #expect(KnockFailure(APIError(status: 410, code: "expired")) == .expired)
        #expect(KnockFailure(APIError(status: 403, code: "not_approver")) == .notApprover)
        #expect(KnockFailure(APIError(status: 403, code: "bad_signature")) == .badSignature)
        #expect(KnockFailure(APIError(status: 401, code: "unauthorized")) == .unauthorized)
        #expect(KnockFailure(APIError(status: 429)) == .rateLimited)
        #expect(KnockFailure(APIError(status: 502)) == .offline)
        #expect(KnockFailure(URLError(.notConnectedToInternet)) == .offline)
        #expect(KnockFailure(APIError(status: 500)) == .other)
        #expect(KnockFailure.alreadyDecided.isFinal && KnockFailure.expired.isFinal && !KnockFailure.offline.isFinal && !KnockFailure.badSignature.isFinal)
    }
}
