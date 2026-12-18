import Foundation
import Synchronization

/// A server this phone is paired with.
public struct PairedServer: Codable, Sendable, Hashable, Identifiable {
    /// Local id; names the key in the key store
    public var id: UUID
    public var address: ServerAddress
    public var name: String
    public var deviceID: String
    public var keyID: String
    /// Whether the server said, at pairing or later, that this phone may approve
    public var approve: Bool
    public var deviceName: String
    public var pairedAt: Date

    public init(id: UUID = UUID(), address: ServerAddress, name: String, deviceID: String, keyID: String, approve: Bool, deviceName: String, pairedAt: Date) {
        self.id = id
        self.address = address
        self.name = name
        self.deviceID = deviceID
        self.keyID = keyID
        self.approve = approve
        self.deviceName = deviceName
        self.pairedAt = pairedAt
    }
}

/// The list of paired servers; the same one in the app and in a notification action.
public protocol ServerStore: Sendable {
    func load() -> [PairedServer]
    func save(_ servers: [PairedServer])
}

public final class MemoryServerStore: ServerStore, Sendable {
    private let servers: Mutex<[PairedServer]>

    public init(_ servers: [PairedServer] = []) {
        self.servers = Mutex(servers)
    }

    public func load() -> [PairedServer] { servers.withLock { $0 } }
    public func save(_ servers: [PairedServer]) { self.servers.withLock { $0 = servers } }
}

/// A JSON file in the app's own storage, readable after the first unlock and left out of backups (the keys are not in them either).
public final class FileServerStore: ServerStore, Sendable {
    private let url: URL

    public init(url: URL) {
        self.url = url
    }

    public static func standard() -> FileServerStore {
        let directory = URL.applicationSupportDirectory.appending(path: "Knockie", directoryHint: .isDirectory)
        return FileServerStore(url: directory.appending(path: "servers.json"))
    }

    public func load() -> [PairedServer] {
        guard let data = try? Data(contentsOf: url) else { return [] }
        return (try? WireCoding.decoder().decode([PairedServer].self, from: data)) ?? []
    }

    public func save(_ servers: [PairedServer]) {
        guard let data = try? WireCoding.encoder().encode(servers) else { return }
        try? FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        #if os(iOS)
        let options: Data.WritingOptions = [.atomic, .completeFileProtectionUntilFirstUserAuthentication]
        #else
        let options: Data.WritingOptions = [.atomic]
        #endif
        try? data.write(to: url, options: options)
        var excluded = URLResourceValues()
        excluded.isExcludedFromBackup = true
        var target = url
        try? target.setResourceValues(excluded)
    }
}
