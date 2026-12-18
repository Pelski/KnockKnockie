import KnockieCore
import SwiftUI

/// Words and formats of the screens. Times and lists follow the person's language and region; the texts are in the string catalog.
enum Format {
    static func time(_ date: Date) -> String {
        date.formatted(date: .omitted, time: .shortened)
    }

    /// "Today", "Yesterday" or "Tuesday, 9 December".
    static func dayTitle(_ day: Date, now: Date = Date(), calendar: Calendar = .current) -> String {
        if calendar.isDate(day, inSameDayAs: now) { return String(localized: "Today") }
        if let yesterday = calendar.date(byAdding: .day, value: -1, to: now), calendar.isDate(day, inSameDayAs: yesterday) { return String(localized: "Yesterday") }
        return day.formatted(.dateTime.weekday(.wide).day().month(.wide))
    }

    /// "7h left": the largest unit, written and ordered by the system.
    static func remaining(until date: Date, now: Date = Date()) -> String {
        let seconds = date.timeIntervalSince(now)
        if seconds < 60 { return String(localized: "ends now") }
        let formatter = DateComponentsFormatter()
        formatter.allowedUnits = [.day, .hour, .minute]
        formatter.maximumUnitCount = 1
        formatter.unitsStyle = .abbreviated
        return String(localized: "\(formatter.string(from: seconds) ?? "") left")
    }

    /// "7h": the largest unit alone, for a column next to a bar.
    static func shortRemaining(until date: Date, now: Date = Date()) -> String {
        let seconds = date.timeIntervalSince(now)
        if seconds < 60 { return String(localized: "ends now") }
        let formatter = DateComponentsFormatter()
        formatter.allowedUnits = [.day, .hour, .minute]
        formatter.maximumUnitCount = 1
        formatter.unitsStyle = .abbreviated
        return formatter.string(from: seconds) ?? ""
    }

    static func title(of duration: LetInDuration) -> String {
        switch duration {
        case .quarterHour: String(localized: "15 minutes")
        case .hour: String(localized: "1 hour")
        case .threeHours: String(localized: "3 hours")
        case .eightHours: String(localized: "8 hours")
        case .day: String(localized: "24 hours")
        case .threeDays: String(localized: "3 days")
        case .week: String(localized: "7 days")
        case .twoWeeks: String(localized: "14 days")
        case .thirtyDays: String(localized: "30 days")
        }
    }

    /// What an approval covers, in words: "Everything" or "Only Grafana". Without an application (settings that are not about one request) the scope is
    /// "Only the application that asks".
    static func title(of scope: ApprovalScope, app: AppRef?) -> String {
        switch scope {
        case .all: String(localized: "Everything")
        case .app: app.map { String(localized: "Only \($0.name)") } ?? String(localized: "Only the application that asks")
        }
    }

    /// "1 hour · Grafana": how long and how far a plain "Let In" lets `app` in. `separator` is ", " where it is spoken.
    static func summary(of defaults: ApprovalDefaults, app: AppRef?, separator: String = " · ") -> String {
        let scope = defaults.scope == .app ? (app?.name ?? title(of: defaults.scope, app: nil)) : title(of: defaults.scope, app: app)
        return [title(of: defaults.duration), scope, defaults.bindAddress ? String(localized: "This address") : nil].compactMap { $0 }.joined(separator: separator)
    }

    /// What a grant covers, in words: the application's name (its id when the server gave no name) or "Everything".
    static func title(of grant: Grant) -> String {
        grant.coversEverything ? String(localized: "Everything") : (grant.appName ?? grant.app)
    }

    /// "Poland": the country's name in the person's language.
    static func country(_ code: String?) -> String? { Place.countryName(code) }

    /// "🇵🇱 198.51.100.7" with the country's name after it: "🇵🇱 198.51.100.7 · Poland".
    static func address(ip: String?, country: String?) -> String? {
        let parts = [Place.line(ip: ip, country: country), Place.countryName(country)].compactMap { $0 }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    /// "10:21" today, "9 Dec, 10:21" before: the absolute time, short.
    static func absolute(_ date: Date) -> String {
        Calendar.current.isDateInToday(date) ? time(date) : date.formatted(.dateTime.day().month(.abbreviated).hour().minute())
    }

    /// "Yesterday, 13:18", "Today, 9:41", or the date and the time.
    static func dayAndTime(_ date: Date) -> String {
        "\(dayTitle(Calendar.current.startOfDay(for: date))), \(time(date))"
    }

    /// "3 minutes ago": the relative time, written by the system.
    static func relative(_ date: Date, now: Date = Date()) -> String {
        let formatter = RelativeDateTimeFormatter()
        formatter.unitsStyle = .full
        return formatter.localizedString(for: date, relativeTo: now)
    }

    /// "10:21 · 3 minutes ago"
    static func absoluteAndRelative(_ date: Date) -> String {
        "\(absolute(date)) · \(relative(date))"
    }

    /// How long an approval was for: "8 hours", "7 days".
    static func span(seconds: Int) -> String {
        let formatter = DateComponentsFormatter()
        formatter.allowedUnits = [.day, .hour, .minute]
        formatter.maximumUnitCount = 1
        formatter.unitsStyle = .full
        return formatter.string(from: TimeInterval(seconds)) ?? ""
    }

    static func client(_ client: Client?) -> String? { client?.summary }

    /// What a failed decision or ending says.
    static func message(_ failure: KnockFailure) -> String {
        switch failure {
        case .alreadyDecided: String(localized: "Someone already decided.")
        case .expired: String(localized: "This request has expired.")
        case .unknownRequest: String(localized: "This request is gone.")
        case .nothingToUndo: String(localized: "This refusal can no longer be taken back.")
        case .notApprover: String(localized: "This phone is not allowed to decide.")
        case .badSignature: String(localized: "The server did not accept this phone's signature.")
        case .unauthorized: String(localized: "The server does not recognise this phone.")
        case .rateLimited: String(localized: "Too many attempts. Try again in a moment.")
        case .storageError: String(localized: "The server could not save this. Try again.")
        case .offline: String(localized: "The server is not answering.")
        case .noKey: String(localized: "This phone could not sign the decision.")
        case .needsApp: String(localized: "Open Knockie to decide.")
        case .other: String(localized: "Something went wrong.")
        }
    }

    static func message(_ failure: PairingFailure) -> String {
        switch failure {
        case .invalidInvite: String(localized: "That is not a Knockie pairing code.")
        case .rejected: String(localized: "The server did not accept this code. It may be wrong, already used or older than 10 minutes.")
        case .rateLimited: String(localized: "Too many wrong codes from this network. Try again later.")
        case .unreachable: String(localized: "Could not reach the server. Check the address and your connection.")
        case .alreadyPaired: String(localized: "This phone is already paired with that server.")
        case .tooManyDevices: String(localized: "That server has as many phones as it allows. Remove one there first.")
        case .noKey: String(localized: "This phone could not create its key.")
        case .unexpectedAnswer: String(localized: "That server did not answer like a KnockKnockie server.")
        }
    }
}

/// The one line about who: "🇵🇱 198.51.100.7 · Firefox, macOS". The client shortens first; only an address that is long by itself (IPv6) is cut, in the
/// middle. At accessibility sizes the line wraps. VoiceOver reads it whole.
struct MetaLine: View {
    var lead: String?
    var place: String?
    var tail: [String]
    var fallback: String
    @Environment(\.dynamicTypeSize) private var typeSize

    private var parts: [String] { [lead, place].compactMap { $0 } + tail }
    private var full: String { parts.isEmpty ? fallback : parts.joined(separator: " · ") }

    var body: some View {
        Group {
            if typeSize.isAccessibilitySize || place == nil {
                Text(full).lineLimit(typeSize.isAccessibilitySize ? 5 : 1)
            } else {
                HStack(spacing: 0) {
                    if let lead { Text(lead + " · ").lineLimit(1).layoutPriority(2) }
                    Text(place ?? "").lineLimit(1).truncationMode(.middle).layoutPriority(1)
                    if !tail.isEmpty { Text(" · " + tail.joined(separator: " · ")).lineLimit(1) }
                }
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(full)
    }
}
