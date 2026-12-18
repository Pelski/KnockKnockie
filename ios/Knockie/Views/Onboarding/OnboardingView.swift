import SwiftUI

/// The first launch, in four pages that share one layout: what Knockie is, how it works, why it asks for notifications, why it asks for Face ID. Only the
/// content changes between pages; the illustration area, the title, the page indicator and the one primary button never move. Nothing is asked for before
/// its reason has been shown, and the permission is asked by the button of its own page.
struct OnboardingView: View {
    var asksForNotifications: () async -> Void
    var onFinish: () -> Void
    @State private var position: Int? = 0
    private let initialPage: Int
    @State private var isAsking = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    init(initialPage: Int = 0, asksForNotifications: @escaping () async -> Void, onFinish: @escaping () -> Void) {
        self.asksForNotifications = asksForNotifications
        self.onFinish = onFinish
        self.initialPage = min(max(initialPage, 0), Self.pageCount - 1)
    }

    private static let pageCount = 4
    private var page: Int { position ?? 0 }
    private var isLast: Bool { page == Self.pageCount - 1 }

    var body: some View {
        NavigationStack {
            StepScaffold(buttonTitle: buttonTitle, isButtonBusy: isAsking, action: primaryAction) {
                pager
            } indicator: {
                PageIndicator(count: Self.pageCount, current: page) { go(to: $0) }
            }
            .toolbar { skipItem }
            .animation(.easeInOut(duration: 0.25), value: page)
        }
        .task { if initialPage > 0 { position = initialPage } }
    }

    /// "Skip" stays in the bar on the last page, invisible, so the bar (and with it everything below) never changes height.
    @ToolbarContentBuilder private var skipItem: some ToolbarContent {
        if #available(iOS 26.0, *) {
            ToolbarItem(placement: .topBarTrailing) { skipButton }
                .sharedBackgroundVisibility(isLast ? .hidden : .automatic)
        } else {
            ToolbarItem(placement: .topBarTrailing) { skipButton }
        }
    }

    private var skipButton: some View {
        Button("Skip", action: onFinish)
            .opacity(isLast ? 0 : 1)
            .disabled(isLast)
            .accessibilityHidden(isLast)
    }

    private var buttonTitle: LocalizedStringKey {
        switch page {
        case 2: "Turn On Notifications"
        case Self.pageCount - 1: "Get Started"
        default: "Continue"
        }
    }

    private var pager: some View {
        ScrollView(.horizontal) {
            HStack(spacing: 0) {
                page(0, title: "Decide who gets in", text: "Knockie lets you answer visitors to your own sites from your phone.") { side in
                    KnockIllustration(size: side)
                }
                page(1, title: "Answer from your phone", text: "Someone knocks on your site, your phone tells you, and you let them in or not.") { _ in
                    HowItWorksPicture()
                }
                page(2, title: "Never miss a knock", text: "Knockie notifies you when someone asks to be let in, so you can answer from the lock screen. It notifies you about nothing else.") { _ in
                    NotificationPicture()
                }
                page(3, title: "You stay in charge", text: "Face ID or your passcode confirms every decision. The key that signs it is made on this phone and never leaves it.") { side in
                    BiometricPicture(side: side)
                }
            }
            .scrollTargetLayout()
        }
        .scrollTargetBehavior(.paging)
        .scrollPosition(id: $position)
        .scrollIndicators(.hidden)
    }

    private func page<Illustration: View>(_ index: Int, title: LocalizedStringKey, text: LocalizedStringKey, @ViewBuilder illustration: @escaping (CGFloat) -> Illustration) -> some View {
        let reduceMotion = reduceMotion
        return StepPage(title: title, text: text, illustration: illustration)
            .containerRelativeFrame(.horizontal)
            .id(index)
            .scrollTransition(axis: .horizontal) { content, phase in
                // The page eases out as it leaves; with motion allowed it also drifts a little slower than the finger and shrinks, a quiet depth.
                content
                    .opacity(1 - min(abs(phase.value), 1))
                    .scaleEffect(reduceMotion ? 1 : 1 - 0.08 * min(abs(phase.value), 1))
                    .offset(x: reduceMotion ? 0 : phase.value * -60)
            }
            .accessibilityHidden(index != page)
    }

    private func primaryAction() {
        switch page {
        case 2:
            isAsking = true
            Task {
                await asksForNotifications()
                isAsking = false
                advance()
            }
        case Self.pageCount - 1:
            onFinish()
        default:
            advance()
        }
    }

    private func advance() { go(to: min(page + 1, Self.pageCount - 1)) }

    private func go(to index: Int) {
        withAnimation(reduceMotion ? .easeInOut(duration: 0.25) : .spring(duration: 0.5, bounce: 0.1)) { position = index }
    }
}
