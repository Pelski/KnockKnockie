import KnockieCore
import SwiftUI

/// One of several knocks: the code, the application, who is asking and the time left. Tapping opens the details; swiping answers.
struct KnockRowView: View {
    let request: KnockRequest
    let model: ServerModel
    let presentations: Presentations
    @State private var isOver = false
    @ScaledMetric(relativeTo: .title2) private var codeSize: CGFloat = 30

    var body: some View {
        NavigationLink(value: Route.knock(request.id)) {
            VStack(alignment: .leading, spacing: 8) {
                HStack(spacing: 12) {
                    Text(request.code)
                        .font(.system(size: codeSize, weight: .semibold))
                        .monospacedDigit()
                        .fixedSize()
                        .foregroundStyle(isOver ? .secondary : .primary)
                        .accessibilityLabel(Text("Code \(spoken(request.code))"))
                    VStack(alignment: .leading, spacing: 2) {
                        Text(request.app.name).font(.headline)
                        if let place = HeroCard.place(of: request) {
                            Text(place).font(.subheadline).foregroundStyle(.secondary)
                        }
                        AppIDLine(request: request)
                        Text(KnockSummary.briefWho(request)).font(.footnote).foregroundStyle(.secondary)
                    }
                    .fixedSize(horizontal: false, vertical: true)
                }
                if let failure = model.failures[request.id] {
                    Text(Format.message(failure)).font(.footnote).bold().foregroundStyle(.red)
                }
                TimeLeftBar(request: request, isOver: isOver)
            }
            .padding(.vertical, 4)
        }
        .swipeActions(edge: .leading, allowsFullSwipe: false) {
            if canAnswer { Button("Let In", systemImage: "checkmark") { presentations.letIn = request }.tint(.green) }
        }
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            if canAnswer { Button("Refuse", systemImage: "xmark", role: .destructive) { Task { await model.deny(request) } } }
        }
        .contextMenu {
            if canAnswer {
                Button("Let In…", systemImage: "checkmark") { presentations.letIn = request }
                Button("Refuse", systemImage: "xmark", role: .destructive) { Task { await model.deny(request) } }
            }
            if let ip = request.ip { Button("Copy Address", systemImage: "doc.on.doc") { UIPasteboard.general.string = ip } }
        }
        .expiring(request, isOver: $isOver)
        .accessibilityElement(children: .combine)
        .accessibilityAction(named: Text("Let In")) { if canAnswer { presentations.letIn = request } }
        .accessibilityAction(named: Text("Refuse")) { if canAnswer { Task { await model.deny(request) } } }
    }

    private var canAnswer: Bool { model.canApprove && !isOver && model.pending.contains { $0.id == request.id } && !model.deciding.contains(request.id) }
}
