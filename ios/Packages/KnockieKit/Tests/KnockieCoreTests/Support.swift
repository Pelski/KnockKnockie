import Foundation
@testable import KnockieCore

/// Polls until `condition` holds (the models work on their own tasks).
@MainActor
func eventually(_ seconds: Double = 3, _ condition: @MainActor () -> Bool) async -> Bool {
    let end = Date().addingTimeInterval(seconds)
    while Date() < end {
        if condition() { return true }
        try? await Task.sleep(for: .milliseconds(10))
    }
    return condition()
}

let shortSleep: @Sendable (Duration) async throws -> Void = { _ in try await Task.sleep(for: .milliseconds(10)) }

/// A fake server, an app model paired with it, and the pieces between.
@MainActor
struct World {
    let server: FakeServer
    let keys: MemoryKeyStore
    let store: MemoryServerStore
    let approvalDefaults = MemoryApprovalDefaultsStore()
    let sessionNames = MemorySessionNameStore()
    let app: AppModel
    let presence = ScriptedPresence()

    static func paired(approve: Bool = true) async -> World {
        let world = World()
        world.server.makeToken(approve: approve)
        let invite = PairingInvite(address: ServerAddress("https://knock.example.com")!, token: "7WQ3H6N2K9XTA4B8VYZ0C1DFGM")
        let ok = await world.app.pair(invite)
        precondition(ok, "pairing failed in test setup")
        return world
    }

    init() {
        server = FakeServer()
        keys = MemoryKeyStore()
        store = MemoryServerStore()
        app = AppModel(store: store, keys: keys, transport: server, approvalDefaults: approvalDefaults, sessionNames: sessionNames, deviceName: "Test Phone", sleep: shortSleep)
        app.presence = presence
    }

    var model: ServerModel { app.servers[0] }
}

@MainActor
final class ScriptedPresence: Presence {
    var answer = true
    private(set) var prompts: [ApprovalPrompt] = []
    var asked: [String] { prompts.map(\.host) }
    func confirm(_ approval: ApprovalPrompt) async -> Bool {
        prompts.append(approval)
        return answer
    }
}

func hex(_ text: String) -> Data {
    var data = Data()
    var index = text.startIndex
    while index < text.endIndex {
        let next = text.index(index, offsetBy: 2)
        data.append(UInt8(text[index..<next], radix: 16)!)
        index = next
    }
    return data
}
