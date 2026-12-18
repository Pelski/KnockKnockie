import Foundation
import Testing
@testable import KnockieCore

/// A round trip against a real `knockknockie serve`: pair with a token from its CLI, knock on the gate, let the knock in (and refuse another) from the app model,
/// and check what the browser gets. Runs only when the environment says where the server is:
///
///     KNOCKIE_E2E_API=http://127.0.0.1:18081 KNOCKIE_E2E_GATE=http://127.0.0.1:18080 \
///     KNOCKIE_E2E_TOKEN=<token from `knockknockie pair`> swift test --filter LiveServerTests
///
/// The server must be fresh (no earlier sessions), with `cookie_domain` example.com, the default client address header (`X-Forwarded-For`) and no
/// `proxy_secret` (or the test would need to send it).
@MainActor
struct LiveServerTests {
    nonisolated static let env = ProcessInfo.processInfo.environment
    nonisolated static let isConfigured = env["KNOCKIE_E2E_API"] != nil && env["KNOCKIE_E2E_GATE"] != nil && env["KNOCKIE_E2E_TOKEN"] != nil

    /// What a browser does behind a proxy: asks `/verify` with the request described in headers.
    private struct Browser {
        let gate: URL
        let ip: String
        var ticket: String?
        var csrfPath: String?
        let session = URLSession(configuration: .ephemeral)

        mutating func open() async throws -> (status: Int, location: String?) {
            let (data, status, headers) = try await verify(method: "GET", uri: "/")
            let setCookie = headers["Set-Cookie"] ?? ""
            if let range = setCookie.range(of: "__Host-wt=") {
                ticket = String(setCookie[range.upperBound...].prefix { $0 != ";" })
            }
            if let html = String(data: data, encoding: .utf8), let form = html.range(of: "action=\"") {
                csrfPath = String(html[form.upperBound...].prefix { $0 != "\"" })
            }
            return (status, headers["Location"])
        }

        func press() async throws -> Int {
            let path = try #require(csrfPath).replacingOccurrences(of: "&amp;", with: "&")
            return try await verify(method: "POST", uri: path).status
        }

        func collect() async throws -> Int {
            try await verify(method: "GET", uri: "/").status
        }

        private func verify(method: String, uri: String) async throws -> (Data, status: Int, headers: [String: String]) {
            var request = URLRequest(url: gate.appending(path: "verify"))
            request.setValue(method, forHTTPHeaderField: "X-KK-Method")
            request.setValue("app.example.com", forHTTPHeaderField: "X-KK-Host")
            request.setValue(uri, forHTTPHeaderField: "X-KK-Uri")
            request.setValue(ip, forHTTPHeaderField: "X-Forwarded-For")
            request.setValue("text/html", forHTTPHeaderField: "Accept")
            request.setValue("navigate", forHTTPHeaderField: "Sec-Fetch-Mode")
            request.setValue("document", forHTTPHeaderField: "Sec-Fetch-Dest")
            request.setValue("Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Version/18.0 Mobile/15E148 Safari/604.1", forHTTPHeaderField: "User-Agent")
            if let ticket { request.setValue("__Host-wt=\(ticket)", forHTTPHeaderField: "Cookie") }
            let (data, response) = try await NoRedirectSession.shared.data(for: request)
            let http = response as! HTTPURLResponse
            var headers: [String: String] = [:]
            for (key, value) in http.allHeaderFields { headers[String(describing: key)] = String(describing: value) }
            return (data, http.statusCode, headers)
        }
    }

    @Test(.enabled(if: LiveServerTests.isConfigured)) func pairKnockApproveRefuseAndEnd() async throws {
        let api = try #require(ServerAddress(Self.env["KNOCKIE_E2E_API"] ?? ""))
        let gate = try #require(URL(string: Self.env["KNOCKIE_E2E_GATE"] ?? ""))
        let token = try #require(Self.env["KNOCKIE_E2E_TOKEN"])
        let app = AppModel(store: MemoryServerStore(), keys: MemoryKeyStore(), transport: URLSessionTransport(), deviceName: "E2E Phone", sleep: shortSleep)
        let presence = ScriptedPresence()
        app.presence = presence

        // Pairing, with the typed form of the code (hyphens, lower case) as the CLI prints it.
        let typed = token.enumerated().map { $0.offset > 0 && $0.offset % 4 == 0 ? "-\($0.element)" : String($0.element) }.joined().lowercased()
        let invite = try #require(PairingInvite(address: api.url.absoluteString, typedCode: typed))
        #expect(await app.pair(invite), "pairing failed: \(String(describing: app.pairingFailure))")
        let model = try #require(app.servers.first)
        #expect(model.server.approve)
        app.registerPush(token: Data([1, 2, 3, 4]), environment: .sandbox)

        // The live stream delivers the knock.
        model.start()
        #expect(await eventually(10) { model.phase == .ready && model.isLive })
        var visitor = Browser(gate: gate, ip: "198.51.100.7")
        #expect(try await visitor.open().status == 403)
        #expect(try await visitor.press() == 303)
        #expect(await eventually(10) { model.pending.count == 1 })
        let knock = try #require(model.pending.first)
        #expect(knock.host == "app.example.com" && knock.ip == "198.51.100.7" && knock.code.count >= 2)
        #expect(knock.client?.summary?.contains("Safari") == true)

        // Let in from the app model: signed over host, address and code; the browser then collects its session.
        await model.approve(knock, for: .hour)
        #expect(model.failures.isEmpty, "decision failed: \(model.failures)")
        #expect(presence.asked == ["app.example.com"])
        #expect(await eventually(10) { model.pending.isEmpty })
        // The session starts when the browser collects its approval.
        #expect(try await visitor.collect() == 303)
        #expect(await eventually(10) { model.sessions.count == 1 })
        let session = try #require(model.sessions.first)
        #expect(session.host == "app.example.com" && abs(session.expiresAt.timeIntervalSince(session.createdAt) - 3600) < 5)
        #expect(knock.app.id == "app.example.com" && session.grants.map(\.app) == ["app.example.com"])

        // Another visitor is refused.
        var other = Browser(gate: gate, ip: "198.51.100.8")
        _ = try await other.open()
        #expect(try await other.press() == 303)
        #expect(await eventually(10) { model.pending.count == 1 })
        await model.deny(model.pending[0])
        #expect(model.failures.isEmpty)
        #expect(await eventually(10) { model.pending.isEmpty })
        #expect(await eventually(10) { model.entries.contains { $0.kind == .denied } })

        // Ending the only grant ends the session.
        await model.end(grant: session.grants[0], of: session)
        #expect(model.sessionFailure == nil)
        #expect(await eventually(10) { model.sessions.isEmpty })
        await model.endAll()
        #expect(model.sessionFailure == nil)

        // Unpairing tells the server, which forgets the device.
        let server = model.server
        try await app.unpair(model, remotely: true)
        #expect(app.servers.isEmpty && server.address == api)
    }
}

/// A session that does not follow redirects: `/verify` answers a collect with a 303 the test wants to see.
final class NoRedirectSession: NSObject, URLSessionTaskDelegate {
    static let shared: URLSession = URLSession(configuration: .ephemeral, delegate: NoRedirectSession(), delegateQueue: nil)
    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest,
                    completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }
}
