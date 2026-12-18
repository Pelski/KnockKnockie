import Foundation
import Synchronization

/// What "Let in" does without asking: for how long, and how far. Kept per paired server, because what is right for a home server is not what is right for
/// an office one.
public struct ApprovalDefaults: Sendable, Hashable, Codable {
    public var duration: LetInDuration
    public var scope: ApprovalScope
    /// Whether a plain "Let In" binds the session to the address that knocked
    public var bindAddress: Bool

    /// What a server gets until its person chooses otherwise: one hour, only the application that knocked. The narrowest scope is also what anything unreadable
    /// falls back to, so a damaged or newer record never lets in more than it said.
    public static let standard = ApprovalDefaults(duration: .hour, scope: .app)

    public init(duration: LetInDuration, scope: ApprovalScope, bindAddress: Bool = false) {
        self.duration = duration
        self.scope = scope
        self.bindAddress = bindAddress
    }

    private enum CodingKeys: String, CodingKey { case seconds, scope, bindAddress = "bind" }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        // Each field alone falls back: an unknown duration or scope in one never spoils the other.
        duration = (try? container.decodeIfPresent(Int.self, forKey: .seconds)).flatMap(LetInDuration.init(rawValue:)) ?? Self.standard.duration
        scope = (try? container.decodeIfPresent(ApprovalScope.self, forKey: .scope)) ?? Self.standard.scope
        bindAddress = (try? container.decodeIfPresent(Bool.self, forKey: .bindAddress)) ?? false
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(duration.seconds, forKey: .seconds)
        try container.encode(scope, forKey: .scope)
        if bindAddress { try container.encode(true, forKey: .bindAddress) }
    }
}

/// Where each paired server's `ApprovalDefaults` are kept.
public protocol ApprovalDefaultsStore: Sendable {
    /// The defaults of the server; `ApprovalDefaults.standard` when none were ever saved (or the saved ones cannot be read).
    func load(for serverID: UUID) -> ApprovalDefaults
    func save(_ defaults: ApprovalDefaults, for serverID: UUID)
    /// Forgets them, when the server is unpaired.
    func remove(for serverID: UUID)
}

/// Defaults that live only as long as the process. For tests and demo mode: they never reach the person's real settings.
public final class MemoryApprovalDefaultsStore: ApprovalDefaultsStore, Sendable {
    private let stored: Mutex<[UUID: ApprovalDefaults]>

    public init(_ stored: [UUID: ApprovalDefaults] = [:]) {
        self.stored = Mutex(stored)
    }

    public func load(for serverID: UUID) -> ApprovalDefaults { stored.withLock { $0[serverID] ?? .standard } }
    public func save(_ defaults: ApprovalDefaults, for serverID: UUID) { stored.withLock { $0[serverID] = defaults } }
    public func remove(for serverID: UUID) { stored.withLock { $0[serverID] = nil } }
}

/// Defaults in a `UserDefaults` suite, one entry per server. They are preferences, not secrets: what they hold is only how a decision is shaped, and every
/// decision is still authenticated and signed.
public final class UserDefaultsApprovalDefaultsStore: ApprovalDefaultsStore, @unchecked Sendable {
    // UserDefaults is documented as safe to use from any thread.
    private let defaults: UserDefaults

    public init(_ defaults: UserDefaults = .standard) {
        self.defaults = defaults
    }

    static func key(for serverID: UUID) -> String { "approvalDefaults." + serverID.uuidString }

    public func load(for serverID: UUID) -> ApprovalDefaults {
        guard let data = defaults.data(forKey: Self.key(for: serverID)) else { return .standard }
        return (try? JSONDecoder().decode(ApprovalDefaults.self, from: data)) ?? .standard
    }

    public func save(_ values: ApprovalDefaults, for serverID: UUID) {
        guard let data = try? JSONEncoder().encode(values) else { return }
        defaults.set(data, forKey: Self.key(for: serverID))
    }

    public func remove(for serverID: UUID) { defaults.removeObject(forKey: Self.key(for: serverID)) }
}
