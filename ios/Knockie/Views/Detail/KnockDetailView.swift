import KnockieCore
import SwiftUI

/// Everything the server knows about one knock, with the two answers.
struct KnockDetailView: View {
    let requestID: String
    let model: ServerModel
    let presentations: Presentations
    @State private var isOver = false

    private var request: KnockRequest? { model.waiting.first { $0.id == requestID } }

    var body: some View {
        if let request {
            Form {
                Section {
                    DetailRow("Application", request.app.name)
                    if request.app.showsID(host: request.host) { DetailRow("Application ID", request.app.id, isMonospaced: true) }
                    DetailRow("Host", request.host)
                    if let path = request.path, !path.isEmpty { DetailRow("Path", path, isMonospaced: true) }
                    DetailRow("Code", request.code, isMonospaced: true)
                }
                Section("Who") {
                    if let ip = request.ip, !ip.isEmpty { DetailRow("Address", ip, isMonospaced: true) }
                    if let country = request.country, let name = Place.countryName(country) {
                        DetailRow("Country", [Place.flag(country: country), name].compactMap { $0 }.joined(separator: " "))
                    }
                    if let browser = request.client?.browser { DetailRow("Browser", browser) }
                    if let system = request.client?.system { DetailRow("System", system) }
                    if let device = request.client?.device { DetailRow("Device", device) }
                    if let agent = request.userAgent, !agent.isEmpty { DetailRow("User agent", agent) }
                }
                Section("This address") {
                    if let attempts = request.attemptsFromAddress { DetailRow("Attempts today", String(attempts)) }
                    if let before = request.letInBefore { DetailRow("Let in before", before ? String(localized: "Yes") : String(localized: "No")) }
                    if request.attemptsFromAddress == nil && request.letInBefore == nil {
                        Text("The server does not say how often this address knocked.").font(.footnote).foregroundStyle(.secondary)
                    }
                }
                Section("Request") {
                    DetailRow("Asked", Format.absoluteAndRelative(request.createdAt))
                    DetailRow("Waits until", Format.absolute(request.expiresAt))
                    if let state = Self.stateText(request) { DetailRow("State", state) }
                }
                if let failure = model.failures[request.id] {
                    Section { Text(Format.message(failure)).foregroundStyle(.red) }
                }
                if model.canApprove, !isOver, model.pending.contains(where: { $0.id == request.id }) {
                    Section { KnockActions(request: request, model: model, presentations: presentations, isOver: isOver) }
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets())
                }
            }
            .navigationTitle(request.app.name)
            .brandBackground()
            .navigationBarTitleDisplayMode(.inline)
            .expiring(request, isOver: $isOver)
            .contentMargins(.bottom, Presentations.contentClearance, for: .scrollContent)
            .contentMargins(.bottom, Presentations.contentClearance, for: .scrollIndicators)
        } else {
            ContentUnavailableView("This request is gone", systemImage: "door.left.hand.closed", description: Text("It was answered, or it ran out."))
        }
    }

    private static func stateText(_ request: KnockRequest) -> String? {
        switch request.state {
        case .pending: String(localized: "Waiting")
        case .approved: String(localized: "outcome.letIn")
        case .denied: String(localized: "outcome.denied")
        case .expired: String(localized: "Expired")
        }
    }
}
