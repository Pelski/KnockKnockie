import KnockieCore
import Foundation

/// The states the app can be launched in for screenshots and review, with `-KnockieDemo <name>`. Everything comes from an in-memory key and a fake server;
/// nothing touches the keychain or the network. Debug builds only: a release build ignores the argument (it has no fake server and no presence-free path).
enum DemoScenario: String {
    /// No server paired: the pairing screen
    case pairing
    /// One knock waiting, sessions and a log below
    case one
    /// Three knocks waiting
    case several
    /// Nobody waiting; sessions and a log
    case sessions
    /// Nothing at all
    case empty
    /// One knock waiting and the device sheet open
    case device
    /// One knock for a named application, with the "Let in" choice of scope and duration open
    case scope
    /// Two servers paired
    case servers
    /// A phone that may watch but not decide
    case watcher
    /// The first launch: the onboarding pages (`-KnockiePage 0|1|2`)
    case onboarding
    /// Just paired: the confirmation with the fingerprint
    case paired
    /// The pairing drawer asking whether to pair (no server paired yet)
    case pairConfirm
    /// The pairing drawer while the server has not answered yet
    case pairWorking
    /// The pairing drawer after the server refused the code
    case pairFailed
    /// Just refused: the Undo banner is up
    case refusal
    /// A refusal a while ago that still blocks its address
    case refused
    /// The history of refusals, with the one that can be taken back
    case refusedList
    /// The server does not answer
    case offline
    /// The attempts sheet pulled up (let in, the default filter)
    case attempts
    /// The attempts sheet pulled up, showing all
    case attemptsAll
    /// The attempts sheet pulled up with nothing in it
    case attemptsEmpty
    /// The details of the knock
    case knockDetail
    /// The details of a browser that is in
    case sessionDetail
    /// The details of one line of the history
    case entryDetail
}

#if DEBUG
/// Fake servers by host name, so demo mode can pair with several.
final class DemoServers: HTTPTransport, Sendable {
    private let scenario: DemoScenario
    private let servers: [String: FakeServer]

    init(scenario: DemoScenario) {
        self.scenario = scenario
        var servers = ["knock.example.com": FakeServer(serverName: "Home")]
        if scenario == .servers { servers["office.example.com"] = FakeServer(serverName: "Office") }
        if scenario == .pairConfirm { servers["knock.example.com"]?.makeToken("DEMO") }
        self.servers = servers
    }

    private func server(for request: URLRequest) -> FakeServer {
        servers[request.url?.host() ?? ""] ?? servers["knock.example.com"]!
    }

    func send(_ request: URLRequest) async throws -> HTTPResult {
        // The pairing that never gets an answer, for the screenshot of the drawer while it waits.
        if scenario == .pairWorking, request.url?.path.contains("pair") == true { try await Task.sleep(for: .seconds(3600)) }
        return try await server(for: request).send(request)
    }
    func stream(_ request: URLRequest) async throws -> (status: Int, lines: AsyncThrowingStream<Data, any Error>) { try await server(for: request).stream(request) }

    /// Pairs the app with the fake servers and fills them in.
    @MainActor
    func populate(_ app: AppModel) async {
        guard ![.pairing, .onboarding, .pairConfirm, .pairWorking, .pairFailed].contains(scenario) else { return }
        for (host, fake) in servers.sorted(by: { $0.key > $1.key }) {
            fake.makeToken("DEMO", approve: scenario != .watcher)
            await app.pair(PairingInvite(address: ServerAddress("https://\(host)")!, token: "DEMO"))
            fill(fake, isMain: host == "knock.example.com")
            if scenario == .offline { fake.setUnreachable(true) }
        }
        if scenario != .paired { app.acknowledgePairing() }
        app.selectedID = app.servers.first { $0.server.name == "Home" }?.id ?? app.servers.first?.id
        app.start()
    }

    private func fill(_ fake: FakeServer, isMain: Bool) {
        let now = Date()
        func knock(_ id: String, _ host: String, _ code: String, _ ip: String, _ country: String, _ client: Client, age: TimeInterval, app: String? = nil, path: String = "/",
                   attempts: Int? = nil, before: Bool? = nil) -> KnockRequest {
            KnockRequest(id: id, challenge: "challenge-\(id)", code: code, host: host, app: app.map { AppRef(id: $0.lowercased(), name: $0) }, path: path, ip: ip, country: country,
                         userAgent: "Mozilla/5.0 (\(client.system ?? "")) \(client.browser ?? "")", client: client, createdAt: now.addingTimeInterval(-age),
                         expiresAt: now.addingTimeInterval(20 * 60 - age), attemptsFromAddress: attempts, letInBefore: before)
        }
        func entry(_ id: String, _ outcome: LogEntry.Outcome, _ host: String, _ ip: String, _ country: String, _ client: Client?, ago: TimeInterval, count: Int = 1, path: String? = nil,
                   app: String? = nil, by: String? = nil, ttl: Int? = nil, scope: ApprovalScope? = nil) -> LogEntry {
            let kind: LogEntry.Kind = switch outcome {
            case .letIn: .approved
            case .denied: .denied
            case .expired: .expired
            case .withdrawn: .approved
            case .refused: path == nil ? .page : .other
            case .blocked: .other
            }
            return LogEntry(id: id, kind: kind, host: host, app: app.map { AppRef(id: $0.lowercased(), name: $0) }, path: path, ip: ip, country: country, client: client, count: count,
                            at: now.addingTimeInterval(-ago), outcome: outcome, decidedBy: by, decidedAt: by == nil ? nil : now.addingTimeInterval(-ago + 20), ttlSeconds: ttl, scope: scope)
        }
        guard scenario != .empty, scenario != .attemptsEmpty else { return }
        let safari = Client(browser: "Safari", system: "iPhone", device: "iPhone")
        let firefox = Client(browser: "Firefox", system: "macOS")
        let chrome = Client(browser: "Chrome", system: "Windows")
        if !isMain {
            fake.seed(requests: [knock("o1", "wiki.example.com", "73", "203.0.113.20", "DE", firefox, age: 12)])
            return
        }
        switch scenario {
        case .one, .device, .servers, .watcher, .paired, .refusal, .refused, .refusedList, .attempts, .attemptsAll, .knockDetail, .entryDetail, .offline:
            fake.seed(requests: [knock("r1", "photos.example.com", "47", "198.51.100.7", "PL", safari, age: 20, path: "/albums/2026", attempts: 3, before: true)])
        case .sessions, .sessionDetail: break
        case .scope:
            fake.seed(requests: [knock("r1", "home.example.com", "47", "198.51.100.7", "PL", safari, age: 20, app: "Grafana", path: "/grafana/d/1", attempts: 1)])
        case .several:
            fake.seed(requests: [knock("r1", "photos.example.com", "47", "198.51.100.7", "PL", safari, age: 40, attempts: 2),
                                 knock("r2", "home.example.com", "08", "203.0.113.44", "DE", firefox, age: 25, app: "Wiki", before: true),
                                 knock("r3", "grafana.example.com", "31", "2001:db8:8012:1010::82", "NL", chrome, age: 10)])
        default: break
        }
        guard scenario != .several else { return }
        fake.seed(
            sessions: [
                KnockSession(id: "s1", challenge: "c1", host: "home.example.com", ip: "203.0.113.44", country: "DE", client: firefox, createdAt: now.addingTimeInterval(-3600),
                             grants: [Grant(app: "wiki", appName: "Wiki", expiresAt: now.addingTimeInterval(7 * 3600), approvedByName: "Phone"),
                                      Grant(app: "grafana", appName: "Grafana", expiresAt: now.addingTimeInterval(2 * 3600), approvedByName: "Phone")],
                             lastSeenAt: now.addingTimeInterval(-240), lastIP: "203.0.113.44", lastHost: "home.example.com", lastPath: "/wiki/Start", requests: 148, approvedBy: "Phone"),
                KnockSession(id: "s2", challenge: "c2", host: "photos.example.com", ip: "198.51.100.23", country: "PL", client: safari, createdAt: now.addingTimeInterval(-86400),
                             grants: [Grant(app: "*", expiresAt: now.addingTimeInterval(6 * 86400), approvedByName: "Phone")],
                             lastSeenAt: now.addingTimeInterval(-1800), lastIP: "198.51.100.23", lastHost: "photos.example.com", lastPath: "/albums", requests: 36, approvedBy: "Phone"),
            ],
            entries: [
                entry("e1", .letIn, "home.example.com", "203.0.113.44", "DE", firefox, ago: 3600, app: "Wiki", by: "Phone", ttl: 28800, scope: .app),
                entry("e2", .refused, "photos.example.com", "198.51.100.99", "FR", chrome, ago: 5400, count: 3),
                entry("e3", .denied, "grafana.example.com", "192.0.2.15", "US", chrome, ago: 7200, by: "Phone"),
                entry("e4", .refused, "photos.example.com", "192.0.2.66", "RU", nil, ago: 9000, path: "/wp-login.php"),
                entry("e5", .letIn, "photos.example.com", "198.51.100.23", "PL", safari, ago: 86400 + 3000, by: "Phone", ttl: 7 * 86400, scope: .all),
                entry("e6", .expired, "wiki.example.com", "198.51.100.150", "PL", safari, ago: 86400 + 20000),
                entry("e7", .letIn, "home.example.com", "198.51.100.7", "PL", safari, ago: 86400 + 30000, app: "Grafana", by: "Phone", ttl: 3600, scope: .app),
                entry("e8", .blocked, "admin.example.com", "192.0.2.200", "CN", nil, ago: 2 * 86400, path: "/admin"),
            ]
        )
    }
}
#endif
