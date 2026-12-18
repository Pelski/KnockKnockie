import Foundation

/// One event of a server-sent-events stream.
public struct ServerSentEvent: Sendable, Hashable {
    public var event: String?
    /// The `data:` lines, joined with newlines
    public var data: String

    public init(event: String? = nil, data: String = "") {
        self.event = event
        self.data = data
    }
}

/// Reads a server-sent-events stream from arbitrary chunks of bytes: lines end with LF, CR or CRLF (also when the pair is split between chunks),
/// a blank line dispatches the event, `:` lines (heartbeats) are ignored and several `data:` lines are joined with newlines. An event that has a name
/// but no data is still an event: the server's `change` carries nothing.
public struct ServerSentEventParser: Sendable {
    /// A line longer than this is dropped whole, and no event buffers more `data:` than this: a hostile server cannot make the app hold more.
    public static let maxLineBytes = 16 << 10
    public static let maxDataBytes = 64 << 10

    private var line: [UInt8] = []
    private var lineOverflowed = false
    private var dataBytes = 0
    private var lastWasCR = false
    private var eventName: String?
    private var dataLines: [String] = []

    public init() {}

    /// Feeds the next bytes; returns the events that are complete now.
    public mutating func feed(_ chunk: some Sequence<UInt8>) -> [ServerSentEvent] {
        var events: [ServerSentEvent] = []
        for byte in chunk {
            if lastWasCR {
                lastWasCR = false
                if byte == 0x0A { continue }
            }
            switch byte {
            case 0x0D:
                lastWasCR = true
                endLine(into: &events)
            case 0x0A:
                endLine(into: &events)
            default:
                if line.count < Self.maxLineBytes { line.append(byte) } else { lineOverflowed = true }
            }
        }
        return events
    }

    private mutating func endLine(into events: inout [ServerSentEvent]) {
        defer {
            line.removeAll(keepingCapacity: true)
            lineOverflowed = false
        }
        if lineOverflowed { return }
        if line.isEmpty {
            if eventName != nil || !dataLines.isEmpty {
                events.append(ServerSentEvent(event: eventName, data: dataLines.joined(separator: "\n")))
            }
            eventName = nil
            dataLines.removeAll()
            dataBytes = 0
            return
        }
        if line[0] == UInt8(ascii: ":") { return }
        let text = String(decoding: line, as: UTF8.self)
        let field: Substring
        var value: Substring
        if let colon = text.firstIndex(of: ":") {
            field = text[..<colon]
            value = text[text.index(after: colon)...]
            if value.first == " " { value = value.dropFirst() }
        } else {
            field = Substring(text)
            value = ""
        }
        switch field {
        case "event": eventName = String(value)
        case "data":
            dataBytes += value.utf8.count
            if dataBytes <= Self.maxDataBytes { dataLines.append(String(value)) }
        default: break
        }
    }
}
