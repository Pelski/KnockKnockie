import Foundation
import Synchronization

/// The names the person gave to browsers that are in, kept on this phone only: never sent to a server, never logged. Per pairing, by the opaque id of the session
/// (never by grant or host: a name belongs to one browser's session, not to what it was let into).
public enum SessionName {
    /// The longest name kept; longer input is cut.
    public static let maximumLength = 60

    /// What would be kept of `text`: whitespace and line breaks around and inside are trimmed, and a name with nothing left is none.
    public static func normalized(_ text: String?) -> String? {
        guard let text else { return nil }
        let lines = text.split(whereSeparator: \.isNewline).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
        let joined = lines.joined(separator: " ")
        let cut = String(joined.prefix(maximumLength)).trimmingCharacters(in: .whitespaces)
        return cut.isEmpty ? nil : cut
    }
}

/// Where each paired server's session names are kept.
public protocol SessionNameStore: Sendable {
    /// The names of the server, by session id; none when none were ever saved (or the saved ones cannot be read).
    func load(for serverID: UUID) -> [String: String]
    func save(_ names: [String: String], for serverID: UUID)
    /// Forgets them all, when the server is unpaired.
    func remove(for serverID: UUID)
}

/// Names that live only as long as the process. For tests and demo mode: they never reach the person's real settings.
public final class MemorySessionNameStore: SessionNameStore, Sendable {
    private let stored: Mutex<[UUID: [String: String]]>

    public init(_ stored: [UUID: [String: String]] = [:]) {
        self.stored = Mutex(stored)
    }

    public func load(for serverID: UUID) -> [String: String] { stored.withLock { $0[serverID] ?? [:] } }
    public func save(_ names: [String: String], for serverID: UUID) { stored.withLock { $0[serverID] = names.isEmpty ? nil : names } }
    public func remove(for serverID: UUID) { stored.withLock { $0[serverID] = nil } }
}

/// Names in a `UserDefaults` suite, one entry per server. They are labels the person typed for their own eyes, not secrets, and they never leave the phone.
public final class UserDefaultsSessionNameStore: SessionNameStore, @unchecked Sendable {
    // UserDefaults is documented as safe to use from any thread.
    private let defaults: UserDefaults

    public init(_ defaults: UserDefaults = .standard) {
        self.defaults = defaults
    }

    static func key(for serverID: UUID) -> String { "sessionNames." + serverID.uuidString }

    public func load(for serverID: UUID) -> [String: String] {
        guard let data = defaults.data(forKey: Self.key(for: serverID)) else { return [:] }
        return (try? JSONDecoder().decode([String: String].self, from: data)) ?? [:]
    }

    public func save(_ names: [String: String], for serverID: UUID) {
        guard !names.isEmpty else { return remove(for: serverID) }
        guard let data = try? JSONEncoder().encode(names) else { return }
        defaults.set(data, forKey: Self.key(for: serverID))
    }

    public func remove(for serverID: UUID) { defaults.removeObject(forKey: Self.key(for: serverID)) }
}
