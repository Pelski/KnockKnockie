import Foundation

/// Times on the wire are RFC 3339 in UTC without fractions; fractions and offsets are accepted when they come.
public enum WireDate {
    public static func parse(_ text: String) -> Date? {
        if let date = try? Date(text, strategy: .iso8601) { return date }
        return try? Date(text, strategy: Date.ISO8601FormatStyle(includingFractionalSeconds: true))
    }

    public static func format(_ date: Date) -> String {
        date.formatted(.iso8601.year().month().day().timeZone(separator: .omitted).time(includingFractionalSeconds: false).timeSeparator(.colon).dateSeparator(.dash))
    }
}

/// The JSON coders of the app API.
public enum WireCoding {
    public static func decoder() -> JSONDecoder {
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .custom { decoder in
            let text = try decoder.singleValueContainer().decode(String.self)
            guard let date = WireDate.parse(text) else {
                throw DecodingError.dataCorrupted(.init(codingPath: decoder.codingPath, debugDescription: "Not an RFC 3339 time: \(text)"))
            }
            return date
        }
        return decoder
    }

    public static func encoder() -> JSONEncoder {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        encoder.dateEncodingStrategy = .custom { date, encoder in
            var container = encoder.singleValueContainer()
            try container.encode(WireDate.format(date))
        }
        return encoder
    }
}

/// An enum that never fails to decode: a value from a newer server becomes `fallback`.
protocol WireEnum: RawRepresentable, Codable where RawValue == String {
    static var fallback: Self { get }
}

extension WireEnum {
    public init(from decoder: any Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = Self(rawValue: raw) ?? Self.fallback
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(rawValue)
    }
}

/// Decodes to nil instead of failing, so one odd element does not take the whole list with it.
private struct Lossy<T: Decodable>: Decodable {
    var value: T?
    init(from decoder: any Decoder) throws { value = try? T(from: decoder) }
}

extension KeyedDecodingContainer {
    func decodeLossy<T: Decodable>(_ type: T.Type, forKey key: Key) -> [T] {
        ((try? decodeIfPresent([Lossy<T>].self, forKey: key)) ?? nil)?.compactMap(\.value) ?? []
    }
}

/// What the server derived from a user agent; any part may be missing.
public struct Client: Codable, Sendable, Hashable {
    public var browser: String?
    public var system: String?
    public var device: String?

    public init(browser: String? = nil, system: String? = nil, device: String? = nil) {
        self.browser = browser
        self.system = system
        self.device = device
    }

    /// "Safari, iPhone": the parts that are known.
    public var summary: String? {
        let text = [browser, system ?? device].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", ")
        return text.isEmpty ? nil : text
    }
}

/// The application a request was for: what the owner sees and what an approval can be limited to. A request that matches no configured application belongs
/// to the implicit application of its host (`id` and `name` are the host).
public struct AppRef: Codable, Sendable, Hashable {
    public var id: String
    public var name: String

    public init(id: String, name: String) {
        self.id = id
        self.name = name
    }

    /// Whether the id has to be shown beside the name. The name is a label the server chose; the id is what the decision is signed over, so wherever the
    /// choice is made it is shown when it says something the name and the host do not.
    public func showsID(host: String) -> Bool { id != name && id != host }
}

/// Where a session works from: the same network as the knock, the same address, or anywhere.
public enum SessionBind: String, WireEnum, Sendable, Hashable, CaseIterable {
    case off, network, address
    public static var fallback: SessionBind { .off }

    /// "198.51.100.0/24" for an IPv4 address, "2001:db8:1:2::/64" for an IPv6 one; nil when `ip` is neither.
    public static func network(of ip: String) -> String? {
        if !ip.contains(":") {
            let octets = ip.split(separator: ".", omittingEmptySubsequences: false)
            guard octets.count == 4, octets.allSatisfy({ UInt8($0) != nil }) else { return nil }
            return octets.prefix(3).joined(separator: ".") + ".0/24"
        }
        var text = ip
        if let zone = text.firstIndex(of: "%") { text = String(text[..<zone]) }
        let halves = text.components(separatedBy: "::")
        guard halves.count <= 2 else { return nil }
        let head = halves[0].isEmpty ? [] : halves[0].split(separator: ":", omittingEmptySubsequences: false).map(String.init)
        let tail = halves.count == 2 && !halves[1].isEmpty ? halves[1].split(separator: ":", omittingEmptySubsequences: false).map(String.init) : []
        let missing = 8 - head.count - tail.count
        guard halves.count == 2 ? missing >= 1 : missing == 0 else { return nil }
        let groups = head + Array(repeating: "0", count: halves.count == 2 ? missing : 0) + tail
        let values = groups.compactMap { UInt16($0, radix: 16) }
        guard values.count == 8 else { return nil }
        var prefix = values.prefix(4).map { String($0, radix: 16) }
        while prefix.last == "0" { prefix.removeLast() }
        // The /64 is the first four groups; trailing zero groups collapse to "::".
        return prefix.joined(separator: ":") + "::/64"
    }
}

/// What an approval covers.
public enum ApprovalScope: String, Codable, Sendable, Hashable, CaseIterable {
    /// Only the application the request was for
    case app
    /// Every gated application
    case all
}

/// A knock: somebody pressed Space on the gate's page and waits to be let in.
public struct KnockRequest: Codable, Identifiable, Sendable, Hashable {
    public enum State: String, WireEnum, Sendable, Hashable {
        case pending, approved, denied, expired
        public static var fallback: State { .expired }
    }

    public var id: String
    public var challenge: String
    /// The digits the stranger sees on the waiting page
    public var code: String
    public var state: State
    public var host: String
    public var app: AppRef
    public var path: String?
    public var ip: String?
    public var country: String?
    public var userAgent: String?
    public var client: Client?
    public var createdAt: Date
    public var expiresAt: Date
    public var decidedAt: Date?
    public var decidedBy: String?
    /// What the decision covered, once decided
    public var scope: ApprovalScope?
    /// How many times this address knocked in the last day (this knock included), when the server says
    public var attemptsFromAddress: Int?
    /// Whether this address was let in before, when the server says
    public var letInBefore: Bool?
    /// A refusal that was taken back
    public var undone: Bool?
    /// What the approval asked for, once approved with a binding
    public var bind: SessionBind?

    public init(id: String, challenge: String, code: String, state: State = .pending, host: String, app: AppRef? = nil, path: String? = nil, ip: String? = nil,
                country: String? = nil, userAgent: String? = nil, client: Client? = nil, createdAt: Date, expiresAt: Date, decidedAt: Date? = nil,
                decidedBy: String? = nil, scope: ApprovalScope? = nil, attemptsFromAddress: Int? = nil, letInBefore: Bool? = nil, undone: Bool? = nil, bind: SessionBind? = nil) {
        self.id = id
        self.challenge = challenge
        self.code = code
        self.state = state
        self.host = host
        self.app = app ?? AppRef(id: host, name: host)
        self.path = path
        self.ip = ip
        self.country = country
        self.userAgent = userAgent
        self.client = client
        self.createdAt = createdAt
        self.expiresAt = expiresAt
        self.decidedAt = decidedAt
        self.decidedBy = decidedBy
        self.scope = scope
        self.attemptsFromAddress = attemptsFromAddress
        self.letInBefore = letInBefore
        self.undone = undone
        self.bind = bind
    }
}

/// One approval a session holds: what it covers (an application id, or `*` for everything) and until when.
public struct Grant: Codable, Sendable, Hashable, Identifiable {
    /// The application id the grant covers, or `*` for every gated application
    public var app: String
    /// The application's name, when the server says it
    public var appName: String?
    public var expiresAt: Date
    public var requestID: String?
    public var approvedBy: String?
    /// The name of the device or key behind `approvedBy`, when the server says (it is gone when that device was removed)
    public var approvedByName: String?

    public static let everything = "*"

    public init(app: String, appName: String? = nil, expiresAt: Date, requestID: String? = nil, approvedBy: String? = nil, approvedByName: String? = nil) {
        self.app = app
        self.appName = appName
        self.expiresAt = expiresAt
        self.requestID = requestID
        self.approvedBy = approvedBy
        self.approvedByName = approvedByName
    }

    public var id: String { app }
    public var coversEverything: Bool { app == Self.everything }

    private enum CodingKeys: String, CodingKey {
        case app, appName, expiresAt, approvedByName
        case requestID = "requestId", approvedBy
    }
}

/// A browser that was let in: one cookie, behind it a set of grants.
public struct KnockSession: Codable, Identifiable, Sendable, Hashable {
    public var id: String
    public var challenge: String
    public var requestID: String?
    /// The host of the request that started the session, when the server says
    public var host: String?
    public var ip: String?
    public var country: String?
    public var client: Client?
    public var createdAt: Date
    public var grants: [Grant]
    public var lastSeenAt: Date?
    public var lastIP: String?
    /// The host and path of the last request the browser made through the gate
    public var lastHost: String?
    public var lastPath: String?
    /// How many requests the browser made through the gate in this session
    public var requests: Int?
    /// Who let it in: the name of the device or key
    public var approvedBy: String?
    /// What is in force for it, when it is bound, and the address it is bound to
    public var bind: SessionBind?
    public var bindIP: String?

    public init(id: String, challenge: String, requestID: String? = nil, host: String? = nil, ip: String? = nil, country: String? = nil, client: Client? = nil,
                createdAt: Date, grants: [Grant], lastSeenAt: Date? = nil, lastIP: String? = nil, lastHost: String? = nil, lastPath: String? = nil, requests: Int? = nil,
                approvedBy: String? = nil, bind: SessionBind? = nil, bindIP: String? = nil) {
        self.id = id
        self.challenge = challenge
        self.requestID = requestID
        self.host = host
        self.ip = ip
        self.country = country
        self.client = client
        self.createdAt = createdAt
        self.grants = grants
        self.lastSeenAt = lastSeenAt
        self.lastIP = lastIP
        self.lastHost = lastHost
        self.lastPath = lastPath
        self.requests = requests
        self.approvedBy = approvedBy
        self.bind = bind
        self.bindIP = bindIP
    }

    /// When the last of its grants runs out.
    public var expiresAt: Date { grants.map(\.expiresAt).max() ?? createdAt }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = try container.decode(String.self, forKey: .id)
        challenge = try container.decode(String.self, forKey: .challenge)
        requestID = try container.decodeIfPresent(String.self, forKey: .requestID)
        host = try container.decodeIfPresent(String.self, forKey: .host)
        ip = try container.decodeIfPresent(String.self, forKey: .ip)
        country = try container.decodeIfPresent(String.self, forKey: .country)
        client = try container.decodeIfPresent(Client.self, forKey: .client)
        createdAt = try container.decode(Date.self, forKey: .createdAt)
        grants = container.decodeLossy(Grant.self, forKey: .grants)
        lastSeenAt = try container.decodeIfPresent(Date.self, forKey: .lastSeenAt)
        lastIP = try container.decodeIfPresent(String.self, forKey: .lastIP)
        lastHost = try container.decodeIfPresent(String.self, forKey: .lastHost)
        lastPath = try container.decodeIfPresent(String.self, forKey: .lastPath)
        requests = try container.decodeIfPresent(Int.self, forKey: .requests)
        approvedBy = try container.decodeIfPresent(String.self, forKey: .approvedBy)
        bind = try container.decodeIfPresent(SessionBind.self, forKey: .bind)
        bindIP = try container.decodeIfPresent(String.self, forKey: .bindIP)
    }

    private enum CodingKeys: String, CodingKey {
        case id, challenge, host, ip, country, client, createdAt, grants, lastSeenAt, lastHost, lastPath, requests, approvedBy, bind
        case requestID = "requestId", lastIP = "lastIp", bindIP = "bindIp"
    }
}

/// One line of the log of attempts.
public struct LogEntry: Codable, Identifiable, Sendable, Hashable {
    public enum Kind: String, WireEnum, Sendable, Hashable {
        case approved, denied, expired, page, other, pass
        public static var fallback: Kind { .other }
    }

    /// The same information as `kind`, in plain words.
    public enum Outcome: String, WireEnum, Sendable, Hashable {
        case letIn = "let_in", denied, expired, withdrawn, refused, blocked
        public static var fallback: Outcome { .refused }
    }

    public var id: String
    public var kind: Kind
    public var host: String
    public var app: AppRef
    public var path: String?
    public var ip: String?
    public var country: String?
    public var client: Client?
    public var count: Int
    public var at: Date
    /// What happened, in plain words, when the server says (older servers send only `kind`)
    public var outcome: Outcome?
    /// Who decided (the name of the device or key), for a decision
    public var decidedBy: String?
    public var decidedAt: Date?
    /// For how long it was let in, in seconds
    public var ttlSeconds: Int?
    public var scope: ApprovalScope?
    /// The knock, when the entry is one
    public var requestID: String?
    /// A refusal that can still be taken back
    public var undoable: Bool?
    /// Until when the address stays blocked, for a refusal
    public var blockedUntil: Date?
    /// When, and by whom, the refusal was taken back
    public var undone: Bool?
    public var undoneAt: Date?
    public var undoneBy: String?
    /// For a refusal that can be taken back: what the signature covers
    public var challenge: String?

    public init(id: String, kind: Kind, host: String, app: AppRef? = nil, path: String? = nil, ip: String? = nil, country: String? = nil, client: Client? = nil,
                count: Int = 1, at: Date, outcome: Outcome? = nil, decidedBy: String? = nil, decidedAt: Date? = nil, ttlSeconds: Int? = nil, scope: ApprovalScope? = nil,
                requestID: String? = nil, undoable: Bool? = nil, blockedUntil: Date? = nil, undone: Bool? = nil, undoneAt: Date? = nil, undoneBy: String? = nil, challenge: String? = nil) {
        self.id = id
        self.kind = kind
        self.host = host
        self.app = app ?? AppRef(id: host, name: host)
        self.path = path
        self.ip = ip
        self.country = country
        self.client = client
        self.count = count
        self.at = at
        self.outcome = outcome
        self.decidedBy = decidedBy
        self.decidedAt = decidedAt
        self.ttlSeconds = ttlSeconds
        self.scope = scope
        self.requestID = requestID
        self.undoable = undoable
        self.blockedUntil = blockedUntil
        self.undone = undone
        self.undoneAt = undoneAt
        self.undoneBy = undoneBy
        self.challenge = challenge
    }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = try container.decode(String.self, forKey: .id)
        kind = try container.decode(Kind.self, forKey: .kind)
        host = try container.decode(String.self, forKey: .host)
        app = try container.decode(AppRef.self, forKey: .app)
        path = try container.decodeIfPresent(String.self, forKey: .path)
        ip = try container.decodeIfPresent(String.self, forKey: .ip)
        country = try container.decodeIfPresent(String.self, forKey: .country)
        client = try container.decodeIfPresent(Client.self, forKey: .client)
        count = try container.decodeIfPresent(Int.self, forKey: .count) ?? 1
        at = try container.decode(Date.self, forKey: .at)
        outcome = try container.decodeIfPresent(Outcome.self, forKey: .outcome)
        decidedBy = try container.decodeIfPresent(String.self, forKey: .decidedBy)
        decidedAt = try container.decodeIfPresent(Date.self, forKey: .decidedAt)
        ttlSeconds = try container.decodeIfPresent(Int.self, forKey: .ttlSeconds)
        scope = try container.decodeIfPresent(ApprovalScope.self, forKey: .scope)
        requestID = try container.decodeIfPresent(String.self, forKey: .requestID)
        undoable = try container.decodeIfPresent(Bool.self, forKey: .undoable)
        blockedUntil = try container.decodeIfPresent(Date.self, forKey: .blockedUntil)
        undone = try container.decodeIfPresent(Bool.self, forKey: .undone)
        undoneAt = try container.decodeIfPresent(Date.self, forKey: .undoneAt)
        undoneBy = try container.decodeIfPresent(String.self, forKey: .undoneBy)
        challenge = try container.decodeIfPresent(String.self, forKey: .challenge)
    }

    private enum CodingKeys: String, CodingKey {
        case id, kind, host, app, path, ip, country, client, count, at, outcome, decidedBy, decidedAt, ttlSeconds, scope, undoable, blockedUntil, undone, undoneAt, undoneBy, challenge
        case requestID = "requestId"
    }
}

/// What the server says about this phone's own registration.
public struct DeviceInfo: Codable, Sendable, Hashable {
    public var name: String
    /// Whether this phone may let browsers in
    public var approve: Bool
    public var passHosts: [String]

    public init(name: String, approve: Bool, passHosts: [String] = []) {
        self.name = name
        self.approve = approve
        self.passHosts = passHosts
    }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        name = try container.decodeIfPresent(String.self, forKey: .name) ?? ""
        approve = try container.decodeIfPresent(Bool.self, forKey: .approve) ?? false
        passHosts = try container.decodeIfPresent([String].self, forKey: .passHosts) ?? []
    }

    private enum CodingKeys: String, CodingKey { case name, approve, passHosts }
}

/// `GET /v1/state`: everything the screen shows.
public struct ServerState: Codable, Sendable, Hashable {
    public var serverName: String
    public var device: DeviceInfo
    public var pending: [KnockRequest]
    public var sessions: [KnockSession]
    /// Newest first
    public var entries: [LogEntry]
    /// The addresses that are blocked now because their knock was refused
    public var blocked: [BlockedAddress]
    /// The binding the server applies to every session; absent from an older server (nothing is bound)
    public var sessionBind: SessionBind?

    public init(serverName: String, device: DeviceInfo, pending: [KnockRequest] = [], sessions: [KnockSession] = [], entries: [LogEntry] = [], blocked: [BlockedAddress] = [],
                sessionBind: SessionBind? = nil) {
        self.serverName = serverName
        self.device = device
        self.pending = pending
        self.sessions = sessions
        self.entries = entries
        self.blocked = blocked
        self.sessionBind = sessionBind
    }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        serverName = try container.decodeIfPresent(String.self, forKey: .serverName) ?? ""
        device = try container.decode(DeviceInfo.self, forKey: .device)
        pending = container.decodeLossy(KnockRequest.self, forKey: .pending)
        sessions = container.decodeLossy(KnockSession.self, forKey: .sessions)
        entries = container.decodeLossy(LogEntry.self, forKey: .entries)
        blocked = container.decodeLossy(BlockedAddress.self, forKey: .blocked)
        sessionBind = try? container.decodeIfPresent(SessionBind.self, forKey: .sessionBind)
    }

    private enum CodingKeys: String, CodingKey { case serverName, device, pending, sessions, entries, blocked, sessionBind }
}

/// `POST /v1/pair`
public struct PairRequest: Codable, Sendable, Hashable {
    public var token: String
    public var name: String
    public var platform: String
    public var publicKey: String
    public var proof: String

    public init(token: String, name: String, platform: String = "ios", publicKey: String, proof: String) {
        self.token = token
        self.name = name
        self.platform = platform
        self.publicKey = publicKey
        self.proof = proof
    }
}

public struct PairAnswer: Codable, Sendable, Hashable {
    public var deviceID: String
    public var keyID: String
    public var approve: Bool
    public var serverName: String

    public init(deviceID: String, keyID: String, approve: Bool, serverName: String) {
        self.deviceID = deviceID
        self.keyID = keyID
        self.approve = approve
        self.serverName = serverName
    }

    private enum CodingKeys: String, CodingKey {
        case deviceID = "deviceId", keyID = "keyId", approve, serverName
    }
}

/// `POST /v1/undo`
public struct UndoInput: Codable, Sendable, Hashable {
    public var requestID: String
    public var signature: String

    public init(requestID: String, signature: String) {
        self.requestID = requestID
        self.signature = signature
    }

    private enum CodingKeys: String, CodingKey { case requestID = "requestId", signature }
}

/// An address that cannot knock now because its knock was refused: the refusal can be taken back while this lasts.
public struct BlockedAddress: Codable, Sendable, Hashable, Identifiable {
    /// The refused request
    public var requestID: String
    /// The refused request's challenge: what the signature of taking the refusal back covers
    public var challenge: String
    public var ip: String?
    public var country: String?
    public var host: String
    public var path: String?
    public var client: Client?
    public var app: AppRef
    public var since: Date
    public var until: Date

    public var id: String { requestID }

    public init(requestID: String, challenge: String, ip: String? = nil, country: String? = nil, host: String, path: String? = nil, client: Client? = nil, app: AppRef? = nil,
                since: Date, until: Date) {
        self.requestID = requestID
        self.challenge = challenge
        self.ip = ip
        self.country = country
        self.host = host
        self.path = path
        self.client = client
        self.app = app ?? AppRef(id: host, name: host)
        self.since = since
        self.until = until
    }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try container.decode(String.self, forKey: .requestID)
        challenge = try container.decode(String.self, forKey: .challenge)
        ip = try container.decodeIfPresent(String.self, forKey: .ip)
        country = try container.decodeIfPresent(String.self, forKey: .country)
        host = try container.decode(String.self, forKey: .host)
        path = try container.decodeIfPresent(String.self, forKey: .path)
        client = try container.decodeIfPresent(Client.self, forKey: .client)
        app = try container.decodeIfPresent(AppRef.self, forKey: .app) ?? AppRef(id: host, name: host)
        since = try container.decode(Date.self, forKey: .since)
        until = try container.decode(Date.self, forKey: .until)
    }

    private enum CodingKeys: String, CodingKey { case requestID = "requestId", challenge, ip, country, host, path, client, app, since, until }
}

/// `POST /v1/decisions`
public struct DecisionInput: Codable, Sendable, Hashable {
    public var requestID: String
    public var approve: Bool
    public var ttlSeconds: Int
    public var scope: ApprovalScope
    public var signature: String
    /// The binding the person chose; only for an approval
    public var bind: SessionBind?

    public init(requestID: String, approve: Bool, ttlSeconds: Int, scope: ApprovalScope, signature: String, bind: SessionBind? = nil) {
        self.bind = bind
        self.requestID = requestID
        self.approve = approve
        self.ttlSeconds = ttlSeconds
        self.scope = scope
        self.signature = signature
    }

    private enum CodingKeys: String, CodingKey {
        case requestID = "requestId", decision, ttlSeconds, scope, signature, bind
    }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try container.decode(String.self, forKey: .requestID)
        approve = try container.decode(String.self, forKey: .decision) == "approve"
        ttlSeconds = try container.decode(Int.self, forKey: .ttlSeconds)
        scope = try container.decode(ApprovalScope.self, forKey: .scope)
        signature = try container.decode(String.self, forKey: .signature)
        bind = try container.decodeIfPresent(SessionBind.self, forKey: .bind)
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(requestID, forKey: .requestID)
        try container.encodeIfPresent(bind, forKey: .bind)
        try container.encode(approve ? "approve" : "deny", forKey: .decision)
        try container.encode(ttlSeconds, forKey: .ttlSeconds)
        try container.encode(scope, forKey: .scope)
        try container.encode(signature, forKey: .signature)
    }
}

/// `POST /v1/endings`: one session, one grant of a session, or all sessions.
public struct EndingInput: Codable, Sendable, Hashable {
    public var sessionID: String?
    /// The grant to end (an application id or `*`); nil ends the whole session
    public var appID: String?
    public var all: Bool
    public var timestamp: Int?
    public var signature: String

    public init(sessionID: String?, appID: String? = nil, all: Bool, timestamp: Int?, signature: String) {
        self.sessionID = sessionID
        self.appID = appID
        self.all = all
        self.timestamp = timestamp
        self.signature = signature
    }

    private enum CodingKeys: String, CodingKey {
        case sessionID = "sessionId", appID = "appId", all, timestamp, signature
    }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        sessionID = try container.decodeIfPresent(String.self, forKey: .sessionID)
        appID = try container.decodeIfPresent(String.self, forKey: .appID)
        all = try container.decodeIfPresent(Bool.self, forKey: .all) ?? false
        timestamp = try container.decodeIfPresent(Int.self, forKey: .timestamp)
        signature = try container.decode(String.self, forKey: .signature)
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        if all {
            try container.encode(true, forKey: .all)
            try container.encode(timestamp, forKey: .timestamp)
        } else {
            try container.encode(sessionID, forKey: .sessionID)
            try container.encodeIfPresent(appID, forKey: .appID)
        }
        try container.encode(signature, forKey: .signature)
    }
}

/// `PUT /v1/push`
public struct PushRegistration: Codable, Sendable, Hashable {
    public enum Environment: String, Codable, Sendable, Hashable { case sandbox, production }

    public var provider: String
    public var token: String
    public var environment: Environment?

    public init(provider: String = "apns", token: String, environment: Environment?) {
        self.provider = provider
        self.token = token
        self.environment = environment
    }
}

/// What `POST /v1/decisions` and `POST /v1/undo` answer: the request after the decision.
public struct DecisionAnswer: Codable, Sendable, Hashable {
    public var request: KnockRequest
    /// For an approval, the seconds the server really gave (it holds the asked time to its shortest and longest session); nil from a server that does not say, and for a refusal
    public var ttlSeconds: Int?

    public init(request: KnockRequest, ttlSeconds: Int? = nil) {
        self.request = request
        self.ttlSeconds = ttlSeconds
    }
}
struct EndingAnswer: Codable { var sessions: [KnockSession] }
struct ErrorAnswer: Decodable { var error: String? }
struct EmptyAnswer: Codable {}
