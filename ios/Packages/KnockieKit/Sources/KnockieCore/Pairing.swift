import Foundation

/// Where a server's app API lives: an `https` origin. Plain `http` to the loopback is accepted only in debug builds (and where a test asks for it), for
/// trying things out on one machine.
public struct ServerAddress: Sendable, Hashable, Codable {
    public let url: URL

    /// Whether loopback `http` is accepted when nobody says otherwise: in debug builds only.
    public static var allowsLoopbackHTTPByDefault: Bool {
        #if DEBUG
        true
        #else
        false
        #endif
    }

    /// Accepts "knock.example.com", "https://knock.example.com/" and the like; refuses paths, queries, credentials, hosts that are not plain ASCII (a look-alike
    /// of a name the person knows) and `http` beyond the permitted loopback.
    public init?(_ text: String, allowsLoopbackHTTP: Bool = ServerAddress.allowsLoopbackHTTPByDefault) {
        var text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return nil }
        if !text.contains("://") { text = "https://" + text }
        guard var parts = URLComponents(string: text), let scheme = parts.scheme?.lowercased(), let host = parts.url?.host(percentEncoded: true)?.lowercased(), !host.isEmpty,
              parts.user == nil, parts.password == nil, parts.query == nil, parts.fragment == nil, parts.path.isEmpty || parts.path == "/" else { return nil }
        // Letters, digits, dots, hyphens (and the brackets and colons of an IPv6 literal): nothing that can look like another name. A name with non-ASCII
        // letters must be written the way the network sees it ("xn--…"), which is also what the confirmation shows.
        guard host.unicodeScalars.allSatisfy({ ($0.isASCII && ($0.properties.isAlphabetic || ("0"..."9").contains(Character($0)))) || ".-:[]".unicodeScalars.contains($0) }) else { return nil }
        let loopback = host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "[::1]"
        guard scheme == "https" || (scheme == "http" && loopback && allowsLoopbackHTTP) else { return nil }
        parts.scheme = scheme
        parts.percentEncodedHost = host
        parts.path = ""
        guard let url = parts.url else { return nil }
        self.url = url
    }

    public init(from decoder: any Decoder) throws {
        let text = try decoder.singleValueContainer().decode(String.self)
        guard let address = ServerAddress(text) else {
            throw DecodingError.dataCorrupted(.init(codingPath: decoder.codingPath, debugDescription: "Not a server address"))
        }
        self = address
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(url.absoluteString)
    }

    /// "knock.example.com", or with the port when it is not the usual one.
    public var display: String {
        let parts = URLComponents(url: url, resolvingAgainstBaseURL: false)
        return (url.host(percentEncoded: true) ?? url.absoluteString) + (parts?.port.map { ":\($0)" } ?? "")
    }
}

/// What a pairing link or a typed code says: the server and the one-use token.
public struct PairingInvite: Sendable, Hashable {
    public var address: ServerAddress
    public var token: String

    public init(address: ServerAddress, token: String) {
        self.address = address
        self.token = token
    }

    /// `knockie://pair?u=<api url>&t=<token>`; nil for anything else.
    public init?(link: URL) {
        guard link.scheme?.lowercased() == "knockie", link.host()?.lowercased() == "pair",
              let items = URLComponents(url: link, resolvingAgainstBaseURL: false)?.queryItems,
              let address = items.first(where: { $0.name == "u" })?.value.flatMap({ ServerAddress($0) }),
              let token = items.first(where: { $0.name == "t" })?.value.map(Self.normalised), !token.isEmpty else { return nil }
        self.init(address: address, token: token)
    }

    /// What a QR code holds: the link as text.
    public init?(scanned text: String) {
        guard let url = URL(string: text.trimmingCharacters(in: .whitespacesAndNewlines)) else { return nil }
        self.init(link: url)
    }

    /// The token as it is sent and signed, from a link or from typing: hyphens, spaces and line breaks go, letters are upper-cased. A token never carries
    /// anything else that could be a separator in what is signed.
    static func normalised(_ text: String) -> String {
        text.uppercased().filter { !$0.isWhitespace && $0 != "-" }
    }

    /// A server address and the short code as typed or pasted. The code is printed in groups ("ABCD-EFGH-…"): hyphens and spaces go, letters are upper-cased.
    /// The token that is sent and signed is exactly this normalised text.
    public init?(address: String, typedCode: String) {
        guard let address = ServerAddress(address) else { return nil }
        let code = Self.normalised(typedCode)
        guard !code.isEmpty else { return nil }
        self.init(address: address, token: code)
    }
}

/// Something to check before pairing that the person could miss.
public enum PairingWarning: Sendable, Hashable {
    /// The address is not `https`: what is sent to it can be read on the way
    case notEncrypted
    /// The address the phone will use is not the one the person typed (the text is what was typed)
    case differsFromTyped(String)
}

extension PairingInvite {
    /// What to point out when the invite is confirmed. `typed` is the server as the person wrote it, when they did.
    public func warnings(typed: String? = nil) -> [PairingWarning] {
        var warnings: [PairingWarning] = []
        if address.url.scheme?.lowercased() != "https" { warnings.append(.notEncrypted) }
        if let typed {
            let text = typed.trimmingCharacters(in: .whitespacesAndNewlines)
            let comparable = text.lowercased().replacingOccurrences(of: "https://", with: "").replacingOccurrences(of: "http://", with: "")
            let trimmed = comparable.hasSuffix("/") ? String(comparable.dropLast()) : comparable
            if trimmed != address.display { warnings.append(.differsFromTyped(text)) }
        }
        return warnings
    }
}

/// Why pairing did not finish.
public enum PairingFailure: Error, Sendable, Hashable {
    /// The link or the address is not one
    case invalidInvite
    /// The server refused the code: wrong, used or too old
    case rejected
    /// Too many wrong codes from this address; try later
    case rateLimited
    /// The server did not answer
    case unreachable
    /// This server is already paired (here, or the server says this key is)
    case alreadyPaired
    /// The server has as many devices as it allows
    case tooManyDevices
    /// The key could not be made
    case noKey
    /// The server answered something that is not a pairing
    case unexpectedAnswer
}

/// Pairs the phone with a server: its own new key, proved with the token.
public enum Pairing {
    /// - Returns: the server as the app keeps it. The key stays in `keys` on success and is removed on failure.
    public static func pair(_ invite: PairingInvite, deviceName: String, keys: any KeyStore, transport: any HTTPTransport, now: Date = Date()) async throws -> PairedServer {
        let id = UUID()
        let key: any SigningKey
        let signer: KnockSigner
        do {
            key = try keys.makeKey(for: id)
            signer = KnockSigner(key: key)
        } catch {
            throw PairingFailure.noKey
        }
        do {
            guard KnockMessage.isSignable(invite.token) else { throw PairingFailure.invalidInvite }
            let body = PairRequest(token: invite.token, name: deviceName, publicKey: key.publicKeyText, proof: try signer.pairingProof(token: invite.token))
            var request = URLRequest(url: invite.address.url.appending(path: "v1/pair"))
            request.httpMethod = "POST"
            request.httpBody = try WireCoding.encoder().encode(body)
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.setValue("application/json", forHTTPHeaderField: "Accept")
            let result: HTTPResult
            do { result = try await transport.send(request) } catch { throw PairingFailure.unreachable }
            switch result.status {
            case 200..<300: break
            case 409:
                throw (KnockAPI.error(from: result).code == "too_many_devices") ? PairingFailure.tooManyDevices : PairingFailure.alreadyPaired
            case 429: throw PairingFailure.rateLimited
            case 400..<500: throw PairingFailure.rejected
            default: throw PairingFailure.unreachable
            }
            guard let answer = try? WireCoding.decoder().decode(PairAnswer.self, from: result.body), answer.keyID == key.keyID else {
                throw PairingFailure.unexpectedAnswer
            }
            return PairedServer(id: id, address: invite.address, name: answer.serverName, deviceID: answer.deviceID, keyID: key.keyID, approve: answer.approve,
                                deviceName: deviceName, pairedAt: now)
        } catch {
            keys.removeKey(for: id)
            throw error as? PairingFailure ?? PairingFailure.unexpectedAnswer
        }
    }
}
