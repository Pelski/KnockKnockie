import Foundation
import Testing
@testable import KnockieCore

struct MoreDataDecodingTests {
    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try WireCoding.decoder().decode(type, from: Data(json.utf8))
    }

    @Test func theNewOptionalFieldsAreDecodedWhenTheServerSendsThem() throws {
        let state = try decode(ServerState.self, """
        {"serverName":"Home","device":{"name":"Phone","approve":true},
         "pending":[{"id":"r1","challenge":"c","code":"47","state":"pending","host":"h","app":{"id":"h","name":"h"},"path":"/albums","createdAt":"2026-12-14T10:00:00Z",
           "expiresAt":"2026-12-14T10:02:00Z","attemptsFromAddress":3,"letInBefore":true}],
         "sessions":[{"id":"s1","challenge":"c","host":"h","createdAt":"2026-12-14T09:00:00Z","lastSeenAt":"2026-12-14T09:30:00Z","lastHost":"h","lastPath":"/albums",
           "requests":148,"approvedBy":"Phone","grants":[{"app":"*","appName":null,"expiresAt":"2026-12-14T17:00:00Z","requestId":"r0","approvedBy":"0123456789abcdef","approvedByName":"Phone"}]}],
         "entries":[{"id":"e1","kind":"approved","host":"h","app":{"id":"h","name":"h"},"count":1,"at":"2026-12-14T10:01:00Z","outcome":"let_in","decidedBy":"Phone",
           "decidedAt":"2026-12-14T10:01:00Z","ttlSeconds":28800,"scope":"all","requestId":"r1"},
           {"id":"e2","kind":"page","host":"h","app":{"id":"h","name":"h"},"count":3,"at":"2026-12-14T10:01:00Z","outcome":"a-new-outcome"}]}
        """)
        let request = try #require(state.pending.first)
        #expect(request.attemptsFromAddress == 3 && request.letInBefore == true)
        let session = try #require(state.sessions.first)
        #expect(session.lastHost == "h" && session.lastPath == "/albums" && session.requests == 148 && session.approvedBy == "Phone")
        #expect(session.grants[0].approvedByName == "Phone" && session.grants[0].coversEverything)
        let entry = state.entries[0]
        #expect(entry.outcome == .letIn && entry.decidedBy == "Phone" && entry.ttlSeconds == 28800 && entry.scope == .all && entry.requestID == "r1" && entry.decidedAt != nil)
        // A value from a newer server is still an outcome the app can show.
        #expect(state.entries[1].outcome == .refused)
    }

    @Test func everythingNewIsAbsentOnAnOlderServer() throws {
        let state = try decode(ServerState.self, """
        {"device":{"approve":true},"pending":[{"id":"r1","challenge":"c","code":"47","state":"pending","host":"h","app":{"id":"h","name":"h"},
           "createdAt":"2026-12-14T10:00:00Z","expiresAt":"2026-12-14T10:02:00Z"}],
         "sessions":[{"id":"s1","challenge":"c","createdAt":"2026-12-14T09:00:00Z","grants":[{"app":"h","expiresAt":"2026-12-14T17:00:00Z"}]}],
         "entries":[{"id":"e1","kind":"approved","host":"h","app":{"id":"h","name":"h"},"at":"2026-12-14T10:01:00Z"}]}
        """)
        #expect(state.pending[0].attemptsFromAddress == nil && state.pending[0].letInBefore == nil)
        #expect(state.sessions[0].requests == nil && state.sessions[0].approvedBy == nil && state.sessions[0].lastHost == nil)
        #expect(state.entries[0].outcome == nil && state.entries[0].decidedBy == nil && state.entries[0].ttlSeconds == nil)
        // Without `outcome` it is read from `kind`.
        #expect(state.entries[0].resolvedOutcome == .letIn)
    }
}

struct AttemptFilterTests {
    private func entry(_ id: String, _ kind: LogEntry.Kind, outcome: LogEntry.Outcome? = nil, host: String = "h.example.com", app: AppRef? = nil, ip: String? = "198.51.100.7",
                       country: String? = "PL", client: Client? = nil, decidedBy: String? = nil, path: String? = nil) -> LogEntry {
        LogEntry(id: id, kind: kind, host: host, app: app, path: path, ip: ip, country: country, client: client, at: Date(), outcome: outcome, decidedBy: decidedBy)
    }

    private var entries: [LogEntry] {
        [entry("a", .approved, outcome: .letIn, host: "photos.example.com", client: Client(browser: "Safari", system: "iPhone"), decidedBy: "Kitchen iPad"),
         entry("b", .denied, outcome: .denied),
         entry("c", .page, outcome: .refused, ip: "192.0.2.66", country: "DE"),
         entry("d", .other, outcome: .blocked, path: "/wp-login.php"),
         entry("e", .expired, outcome: .expired),
         entry("f", .approved, outcome: .withdrawn),
         entry("g", .approved)]  // an older server: no outcome
    }

    @Test func letInIsTheDefaultViewAndShowsOnlyTheLetIn() {
        #expect(AttemptFilter.allCases.first == .letIn)
        let ids = LogEntry.visible(entries, filter: .letIn).map(\.id)
        #expect(ids == ["a", "g"])
    }

    @Test func refusedCoversRefusalsTurnedAwayAndBlocked() {
        #expect(LogEntry.visible(entries, filter: .refused).map(\.id) == ["b", "c", "d"])
        #expect(LogEntry.visible(entries, filter: .all).count == 7)
    }

    @Test func searchLooksAtHostAddressApplicationCountryClientPathAndWhoDecided() {
        func ids(_ query: String, _ filter: AttemptFilter = .all) -> [String] { LogEntry.visible(entries, filter: filter, search: query).map(\.id) }
        #expect(ids("photos") == ["a"])
        #expect(ids("192.0.2") == ["c"])
        #expect(ids("safari") == ["a"])
        #expect(ids("kitchen ipad") == ["a"])
        #expect(ids("wp-login") == ["d"])
        #expect(ids("PHOTOS safari") == ["a"])
        #expect(ids("photos nothing") == [])
        #expect(ids("   ").count == 7)
        // The search applies inside the filter.
        #expect(ids("photos", .refused) == [])
        // A country is found by its name as well as its code.
        let germany = Place.countryName("DE", locale: Locale(identifier: "en_US")) ?? ""
        #expect(germany == "Germany")
        #expect(LogEntry.visible(entries, filter: .all, search: "de").map(\.id).contains("c"))
    }

    @Test func entriesAreGroupedByDayAfterFiltering() {
        let calendar = Calendar(identifier: .gregorian)
        let now = Date()
        let list = [LogEntry(id: "x", kind: .approved, host: "h", at: now), LogEntry(id: "y", kind: .approved, host: "h", at: now.addingTimeInterval(-86400 * 2))]
        #expect(LogEntry.grouped(LogEntry.visible(list, filter: .letIn), calendar: calendar).count == 2)
    }
}

@MainActor
struct EmptyHomeFactsTests {
    @Test func theLastKnockIsTheNewestKnockNotTheNewestVisit() async {
        let world = await World.paired()
        let now = Date()
        world.server.seed(entries: [
            LogEntry(id: "visit", kind: .page, host: "h", at: now),
            LogEntry(id: "old", kind: .approved, host: "h", at: now.addingTimeInterval(-7200)),
            LogEntry(id: "new", kind: .denied, host: "h", at: now.addingTimeInterval(-600)),
        ])
        #expect(world.model.lastKnock == nil)
        await world.model.refresh()
        #expect(world.model.lastKnock?.id == "new")
        #expect(LogEntry(id: "x", kind: .other, host: "h", at: now, requestID: "r").isKnock)
        #expect(!LogEntry(id: "x", kind: .pass, host: "h", at: now).isKnock)
    }
}

@MainActor
struct UXModelTests {
    @Test func aDecisionThatWentThroughIsAnEventEachTime() async {
        let world = await World.paired()
        #expect(world.model.lastDecision == nil)
        world.server.knock()
        await world.model.refresh()
        await world.model.approve(world.model.pending[0], for: .hour)
        #expect(world.model.lastDecision == DecisionEvent(serial: 1, approve: true))
        world.server.knock(code: "12")
        await world.model.refresh()
        await world.model.deny(world.model.pending[0])
        #expect(world.model.lastDecision == DecisionEvent(serial: 2, approve: false))
        // A decision that did not go through is no event.
        world.server.knock(code: "13")
        await world.model.refresh()
        world.server.failNext(status: 500, code: "storage_error", path: "/v1/decisions")
        await world.model.deny(world.model.pending[0])
        #expect(world.model.lastDecision?.serial == 2)
    }

    @Test func pairingLeavesAConfirmationUntilItIsSeen() async throws {
        let world = World()
        world.server.makeToken()
        #expect(world.app.lastPaired == nil)
        #expect(await world.app.pair(PairingInvite(address: ServerAddress("https://knock.example.com")!, token: "7WQ3H6N2K9XTA4B8VYZ0C1DFGM")))
        let paired = try #require(world.app.lastPaired)
        #expect(paired.name == "Home" && paired.keyID.count == 16 && paired.id == world.app.selectedID)
        world.app.acknowledgePairing()
        #expect(world.app.lastPaired == nil)
    }

    @Test func aFailedPairingLeavesNoConfirmation() async {
        let world = World()
        #expect(await world.app.pair(PairingInvite(address: ServerAddress("https://knock.example.com")!, token: "WRONG")) == false)
        #expect(world.app.lastPaired == nil)
    }
}
