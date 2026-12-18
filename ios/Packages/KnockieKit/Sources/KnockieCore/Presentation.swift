import CryptoKit
import Foundation

/// How long a browser is let in.
public enum LetInDuration: Int, CaseIterable, Sendable, Hashable, Identifiable {
    case quarterHour = 900
    case hour = 3600
    case threeHours = 10800
    case eightHours = 28800
    case day = 86400
    case threeDays = 259_200
    case week = 604_800
    case twoWeeks = 1_209_600
    case thirtyDays = 2_592_000

    public var id: Int { rawValue }
    public var seconds: Int { rawValue }
}

/// The log of attempts for one calendar day.
public struct EntryDay: Identifiable, Sendable, Hashable {
    /// The start of the day
    public var day: Date
    public var entries: [LogEntry]
    public var id: Date { day }
}

extension LogEntry {
    /// The entries by calendar day, newest day first and newest entry first within it.
    public static func grouped(_ entries: [LogEntry], calendar: Calendar = .current) -> [EntryDay] {
        let days = Dictionary(grouping: entries) { calendar.startOfDay(for: $0.at) }
        return days.keys.sorted(by: >).map { EntryDay(day: $0, entries: days[$0, default: []].sorted { $0.at > $1.at }) }
    }
}

/// Which attempts the history shows. The default is the ones that were let in.
public enum AttemptFilter: String, CaseIterable, Sendable, Hashable, Identifiable {
    case letIn, refused, all
    public var id: String { rawValue }
}

/// What became of a refusal, for the history and the details.
public enum RefusalStatus: Equatable, Sendable {
    /// The address cannot ask again until then, and the refusal can be taken back
    case blocked(until: Date)
    /// It was taken back, by that device or key when the server says who
    case takenBack(by: String?, at: Date?)
}

extension LogEntry {
    /// The state of a refusal that can be, or was, taken back; nil for everything else (and for a refusal whose block has run out).
    public func refusalStatus(now: Date = Date()) -> RefusalStatus? {
        if undone == true { return .takenBack(by: undoneBy, at: undoneAt) }
        if undoable == true, let until = blockedUntil, until > now { return .blocked(until: until) }
        return nil
    }

    /// The outcome in plain words: the server's when it says, otherwise read from `kind`.
    public var resolvedOutcome: Outcome {
        if let outcome { return outcome }
        switch kind {
        case .approved: return .letIn
        case .denied: return .denied
        case .expired: return .expired
        case .page, .other, .pass: return .refused
        }
    }

    /// Whether the entry is a knock that somebody answered or gave up on (not a visit that was only turned away).
    public var isKnock: Bool { [.approved, .denied, .expired].contains(kind) || requestID != nil }

    public func matches(_ filter: AttemptFilter) -> Bool {
        switch filter {
        case .all: true
        case .letIn: resolvedOutcome == .letIn
        case .refused: [.denied, .refused, .blocked].contains(resolvedOutcome)
        }
    }

    /// Whether `query` (case-insensitive, any word) is in the host, application, path, address, country, client or the name of whoever decided.
    public func matches(search query: String) -> Bool {
        let words = query.lowercased().split(whereSeparator: \.isWhitespace)
        guard !words.isEmpty else { return true }
        let haystack = [host, app.name, app.id, path, ip, country, Place.countryName(country), client?.browser, client?.system, client?.device, decidedBy]
            .compactMap { $0?.lowercased() }.joined(separator: "\n")
        return words.allSatisfy { haystack.contains($0) }
    }

    /// The entries the history shows for `filter` and `query`, in their order (newest first).
    public static func visible(_ entries: [LogEntry], filter: AttemptFilter, search query: String = "") -> [LogEntry] {
        entries.filter { $0.matches(filter) && $0.matches(search: query) }
    }
}

public enum Place {
    /// The name of a country in the person's language, from its two-letter code.
    public static func countryName(_ code: String?, locale: Locale = .current) -> String? {
        guard let code, code.count == 2 else { return nil }
        return locale.localizedString(forRegionCode: code.uppercased())
    }

    /// The flag of a two-letter country code; nil when there is none.
    public static func flag(country: String?) -> String? {
        guard let country, country.count == 2, country.unicodeScalars.allSatisfy({ $0.isASCII && CharacterSet.letters.contains($0) }) else { return nil }
        return String(String.UnicodeScalarView(country.uppercased().unicodeScalars.compactMap { Unicode.Scalar(0x1F1E6 + $0.value - 65) }))
    }

    /// "🇵🇱 198.51.100.7": the flag and the address, whichever are known.
    public static func line(ip: String?, country: String?) -> String? {
        let parts = [flag(country: country), ip.flatMap { $0.isEmpty ? nil : $0 }].compactMap { $0 }
        return parts.isEmpty ? nil : parts.joined(separator: " ")
    }

    /// The key id in two groups: "51183a60 89435246".
    public static func fingerprint(_ keyID: String) -> String {
        guard keyID.count == 16 else { return keyID }
        return "\(keyID.prefix(8)) \(keyID.suffix(8))"
    }
}

/// The code as dots: per digit a 3x3 square of small circles with as many lit as the digit. Which are lit is fixed per request, and the same as on
/// the gate's page: the cells are shuffled by the bytes of SHA-256 of `"<requestId>:<digitIndex>"` and the first `digit` of them are lit.
public enum CodeDots {
    /// For each digit of `code`, the lit cells (0...8, row by row). Characters that are not digits light nothing.
    public static func lit(code: String, requestID: String) -> [Set<Int>] {
        code.enumerated().map { index, character in
            guard let digit = character.wholeNumberValue, character.isASCII else { return [] }
            return cells(digit: digit, requestID: requestID, index: index)
        }
    }

    static func cells(digit: Int, requestID: String, index: Int) -> Set<Int> {
        let seed = Array(SHA256.hash(data: Data("\(requestID):\(index)".utf8)))
        var order = Array(0..<9)
        for i in stride(from: 8, through: 1, by: -1) { order.swapAt(i, Int(seed[i]) % (i + 1)) }
        return Set(order.prefix(digit))
    }
}

/// The environment of this build's APNs tokens.
public enum PushEnvironmentResolver {
    /// - Parameters:
    ///   - profile: the contents of `embedded.mobileprovision`, nil when the build has none (App Store and TestFlight builds do not)
    ///   - isSimulator: the simulator gets sandbox tokens
    /// - Returns: nil when the build is signed without the push entitlement
    public static func resolve(profile: Data?, isSimulator: Bool) -> PushRegistration.Environment? {
        if isSimulator { return .sandbox }
        guard let profile else { return .production }
        // The profile is a signed blob around an XML property list.
        guard let start = profile.range(of: Data("<?xml".utf8)), let end = profile.range(of: Data("</plist>".utf8), in: start.lowerBound..<profile.endIndex),
              let plist = try? PropertyListSerialization.propertyList(from: profile[start.lowerBound..<end.upperBound], format: nil) as? [String: Any],
              let entitlements = plist["Entitlements"] as? [String: Any], let value = entitlements["aps-environment"] as? String else { return nil }
        return value == "production" ? .production : .sandbox
    }
}
