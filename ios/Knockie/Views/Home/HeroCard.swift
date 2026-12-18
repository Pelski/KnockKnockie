import KnockieCore
import SwiftUI

/// Whether a knock has run out, flipped at the moment it does and not before.
struct ExpiryModifier: ViewModifier {
    let request: KnockRequest
    @Binding var isOver: Bool

    func body(content: Content) -> some View {
        content.task(id: request.id) {
            isOver = request.expiresAt <= Date()
            guard !isOver else { return }
            try? await Task.sleep(for: .seconds(request.expiresAt.timeIntervalSinceNow))
            isOver = !Task.isCancelled
        }
    }
}

extension View {
    func expiring(_ request: KnockRequest, isOver: Binding<Bool>) -> some View {
        modifier(ExpiryModifier(request: request, isOver: isOver))
    }
}

/// The time a knock has left, as the system's own progress bar counting down to its deadline.
struct TimeLeftBar: View {
    let request: KnockRequest
    let isOver: Bool

    var body: some View {
        if isOver {
            ProgressView(value: 0)
        } else {
            ProgressView(timerInterval: request.createdAt...max(request.expiresAt, request.createdAt.addingTimeInterval(1)), countsDown: true) {
                EmptyView()
            } currentValueLabel: {
                EmptyView()
            }
        }
    }
}

/// The settings row changes the decision. Only the two buttons below it answer the request.
struct KnockActions: View {
    let request: KnockRequest
    let model: ServerModel
    let presentations: Presentations
    let isOver: Bool

    @Environment(\.dynamicTypeSize) private var typeSize
    private var isSettled: Bool { !model.pending.contains { $0.id == request.id } }
    private var isDeciding: Bool { model.deciding.contains(request.id) }
    private var summary: String { Format.summary(of: model.approvalDefaults, app: request.app, separator: ", ") }

    var body: some View {
        if isSettled {
            Button("Close") { model.dismiss(request) }
                .buttonStyle(.bordered)
                .controlSize(.large)
        } else if isOver {
            Label("Expired", systemImage: "clock.badge.xmark")
                .foregroundStyle(.secondary)
        } else if model.canApprove {
            VStack(spacing: 12) {
                Button { presentations.letInOptions = request } label: {
                    HStack(spacing: 10) {
                        if model.approvalDefaults.scope == .app {
                            Image(systemName: "clock").foregroundStyle(.secondary)
                        }
                        ApprovalSummaryLine(defaults: model.approvalDefaults, app: request.app, style: .options)
                        Image(systemName: "slider.horizontal.3").foregroundStyle(.tint)
                    }
                    .padding(.vertical, 6)
                    .frame(minHeight: 44)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text("Let In Options"))
                .accessibilityValue(Text(summary))
                .accessibilityHint(Text("Choose what to let in and for how long"))

                let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(spacing: 10)) : AnyLayout(HStackLayout(spacing: 10))
                layout {
                    Button(role: .destructive) { Task { await model.deny(request) } } label: {
                        HStack(spacing: 7) {
                            Image(systemName: "xmark").imageScale(.small).accessibilityHidden(true)
                            Text("Refuse")
                        }
                        .frame(maxWidth: .infinity)
                        .foregroundStyle(.white)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(Color.red.mix(with: .black, by: 0.18))
                    Button { Task { await model.approveWithDefaults(request) } } label: {
                        if isDeciding {
                            ProgressView().frame(maxWidth: .infinity)
                        } else {
                            HStack(spacing: 7) {
                                Image(systemName: "checkmark").imageScale(.small).accessibilityHidden(true)
                                Text("Let In")
                            }
                            .frame(maxWidth: .infinity)
                            .foregroundStyle(.white)
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(Color.accentColor.mix(with: .black, by: 0.16))
                    .accessibilityLabel(Text("Let In"))
                    .accessibilityValue(Text(summary))
                    .accessibilityHint(Text("Confirms it is you first"))
                }
                .font(.body.weight(.semibold))
                .controlSize(.large)
            }
            .disabled(isDeciding)
        }
    }
}

/// The knock that is the whole screen's subject: the application and where it was asked, the code (large, and as dots), who is asking, how long is left, two answers.
struct HeroCard: View {
    let request: KnockRequest
    let model: ServerModel
    let presentations: Presentations
    @State private var isOver = false
    @ScaledMetric(relativeTo: .largeTitle) private var codeSize: CGFloat = 72
    @ScaledMetric(relativeTo: .body) private var dotSize: CGFloat = 8

    var body: some View {
        VStack(spacing: 16) {
            VStack(spacing: 4) {
                Text(request.app.name)
                    .font(.title2.bold())
                    .multilineTextAlignment(.center)
                if let place = Self.place(of: request) {
                    Text(place)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                }
                AppIDLine(request: request)
            }
            .accessibilityElement(children: .combine)
            Text(request.code)
                .font(.system(size: codeSize, weight: .semibold))
                .monospacedDigit()
                .lineLimit(1)
                .minimumScaleFactor(0.2)
                .foregroundStyle(isOver ? .secondary : .primary)
                .accessibilityLabel(Text("Code \(spoken(request.code))"))
            CodeDotsView(code: request.code, requestID: request.id, dot: dotSize)
                .opacity(isOver ? 0.4 : 1)
            TimeLeftBar(request: request, isOver: isOver)
                .frame(maxWidth: 220)
            VStack(alignment: .leading, spacing: 12) {
                Button {
                    presentations.path.append(.knock(request.id))
                } label: {
                    HStack(spacing: 12) {
                        Image(systemName: "macwindow")
                            .font(.title3)
                            .foregroundStyle(.tint)
                            .frame(width: 42, height: 42)
                            .background(.tint.opacity(0.1), in: RoundedRectangle(cornerRadius: 12))
                        VStack(alignment: .leading, spacing: 4) {
                            Text(Format.client(request.client) ?? String(localized: "Unknown browser"))
                                .font(.subheadline.weight(.semibold))
                            if let address = Format.address(ip: request.ip, country: request.country) {
                                Text(address).font(.footnote).foregroundStyle(.secondary)
                            }
                        }
                        .multilineTextAlignment(.leading)
                        .fixedSize(horizontal: false, vertical: true)
                        Spacer(minLength: 0)
                        Image(systemName: "chevron.right").font(.footnote.bold()).foregroundStyle(.tertiary)
                    }
                    .frame(minHeight: 44)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text("Details"))
                .accessibilityValue(Text(KnockSummary.who(request)))
                KnockHints(request: request)
                if let failure = model.failures[request.id] {
                    Text(Format.message(failure))
                        .font(.footnote)
                        .bold()
                        .foregroundStyle(.red)
                        .multilineTextAlignment(.center)
                        .frame(maxWidth: .infinity)
                }
                KnockActions(request: request, model: model, presentations: presentations, isOver: isOver)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 8)
        .expiring(request, isOver: $isOver)
        .animation(.smooth, value: model.failures[request.id])
        .animation(.smooth, value: isOver)
        .accessibilityElement(children: .contain)
    }

    /// Where it was asked, beyond what the application's name already says: the host and path, or only the path when the name is the host.
    static func place(of request: KnockRequest) -> String? {
        let path = request.path.flatMap { $0 == "/" || $0.isEmpty ? nil : $0 }
        if request.app.name == request.host { return path }
        return request.host + (path ?? "")
    }
}

func spoken(_ code: String) -> String { code.map(String.init).joined(separator: " ") }
