import Foundation
import Testing
@testable import KnockieCore

@MainActor
struct SessionNameTests {
    /// A world whose server lists two active sessions, read once.
    private func activeWorld() async -> World {
        let world = await World.paired()
        let now = Date()
        for (id, host) in [("s1", "home.example.com"), ("s2", "photos.example.com")] {
            world.server.addSession(KnockSession(id: id, challenge: "c-\(id)", host: host, ip: "203.0.113.44", createdAt: now, grants: [Grant(app: "*", expiresAt: now.addingTimeInterval(3600))]))
        }
        await world.model.refresh()
        return world
    }

    @Test func aNameIsTrimmedKeptPerSessionAndClearedByNothing() async {
        let world = await activeWorld()
        let (first, second) = (world.model.sessions[0], world.model.sessions[1])
        world.model.rename(first, to: "  Laptop Ani \n")
        #expect(world.model.name(of: first) == "Laptop Ani" && world.model.name(of: second) == nil)
        #expect(world.sessionNames.load(for: world.model.id) == ["s1": "Laptop Ani"])

        world.model.rename(first, to: "Laptop Ola")
        #expect(world.model.name(of: first) == "Laptop Ola")
        world.model.rename(first, to: "   ")
        #expect(world.model.name(of: first) == nil && world.sessionNames.load(for: world.model.id).isEmpty)
        world.model.rename(second, to: "Desk")
        world.model.rename(second, to: nil)
        #expect(world.model.sessionNames.isEmpty && world.sessionNames.load(for: world.model.id).isEmpty)
    }

    @Test func aNameStaysOnThePhone() async {
        let world = await activeWorld()
        let calls = world.server.calls
        let sessions = world.server.sessions
        world.model.rename(world.model.sessions[0], to: "Laptop Ani")
        await world.model.refresh()
        // Not a single call went out because of it, and the session the server holds is what it was.
        #expect(world.server.calls == calls + ["GET /v1/state"])
        #expect(world.server.sessions == sessions)
    }

    @Test func aNameIsKeptForTheSameSessionAfterARelaunchAndForNoOtherPairing() async {
        let world = await activeWorld()
        world.model.rename(world.model.sessions[0], to: "Laptop Ani")
        #expect(world.sessionNames.load(for: UUID()).isEmpty, "keyed by the pairing")

        let relaunched = AppModel(store: world.store, keys: world.keys, transport: world.server, approvalDefaults: world.approvalDefaults, sessionNames: world.sessionNames,
                                  deviceName: "Test Phone", sleep: shortSleep)
        #expect(relaunched.servers[0].sessionNames == ["s1": "Laptop Ani"], "there before the first read")
        await relaunched.servers[0].refresh()
        #expect(relaunched.servers[0].name(of: relaunched.servers[0].sessions[0]) == "Laptop Ani")
    }

    @Test func aNameIsForgottenWhenTheServerStopsListingItsSessionAndNeverComesBack() async {
        let world = await activeWorld()
        world.model.rename(world.model.sessions[0], to: "Laptop Ani")
        world.model.rename(world.model.sessions[1], to: "Desk")
        let ended = world.model.sessions[0]
        await world.model.end(ended)
        #expect(world.model.sessions.map(\.id) == ["s2"])
        #expect(world.model.sessionNames == ["s2": "Desk"] && world.sessionNames.load(for: world.model.id) == ["s2": "Desk"])

        // The same id showing up again is a different session as far as the person is concerned.
        world.server.addSession(ended)
        await world.model.refresh()
        #expect(world.model.name(of: ended) == nil)
        // And a session that is not listed cannot be named.
        world.model.rename(KnockSession(id: "gone", challenge: "c", createdAt: Date(), grants: []), to: "Ghost")
        #expect(world.model.sessionNames == ["s2": "Desk"])
    }

    @Test func aReadThatFailsForgetsNothing() async {
        let world = await activeWorld()
        world.model.rename(world.model.sessions[0], to: "Laptop Ani")
        world.server.setUnreachable(true)
        await world.model.refresh()
        #expect(world.model.refreshFailure == .offline)
        #expect(world.model.sessionNames == ["s1": "Laptop Ani"] && world.sessionNames.load(for: world.model.id) == ["s1": "Laptop Ani"])
    }

    @Test func unpairingForgetsTheNames() async throws {
        let world = await activeWorld()
        world.model.rename(world.model.sessions[0], to: "Laptop Ani")
        let id = world.model.id
        try await world.app.unpair(world.model, remotely: false)
        #expect(world.sessionNames.load(for: id).isEmpty)
    }

    @Test func aNameIsCutToItsLengthAndLineBreaksBecomeSpaces() {
        #expect(SessionName.normalized("  Laptop\n  Ani  ") == "Laptop Ani")
        #expect(SessionName.normalized("\n\t ") == nil && SessionName.normalized("") == nil && SessionName.normalized(nil) == nil)
        let long = String(repeating: "ab ", count: 40)
        let cut = SessionName.normalized(long)
        #expect(cut != nil && cut!.count <= SessionName.maximumLength && cut == cut!.trimmingCharacters(in: .whitespaces))
        #expect(SessionName.normalized("Zażółć gęślą jaźń 🖥️") == "Zażółć gęślą jaźń 🖥️")
    }
}

struct SessionNameStorageTests {
    @Test func theUserDefaultsStoreKeepsOneEntryPerServerAndDropsAnEmptyOne() {
        let name = "knockie.tests." + UUID().uuidString
        let defaults = UserDefaults(suiteName: name)!
        defer { defaults.removePersistentDomain(forName: name) }
        let store = UserDefaultsSessionNameStore(defaults)
        let (home, office) = (UUID(), UUID())
        store.save(["s1": "Laptop Ani"], for: home)
        #expect(UserDefaultsSessionNameStore(defaults).load(for: home) == ["s1": "Laptop Ani"] && store.load(for: office).isEmpty)
        store.save([:], for: home)
        #expect(defaults.data(forKey: UserDefaultsSessionNameStore.key(for: home)) == nil)

        store.save(["s1": "x"], for: office)
        defaults.set(Data("not json".utf8), forKey: UserDefaultsSessionNameStore.key(for: office))
        #expect(store.load(for: office).isEmpty, "unreadable is none")
        store.remove(for: office)
        #expect(defaults.data(forKey: UserDefaultsSessionNameStore.key(for: office)) == nil)
    }
}
