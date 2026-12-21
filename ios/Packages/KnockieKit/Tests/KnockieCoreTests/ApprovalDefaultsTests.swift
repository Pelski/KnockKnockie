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

    @Test func bindingToTheAddressIsSignedSentRememberedAndShownOnTheSession() async {
        let world = await World.paired()
        world.server.knock(ip: "198.51.100.7")
        await world.model.refresh()
        await world.model.approve(world.model.pending[0], for: .hour, bindAddress: true, remember: true)
        #expect(world.server.decisions.count == 1, "the fake verifies the v2 signature")
        #expect(world.model.sessions[0].bind == .address && world.model.sessions[0].bindIP == "198.51.100.7")
        #expect(world.model.approvalDefaults == ApprovalDefaults(duration: .hour, scope: .app, bindAddress: true))
        #expect(world.approvalDefaults.load(for: world.model.id).bindAddress)
        #expect(ApprovalDefaults.standard.bindAddress == false)
    }

    @Test func aServerWithoutSessionBindingIsNeverAskedForItAndTheSavedChoiceWaits() async {
        let world = await World.paired()
        world.server.knock(ip: "198.51.100.7")
        await world.model.refresh()
        await world.model.approve(world.model.pending[0], for: .hour, bindAddress: true, remember: true)
        #expect(world.approvalDefaults.load(for: world.model.id).bindAddress)

        world.server.sessionBind = nil // the server is an older one
        let next = world.server.knock(host: "b.example.com", ip: "198.51.100.8", code: "08")
        await world.model.refresh()
        #expect(!world.model.canBindAddress && !world.model.approvalDefaults.bindAddress)
        await world.model.approveWithDefaults(world.model.pending.first { $0.id == next.id }!)
        #expect(world.server.decisions.last?.requestID == next.id, "the approval goes through, without the binding the server would refuse")
        #expect(world.model.failures[next.id] == nil)
        #expect(world.approvalDefaults.load(for: world.model.id).bindAddress, "the saved choice stays for when the server can bind")
    }

    @Test func theBindingIsOptionalOnTheWireAndAnAddressNetworkIsFormatted() throws {
        let json = #"{"serverName":"s","device":{"name":"d","approve":true},"sessions":[{"id":"a","challenge":"c","createdAt":"2026-01-01T00:00:00Z","bind":"address","bindIp":"198.51.100.7"}]}"#
        let state = try WireCoding.decoder().decode(ServerState.self, from: Data(json.utf8))
        #expect(state.sessionBind == nil && state.sessions[0].bind == .address && state.sessions[0].bindIP == "198.51.100.7")
        #expect(SessionBind.network(of: "198.51.100.7") == "198.51.100.0/24")
        #expect(SessionBind.network(of: "2001:db8:1:2:aaaa:bbbb:cccc:dddd") == "2001:db8:1:2::/64")
        #expect(SessionBind.network(of: "2001:db8::5") == "2001:db8::/64")
        #expect(SessionBind.network(of: "nonsense") == nil)
        let body = String(decoding: try WireCoding.encoder().encode(DecisionInput(requestID: "r", approve: true, ttlSeconds: 60, scope: .app, signature: "s")), as: UTF8.self)
        #expect(!body.contains("bind"))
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
