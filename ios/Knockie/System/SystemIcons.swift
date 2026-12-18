import KnockieCore
import UIKit

/// The system's alternate app icons (`UIApplication`). Changing the icon makes iOS show its own notice; nothing here changes it but an explicit choice.
@MainActor
struct SystemIcons: AppIconSwitching {
    var supportsAlternateIcons: Bool { UIApplication.shared.supportsAlternateIcons }
    var currentAlternateName: String? { UIApplication.shared.alternateIconName }

    func setAlternateName(_ name: String?) async throws {
        try await UIApplication.shared.setAlternateIconName(name)
    }
}
