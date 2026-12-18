import SwiftUI

/// The three steps in one picture: a browser knocks, the phone is told, the person answers. Drawn with shapes and symbols, so it follows light and dark.
struct HowItWorksPicture: View {
    var body: some View {
        HStack(alignment: .top, spacing: 4) {
            step("Someone knocks") { BrowserGlyph() }
            arrow
            step("Your phone") { PhoneGlyph() }
            arrow
            step("You answer") { AnswerGlyph() }
        }
        .scenePadding(.horizontal)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text("Someone knocks, your phone tells you, you answer."))
    }

    private func step<Glyph: View>(_ caption: LocalizedStringKey, @ViewBuilder glyph: () -> Glyph) -> some View {
        VStack(spacing: 12) {
            glyph().frame(width: 88, height: 128)
            Text(caption)
                .font(.footnote)
                .multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity)
    }

    private var arrow: some View {
        Image(systemName: "chevron.right")
            .font(.footnote)
            .bold()
            .foregroundStyle(.tertiary)
            .frame(height: 128)
    }
}

private struct BrowserGlyph: View {
    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 3) {
                ForEach(0..<3, id: \.self) { _ in Circle().fill(.quaternary).frame(width: 5, height: 5) }
                Spacer(minLength: 0)
            }
            .padding(8)
            Divider()
            Image(systemName: "door.left.hand.closed")
                .resizable()
                .scaledToFit()
                .frame(height: 40)
                .foregroundStyle(.tint)
                .frame(maxHeight: .infinity)
        }
        .frame(height: 84)
        .background(Color(.secondarySystemFill), in: .rect(cornerRadius: 10))
        .frame(maxHeight: .infinity, alignment: .center)
    }
}

private struct PhoneGlyph: View {
    var body: some View {
        RoundedRectangle(cornerRadius: 16)
            .fill(Color(.secondarySystemFill))
            .overlay { RoundedRectangle(cornerRadius: 12).fill(Color(.systemBackground)).padding(4) }
            .overlay(alignment: .top) {
                HStack(spacing: 5) {
                    Image(systemName: "bell.badge.fill")
                        .symbolRenderingMode(.multicolor)
                        .font(.caption)
                    VStack(alignment: .leading, spacing: 3) {
                        Capsule().fill(.secondary).frame(height: 4)
                        Capsule().fill(.quaternary).frame(width: 22, height: 4)
                    }
                }
                .padding(6)
                .background(.tint.opacity(0.18), in: .rect(cornerRadius: 8))
                .padding(.horizontal, 7)
                .padding(.top, 20)
            }
            .overlay(alignment: .top) { Capsule().fill(.secondary).frame(width: 18, height: 4).padding(.top, 8) }
            .frame(width: 60)
    }
}

private struct AnswerGlyph: View {
    var body: some View {
        VStack(spacing: 10) {
            Image(systemName: "checkmark.circle.fill")
                .resizable()
                .scaledToFit()
                .frame(height: 44)
                .foregroundStyle(.green)
            Image(systemName: "xmark.circle.fill")
                .resizable()
                .scaledToFit()
                .frame(height: 32)
                .foregroundStyle(.secondary)
        }
    }
}

/// What a knock looks like on the lock screen: the notification Knockie sends.
struct NotificationPicture: View {
    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            KnockMark(size: 40)
                .padding(6)
                .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: 12))
            VStack(alignment: .leading, spacing: 2) {
                HStack {
                    Text("Knockie").font(.footnote).bold()
                    Spacer(minLength: 8)
                    Text("now").font(.footnote).foregroundStyle(.secondary)
                }
                Text("Someone knocks").font(.subheadline).bold()
                Text("app.example.com · Code 4829").font(.subheadline).monospacedDigit().foregroundStyle(.secondary)
            }
        }
        .padding(12)
        .background(.regularMaterial, in: .rect(cornerRadius: 24))
        .shadow(color: .black.opacity(0.12), radius: 12, y: 4)
        .padding(.horizontal, 28)
        .frame(maxWidth: 420)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text("A notification from Knockie: someone knocks."))
    }
}

/// Face ID, large, in the accent.
struct BiometricPicture: View {
    let side: CGFloat

    var body: some View {
        ZStack {
            Circle().fill(.tint.opacity(0.12))
            Image(systemName: "faceid")
                .resizable()
                .scaledToFit()
                .symbolRenderingMode(.hierarchical)
                .foregroundStyle(.tint)
                .padding(side * 0.28)
        }
        .frame(width: side * 0.8, height: side * 0.8)
    }
}
