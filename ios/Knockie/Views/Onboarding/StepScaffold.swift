import SwiftUI
import UIKit

/// The layout the onboarding and the pairing screen share, so that moving between them changes nothing but the content: the page fills the screen, the
/// page indicator's slot and the one primary button are pinned to the bottom at the same place, and the quiet top-corner item is a toolbar item.
struct StepScaffold<Content: View, Indicator: View>: View {
    @Environment(\.dynamicTypeSize) private var typeSize
    let buttonTitle: LocalizedStringKey
    var isButtonBusy = false
    let action: () -> Void
    @ViewBuilder var content: Content
    @ViewBuilder var indicator: Indicator

    var body: some View {
        content
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background { BrandBackground() }
            .safeAreaInset(edge: .bottom, spacing: 0) {
                VStack(spacing: 8) {
                    indicator.frame(height: StepLayout.indicatorHeight)
                    Button(action: action) {
                        Text(buttonTitle)
                            .frame(maxWidth: .infinity)
                            .contentTransition(.opacity)
                    }
                    .primaryButtonStyle()
                    .allowsHitTesting(!isButtonBusy)
                }
                .scenePadding()
                // At the largest text sizes the page scrolls under the button, which then sits on the system's bar material.
                .background { if typeSize.isAccessibilitySize { Rectangle().fill(.bar).ignoresSafeArea() } }
            }
    }
}

enum StepLayout {
    /// The height of the page indicator's slot: reserved by the pairing screen too, which has no indicator, so its button sits where onboarding's does.
    static let indicatorHeight: CGFloat = 26
}

/// One page: an illustration area of fixed height, a title and a short paragraph, from the top. The vertical scroll view only matters at the largest text sizes.
struct StepPage<Illustration: View, Footer: View>: View {
    @Environment(\.dynamicTypeSize) private var typeSize
    let title: LocalizedStringKey
    let text: LocalizedStringKey
    @ViewBuilder var illustration: (CGFloat) -> Illustration
    @ViewBuilder var footer: Footer

    var body: some View {
        ScrollView {
            VStack(spacing: 24) {
                Color.clear
                    .containerRelativeFrame(.vertical) { length, _ in min(length * (typeSize.isAccessibilitySize ? 0.3 : 0.55), 400) }
                    .overlay {
                        GeometryReader { proxy in
                            illustration(min(proxy.size.width, proxy.size.height))
                                .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                                .frame(width: proxy.size.width, height: proxy.size.height)
                        }
                    }
                VStack(spacing: 12) {
                    Text(title)
                        .font(.title)
                        .bold()
                        .multilineTextAlignment(.center)
                        .accessibilityAddTraits(.isHeader)
                    Text(text)
                        .font(.body)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                    footer
                }
                .scenePadding(.horizontal)
            }
        }
        .scrollBounceBehavior(.basedOnSize)
        .scrollIndicators(.hidden)
    }
}

extension StepPage where Footer == EmptyView {
    init(title: LocalizedStringKey, text: LocalizedStringKey, @ViewBuilder illustration: @escaping (CGFloat) -> Illustration) {
        self.init(title: title, text: text, illustration: illustration) { EmptyView() }
    }
}

/// The system page control (dots), with the accent for the current page.
struct PageIndicator: UIViewRepresentable {
    let count: Int
    let current: Int
    var onSelect: (Int) -> Void

    func makeUIView(context: Context) -> UIPageControl {
        let control = UIPageControl()
        control.numberOfPages = count
        control.currentPageIndicatorTintColor = .tintColor
        control.pageIndicatorTintColor = .tertiaryLabel
        control.addTarget(context.coordinator, action: #selector(Coordinator.changed(_:)), for: .valueChanged)
        return control
    }

    func updateUIView(_ control: UIPageControl, context: Context) {
        control.currentPage = current
        context.coordinator.onSelect = onSelect
    }

    func makeCoordinator() -> Coordinator { Coordinator(onSelect: onSelect) }

    final class Coordinator: NSObject {
        var onSelect: (Int) -> Void
        init(onSelect: @escaping (Int) -> Void) { self.onSelect = onSelect }
        @objc func changed(_ control: UIPageControl) { onSelect(control.currentPage) }
    }
}

extension View {
    /// The system's prominent style for the one most likely action of a screen, at the large control size: on iOS 26 the glass kind, before it the filled one.
    @ViewBuilder func primaryButtonStyle() -> some View {
        if #available(iOS 26.0, *) {
            buttonStyle(.glassProminent).controlSize(.large)
        } else {
            buttonStyle(.borderedProminent).controlSize(.large)
        }
    }
}
