import Foundation
import Testing
@testable import KnockieCore

struct WireTests {
    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try WireCoding.decoder().decode(type, from: Data(json.utf8))
    }

    @Test func stateDecodesEveryShape() throws {
        let state = try decode(ServerState.self, """
        {"serverName":"Home","device":{"name":"Phone","approve":true,"passHosts":["api.example.com"]},
         "pending":[{"id":"r1","challenge":"c1","code":"47","state":"pending","host":"app.example.com","app":{"id":"grafana","name":"Grafana"},"path":"/x","ip":"198.51.100.7","country":"PL",
           "userAgent":"UA","client":{"browser":"Safari","system":"iPhone","device":"Phone"},"createdAt":"2026-12-14T10:00:00Z","expiresAt":"2026-12-14T10:02:00Z",
           "decidedAt":null,"decidedBy":null,"scope":null}],
         "sessions":[{"id":"s1","challenge":"c2","requestId":"r0","host":"app.example.com","ip":"198.51.100.8","country":"DE","client":{"browser":"Firefox"},
           "createdAt":"2026-12-14T09:00:00Z","lastSeenAt":"2026-12-14T09:30:00Z","lastIp":"198.51.100.9",
           "grants":[{"app":"grafana","appName":"Grafana","expiresAt":"2026-12-14T17:00:00Z","requestId":"r0","approvedBy":"Phone"},
                     {"app":"*","expiresAt":"2026-12-14T12:00:00Z","requestId":"r9","approvedBy":"Phone"},{"nonsense":true}]}],
         "entries":[{"id":"e1","kind":"approved","host":"app.example.com","app":{"id":"grafana","name":"Grafana"},"path":"/","ip":"198.51.100.7","country":"PL","client":{"browser":"Safari"},"count":3,"at":"2026-12-14T10:01:00Z"}]}
        """)
        #expect(state.serverName == "Home")
        #expect(state.device == DeviceInfo(name: "Phone", approve: true, passHosts: ["api.example.com"]))
        let request = try #require(state.pending.first)
        #expect(request.code == "47" && request.state == .pending && request.client?.summary == "Safari, iPhone" && request.decidedAt == nil)
        #expect(request.app == AppRef(id: "grafana", name: "Grafana"))
        #expect(request.expiresAt.timeIntervalSince(request.createdAt) == 120)
        let session = try #require(state.sessions.first)
        #expect(session.requestID == "r0" && session.lastIP == "198.51.100.9" && session.client?.summary == "Firefox")
        // Two grants (the malformed third is dropped): one for an application, one for everything. The session runs as long as its longest grant.
        #expect(session.grants.map(\.app) == ["grafana", "*"] && session.grants[0].appName == "Grafana" && session.grants[1].coversEverything)
        #expect(session.grants[0].approvedBy == "Phone" && session.grants[1].requestID == "r9")
        #expect(session.expiresAt == WireDate.parse("2026-12-14T17:00:00Z"))
        #expect(state.entries.first?.app.name == "Grafana")
        #expect(state.entries.first?.count == 3 && state.entries.first?.kind == .approved)
    }

    @Test func oddElementsAndValuesDoNotBreakTheState() throws {
        let state = try decode(ServerState.self, """
        {"device":{"approve":false},
         "pending":[{"id":"broken"},{"id":"no-app","challenge":"c","code":"01","state":"pending","host":"h","createdAt":"2026-12-14T10:00:00Z","expiresAt":"2026-12-14T10:02:00Z"},
                    {"id":"r1","challenge":"c","code":"01","state":"someday","host":"h","app":{"id":"h","name":"h"},"createdAt":"2026-12-14T10:00:00Z","expiresAt":"2026-12-14T10:02:00Z"}],
         "sessions":null,
         "entries":[{"id":"e","kind":"future-kind","host":"h","app":{"id":"h","name":"h"},"at":"2026-12-14T10:00:00.250Z"}]}
        """)
        #expect(state.pending.count == 1)
        #expect(state.pending[0].state == .expired)
        #expect(state.sessions.isEmpty)
        #expect(state.entries.first?.kind == .other && state.entries.first?.count == 1)
        #expect(state.serverName.isEmpty)
    }

    @Test func datesAreRFC3339WithoutFractions() throws {
        let date = Date(timeIntervalSince1970: 1_765_740_000)
        #expect(WireDate.format(date) == "2025-12-14T19:20:00Z")
        #expect(WireDate.parse("2025-12-14T19:20:00Z") == date)
        #expect(WireDate.parse("2025-12-14T20:20:00+01:00") == date)
        #expect(WireDate.parse("nonsense") == nil)
    }

    @Test func decisionAndEndingBodiesHaveTheSpecsKeys() throws {
        func json(_ value: some Encodable) throws -> [String: Any] {
            try #require(JSONSerialization.jsonObject(with: WireCoding.encoder().encode(value)) as? [String: Any])
        }
        let approve = try json(DecisionInput(requestID: "r", approve: true, ttlSeconds: 3600, scope: .all, signature: "s"))
        #expect(approve as NSDictionary == ["requestId": "r", "decision": "approve", "ttlSeconds": 3600, "scope": "all", "signature": "s"] as NSDictionary)
        let deny = try json(DecisionInput(requestID: "r", approve: false, ttlSeconds: 0, scope: .app, signature: "s"))
        #expect(deny["decision"] as? String == "deny" && deny["scope"] as? String == "app")
        let one = try json(EndingInput(sessionID: "x", all: false, timestamp: nil, signature: "s"))
        #expect(one as NSDictionary == ["sessionId": "x", "signature": "s"] as NSDictionary)
        let grant = try json(EndingInput(sessionID: "x", appID: "grafana", all: false, timestamp: nil, signature: "s"))
        #expect(grant as NSDictionary == ["sessionId": "x", "appId": "grafana", "signature": "s"] as NSDictionary)
        let all = try json(EndingInput(sessionID: nil, all: true, timestamp: 5, signature: "s"))
        #expect(all as NSDictionary == ["all": true, "timestamp": 5, "signature": "s"] as NSDictionary)
        let pair = try json(PairRequest(token: "t", name: "n", publicKey: "k", proof: "p"))
        #expect(pair as NSDictionary == ["token": "t", "name": "n", "platform": "ios", "publicKey": "k", "proof": "p"] as NSDictionary)
        let push = try json(PushRegistration(token: "ab", environment: .sandbox))
        #expect(push as NSDictionary == ["provider": "apns", "token": "ab", "environment": "sandbox"] as NSDictionary)
        let answer = try decode(PairAnswer.self, #"{"deviceId":"d","keyId":"k","approve":false,"serverName":"S"}"#)
        #expect(answer == PairAnswer(deviceID: "d", keyID: "k", approve: false, serverName: "S"))
    }

    @Test func sseParserHandlesChunksCommentsAndDatalessEvents() {
        var parser = ServerSentEventParser()
        var events = parser.feed(Array(": connected\n\nevent: chan".utf8))
        #expect(events.isEmpty)
        events = parser.feed(Array("ge\n\n: ping\r\nevent: change\r\ndata: {}\r\n\r\n".utf8))
        #expect(events == [ServerSentEvent(event: "change"), ServerSentEvent(event: "change", data: "{}")])
        // A CRLF split between two chunks is one line end.
        _ = parser.feed(Array("event: a\r".utf8))
        events = parser.feed(Array("\n\r\n".utf8))
        #expect(events == [ServerSentEvent(event: "a")])
    }

    @Test func base64URLRoundTripsAndRejectsGarbage() {
        let data = Data([0xfb, 0xff, 0xfe, 0x00, 0x01])
        #expect(Base64URL.encode(data) == "-__-AAE")
        #expect(Base64URL.decode("-__-AAE") == data)
        #expect(Base64URL.decode("a") == nil)
    }
}
