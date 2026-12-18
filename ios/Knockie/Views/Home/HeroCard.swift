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

/// "Let In" and "Refuse" for one knock, as system buttons: the likely answer prominent, the other beside it in the standard style, the destructive one by its role.
struct KnockActions: View {
    let request: KnockRequest
    let model: ServerModel
    let presentations: Presentations
    let isOver: Bool

    private var isSettled: Bool { !model.pending.contains { $0.id == request.id } }
    private var isDeciding: Bool { model.deciding.contains(request.id) }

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
                Button { presentations.letIn = request } label: {
                    Text("Let In").frame(maxWidth: .infinity)
                }
                .buttonStyle(.borderedProminent)
                .accessibilityHint(Text("Choose what to let in and for how long"))
                Button(role: .destructive) { Task { await model.deny(request) } } label: {
                    Text("Refuse").frame(maxWidth: .infinity)
                }
                .buttonStyle(.bordered)
            }
            .controlSize(.large)
            .disabled(isDeciding)
            .overlay { if isDeciding { ProgressView() } }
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
            VStack(spacing: 6) {
                Text(KnockSummary.who(request))
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                KnockHints(request: request)
            }
            TimeLeftBar(request: request, isOver: isOver)
                .frame(maxWidth: 220)
            if let failure = model.failures[request.id] {
                Text(Format.message(failure))
                    .font(.footnote)
                    .bold()
                    .foregroundStyle(.red)
                    .multilineTextAlignment(.center)
            }
            KnockActions(request: request, model: model, presentations: presentations, isOver: isOver)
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
