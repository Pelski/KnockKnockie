import Foundation
import Observation

/// The app icons the person can choose between. `automatic` is the primary icon, which the system shows in its light or dark version by the appearance;
/// the others are alternate icons that stay as they are. The same set, in the same order and under the same ids, is offered on Android.
public enum AppIconChoice: String, CaseIterable, Sendable, Identifiable {
    case automatic, light, dark, blue, graphite, indigo, orange

    public var id: String { rawValue }

    /// The name of the alternate icon in the asset catalog; nil for the primary one, which is what the system asks for to go back to it.
    public var alternateName: String? {
        self == .automatic ? nil : "AppIcon-" + rawValue.prefix(1).uppercased() + rawValue.dropFirst()
    }

    /// The choice that has this alternate icon name; the primary icon (nil), and any name this version does not know, is `automatic`.
    public init(alternateName: String?) {
        self = Self.allCases.first { $0.alternateName == alternateName } ?? .automatic
    }
}

/// What the system offers for the icon. The app's implementation is `UIApplication`'s; tests use their own.
@MainActor
public protocol AppIconSwitching {
    var supportsAlternateIcons: Bool { get }
    /// The alternate icon in use; nil for the primary icon
    var currentAlternateName: String? { get }
    func setAlternateName(_ name: String?) async throws
}

/// The choice of icon: what is selected, and changing it only when the person asks to.
@MainActor
@Observable
public final class AppIconModel {
    public private(set) var selection: AppIconChoice
    public private(set) var failure: String?
    private let system: any AppIconSwitching

    public init(system: any AppIconSwitching) {
        self.system = system
        selection = AppIconChoice(alternateName: system.currentAlternateName)
    }

    public var isAvailable: Bool { system.supportsAlternateIcons }

    /// Switches the icon. Choosing the icon already in use does nothing (the system would show its notice for no reason); a refusal leaves the selection as it was.
    public func choose(_ choice: AppIconChoice) async {
        failure = nil
        guard choice != selection else { return }
        do {
            try await system.setAlternateName(choice.alternateName)
            selection = AppIconChoice(alternateName: system.currentAlternateName)
        } catch {
            failure = error.localizedDescription
        }
    }
}
