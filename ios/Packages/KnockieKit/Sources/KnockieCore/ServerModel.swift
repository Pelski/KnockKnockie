import Foundation
import Observation

/// What the person is about to approve, as the prompt has to show it: the same facts the decision is signed over.
public struct ApprovalPrompt: Sendable, Hashable {
    public var app: AppRef
    public var host: String
    public var code: String
    public var ip: String?
    public var scope: ApprovalScope

    public init(app: AppRef, host: String, code: String, ip: String?, scope: ApprovalScope) {
        self.app = app
        self.host = host
        self.code = code
        self.ip = ip
        self.scope = scope
    }

    public init(request: KnockRequest, scope: ApprovalScope) {
        self.init(app: request.app, host: request.host, code: request.code, ip: request.ip, scope: scope)
    }
}

/// A decision that went through.
public struct DecisionEvent: Equatable, Sendable {
    public var serial: Int
    public var approve: Bool
}

/// An approval the server gave for another time than the one asked (it holds approvals to its shortest and longest session): what the person is told.
public struct AdjustedApproval: Equatable, Sendable, Identifiable {
    public var id: String { request.id }
    public var request: KnockRequest
    /// The seconds the person chose
    public var askedSeconds: Int
    /// The seconds the server gave
    public var grantedSeconds: Int
    public var serial: Int
}

/// A refusal that has just been made and can be taken back at once: the banner that offers it is on screen for a few seconds.
public struct RefusalOffer: Equatable, Sendable, Identifiable {
    public var id: String { request.id }
    public var request: KnockRequest
    public var serial: Int
}

/// Asks the person to prove they are the one holding the phone (Face ID, or the passcode) before a browser is let in.
@MainActor
public protocol Presence: AnyObject {
    /// True when the person proved it; false when they gave up or could not.
    func confirm(_ approval: ApprovalPrompt) async -> Bool
}

/// The notifications about knocks that are still on the Lock Screen and in the Notification Centre.
@MainActor
public protocol DeliveredNotifications: AnyObject {
    /// Removes the delivered knock notifications whose request is not among `requestIDs` any more.
    func removeDelivered(keeping requestIDs: Set<String>) async
}

/// The presence of a model nobody has given one: nobody is present, so nothing is let in. Fail closed.
@MainActor
public final class RefusingPresence: Presence {
    public init() {}
    public func confirm(_ approval: ApprovalPrompt) async -> Bool { false }
}

/// Presence that needs nothing. For demo mode (debug builds) and tests only; never a default.
@MainActor
public final class NoPresence: Presence {
    public init() {}
    public func confirm(_ approval: ApprovalPrompt) async -> Bool { true }
}

/// What the screen of one server shows and does: the knocks waiting, the browsers let in and the log of attempts, with decisions signed by this server's key.
/// The server decides whether a decision counts, by checking the signature.
@MainActor
@Observable
public final class ServerModel: Identifiable {
    public enum Phase: Sendable, Hashable {
        case loading
        case ready
        /// The first read failed
        case failed(KnockFailure)
        /// The server does not accept this phone's key any more (it was removed there, or the clock is far off)
        case unauthorized
    }

    /// The shortest time between two reads that events (or reconnects) cause. Two seconds is at most 30 signed reads a minute from a stream that never
    /// stops, a quarter of the server's default budget of 120 calls a minute per key, so deciding and ending always have room.
    public static let minimumReadInterval = Duration.seconds(2)

    public private(set) var server: PairedServer
    public private(set) var phase = Phase.loading
    public private(set) var device: DeviceInfo?
    public private(set) var pending: [KnockRequest] = []
    public private(set) var sessions: [KnockSession] = []
    /// The binding the server applies to every session (the owner's setting); nil from a server without session binding,
    /// which also refuses a decision that asks for one
    public private(set) var sessionBind: SessionBind?
    /// Whether an approval may ask to bind its session to the address: only a server that says `sessionBind` knows how.
    public var canBindAddress: Bool { sessionBind != nil }
    public private(set) var entries: [LogEntry] = []
    /// Requests whose decision failed for good (somebody else decided, it expired): they stay on screen with the reason until closed.
    public private(set) var settled: [KnockRequest] = []
    /// The reason a decision on a request failed, by request id
    public private(set) var failures: [String: KnockFailure] = [:]
    public private(set) var deciding: Set<String> = []
    public private(set) var ending: Set<String> = []
    public private(set) var isEndingAll = false
    public private(set) var sessionFailure: KnockFailure?
    /// The last read failed while older data is still shown
    public private(set) var refreshFailure: KnockFailure?
    /// The last decision that went through: its serial changes every time, so a view can react to each one (a haptic, say)
    public private(set) var lastDecision: DecisionEvent?
    /// The last approval, when the server gave another time than the one chosen; cleared by the next decision or by `clearApprovalNotice`
    public private(set) var approvalNotice: AdjustedApproval?
    /// The refusal just made, until it is taken back, another decision is made or `clearRefusalOffer` is called
    public private(set) var refusalOffer: RefusalOffer?
    /// The addresses that cannot knock now because their knock was refused; each refusal can be taken back
    public private(set) var blocked: [BlockedAddress] = []
    public private(set) var takingBack: Set<String> = []
    public private(set) var takeBackFailure: KnockFailure?
    /// Whether the event stream is connected right now
    public private(set) var isLive = false
    /// Whether this phone still has the key it paired with; without it nothing can be signed and the server has to be paired again
    public let hasKey: Bool
    /// What "Let in" does without asking, for this server: changed only by an approval that was made with "remember" and went through.
    /// The address binding in it counts only where the server can bind (`canBindAddress`); it stays saved for when it can.
    public var approvalDefaults: ApprovalDefaults {
        var defaults = savedDefaults
        if !canBindAddress { defaults.bindAddress = false }
        return defaults
    }
    private var savedDefaults: ApprovalDefaults
    /// The names the person gave to browsers that are in, by session id: on this phone only, and only for sessions the server still lists
    public private(set) var sessionNames: [String: String]

    @ObservationIgnored public var presence: any Presence = RefusingPresence()
    @ObservationIgnored private let backend: any KnockBackend
    @ObservationIgnored private let defaultsStore: any ApprovalDefaultsStore
    @ObservationIgnored private let namesStore: any SessionNameStore
    @ObservationIgnored private let signer: KnockSigner
    @ObservationIgnored private let sleep: @Sendable (Duration) async throws -> Void
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private var isRefreshing = false
    @ObservationIgnored private var isDirty = false
    @ObservationIgnored private var lastEndAll: Int?
    @ObservationIgnored private var runner: Task<Void, Never>?
    /// Called after every successful read, with the ids still waiting.
    @ObservationIgnored public var didRead: (@MainActor (ServerModel) -> Void)?

    public nonisolated let id: UUID

    public init(server: PairedServer, backend: any KnockBackend, key: any SigningKey, hasKey: Bool = true, approvalDefaults store: any ApprovalDefaultsStore = MemoryApprovalDefaultsStore(),
                sessionNames names: any SessionNameStore = MemorySessionNameStore(),
                now: @escaping @Sendable () -> Date = { Date() }, sleep: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) }) {
        self.server = server
        id = server.id
        self.hasKey = hasKey
        self.backend = backend
        defaultsStore = store
        savedDefaults = store.load(for: server.id)
        namesStore = names
        sessionNames = names.load(for: server.id)
        self.signer = KnockSigner(key: key, now: now)
        self.now = now
        self.sleep = sleep
    }

    // MARK: Reading

    /// What waits for a decision, with the requests that failed for good after it.
    public var waiting: [KnockRequest] { pending + settled.filter { settled in !pending.contains { $0.id == settled.id } } }

    /// The most recent knock in the history, whatever became of it: what the empty home screen mentions.
    public var lastKnock: LogEntry? { entries.filter(\.isKnock).max { $0.at < $1.at } }

    /// Whether this phone may let browsers in on this server.
    public var canApprove: Bool { device?.approve ?? server.approve }

    /// Reads the server again. Calls that arrive while one runs make it run once more afterwards instead of in parallel.
    public func refresh() async {
        if isRefreshing {
            isDirty = true
            return
        }
        isRefreshing = true
        defer { isRefreshing = false }
        repeat {
            isDirty = false
            await load()
        } while isDirty
    }

    private func load() async {
        do {
            apply(try await backend.state())
            refreshFailure = nil
            didRead?(self)
        } catch is CancellationError {
            return
        } catch {
            let failure = KnockFailure(error)
            if failure == .unauthorized {
                phase = .unauthorized
            } else if phase == .loading || { if case .failed = phase { true } else { false } }() {
                phase = .failed(failure)
            } else {
                refreshFailure = failure
            }
        }
    }

    private func apply(_ state: ServerState) {
        phase = .ready
        device = state.device
        if !state.serverName.isEmpty, state.serverName != server.name { server.name = state.serverName }
        if state.device.approve != server.approve { server.approve = state.device.approve }
        pending = state.pending.filter { $0.state == .pending }.sorted { $0.createdAt < $1.createdAt }
        sessions = state.sessions
        sessionBind = state.sessionBind
        forgetNamesOfEndedSessions()
        entries = state.entries
        blocked = state.blocked.filter { $0.until > Date() }
        let live = Set(pending.map(\.id))
        settled.removeAll { live.contains($0.id) }
        let kept = live.union(settled.map(\.id))
        failures = failures.filter { kept.contains($0.key) }
    }

    /// Keeps the screen current while it is open: reads, then follows the event stream and reads again on every change, reconnecting when it drops.
    public func start() {
        guard runner == nil else { return }
        runner = Task { [weak self] in await self?.run() }
    }

    public func stop() {
        runner?.cancel()
        runner = nil
        isLive = false
    }

    private func run() async {
        var delay = Self.minimumReadInterval.seconds
        while !Task.isCancelled {
            do {
                // Connected before the read, so a change in between is not lost: the server sends no event on connect.
                let stream = try await backend.events()
                isLive = true
                await refresh()
                if phase == .unauthorized { break }
                for try await _ in stream {
                    delay = Self.minimumReadInterval.seconds
                    await refresh()
                    // A server that sends events without end gets one signed read per pause, not one per event; what arrives meanwhile is one event.
                    try? await sleep(Self.minimumReadInterval)
                }
            } catch is CancellationError {
                break
            } catch {
                let failure = KnockFailure(error)
                if failure == .unauthorized {
                    phase = .unauthorized
                    break
                }
                if phase == .loading { await refresh() }
            }
            isLive = false
            if Task.isCancelled { break }
            try? await sleep(.seconds(delay))
            delay = min(max(delay * 2, Self.minimumReadInterval.seconds), 30)
        }
        isLive = false
    }

    // MARK: Decisions

    /// Lets a browser in for `duration`, after the person proved they hold the phone. The outcome is on the request's card (`failures`).
    /// - Parameter remember: make this choice the server's `approvalDefaults`, but only once the person has proved they are present and the server has taken the decision;
    ///   an approval that is cancelled, refused or fails changes nothing.
    public func approve(_ request: KnockRequest, for duration: LetInDuration, scope: ApprovalScope = .app, bindAddress: Bool = false, remember: Bool = false) async {
        guard begin(request) else { return }
        defer { deciding.remove(request.id) }
        guard await presence.confirm(ApprovalPrompt(request: request, scope: scope)) else { return }
        // A server that binds every session to the address applies it itself: nothing to ask for. One without binding refuses it.
        let bind: SessionBind? = bindAddress && canBindAddress && sessionBind != .address ? .address : nil
        let isDecided = await decide(request, approve: true, ttlSeconds: duration.seconds, scope: scope, bind: bind)
        if remember, isDecided {
            let chosen = ApprovalDefaults(duration: duration, scope: scope, bindAddress: bindAddress)
            defaultsStore.save(chosen, for: server.id)
            savedDefaults = chosen
        }
    }

    /// Lets a browser in the way this server is set to: its `approvalDefaults`, read now. This is what a plain "Let In" does.
    public func approveWithDefaults(_ request: KnockRequest) async {
        let chosen = approvalDefaults
        await approve(request, for: chosen.duration, scope: chosen.scope, bindAddress: chosen.bindAddress)
    }

    /// Turns a browser away.
    public func deny(_ request: KnockRequest) async {
        guard begin(request) else { return }
        defer { deciding.remove(request.id) }
        await decide(request, approve: false, ttlSeconds: 0, scope: .app)
    }

    /// Takes a request that failed for good off the screen.
    public func dismiss(_ request: KnockRequest) {
        settled.removeAll { $0.id == request.id }
        if !pending.contains(where: { $0.id == request.id }) { failures[request.id] = nil }
    }

    private func begin(_ request: KnockRequest) -> Bool {
        guard canApprove, !deciding.contains(request.id) else { return false }
        deciding.insert(request.id)
        failures[request.id] = nil
        return true
    }

    /// - Returns: whether the server took the decision
    @discardableResult
    private func decide(_ request: KnockRequest, approve: Bool, ttlSeconds: Int, scope: ApprovalScope, bind: SessionBind? = nil) async -> Bool {
        do {
            let input: DecisionInput
            do {
                input = try signer.decision(requestID: request.id, challenge: request.challenge, approve: approve, ttlSeconds: ttlSeconds, scope: scope, appID: request.app.id, host: request.host,
                                            ip: request.ip ?? "", code: request.code, bind: bind)
            } catch {
                throw KnockFailure.noKey
            }
            let answer = try await backend.decide(input)
            lastDecision = DecisionEvent(serial: (lastDecision?.serial ?? 0) + 1, approve: approve)
            refusalOffer = approve ? nil : RefusalOffer(request: request, serial: lastDecision?.serial ?? 0)
            approvalNotice = nil
            if approve, let granted = answer.ttlSeconds, granted != ttlSeconds {
                approvalNotice = AdjustedApproval(request: request, askedSeconds: ttlSeconds, grantedSeconds: granted, serial: lastDecision?.serial ?? 0)
            }
            pending.removeAll { $0.id == request.id }
            await refresh()
            return true
        } catch {
            let failure = KnockFailure(error)
            failures[request.id] = failure
            if failure.isFinal, !settled.contains(where: { $0.id == request.id }) { settled.append(request) }
            if failure.isFinal || failure == .offline { await refresh() }
            return false
        }
    }

    // MARK: Taking a refusal back

    public func clearRefusalOffer() { refusalOffer = nil }

    public func clearApprovalNotice() { approvalNotice = nil }

    /// Whether the refusal of `requestID` can be taken back from here (the server says it is still blocking, and this phone may decide).
    public func canTakeBack(_ requestID: String) -> Bool { canApprove && blocked.contains { $0.requestID == requestID } }

    /// Lets the refused browser ask again: signs over the refused request's challenge (the server's, from the block it lists; or the request's own, right after
    /// refusing) and sends it. Nothing is let in, so there is no Face ID. A refusal that is no longer in force (`409`) is not an error: it is simply over.
    public func takeBack(requestID: String) async {
        guard canApprove, !takingBack.contains(requestID) else { return }
        let challenge = blocked.first { $0.requestID == requestID }?.challenge ?? (refusalOffer?.request.id == requestID ? refusalOffer?.request.challenge : nil)
        guard let challenge else { return }
        takingBack.insert(requestID)
        takeBackFailure = nil
        defer { takingBack.remove(requestID) }
        do {
            let input: UndoInput
            do { input = try signer.undo(requestID: requestID, challenge: challenge) } catch { throw KnockFailure.noKey }
            _ = try await backend.undo(input)
            if refusalOffer?.request.id == requestID { refusalOffer = nil }
            lastDecision = DecisionEvent(serial: (lastDecision?.serial ?? 0) + 1, approve: true)
            blocked.removeAll { $0.requestID == requestID }
            await refresh()
        } catch {
            let failure = KnockFailure(error)
            if failure.isFinal {
                // Nothing left to take back: the block ran out, or somebody else already did.
                if refusalOffer?.request.id == requestID { refusalOffer = nil }
                await refresh()
            }
            takeBackFailure = failure
        }
    }

    // MARK: Sessions

    /// The name the person gave the session, if any.
    public func name(of session: KnockSession) -> String? { sessionNames[session.id] }

    /// Names a browser that is in, on this phone only (the server is not told). The name is trimmed; nothing left of it, or `nil`, clears it.
    /// A session the server does not list as active is not named.
    public func rename(_ session: KnockSession, to name: String?) {
        guard sessions.contains(where: { $0.id == session.id }) else { return }
        var names = sessionNames
        names[session.id] = SessionName.normalized(name)
        guard names != sessionNames else { return }
        sessionNames = names
        namesStore.save(names, for: server.id)
    }

    /// Every read is the server's whole list of active sessions: a name whose session is not on it is gone for good.
    private func forgetNamesOfEndedSessions() {
        let active = Set(sessions.map(\.id))
        let kept = sessionNames.filter { active.contains($0.key) }
        guard kept.count != sessionNames.count else { return }
        sessionNames = kept
        namesStore.save(kept, for: server.id)
    }

    public func end(_ session: KnockSession) async {
        guard canApprove, !ending.contains(session.id) else { return }
        ending.insert(session.id)
        sessionFailure = nil
        defer { ending.remove(session.id) }
        // The session's challenge changes whenever a grant is added to it or ended, and the signature must be over the latest one: read first.
        await refresh()
        guard let current = sessions.first(where: { $0.id == session.id }) else { return }
        await endSessions { try self.signer.ending(sessionID: current.id, challenge: current.challenge) }
    }

    /// Ends one grant of a session (an application id, or `*`); the other grants stay.
    public func end(grant: Grant, of session: KnockSession) async {
        let key = session.id + "/" + grant.app
        guard canApprove, !ending.contains(key) else { return }
        ending.insert(key)
        sessionFailure = nil
        defer { ending.remove(key) }
        await refresh()
        // A session or grant that is gone by now is what was asked for; nothing is signed over a challenge that no longer exists.
        guard let current = sessions.first(where: { $0.id == session.id }), current.grants.contains(where: { $0.app == grant.app }) else { return }
        await endSessions { try self.signer.endingGrant(sessionID: current.id, challenge: current.challenge, appID: grant.app) }
    }

    public func endAll() async {
        guard canApprove, !isEndingAll else { return }
        isEndingAll = true
        sessionFailure = nil
        defer { isEndingAll = false }
        await endSessions {
            let input = try self.signer.endingAll(after: self.lastEndAll)
            self.lastEndAll = input.timestamp
            return input
        }
    }

    private func endSessions(_ sign: () throws -> EndingInput) async {
        do {
            let input: EndingInput
            do { input = try sign() } catch { throw KnockFailure.noKey }
            sessions = try await backend.end(input)
            await refresh()
        } catch {
            let failure = KnockFailure(error)
            sessionFailure = failure
            if failure.isFinal { await refresh() }
        }
    }

    /// Whether `requestID` is one this server has, waiting or just settled.
    public func has(requestID: String) -> Bool { waiting.contains { $0.id == requestID } }
}

extension Duration {
    fileprivate var seconds: Double { Double(components.seconds) + Double(components.attoseconds) / 1e18 }
}
