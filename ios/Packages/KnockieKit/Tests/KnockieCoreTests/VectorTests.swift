import Foundation
import Testing
@testable import KnockieCore

/// The server's `testdata/vectors.json`: the messages the app builds must equal the server's byte for byte, and the signatures it made must verify.
struct VectorTests {
    struct Vectors: Decodable {
        struct Case: Decodable {
            var name: String
            var kind: String
            var parts: [String: JSONValue]
            var message: String
            var signature: String
            var header: String?
        }
        struct Dots: Decodable {
            var requestId: String
            var code: String
            var cells: [[Int]]
        }
        var publicKey: String
        var keyId: String
        var privateKey: String
        var cases: [Case]
        var highS: [String: String]
        var dots: [Dots]
    }

    enum JSONValue: Decodable {
        case string(String), int(Int)
        init(from decoder: any Decoder) throws {
            let container = try decoder.singleValueContainer()
            if let value = try? container.decode(Int.self) { self = .int(value) } else { self = .string(try container.decode(String.self)) }
        }
        var string: String { if case .string(let value) = self { value } else { "" } }
        var int: Int { if case .int(let value) = self { value } else { 0 } }
    }

    static let vectors: Vectors = {
        let url = Bundle.module.url(forResource: "vectors", withExtension: "json", subdirectory: "Resources")!
        return try! JSONDecoder().decode(Vectors.self, from: Data(contentsOf: url))
    }()

    private func built(_ item: Vectors.Case) -> String {
        let p = item.parts
        switch item.kind {
        case "api":
            return KnockMessage.api(keyID: p["keyId"]!.string, timestamp: p["timestamp"]!.int, nonce: p["nonce"]!.string, method: p["method"]!.string,
                                    pathWithQuery: p["path"]!.string, body: Data(p["body"]!.string.utf8))
        case "pair": return KnockMessage.pair(keyID: p["keyId"]!.string, token: p["token"]!.string)
        case "decision":
            return KnockMessage.decision(requestID: p["requestId"]!.string, challenge: p["challenge"]!.string, approve: p["decision"]!.string == "approve",
                                         ttlSeconds: p["ttlSeconds"]!.int, scope: ApprovalScope(rawValue: p["scope"]!.string)!, appID: p["appId"]!.string, host: p["host"]!.string, ip: p["ip"]!.string, code: p["code"]!.string,
                                         bind: p["bind"].flatMap { SessionBind(rawValue: $0.string) })
        case "end_grant": return KnockMessage.endGrant(sessionID: p["sessionId"]!.string, challenge: p["challenge"]!.string, appID: p["appId"]!.string)
        case "end": return KnockMessage.end(sessionID: p["sessionId"]!.string, challenge: p["challenge"]!.string)
        case "undo": return KnockMessage.undo(requestID: p["requestId"]!.string, challenge: p["challenge"]!.string)
        case "end_all": return KnockMessage.endAll(timestamp: p["timestamp"]!.int)
        case "pass": return KnockMessage.pass(keyID: p["keyId"]!.string, timestamp: p["timestamp"]!.int, host: p["host"]!.string)
        default: Issue.record("unknown kind \(item.kind)"); return ""
        }
    }

    @Test func messagesAreByteForByteTheServers() {
        #expect(Self.vectors.cases.count >= 8)
        for item in Self.vectors.cases { #expect(built(item) == item.message, "\(item.name)") }
    }

    @Test func serverSignaturesVerifyAndHighSIsAccepted() {
        let vectors = Self.vectors
        for item in vectors.cases { #expect(SignatureCheck.verify(item.signature, of: item.message, publicKey: vectors.publicKey), "\(item.name)") }
        #expect(!vectors.highS.isEmpty)
        for (name, signature) in vectors.highS {
            let item = vectors.cases.first { $0.name == name }!
            #expect(SignatureCheck.verify(signature, of: item.message, publicKey: vectors.publicKey), "high-s \(name)")
        }
    }

    @Test func keyIDIsTheServers() throws {
        let vectors = Self.vectors
        let key = try SoftwareKey(rawRepresentation: hex(vectors.privateKey))
        #expect(key.publicKeyText == vectors.publicKey)
        #expect(key.keyID == vectors.keyId)
    }

    @Test func oursSignaturesVerifyOverTheServersMessages() throws {
        let vectors = Self.vectors
        let key = try SoftwareKey(rawRepresentation: hex(vectors.privateKey))
        for item in vectors.cases {
            let signature = try key.signature(of: item.message)
            #expect(SignatureCheck.verify(signature, of: item.message, publicKey: vectors.publicKey), "\(item.name)")
            #expect(Base64URL.decode(signature)?.count == 64)
        }
    }

    @Test func apiHeaderHasTheServersShape() throws {
        let vectors = Self.vectors
        let key = try SoftwareKey(rawRepresentation: hex(vectors.privateKey))
        for item in vectors.cases where item.kind == "api" {
            let p = item.parts
            let api = KnockAPI(base: URL(string: "https://knock.example.com")!, key: key, transport: FakeServer(), now: { Date(timeIntervalSince1970: Double(p["timestamp"]!.int)) },
                               nonce: { p["nonce"]!.string })
            let body = p["body"]!.string.isEmpty ? nil : Data(p["body"]!.string.utf8)
            let request = try api.signedRequest(p["method"]!.string, p["path"]!.string, body: body)
            let header = request.value(forHTTPHeaderField: "X-KK-Auth")!
            let expectedPrefix = String(item.header!.split(separator: ".").prefix(4).joined(separator: ".")) + "."
            #expect(header.hasPrefix(expectedPrefix), "\(item.name)")
            #expect(SignatureCheck.verify(String(header.dropFirst(expectedPrefix.count)), of: item.message, publicKey: vectors.publicKey))
            #expect(request.url?.absoluteString == "https://knock.example.com" + p["path"]!.string)
        }
    }

    @Test func theSignerBuildsTheServersDecisionAndGrantSignatures() throws {
        let vectors = Self.vectors
        let signer = KnockSigner(key: try SoftwareKey(rawRepresentation: hex(vectors.privateKey)))
        var decisions = 0
        for item in vectors.cases where item.kind == "decision" {
            let p = item.parts
            let input = try signer.decision(requestID: p["requestId"]!.string, challenge: p["challenge"]!.string, approve: p["decision"]!.string == "approve",
                                            ttlSeconds: p["ttlSeconds"]!.int, scope: ApprovalScope(rawValue: p["scope"]!.string)!, appID: p["appId"]!.string,
                                            host: p["host"]!.string, ip: p["ip"]!.string, code: p["code"]!.string,
                                            bind: p["bind"].flatMap { SessionBind(rawValue: $0.string) })
            #expect(input.bind?.rawValue == p["bind"]?.string, "\(item.name)")
            #expect(input.scope.rawValue == p["scope"]!.string && input.ttlSeconds == p["ttlSeconds"]!.int, "\(item.name)")
            #expect(SignatureCheck.verify(input.signature, of: item.message, publicKey: vectors.publicKey), "\(item.name)")
            decisions += 1
        }
        #expect(decisions >= 7)
        #expect(vectors.cases.contains { $0.parts["bind"] != nil })
        for item in vectors.cases where item.kind == "end_grant" {
            let input = try signer.endingGrant(sessionID: item.parts["sessionId"]!.string, challenge: item.parts["challenge"]!.string, appID: item.parts["appId"]!.string)
            #expect(input.appID == item.parts["appId"]!.string)
            #expect(SignatureCheck.verify(input.signature, of: item.message, publicKey: vectors.publicKey), "\(item.name)")
        }
        // The scope is in what is signed: the same request approved for `app` and for `all` gives different messages, and a refusal is always `app`.
        let all = try signer.decision(requestID: "r", challenge: "c", approve: true, ttlSeconds: 60, scope: .all, appID: "a", host: "h", ip: "i", code: "1")
        let app = try signer.decision(requestID: "r", challenge: "c", approve: true, ttlSeconds: 60, scope: .app, appID: "a", host: "h", ip: "i", code: "1")
        #expect(all.signature != app.signature)
        #expect(try signer.decision(requestID: "r", challenge: "c", approve: false, ttlSeconds: 60, scope: .all, appID: "a", host: "h", ip: "i", code: "1").scope == .app)
    }

    @Test func dotsMatchTheServers() {
        for dots in Self.vectors.dots {
            let lit = CodeDots.lit(code: dots.code, requestID: dots.requestId)
            #expect(lit == dots.cells.map(Set.init))
        }
    }
}
