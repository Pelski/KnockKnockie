import Foundation
import Testing
@testable import KnockieCore

@MainActor
struct ServerModelTests {
    @Test func firstReadFillsTheScreen() async {
        let world = await World.paired()
        world.server.knock()
        world.server.knock(host: "b.example.com", code: "08")
        #expect(world.model.phase == .loading)
        await world.model.refresh()
        #expect(world.model.phase == .ready && world.model.pending.count == 2 && world.model.waiting.count == 2)
        #expect(world.model.pending[0].createdAt <= world.model.pending[1].createdAt)
        #expect(world.model.canApprove)
    }

    @Test func denyNeedsNoPresenceAndSignsZeroTTL() async {
        let world = await World.paired()
        let request = world.server.knock()
        await world.model.refresh()
        world.presence.answer = false
        await world.model.deny(world.model.pending[0])
        #expect(world.presence.asked.isEmpty)
        #expect(world.server.decisions == [.init(requestID: request.id, approve: false, ttlSeconds: 0)])
        #expect(world.model.waiting.isEmpty)
    }

    @Test func approvalWithoutPresenceSendsNothing() async {
        let world = await World.paired()
        world.server.knock()
        await world.model.refresh()
        world.presence.answer = false
        let before = world.server.calls.count
        await world.model.approve(world.model.pending[0], for: .hour)
        #expect(world.server.calls.count == before && world.server.decisions.isEmpty)
        #expect(world.model.pending.count == 1 && world.model.deciding.isEmpty && world.model.failures.isEmpty)
    }

    @Test func aRequestDecidedElsewhereStaysWithItsReasonUntilClosed() async throws {
        let world = await World.paired()
        let request = world.server.knock()
        await world.model.refresh()
        let shown = world.model.pending[0]
        // Somebody else (another phone) decides first: the server's record changes behind the app's back.
        world.server.settle(requestID: request.id, as: .denied)
        await world.model.approve(shown, for: .hour)
        #expect(world.model.failures[request.id] == .alreadyDecided)
        #expect(world.model.waiting.map(\.id).contains(request.id))
        world.model.dismiss(shown)
        #expect(world.model.failures[request.id] == nil)
    }

    @Test func expiredAndUnknownAreFinalButOfflineIsNot() async {
        let world = await World.paired()
        world.server.knock()
        await world.model.refresh()
        let shown = world.model.pending[0]
        world.server.failNext(status: 410)
        await world.model.deny(shown)
        #expect(world.model.failures[shown.id] == .expired)
        world.model.dismiss(shown)
        world.server.setUnreachable(true)
        await world.model.deny(shown)
        #expect(world.model.failures[shown.id] == .offline)
        #expect(!world.model.settled.contains { $0.id == shown.id })
        #expect(world.model.refreshFailure == .offline)
    }

    @Test func aServerThatCouldNotSaveIsNotTakenAsDone() async throws {
        let world = await World.paired()
        let now = Date()
        world.server.addSession(KnockSession(id: "s1", challenge: "c1", host: "h.example.com", createdAt: now, grants: [Grant(app: "h", expiresAt: now.addingTimeInterval(3600))]))
        let knock = world.server.knock()
        await world.model.refresh()
        // Ending a session: the server's disk failed. The session stays on screen, with its own message, and is not treated as gone.
        world.server.failNext(status: 500, code: "storage_error", path: "/v1/endings")
        await world.model.end(world.model.sessions[0])
        #expect(world.model.sessionFailure == .storageError && world.model.sessions.map(\.id) == ["s1"])
        #expect(!KnockFailure.storageError.isFinal)
        // A decision: same, and the request is not moved to "settled".
        world.server.failNext(status: 500, code: "storage_error", path: "/v1/decisions")
        await world.model.deny(world.model.pending[0])
        #expect(world.model.failures[knock.id] == .storageError && world.model.settled.isEmpty && world.model.pending.count == 1)
        // Trying again works.
        await world.model.end(world.model.sessions[0])
        #expect(world.model.sessions.isEmpty && world.model.sessionFailure == nil)
    }

    @Test func aFailedSelfUnpairKeepsTheServerPaired() async throws {
        let world = await World.paired()
        world.server.failNext(status: 500, code: "storage_error", path: "/v1/device")
        await #expect(throws: KnockFailure.storageError) { try await world.app.unpair(world.model, remotely: true) }
        #expect(world.app.servers.count == 1 && world.store.load().count == 1 && world.server.devices.count == 1)
        _ = try world.keys.key(for: world.model.id)
        // Once the server can save, the same call goes through.
        try await world.app.unpair(world.model, remotely: true)
        #expect(world.app.servers.isEmpty && world.server.devices.isEmpty)
    }

    @Test func approvingForEverythingGivesAnEverythingGrantAndForOneAppAGrantOfThatApp() async throws {
        let world = await World.paired()
        let grafana = AppRef(id: "grafana", name: "Grafana")
        let first = world.server.knock(host: "grafana.example.com", app: grafana)
        await world.model.refresh()
        #expect(world.model.pending[0].app == grafana)
        await world.model.approve(world.model.pending[0], for: .eightHours, scope: .app)
        #expect(world.server.decisions == [.init(requestID: first.id, approve: true, ttlSeconds: 28800, scope: .app)])
        #expect(world.model.sessions.count == 1 && world.model.sessions[0].grants.map(\.app) == ["grafana"] && world.model.sessions[0].grants[0].appName == "Grafana")
        // The same browser asks for another application and is let in for everything: the session gains a grant, it does not get a second session.
        let second = world.server.knock(host: "grafana.example.com", app: AppRef(id: "wiki", name: "Wiki"))
        await world.model.refresh()
        await world.model.approve(world.model.pending.first { $0.id == second.id }!, for: .day, scope: .all)
        #expect(world.server.decisions.last == .init(requestID: second.id, approve: true, ttlSeconds: 86400, scope: .all))
        #expect(world.model.sessions.count == 1 && Set(world.model.sessions[0].grants.map(\.app)) == ["grafana", "*"])
        #expect(world.model.failures.isEmpty)
    }

    @Test func thePromptCarriesWhatIsSignedAndTheIdShowsWhenItSaysSomethingNew() async throws {
        let world = await World.paired()
        let request = world.server.knock(host: "home.example.com", app: AppRef(id: "grafana-prod", name: "Grafana"), ip: "198.51.100.7", code: "47")
        await world.model.refresh()
        await world.model.approve(world.model.pending[0], for: .hour, scope: .all)
        #expect(world.presence.prompts == [ApprovalPrompt(app: AppRef(id: "grafana-prod", name: "Grafana"), host: "home.example.com", code: "47", ip: "198.51.100.7", scope: .all)])
        _ = request
        #expect(AppRef(id: "grafana-prod", name: "Grafana").showsID(host: "home.example.com"))
        #expect(!AppRef(id: "stats.example.com", name: "stats.example.com").showsID(host: "stats.example.com"))
        #expect(!AppRef(id: "stats.example.com", name: "Stats").showsID(host: "stats.example.com"))
        #expect(!AppRef(id: "Grafana", name: "Grafana").showsID(host: "home.example.com"))
    }

    @Test func oneGrantCanBeEndedAndTheOthersStay() async throws {
        let world = await World.paired()
        let now = Date()
        world.server.addSession(KnockSession(id: "s1", challenge: "c1", host: "h", createdAt: now, grants: [
            Grant(app: "grafana", appName: "Grafana", expiresAt: now.addingTimeInterval(3600)),
            Grant(app: "*", expiresAt: now.addingTimeInterval(7200)),
        ]))
        await world.model.refresh()
        let session = world.model.sessions[0]
        await world.model.end(grant: session.grants[0], of: session)
        #expect(world.model.sessionFailure == nil && world.model.sessions.count == 1 && world.model.sessions[0].grants.map(\.app) == ["*"])
        // Ending the last grant ends the session.
        await world.model.end(grant: world.model.sessions[0].grants[0], of: world.model.sessions[0])
        #expect(world.model.sessions.isEmpty && world.model.sessionFailure == nil)
        // A grant the session does not have is not there to end: nothing is sent.
        world.server.addSession(KnockSession(id: "s2", challenge: "c2", host: "h", createdAt: now, grants: [Grant(app: "wiki", expiresAt: now.addingTimeInterval(3600))]))
        await world.model.refresh()
        let calls = world.server.calls.filter { $0 == "POST /v1/endings" }.count
        await world.model.end(grant: Grant(app: "other", expiresAt: now), of: world.model.sessions[0])
        #expect(world.model.sessionFailure == nil && world.server.calls.filter { $0 == "POST /v1/endings" }.count == calls && world.model.sessions.count == 1)
    }

    @Test func endingSignsOverTheLatestChallengeEvenWhenTheScreenIsStale() async throws {
        let world = await World.paired()
        let grafana = AppRef(id: "grafana", name: "Grafana")
        world.server.knock(host: "g.example.com", app: grafana)
        await world.model.refresh()
        await world.model.approve(world.model.pending[0], for: .day, scope: .app)
        let stale = world.model.sessions[0]
        // Another grant is added behind the screen's back (the stream is not running): the session's challenge changes.
        let wiki = world.server.knock(host: "g.example.com", app: AppRef(id: "wiki", name: "Wiki"))
        await world.model.refresh()
        await world.model.approve(world.model.pending.first { $0.id == wiki.id }!, for: .day, scope: .app)
        let fresh = world.server.sessions[0]
        #expect(fresh.challenge != stale.challenge && fresh.grants.count == 2)
        // The model is handed the stale session and still ends the grant: it reads first and signs over the new challenge.
        await world.model.end(grant: stale.grants[0], of: stale)
        #expect(world.model.sessionFailure == nil && world.model.sessions[0].grants.map(\.app) == ["wiki"])
        // The challenge changed again with that ending; ending the whole (stale) session works the same way.
        await world.model.end(stale)
        #expect(world.model.sessionFailure == nil && world.model.sessions.isEmpty)
        // A session that is already gone is not an error and nothing is sent for it.
        let calls = world.server.calls.filter { $0 == "POST /v1/endings" }.count
        await world.model.end(stale)
        #expect(world.model.sessionFailure == nil && world.server.calls.filter { $0 == "POST /v1/endings" }.count == calls)
    }

    @Test func aPhoneThatMayNotApproveCannotDecide() async {
        let world = await World.paired(approve: false)
        world.server.knock()
        await world.model.refresh()
        #expect(!world.model.canApprove)
        let before = world.server.calls.count
        await world.model.approve(world.model.pending[0], for: .hour)
        await world.model.deny(world.model.pending[0])
        #expect(world.server.calls.count == before && world.presence.asked.isEmpty)
    }

    @Test func endingSessionsOneAndAll() async throws {
        let world = await World.paired()
        let now = Date()
        for index in 0..<3 {
            world.server.addSession(KnockSession(id: "s\(index)", challenge: "ch\(index)", host: "h\(index).example.com", createdAt: now, grants: [Grant(app: "h", expiresAt: now.addingTimeInterval(3600))]))
        }
        await world.model.refresh()
        #expect(world.model.sessions.count == 3)
        await world.model.end(world.model.sessions[1])
        #expect(world.model.sessions.map(\.id) == ["s0", "s2"] && world.model.sessionFailure == nil)
        await world.model.endAll()
        #expect(world.model.sessions.isEmpty && world.model.sessionFailure == nil)
        // A second "end all" in the same second is later than the first: the server insists on strictly greater.
        world.server.addSession(KnockSession(id: "s9", challenge: "c9", host: "h", createdAt: now, grants: [Grant(app: "h", expiresAt: now.addingTimeInterval(3600))]))
        await world.model.endAll()
        #expect(world.model.sessions.isEmpty && world.model.sessionFailure == nil)
    }

    @Test func liveUpdatesArriveOverTheStreamAndSurviveAReconnect() async {
        let world = await World.paired()
        world.model.start()
        #expect(await eventually { world.model.phase == .ready && world.model.isLive })
        world.server.knock(code: "11")
        #expect(await eventually { world.model.pending.count == 1 })
        world.server.dropStreams()
        #expect(await eventually { world.server.watcherCount == 1 && world.model.isLive })
        // A knock that came while the stream was down is found by the read after the reconnect.
        world.server.dropStreams()
        world.server.knock(code: "22")
        #expect(await eventually { world.model.pending.count == 2 })
        world.model.stop()
        #expect(await eventually { world.server.watcherCount == 0 })
    }

    @Test func aServerThatForgotThePhoneIsNoticed() async {
        let world = await World.paired()
        await world.model.refresh()
        world.server.removeAllDevices()
        await world.model.refresh()
        #expect(world.model.phase == .unauthorized)
    }

    @Test func firstReadFailureIsAPhaseAndLaterOnesKeepTheOldScreen() async {
        let world = await World.paired()
        world.server.setUnreachable(true)
        await world.model.refresh()
        #expect(world.model.phase == .failed(.offline))
        world.server.setUnreachable(false)
        world.server.knock()
        await world.model.refresh()
        #expect(world.model.phase == .ready && world.model.pending.count == 1)
        world.server.setUnreachable(true)
        await world.model.refresh()
        #expect(world.model.phase == .ready && world.model.pending.count == 1 && world.model.refreshFailure == .offline)
    }

    @Test func settledKnocksCleanUpDeliveredNotificationsOnceEveryServerIsRead() async {
        let world = await World.paired()
        let notifications = RecordingNotifications()
        world.app.notifications = notifications
        let kept = world.server.knock()
        await world.app.refreshAll()
        #expect(await eventually { notifications.kept.last == [kept.id] })
        await world.model.deny(world.model.pending[0])
        #expect(await eventually { notifications.kept.last == [] })
    }

    @Test func tappingANotificationFocusesItsServerAndKnock() async {
        let world = await World.paired()
        let request = world.server.knock()
        await world.app.open(requestID: request.id, deviceID: world.server.devices[0].id)
        #expect(world.app.focusedRequestID == request.id && world.app.selected?.id == world.model.id && world.model.has(requestID: request.id))
    }
}

@MainActor
final class RecordingNotifications: DeliveredNotifications {
    var kept: [Set<String>] = []
    func removeDelivered(keeping requestIDs: Set<String>) async { kept.append(requestIDs) }
}
