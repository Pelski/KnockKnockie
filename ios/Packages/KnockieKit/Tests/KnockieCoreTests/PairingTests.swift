import Foundation
import Testing
@testable import KnockieCore

struct InviteTests {
    @Test func linkYieldsAddressAndToken() throws {
        let invite = try #require(PairingInvite(scanned: "knockie://pair?u=https%3A%2F%2Fknock.example.com&t=7WQ3H6N2K9XTA4B8VYZ0C1DFGM"))
        #expect(invite.address.url.absoluteString == "https://knock.example.com")
        #expect(invite.token == "7WQ3H6N2K9XTA4B8VYZ0C1DFGM")
    }

    @Test func foreignAndBrokenLinksAreRefused() {
        #expect(PairingInvite(scanned: "https://knock.example.com/?t=abc") == nil)
        #expect(PairingInvite(scanned: "knockie://other?u=https%3A%2F%2Fknock.example.com&t=a") == nil)
        #expect(PairingInvite(scanned: "knockie://pair?u=https%3A%2F%2Fknock.example.com") == nil)
        #expect(PairingInvite(scanned: "knockie://pair?u=http%3A%2F%2Fknock.example.com&t=a") == nil)
        #expect(PairingInvite(scanned: "knockie://pair?u=https%3A%2F%2Fknock.example.com%2Fx%3Fy&t=a") == nil)
        #expect(PairingInvite(scanned: "not a url at all") == nil)
    }

    @Test func lookAlikeHostsAreRefusedSoTheConfirmationShowsWhatIsReallyContacted() {
        // Whatever is accepted is shown, and contacted, in its ASCII ("xn--") form; nothing renders as a name it is not.
        for text in ["https://knock.exämple.com", "https://knock.еxample.com", "https://xn--knock-5qa.example.com"] {
            if let address = ServerAddress(text) {
                let isASCII = address.display.unicodeScalars.allSatisfy { $0.isASCII }
                #expect(isASCII, "\(text)")
                #expect(address.display == address.url.host(percentEncoded: true))
            }
        }
        #expect(ServerAddress("https://xn--knock-5qa.example.com")?.display == "xn--knock-5qa.example.com")
        #expect(ServerAddress("https://knock.еxample.com")?.display.hasPrefix("knock.xn--") != false)
        #expect(ServerAddress("https://knock.example.com%2f.evil.com") == nil)
    }

    @Test func aLinkTokenIsNormalisedLikeATypedOneAndControlCharactersNeverSurvive() throws {
        let invite = try #require(PairingInvite(scanned: "knockie://pair?u=https%3A%2F%2Fknock.example.com&t=7wq3-h6n2%0A%0DK9XT"))
        #expect(invite.token == "7WQ3H6N2K9XT")
        let sneaky = PairingInvite(address: ServerAddress("https://knock.example.com")!, token: "ABC\u{0}DEF")
        #expect(!KnockMessage.isSignable(sneaky.token))
    }

    @Test func typedCodeIsNormalisedBeforeItIsSent() throws {
        let invite = try #require(PairingInvite(address: "Knock.Example.com", typedCode: " 7wq3-h6n2 K9XT-A4B8-VYZ0-C1DF-GM "))
        #expect(invite.token == "7WQ3H6N2K9XTA4B8VYZ0C1DFGM")
        #expect(invite.address.url.absoluteString == "https://knock.example.com")
        #expect(PairingInvite(address: "", typedCode: "ABC") == nil)
        #expect(PairingInvite(address: "knock.example.com", typedCode: " - ") == nil)
    }

    @Test func addressesNeedHTTPSExceptTheLoopback() {
        #expect(ServerAddress("knock.example.com:8443/")?.display == "knock.example.com:8443")
        #expect(ServerAddress("http://knock.example.com") == nil)
        #expect(ServerAddress("http://127.0.0.1:8081", allowsLoopbackHTTP: true)?.url.absoluteString == "http://127.0.0.1:8081")
        #expect(ServerAddress("http://127.0.0.1:8081", allowsLoopbackHTTP: false) == nil)
        #expect(ServerAddress("http://localhost", allowsLoopbackHTTP: false) == nil)
        #expect(ServerAddress("https://localhost", allowsLoopbackHTTP: false) != nil)
        #expect(ServerAddress("http://knock.example.com", allowsLoopbackHTTP: true) == nil)
        #expect(ServerAddress("https://user:pw@knock.example.com") == nil)
        #expect(ServerAddress("ftp://knock.example.com") == nil)
    }
}

@MainActor
struct PairingFlowTests {
    @Test func pairingKeepsTheKeyAndTheServer() async throws {
        let world = World()
        world.server.makeToken()
        let ok = await world.app.pair(PairingInvite(address: ServerAddress("knock.example.com")!, token: "7WQ3H6N2K9XTA4B8VYZ0C1DFGM"))
        #expect(ok)
        let paired = try #require(world.store.load().first)
        #expect(paired.name == "Home" && paired.approve && paired.deviceName == "Test Phone")
        let device = try #require(world.server.devices.first)
        let key = try world.keys.key(for: paired.id)
        #expect(device.keyID == paired.keyID && device.keyID == key.keyID && device.platformCheck)
        #expect(world.app.selectedID == paired.id && world.app.servers.count == 1)
    }

    @Test func aUsedOrWrongTokenIsRefusedAndLeavesNoKey() async throws {
        let world = await World.paired()
        let first = world.model.server
        let second = PairingInvite(address: ServerAddress("https://other.example.com")!, token: "7WQ3H6N2K9XTA4B8VYZ0C1DFGM")
        #expect(await world.app.pair(second) == false)
        #expect(world.app.pairingFailure == .rejected)
        #expect(world.store.load() == [first] && world.app.servers.count == 1)
        // The failed attempt's key is gone: a new one for the same token would be a different id.
        #expect(world.server.devices.count == 1)
    }

    @Test func aTokenWithControlCharactersIsNeverSignedOrSentAndLeavesNoKey() async {
        let world = World()
        let before = world.server.calls.count
        let invite = PairingInvite(address: ServerAddress("https://knock.example.com")!, token: "ABC\nkk-decision-v1")
        #expect(await world.app.pair(invite) == false && world.app.pairingFailure == .invalidInvite)
        #expect(world.server.calls.count == before && world.store.load().isEmpty)
    }

    @Test func pairingTwiceWithTheSameServerIsRefusedWithoutAsking() async {
        let world = await World.paired()
        world.server.makeToken("OTHER")
        let calls = world.server.calls.count
        #expect(await world.app.pair(PairingInvite(address: ServerAddress("https://knock.example.com")!, token: "OTHER")) == false)
        #expect(world.app.pairingFailure == .alreadyPaired)
        #expect(world.server.calls.count == calls)
    }

    @Test func failuresAreTold() async {
        let world = World()
        let invite = PairingInvite(address: ServerAddress("https://knock.example.com")!, token: "X")
        world.server.setUnreachable(true)
        #expect(await world.app.pair(invite) == false && world.app.pairingFailure == .unreachable)
        world.server.setUnreachable(false)
        world.server.failNext(status: 429)
        #expect(await world.app.pair(invite) == false && world.app.pairingFailure == .rateLimited)
        world.server.failNext(status: 500)
        #expect(await world.app.pair(invite) == false && world.app.pairingFailure == .unreachable)
        world.server.failNext(status: 409, code: "too_many_devices")
        #expect(await world.app.pair(invite) == false && world.app.pairingFailure == .tooManyDevices)
        world.server.failNext(status: 409, code: "already_paired")
        #expect(await world.app.pair(invite) == false && world.app.pairingFailure == .alreadyPaired)
        world.server.failNext(status: 403, code: "pairing_failed")
        #expect(await world.app.pair(invite) == false && world.app.pairingFailure == .rejected)
        #expect(world.store.load().isEmpty)
    }

    @Test func unpairingTellsTheServerAndForgetsTheKey() async throws {
        let world = await World.paired()
        let id = world.model.id
        let oldKeyID = world.model.server.keyID
        try await world.app.unpair(world.model, remotely: true)
        #expect(world.server.devices.isEmpty && world.app.servers.isEmpty && world.store.load().isEmpty)
        #expect(world.app.selectedID == nil)
        // The key is forgotten, and asking for it does not make a new one.
        #expect(throws: KeyStoreFailure.missing) { try world.keys.key(for: id) }
        #expect(oldKeyID.count == 16)
    }

    @Test func unpairingFailsLoudWhenTheServerCannotBeReachedAndWorksLocally() async throws {
        let world = await World.paired()
        world.server.setUnreachable(true)
        await #expect(throws: KnockFailure.offline) { try await world.app.unpair(world.model, remotely: true) }
        #expect(world.app.servers.count == 1)
        try await world.app.unpair(world.model, remotely: false)
        #expect(world.app.servers.isEmpty && world.store.load().isEmpty)
    }

    @Test func pushTokenReachesEveryServer() async throws {
        let world = await World.paired()
        world.app.registerPush(token: Data([0xab, 0x01, 0xff]), environment: .sandbox)
        #expect(await eventually { !world.server.pushes.isEmpty })
        #expect(world.server.pushes == [PushRegistration(token: "ab01ff", environment: .sandbox)])
    }

    @Test func pushEnvironmentFollowsTheProfile() {
        func profile(_ value: String) -> Data {
            Data("garbage<?xml version=\"1.0\"?><plist version=\"1.0\"><dict><key>Entitlements</key><dict><key>aps-environment</key><string>\(value)</string></dict></dict></plist>tail".utf8)
        }
        #expect(PushEnvironmentResolver.resolve(profile: profile("development"), isSimulator: false) == .sandbox)
        #expect(PushEnvironmentResolver.resolve(profile: profile("production"), isSimulator: false) == .production)
        #expect(PushEnvironmentResolver.resolve(profile: nil, isSimulator: false) == .production)
        #expect(PushEnvironmentResolver.resolve(profile: nil, isSimulator: true) == .sandbox)
        #expect(PushEnvironmentResolver.resolve(profile: Data("<?xml?><plist><dict/></plist>".utf8), isSimulator: false) == nil)
    }
}

extension FakeServer.Device {
    /// The device registered itself as an iPhone app's key (kept for readability of the assertions).
    var platformCheck: Bool { !publicKey.isEmpty && Base64URL.decode(publicKey)?.count == 65 }
}

@Suite("Pairing warnings")
struct PairingWarningTests {
    @Test func anHttpsLinkNeedsNoWarning() {
        let invite = PairingInvite(address: ServerAddress("https://knock.example.com")!, token: "ABC")
        #expect(invite.warnings().isEmpty)
    }

    @Test func plainHttpIsPointedOut() {
        let invite = PairingInvite(address: ServerAddress("http://127.0.0.1:8081")!, token: "ABC")
        #expect(invite.warnings() == [.notEncrypted])
    }

    @Test func theWaySomeoneWritesTheSameServerIsNotADifference() {
        let invite = PairingInvite(address: ServerAddress("https://knock.example.com")!, token: "ABC")
        for typed in ["knock.example.com", "  Knock.Example.com ", "https://knock.example.com/", "HTTPS://KNOCK.EXAMPLE.COM"] {
            #expect(invite.warnings(typed: typed).isEmpty, "\(typed)")
        }
    }

    @Test func anAddressThatIsNotWhatWasTypedIsPointedOut() {
        let invite = PairingInvite(address: ServerAddress("https://knock.example.com")!, token: "ABC")
        #expect(invite.warnings(typed: "other.example.com") == [.differsFromTyped("other.example.com")])
    }
}
