import Foundation
import Testing
@testable import KnockieCore

@MainActor
struct ApprovalDefaultsTests {
    private let grafana = AppRef(id: "grafana", name: "Grafana")

    @Test func aServerStartsWithOneHourAndOnlyTheApplication() async {
        let world = await World.paired()
        #expect(world.model.approvalDefaults == ApprovalDefaults(duration: .hour, scope: .app))
        let request = world.server.knock(host: "home.example.com", app: grafana)
        await world.model.refresh()
        await world.model.approveWithDefaults(world.model.pending[0])
        // Straight to the presence check, no choice in between, and what is signed is the default.
        #expect(world.presence.prompts.map(\.scope) == [.app])
        #expect(world.server.decisions == [.init(requestID: request.id, approve: true, ttlSeconds: 3600, scope: .app)])
        #expect(world.model.approvalDefaults == .standard && world.approvalDefaults.load(for: world.model.id) == .standard)
    }

    @Test func aOneOffChoiceIsSignedButNeverSaved() async {
        let world = await World.paired()
        let request = world.server.knock()
        await world.model.refresh()
        await world.model.approve(world.model.pending[0], for: .week, scope: .all)
        #expect(world.server.decisions == [.init(requestID: request.id, approve: true, ttlSeconds: 604_800, scope: .all)])
        #expect(world.model.approvalDefaults == .standard)
        // The next plain approval is the narrow default again, not the broad one-off.
        let next = world.server.knock(host: "b.example.com", code: "08")
        await world.model.refresh()
        await world.model.approveWithDefaults(world.model.pending.first { $0.id == next.id }!)
        #expect(world.server.decisions.last == .init(requestID: next.id, approve: true, ttlSeconds: 3600, scope: .app))
    }

    @Test func rememberingChangesWhatAPlainApprovalDoesAndSurvivesARestart() async {
        let world = await World.paired()
        world.server.knock()
        await world.model.refresh()
        await world.model.approve(world.model.pending[0], for: .eightHours, scope: .all, remember: true)
        let saved = ApprovalDefaults(duration: .eightHours, scope: .all)
        #expect(world.model.approvalDefaults == saved && world.approvalDefaults.load(for: world.model.id) == saved)

        let next = world.server.knock(host: "b.example.com", code: "08")
        await world.model.refresh()
        await world.model.approveWithDefaults(world.model.pending.first { $0.id == next.id }!)
        #expect(world.server.decisions.last == .init(requestID: next.id, approve: true, ttlSeconds: 28800, scope: .all))
        #expect(world.presence.prompts.last?.scope == .all, "the person is asked about what is signed")

        let restarted = AppModel(store: world.store, keys: world.keys, transport: world.server, approvalDefaults: world.approvalDefaults, deviceName: "Test Phone", sleep: shortSleep)
        #expect(restarted.servers[0].approvalDefaults == saved)
    }

    @Test func nothingIsRememberedWhenThePersonIsNotPresentOrTheServerDoesNotTakeIt() async {
        let world = await World.paired()
        let request = world.server.knock()
        await world.model.refresh()
        let shown = world.model.pending[0]
        world.presence.answer = false
        await world.model.approve(shown, for: .week, scope: .all, remember: true)
        #expect(world.server.decisions.isEmpty && world.model.approvalDefaults == .standard)

        world.presence.answer = true
        world.server.settle(requestID: request.id, as: .denied)
        await world.model.approve(shown, for: .week, scope: .all, remember: true)
        #expect(world.model.failures[request.id] == .alreadyDecided)
        #expect(world.model.approvalDefaults == .standard && world.approvalDefaults.load(for: world.model.id) == .standard)
    }

    @Test func aPhoneThatMayOnlyWatchCannotApproveWithDefaultsEither() async {
        let world = await World.paired(approve: false)
        world.server.knock()
        await world.model.refresh()
        await world.model.approveWithDefaults(world.model.pending[0])
        await world.model.approve(world.model.pending[0], for: .hour, scope: .all, remember: true)
        #expect(world.presence.prompts.isEmpty && world.server.decisions.isEmpty && world.model.approvalDefaults == .standard)
    }

    @Test func unpairingForgetsTheDefaults() async throws {
        let world = await World.paired()
        world.server.knock()
        await world.model.refresh()
        await world.model.approve(world.model.pending[0], for: .day, scope: .all, remember: true)
        let id = world.model.id
        try await world.app.unpair(world.model, remotely: false)
        #expect(world.approvalDefaults.load(for: id) == .standard)
    }

    @Test func eachServerKeepsItsOwnDefaults() {
        let store = MemoryApprovalDefaultsStore()
        let (home, office) = (UUID(), UUID())
        store.save(ApprovalDefaults(duration: .day, scope: .all), for: home)
        #expect(store.load(for: office) == .standard)
        store.save(ApprovalDefaults(duration: .quarterHour, scope: .app), for: office)
        #expect(store.load(for: home) == ApprovalDefaults(duration: .day, scope: .all))
        store.remove(for: home)
        #expect(store.load(for: home) == .standard && store.load(for: office).duration == .quarterHour)
    }
}

struct ApprovalDefaultsStorageTests {
    private func suite() -> (UserDefaults, String) {
        let name = "knockie.tests." + UUID().uuidString
        return (UserDefaults(suiteName: name)!, name)
    }

    @Test func theUserDefaultsStoreKeepsOneEntryPerServer() {
        let (defaults, name) = suite()
        defer { defaults.removePersistentDomain(forName: name) }
        let store = UserDefaultsApprovalDefaultsStore(defaults)
        let (home, office) = (UUID(), UUID())
        #expect(store.load(for: home) == .standard)
        store.save(ApprovalDefaults(duration: .threeDays, scope: .all), for: home)
        #expect(UserDefaultsApprovalDefaultsStore(defaults).load(for: home) == ApprovalDefaults(duration: .threeDays, scope: .all))
        #expect(store.load(for: office) == .standard)
        store.remove(for: home)
        #expect(store.load(for: home) == .standard)
    }

    @Test func somethingUnreadableNeverBroadensTheScope() throws {
        let decoder = JSONDecoder()
        func decode(_ json: String) throws -> ApprovalDefaults { try decoder.decode(ApprovalDefaults.self, from: Data(json.utf8)) }
        #expect(try decode(#"{"seconds":28800,"scope":"all"}"#) == ApprovalDefaults(duration: .eightHours, scope: .all))
        // A duration this version does not offer, or a scope it does not know: that field alone goes back to the standard.
        #expect(try decode(#"{"seconds":12345,"scope":"all"}"#) == ApprovalDefaults(duration: .hour, scope: .all))
        #expect(try decode(#"{"seconds":86400,"scope":"galaxy"}"#) == ApprovalDefaults(duration: .day, scope: .app))
        #expect(try decode(#"{}"#) == .standard)

        let (defaults, name) = suite()
        defer { defaults.removePersistentDomain(forName: name) }
        let id = UUID()
        defaults.set(Data("not json".utf8), forKey: UserDefaultsApprovalDefaultsStore.key(for: id))
        #expect(UserDefaultsApprovalDefaultsStore(defaults).load(for: id) == .standard)
    }
}
