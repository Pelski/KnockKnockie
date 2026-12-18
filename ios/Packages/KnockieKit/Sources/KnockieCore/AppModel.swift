import Foundation
import Observation

/// A key that cannot sign (the keychain item is gone or unreadable); the server stays listed so it can be unpaired.
struct UnavailableKey: SigningKey {
    var publicKey: Data { Data(count: 65) }
    func sign(_ message: Data) throws -> Data { throw KnockFailure.noKey }
}

/// Everything the app knows: the paired servers, one model each, and the flows that change the list (pairing, unpairing) and tie the phone's push token
/// to every server.
@MainActor
@Observable
public final class AppModel {
    public private(set) var servers: [ServerModel] = []
    /// The server on screen
    public var selectedID: UUID?
    public private(set) var isPairing = false
    public private(set) var pairingFailure: PairingFailure?
    /// The server paired last, until the person has seen the confirmation (its name and the key's fingerprint to compare)
    public private(set) var lastPaired: PairedServer?
    /// The knock a tapped notification was about; the screen puts it first
    public var focusedRequestID: String?

    @ObservationIgnored public var presence: any Presence = RefusingPresence() { didSet { servers.forEach { $0.presence = presence } } }
    @ObservationIgnored public var notifications: (any DeliveredNotifications)?
    @ObservationIgnored private let store: any ServerStore
    @ObservationIgnored private let keys: any KeyStore
    @ObservationIgnored private let approvalDefaults: any ApprovalDefaultsStore
    @ObservationIgnored private let sessionNames: any SessionNameStore
    @ObservationIgnored private let transport: any HTTPTransport
    @ObservationIgnored private let deviceName: String
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private let sleep: @Sendable (Duration) async throws -> Void
    @ObservationIgnored private var push: (token: String, environment: PushRegistration.Environment)?
    @ObservationIgnored private var isRunning = false

    public init(store: any ServerStore, keys: any KeyStore, transport: any HTTPTransport, approvalDefaults: any ApprovalDefaultsStore = MemoryApprovalDefaultsStore(),
                sessionNames: any SessionNameStore = MemorySessionNameStore(), deviceName: String = "iPhone", now: @escaping @Sendable () -> Date = { Date() }, sleep: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) }) {
        self.store = store
        self.keys = keys
        self.approvalDefaults = approvalDefaults
        self.sessionNames = sessionNames
        self.transport = transport
        self.deviceName = deviceName
        self.now = now
        self.sleep = sleep
        servers = store.load().map(makeModel)
        selectedID = servers.first?.id
    }

    public var selected: ServerModel? { servers.first { $0.id == selectedID } ?? servers.first }

    private func makeModel(_ server: PairedServer) -> ServerModel {
        let stored = try? keys.key(for: server.id)
        let key = stored ?? UnavailableKey()
        let model = ServerModel(server: server, backend: KnockAPI(base: server.address.url, key: key, transport: transport, now: now), key: key,
                                hasKey: stored != nil && stored?.keyID == server.keyID, approvalDefaults: approvalDefaults, sessionNames: sessionNames, now: now, sleep: sleep)
        model.presence = presence
        model.didRead = { [weak self] _ in self?.serverRead() }
        return model
    }

    // MARK: Running

    /// The app is in front: every server is read and followed.
    public func start() {
        isRunning = true
        for server in servers {
            server.start()
            Task { await registerPush(on: server) }
        }
    }

    public func stop() {
        isRunning = false
        servers.forEach { $0.stop() }
    }

    public func refreshAll() async {
        await withTaskGroup(of: Void.self) { group in
            for server in servers { group.addTask { await server.refresh() } }
        }
    }

    /// Once every server has been read, the delivered notifications of knocks nobody waits on any more are taken away.
    private func serverRead() {
        guard !servers.isEmpty, servers.allSatisfy({ $0.phase == .ready }) else { return }
        let waiting = Set(servers.flatMap { $0.pending.map(\.id) })
        Task { await notifications?.removeDelivered(keeping: waiting) }
    }

    // MARK: Pairing

    /// - Returns: whether the server was paired; the reason is in `pairingFailure` otherwise
    @discardableResult
    public func pair(_ invite: PairingInvite) async -> Bool {
        guard !isPairing else { return false }
        isPairing = true
        pairingFailure = nil
        defer { isPairing = false }
        if servers.contains(where: { $0.server.address == invite.address }) {
            pairingFailure = .alreadyPaired
            return false
        }
        do {
            let server = try await Pairing.pair(invite, deviceName: deviceName, keys: keys, transport: transport, now: now())
            store.save(store.load() + [server])
            let model = makeModel(server)
            servers.append(model)
            selectedID = server.id
            lastPaired = server
            if isRunning { model.start() }
            Task { await registerPush(on: model) }
            return true
        } catch {
            pairingFailure = error as? PairingFailure ?? .unexpectedAnswer
            return false
        }
    }

    public func clearPairingFailure() { pairingFailure = nil }

    /// The person has seen the confirmation of the pairing.
    public func acknowledgePairing() { lastPaired = nil }

    // MARK: Unpairing

    /// Removes the server. With `remotely` the server is told first and a failure to reach it throws (the phone stays paired); without, the phone forgets it alone and
    /// the server keeps the device until its operator removes it.
    public func unpair(_ model: ServerModel, remotely: Bool) async throws {
        if remotely {
            do {
                try await KnockAPI(base: model.server.address.url, key: try keys.key(for: model.id), transport: transport, now: now).removeDevice()
            } catch {
                // A server that no longer knows this phone has nothing to remove.
                let failure = KnockFailure(error)
                if failure != .unauthorized { throw failure }
            }
        }
        model.stop()
        servers.removeAll { $0.id == model.id }
        store.save(store.load().filter { $0.id != model.id })
        keys.removeKey(for: model.id)
        approvalDefaults.remove(for: model.id)
        sessionNames.remove(for: model.id)
        if selectedID == model.id { selectedID = servers.first?.id }
    }

    // MARK: Push

    /// The phone's APNs token: told to every server that may notify it, and again whenever the app comes to the front.
    public func registerPush(token: Data, environment: PushRegistration.Environment) {
        push = (token.map { String(format: "%02x", $0) }.joined(), environment)
        for server in servers { Task { await registerPush(on: server) } }
    }

    private func registerPush(on model: ServerModel) async {
        guard let push, model.phase != .unauthorized else { return }
        let backend = KnockAPI(base: model.server.address.url, key: (try? keys.key(for: model.id)) ?? UnavailableKey(), transport: transport, now: now)
        try? await backend.registerPush(PushRegistration(token: push.token, environment: push.environment))
    }

    // MARK: Notifications

    /// A knock notification was tapped: its server is brought up and the knock put first.
    public func open(requestID: String?, deviceID: String? = nil) async {
        focusedRequestID = requestID
        if let deviceID, let server = servers.first(where: { $0.server.deviceID == deviceID }) { selectedID = server.id }
        await refreshAll()
        if let requestID, let server = servers.first(where: { $0.has(requestID: requestID) }) { selectedID = server.id }
    }
}
