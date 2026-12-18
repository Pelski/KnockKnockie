import Foundation
import Testing
@testable import KnockieCore

@MainActor
struct NotificationTests {
    private func userInfo(_ request: KnockRequest, deviceID: String?) -> [AnyHashable: Any] {
        var knock: [String: Any] = ["requestId": request.id, "challenge": request.challenge, "code": request.code, "host": request.host, "ip": request.ip ?? "",
                                    "appId": request.app.id, "appName": request.app.name,
                                    "expiresAt": WireDate.format(request.expiresAt)]
        if let deviceID { knock["deviceId"] = deviceID }
        return ["aps": ["alert": ["title": "Someone is knocking"]], "knock": knock]
    }

    private func responder(_ world: World, canApproveHere: Bool = true) -> KnockNotification.Responder {
        KnockNotification.Responder(servers: world.store, keys: world.keys, canApproveHere: { canApproveHere }, backend: { server, key in
            KnockAPI(base: server.address.url, key: key, transport: world.server)
        })
    }

    @Test func payloadIsParsedFromThePushAndRejectedWithoutIds() throws {
        let request = KnockRequest(id: "r1", challenge: "c1", code: "47", host: "h", ip: "198.51.100.7", createdAt: Date(), expiresAt: Date(timeIntervalSince1970: 1_765_740_000))
        let payload = try #require(KnockNotification.Payload(userInfo: userInfo(request, deviceID: "d1")))
        #expect(payload == KnockNotification.Payload(requestID: "r1", challenge: "c1", code: "47", host: "h", appID: "h", appName: "h", ip: "198.51.100.7",
                                                     expiresAt: Date(timeIntervalSince1970: 1_765_740_000), deviceID: "d1"))
        #expect(KnockNotification.Payload(userInfo: ["knock": ["requestId": "r1"]]) == nil)
        #expect(KnockNotification.Payload(userInfo: ["aps": [:]]) == nil)
    }

    @Test func approveActionLetsInForOneHourWithoutOpeningTheApp() async throws {
        let world = await World.paired()
        let request = world.server.knock()
        let payload = try #require(KnockNotification.Payload(userInfo: userInfo(request, deviceID: world.server.devices[0].id)))
        #expect(try await responder(world).respond(actionID: KnockNotification.approveAction, payload: payload))
        #expect(world.server.decisions == [.init(requestID: request.id, approve: true, ttlSeconds: 3600, scope: .app)])
    }

    @Test func theNotificationLetsInForThisApplicationOnlyAndSignsItsId() async throws {
        let world = await World.paired()
        let request = world.server.knock(host: "g.example.com", app: AppRef(id: "grafana", name: "Grafana"))
        let payload = try #require(KnockNotification.Payload(userInfo: userInfo(request, deviceID: world.server.devices[0].id)))
        #expect(payload.appID == "grafana" && payload.appName == "Grafana")
        #expect(try await responder(world).respond(actionID: KnockNotification.approveAction, payload: payload))
        // The fake server verifies the signature over scope `app` and the request's own app id; it would answer bad_signature otherwise.
        #expect(world.server.decisions == [.init(requestID: request.id, approve: true, ttlSeconds: 3600, scope: .app)])
        #expect(world.server.sessions.map { $0.grants.map(\.app) } == [["grafana"]])
    }

    @Test func aPayloadWithoutAnAppIdIsNotAnsweredFromTheNotification() async throws {
        let world = await World.paired()
        let payload = KnockNotification.Payload(requestID: "r", challenge: "c", code: "47", host: "h", ip: "i", deviceID: world.server.devices[0].id)
        await #expect(throws: KnockFailure.needsApp) { try await responder(world).respond(actionID: KnockNotification.approveAction, payload: payload) }
    }

    @Test func denyActionRefuses() async throws {
        let world = await World.paired()
        let request = world.server.knock()
        let payload = try #require(KnockNotification.Payload(userInfo: userInfo(request, deviceID: world.server.devices[0].id)))
        #expect(try await responder(world).respond(actionID: KnockNotification.denyAction, payload: payload))
        #expect(world.server.decisions == [.init(requestID: request.id, approve: false, ttlSeconds: 0, scope: .app)])
    }

    @Test func otherActionsAreNotOurs() async throws {
        let world = await World.paired()
        let payload = KnockNotification.Payload(requestID: "r", challenge: "c", code: "1", host: "h", ip: "i")
        #expect(try await responder(world).respond(actionID: "com.apple.UNNotificationDefaultActionIdentifier", payload: payload) == false)
        #expect(world.server.decisions.isEmpty)
    }

    @Test func aPayloadWithoutWhatIsSignedNeedsTheApp() async {
        let world = await World.paired()
        let payload = KnockNotification.Payload(requestID: "r", challenge: "c", code: "47", host: nil, appID: "h", ip: "i", deviceID: world.server.devices[0].id)
        await #expect(throws: KnockFailure.needsApp) { try await responder(world).respond(actionID: KnockNotification.approveAction, payload: payload) }
    }

    @Test func anExpiredKnockIsNotSentAtAll() async {
        let world = await World.paired()
        let payload = KnockNotification.Payload(requestID: "r", challenge: "c", code: "47", host: "h", appID: "h", ip: "i", expiresAt: Date().addingTimeInterval(-5), deviceID: world.server.devices[0].id)
        let before = world.server.calls.count
        await #expect(throws: KnockFailure.expired) { try await responder(world).respond(actionID: KnockNotification.approveAction, payload: payload) }
        #expect(world.server.calls.count == before)
    }

    @Test func aPhoneThatMayNotApproveCannotAnswerFromTheNotification() async throws {
        let world = await World.paired(approve: false)
        let request = world.server.knock()
        let payload = try #require(KnockNotification.Payload(userInfo: userInfo(request, deviceID: world.server.devices[0].id)))
        await #expect(throws: KnockFailure.needsApp) { try await responder(world).respond(actionID: KnockNotification.approveAction, payload: payload) }
    }

    @Test func approvingNeedsAPhoneThatCanProvePresenceButRefusingDoesNot() async throws {
        let world = await World.paired()
        let request = world.server.knock()
        let payload = try #require(KnockNotification.Payload(userInfo: userInfo(request, deviceID: world.server.devices[0].id)))
        let before = world.server.calls.count
        await #expect(throws: KnockFailure.needsApp) {
            try await responder(world, canApproveHere: false).respond(actionID: KnockNotification.approveAction, payload: payload)
        }
        #expect(world.server.calls.count == before && world.server.decisions.isEmpty)
        #expect(try await responder(world, canApproveHere: false).respond(actionID: KnockNotification.denyAction, payload: payload))
        #expect(world.server.decisions == [.init(requestID: request.id, approve: false, ttlSeconds: 0, scope: .app)])
    }

    @Test func aPushWithoutADeviceIdOrWithAnUnknownOneIsNeverPostedAnywhere() async throws {
        let world = await World.paired()
        let request = world.server.knock()
        let before = world.server.calls.count
        for deviceID in [nil, "someone-elses-device"] {
            let payload = try #require(KnockNotification.Payload(userInfo: userInfo(request, deviceID: deviceID)))
            await #expect(throws: KnockFailure.needsApp) { try await responder(world).respond(actionID: KnockNotification.approveAction, payload: payload) }
            await #expect(throws: KnockFailure.needsApp) { try await responder(world).respond(actionID: KnockNotification.denyAction, payload: payload) }
        }
        #expect(world.server.calls.count == before && world.server.decisions.isEmpty)
    }

    @Test func withSeveralServersOnlyTheNamedOneHearsOfTheRequest() async throws {
        let world = await World.paired()
        // A second server, paired later with its own key.
        let other = FakeServer(serverName: "Office")
        other.makeToken("OTHERTOKEN")
        let router = Router(first: world.server, second: other)
        let app = AppModel(store: world.store, keys: world.keys, transport: router, deviceName: "Test Phone")
        #expect(await app.pair(PairingInvite(address: ServerAddress("https://office.example.com")!, token: "OTHERTOKEN")))
        let request = other.knock(host: "wiki.example.com")
        let calls = world.server.calls.count
        let responder = KnockNotification.Responder(servers: world.store, keys: world.keys, canApproveHere: { true }, backend: { server, key in
            KnockAPI(base: server.address.url, key: key, transport: router)
        })
        let payload = try #require(KnockNotification.Payload(userInfo: userInfo(request, deviceID: other.devices[0].id)))
        #expect(try await responder.respond(actionID: KnockNotification.approveAction, payload: payload))
        #expect(other.decisions.count == 1 && world.server.decisions.isEmpty && world.server.calls.count == calls)
    }

    @Test func aRequestNoServerKnowsIsReportedAsGone() async throws {
        let world = await World.paired()
        let ghost = KnockRequest(id: "ghost", challenge: "c", code: "47", host: "h", ip: "198.51.100.7", createdAt: Date(), expiresAt: Date().addingTimeInterval(60))
        let payload = try #require(KnockNotification.Payload(userInfo: userInfo(ghost, deviceID: world.server.devices[0].id)))
        await #expect(throws: KnockFailure.unknownRequest) { try await responder(world).respond(actionID: KnockNotification.approveAction, payload: payload) }
    }
}

/// Sends each call to the fake server of its host.
final class Router: HTTPTransport, Sendable {
    let first: FakeServer
    let second: FakeServer

    init(first: FakeServer, second: FakeServer) {
        self.first = first
        self.second = second
    }

    private func pick(_ request: URLRequest) -> FakeServer { request.url?.host == "office.example.com" ? second : first }
    func send(_ request: URLRequest) async throws -> HTTPResult { try await pick(request).send(request) }
    func stream(_ request: URLRequest) async throws -> (status: Int, lines: AsyncThrowingStream<Data, any Error>) { try await pick(request).stream(request) }
}
