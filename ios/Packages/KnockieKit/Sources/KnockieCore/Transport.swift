import Foundation

/// What came back from one call.
public struct HTTPResult: Sendable {
    public var status: Int
    public var body: Data

    public init(status: Int, body: Data) {
        self.status = status
        self.body = body
    }
}

/// The network, behind a protocol so tests and demo mode talk to a fake server.
public protocol HTTPTransport: Sendable {
    /// Any HTTP status is an answer; only a failure to get one throws.
    func send(_ request: URLRequest) async throws -> HTTPResult
    /// Opens a stream and returns once the response head is in. The bytes arrive in pieces that each end at a line feed.
    func stream(_ request: URLRequest) async throws -> (status: Int, lines: AsyncThrowingStream<Data, any Error>)
}

/// The real network. No cookies, no cache, no credentials stored; redirects are not followed (an API host that redirects is misconfigured, and a signed request
/// must not travel on to somewhere else).
public final class URLSessionTransport: HTTPTransport, Sendable {
    /// The most a response body may hold. A state of 200 entries is well under 1 MiB.
    public static let maxBodyBytes = 4 << 20
    /// The longest line of an event stream; a longer one ends the stream.
    public static let maxLineBytes = 16 << 10

    private let session: URLSession
    private let redirects = NoRedirects()

    /// - Parameter protocolClasses: URL protocols in front of the network (tests)
    public init(requestTimeout: TimeInterval = 20, protocolClasses: [AnyClass] = []) {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.timeoutIntervalForRequest = requestTimeout
        configuration.urlCache = nil
        configuration.httpCookieStorage = nil
        configuration.httpShouldSetCookies = false
        configuration.requestCachePolicy = .reloadIgnoringLocalCacheData
        if !protocolClasses.isEmpty { configuration.protocolClasses = protocolClasses }
        session = URLSession(configuration: configuration, delegate: redirects, delegateQueue: nil)
    }

    public func send(_ request: URLRequest) async throws -> HTTPResult {
        let (bytes, response) = try await session.bytes(for: request)
        guard let http = response as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        if http.expectedContentLength > Int64(Self.maxBodyBytes) { throw URLError(.dataLengthExceedsMaximum) }
        var body = Data()
        for try await byte in bytes {
            body.append(byte)
            if body.count > Self.maxBodyBytes { throw URLError(.dataLengthExceedsMaximum) }
        }
        return HTTPResult(status: http.statusCode, body: body)
    }

    public func stream(_ request: URLRequest) async throws -> (status: Int, lines: AsyncThrowingStream<Data, any Error>) {
        let (bytes, response) = try await session.bytes(for: request)
        guard let http = response as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        let lines = AsyncThrowingStream<Data, any Error> { continuation in
            let task = Task {
                do {
                    var line = Data()
                    for try await byte in bytes {
                        line.append(byte)
                        if line.count > Self.maxLineBytes { throw URLError(.dataLengthExceedsMaximum) }
                        if byte == 0x0A {
                            continuation.yield(line)
                            line.removeAll(keepingCapacity: true)
                        }
                    }
                    continuation.finish()
                } catch {
                    continuation.finish(throwing: error)
                }
            }
            continuation.onTermination = { _ in task.cancel() }
        }
        return (http.statusCode, lines)
    }
}

private final class NoRedirects: NSObject, URLSessionTaskDelegate, Sendable {
    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest,
                    completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }
}
