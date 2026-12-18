import Foundation
import Security
import Synchronization
import Testing
@testable import KnockieCore

/// Answers every request with a canned body, so the transport's limits can be tried without a network.
final class StubProtocol: URLProtocol {
    nonisolated(unsafe) static var body = Data()
    nonisolated(unsafe) static var chunk = 64 << 10
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func startLoading() {
        let response = HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: [:])!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        var offset = 0
        while offset < Self.body.count {
            let end = min(offset + Self.chunk, Self.body.count)
            client?.urlProtocol(self, didLoad: Self.body[offset..<end])
            offset = end
        }
        client?.urlProtocolDidFinishLoading(self)
    }
    override func stopLoading() {}
}

@Suite(.serialized) struct TransportLimitTests {
    private func request() -> URLRequest { URLRequest(url: URL(string: "https://knock.example.com/v1/state")!) }

    @Test func aBodyUnderTheLimitArrivesWhole() async throws {
        StubProtocol.body = Data(repeating: 0x61, count: 300_000)
        let result = try await URLSessionTransport(protocolClasses: [StubProtocol.self]).send(request())
        #expect(result.status == 200 && result.body.count == 300_000)
    }

    @Test func aBodyOverTheLimitIsCutOff() async {
        StubProtocol.body = Data(repeating: 0x61, count: URLSessionTransport.maxBodyBytes + 1000)
        await #expect(throws: URLError.self) { try await URLSessionTransport(protocolClasses: [StubProtocol.self]).send(request()) }
    }

    @Test func aStreamLineOverTheLimitEndsTheStream() async throws {
        StubProtocol.body = Data(repeating: 0x61, count: URLSessionTransport.maxLineBytes + 10) + Data("\n".utf8)
        let (status, lines) = try await URLSessionTransport(protocolClasses: [StubProtocol.self]).stream(request())
        #expect(status == 200)
        await #expect(throws: URLError.self) { for try await _ in lines {} }
    }
}

struct ParserLimitTests {
    @Test func aHugeLineIsDroppedAndTheStreamGoesOn() {
        var parser = ServerSentEventParser()
        let huge = Array("data: ".utf8) + Array(repeating: UInt8(ascii: "x"), count: ServerSentEventParser.maxLineBytes * 3) + Array("\n\n".utf8)
        #expect(parser.feed(huge).isEmpty)
        #expect(parser.feed(Array("event: change\n\n".utf8)) == [ServerSentEvent(event: "change")])
    }

    @Test func dataBeyondTheCapIsNotBuffered() {
        var parser = ServerSentEventParser()
        let line = Array("data: ".utf8) + Array(repeating: UInt8(ascii: "y"), count: 8000) + Array("\n".utf8)
        var bytes = Array("event: change\n".utf8)
        for _ in 0..<100 { bytes += line }
        bytes += Array("\n".utf8)
        let events = parser.feed(bytes)
        #expect(events.count == 1)
        #expect(events[0].data.utf8.count <= ServerSentEventParser.maxDataBytes)
    }
}

@MainActor
struct FloodTests {
    @Test func aFloodOfEventsCausesFarFewerReadsThanEvents() async {
        let world = await World.paired()
        world.model.start()
        #expect(await eventually { world.model.phase == .ready && world.model.isLive })
        let reads = { world.server.calls.filter { $0 == "GET /v1/state" }.count }
        let before = reads()
        for _ in 0..<200 { world.server.knock(); await Task.yield() }
        #expect(await eventually { world.model.pending.count == 200 })
        #expect(reads() - before < 100)
        world.model.stop()
    }
}

@MainActor
struct PresenceDefaultTests {
    @Test func aModelNobodyGavePresenceToLetsNobodyIn() async {
        let world = World()
        world.server.makeToken()
        // A fresh app model, with the presence it has by default (not the test world's scripted one).
        let app = AppModel(store: MemoryServerStore(), keys: MemoryKeyStore(), transport: world.server, deviceName: "Test Phone", sleep: shortSleep)
        #expect(await app.pair(PairingInvite(address: ServerAddress("https://knock.example.com")!, token: "7WQ3H6N2K9XTA4B8VYZ0C1DFGM")))
        world.server.knock()
        let model = app.servers[0]
        await model.refresh()
        await model.approve(model.pending[0], for: .hour)
        #expect(world.server.decisions.isEmpty)
        #expect(model.pending.count == 1)
    }
}

@MainActor
struct ReadIntervalTests {
    @Test func eventDrivenReadsAreAtLeastTwoSecondsApart() async {
        #expect(ServerModel.minimumReadInterval >= .seconds(2))
        // Record every pause the model takes; none is actually waited.
        let pauses = Mutex<[Duration]>([])
        let record: @Sendable (Duration) async throws -> Void = { duration in
            pauses.withLock { $0.append(duration) }
            try await Task.sleep(for: .milliseconds(5))
        }
        let server = FakeServer()
        let keys = MemoryKeyStore()
        let app = AppModel(store: MemoryServerStore(), keys: keys, transport: server, deviceName: "Test Phone", sleep: record)
        server.makeToken()
        #expect(await app.pair(PairingInvite(address: ServerAddress("https://knock.example.com")!, token: "7WQ3H6N2K9XTA4B8VYZ0C1DFGM")))
        let model = app.servers[0]
        model.start()
        #expect(await eventually { model.isLive && model.phase == .ready })
        for _ in 0..<5 { server.knock(); try? await Task.sleep(for: .milliseconds(20)) }
        #expect(await eventually { pauses.withLock { $0.count } >= 2 })
        model.stop()
        let taken = pauses.withLock { $0 }
        #expect(!taken.isEmpty && taken.allSatisfy { $0 >= .seconds(2) })
    }
}

struct SigningFieldTests {
    @Test func fieldsWithControlCharactersAreNeverSigned() throws {
        let signer = KnockSigner(key: SoftwareKey())
        #expect(throws: KnockFailure.other) { try signer.decision(requestID: "r", challenge: "c\nkk-end-v1", approve: true, ttlSeconds: 60, appID: "a", host: "h", ip: "", code: "1") }
        #expect(throws: KnockFailure.other) { try signer.decision(requestID: "r", challenge: "c", approve: true, ttlSeconds: 60, appID: "a", host: "h\r", ip: "", code: "1") }
        #expect(throws: KnockFailure.other) { try signer.decision(requestID: "r", challenge: "c", approve: false, ttlSeconds: 0, appID: "a", host: "h", ip: "1.2.3.4\u{0}", code: "1") }
        #expect(throws: KnockFailure.other) { try signer.ending(sessionID: "s\n", challenge: "c") }
        #expect(throws: KnockFailure.other) { try signer.pairingProof(token: "T\u{7f}") }
        _ = try signer.decision(requestID: "r", challenge: "c", approve: true, ttlSeconds: 60, appID: "a", host: "stats.example.com", ip: "2001:db8::1", code: "47")
        #expect(KnockMessage.isSignable("plain", "", "ünïcode ok"))
        #expect(!KnockMessage.isSignable("tab\there"))
    }

    @Test func apiRequestsRefuseAControlCharacterInThePath() {
        let api = KnockAPI(base: URL(string: "https://knock.example.com")!, key: SoftwareKey(), transport: FakeServer())
        #expect(throws: KnockFailure.other) { try api.signedRequest("GET", "/v1/state?x=a%0Ab\n", body: nil) }
    }
}

/// Whether this host's keychain takes test items; where it does not, the test that needs it is reported as skipped, not passed.
enum KeychainProbe {
    static let works: Bool = {
        let query: [CFString: Any] = [kSecClass: kSecClassGenericPassword, kSecAttrService: "test.knockie.probe", kSecAttrAccount: UUID().uuidString]
        let status = SecItemAdd(query.merging([kSecValueData: Data("x".utf8)]) { _, new in new } as CFDictionary, nil)
        if status == errSecSuccess { SecItemDelete(query as CFDictionary) }
        return status == errSecSuccess
    }()
}

struct KeyStoreTests {
    @Test func aMissingKeyIsReportedNotMadeAndMakingIsExplicit() throws {
        let keys = MemoryKeyStore()
        let id = UUID()
        #expect(throws: KeyStoreFailure.missing) { try keys.key(for: id) }
        let made = try keys.makeKey(for: id)
        #expect(try keys.key(for: id).keyID == made.keyID)
    }

    @Test func aDeviceWithoutAnEnclaveRefusesSoftwareKeysUnlessAllowed() {
        let store = KeychainKeyStore(service: "test.knockie.\(UUID().uuidString)", useEnclave: false, allowsSoftware: false)
        let id = UUID()
        #expect(throws: KeyStoreFailure.noSecureHardware) { try store.makeKey(for: id) }
        #expect(throws: KeyStoreFailure.missing) { try store.key(for: id) }
    }

    @Test(.enabled(if: KeychainProbe.works, "the host keychain does not take test items"))
    func aKeyThatCannotBeLoadedIsNeitherDeletedNorReplaced() throws {
        let service = "test.knockie.\(UUID().uuidString)"
        let id = UUID()
        let query: [CFString: Any] = [kSecClass: kSecClassGenericPassword, kSecAttrService: service, kSecAttrAccount: id.uuidString]
        let added = SecItemAdd(query.merging([kSecValueData: Data("not a key".utf8)]) { _, new in new } as CFDictionary, nil)
        try #require(added == errSecSuccess)
        defer { SecItemDelete(query as CFDictionary) }
        let store = KeychainKeyStore(service: service, useEnclave: false, allowsSoftware: true)
        #expect(throws: KeyStoreFailure.unusable) { try store.key(for: id) }
        #expect(throws: KeyStoreFailure.unusable) { try store.key(for: id) }
        var probe = query
        probe[kSecReturnData] = true
        var item: CFTypeRef?
        #expect(SecItemCopyMatching(probe as CFDictionary, &item) == errSecSuccess)
    }
}

@MainActor
struct MissingKeyTests {
    @Test func aServerWhoseKeyIsGoneIsMarkedSo() async throws {
        let world = await World.paired()
        let server = world.model.server
        world.keys.removeKey(for: server.id)
        let app = AppModel(store: world.store, keys: world.keys, transport: world.server, deviceName: "Test Phone", sleep: shortSleep)
        #expect(app.servers.count == 1 && app.servers[0].hasKey == false)
        #expect(world.model.hasKey)
    }
}
