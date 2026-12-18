import SwiftUI

/// The product mark: a door ajar with two eyes in the doorway, from the vector master (`mark.svg`). It has no background of its own.
struct KnockMark: View {
    var size: CGFloat = 96

    var body: some View {
        Image("KnockMark")
            .resizable()
            .scaledToFit()
            .frame(width: size, height: size)
            .accessibilityHidden(true)
    }
}

/// The background of the main screens: the system's grouped background with the accent barely there in the top-leading corner, gone by about half the diagonal.
/// Quiet enough to notice only by its absence; a little stronger in dark, where the same tint reads fainter.
struct BrandBackground: View {
    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        ZStack {
            Color(.systemGroupedBackground)
            LinearGradient(stops: [.init(color: .accentColor.opacity(colorScheme == .dark ? 0.11 : 0.07), location: 0), .init(color: .accentColor.opacity(0), location: 0.55)],
                           startPoint: .topLeading, endPoint: .bottomTrailing)
        }
        .ignoresSafeArea()
    }
}

extension View {
    /// Puts `BrandBackground` behind a list or form (whose own background is hidden) or any other screen.
    func brandBackground() -> some View {
        scrollContentBackground(.hidden).background { BrandBackground() }
    }
}
