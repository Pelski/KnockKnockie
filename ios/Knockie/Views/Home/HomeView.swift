import KnockieCore
import SwiftUI

/// The home screen of one server: whoever is knocking now, then the browsers that are in. The history of attempts is a sheet that rests at the bottom.
struct HomeView: View {
    let app: AppModel
    let model: ServerModel
    @Bindable var presentations: Presentations

    var body: some View {
        NavigationStack(path: $presentations.path) {
            List {
                content
            }
            .brandBackground()
            .overlay(alignment: .bottom) {
                if let offer = model.refusalOffer {
                    UndoBanner(offer: offer, model: model)
                        .padding(.horizontal)
                        .padding(.bottom, Presentations.restingHeight + 12)
                        .transition(.move(edge: .bottom).combined(with: .opacity))
                }
            }
            .animation(.smooth, value: model.refusalOffer)
            // The attempts sheet rests over the bottom of the screen: the last row can always be scrolled clear of it.
            .contentMargins(.bottom, Presentations.contentClearance, for: .scrollContent)
            .contentMargins(.bottom, Presentations.contentClearance, for: .scrollIndicators)
            .navigationTitle(serverTitle)
            // The server's name is the large title, on the same row as the settings button: an inline bar whose leading item is the title.
            .navigationBarTitleDisplayMode(.inline)
            .toolbar(removing: .title)
            .toolbar {
                titleItem
                ToolbarItem(placement: .topBarTrailing) {
                    Button("This phone", systemImage: "key.horizontal") { presentations.isShowingDevice = true }
                }
            }
            .refreshable { await model.refresh() }
            .navigationDestination(for: Route.self) { route in
                switch route {
                case .knock(let id): KnockDetailView(requestID: id, model: model, presentations: presentations)
                case .session(let id): SessionDetailView(sessionID: id, model: model, presentations: presentations)
                }
            }
            .animation(.smooth, value: model.waiting.map(\.id))
            .animation(.smooth, value: model.sessions.map(\.id))
        }
        .sensoryFeedback(trigger: model.lastDecision) { _, event in
            guard let event else { return nil }
            return event.approve ? .success : .impact(flexibility: .soft)
        }
    }

    /// On recent iOS a toolbar item sits in a glass capsule; the title should not.
    @ToolbarContentBuilder private var titleItem: some ToolbarContent {
        if #available(iOS 26.0, *) {
            ToolbarItem(placement: .topBarLeading) { titleMenu }.sharedBackgroundVisibility(.hidden)
        } else {
            ToolbarItem(placement: .topBarLeading) { titleMenu }
        }
    }

    /// About a third of the screen's height, scaled with the text.
    @ScaledMetric(relativeTo: .largeTitle) private var illustrationSize: CGFloat = 270

    /// The small facts under the empty state, when the server has told enough to say them.
    @ViewBuilder private var emptyFacts: some View {
        VStack(spacing: 4) {
            if let last = model.lastKnock {
                Text("Last knock: \(Format.dayAndTime(last.at))")
            }
            if !model.sessions.isEmpty {
                Text("\(model.sessions.count) browsers are in")
            }
        }
        .font(.subheadline)
        .foregroundStyle(.secondary)
        .padding(.top, 4)
    }

    private var serverTitle: String { model.server.name.isEmpty ? model.server.address.display : model.server.name }

    /// The title, large and bold; it opens the choice of server when there are several, and "Pair Another Server".
    private var titleMenu: some View {
        Menu {
            if app.servers.count > 1 {
                Picker("Server", selection: Binding(get: { app.selectedID ?? model.id }, set: { app.selectedID = $0 })) {
                    ForEach(app.servers) { server in
                        Text(server.server.name.isEmpty ? server.server.address.display : server.server.name).tag(server.id)
                    }
                }
            }
            Button("Pair Another Server", systemImage: "plus") { presentations.isPairingAnother = true }
        } label: {
            HStack(spacing: 6) {
                Text(serverTitle).font(.largeTitle.bold()).lineLimit(1)
                Image(systemName: "chevron.down.circle.fill").font(.body).foregroundStyle(.secondary).symbolRenderingMode(.hierarchical)
            }
            .foregroundStyle(.primary)
        }
        .accessibilityAddTraits(.isHeader)
    }

    @ViewBuilder private var content: some View {
        switch model.phase {
        case .loading:
            ProgressView()
                .frame(maxWidth: .infinity, minHeight: 200)
                .listRowBackground(Color.clear)
                .accessibilityLabel(Text("Loading"))
        case .failed(let failure):
            ContentUnavailableView {
                Label(failure == .offline ? "Can't reach the server" : "Something went wrong", systemImage: "wifi.exclamationmark")
            } description: {
                Text(failure == .offline ? "Check your connection. \(model.server.address.display) is not answering." : Format.message(failure))
            } actions: {
                Button("Try Again") { Task { await model.refresh() } }.buttonStyle(.borderedProminent)
            }
            .listRowBackground(Color.clear)
        case .unauthorized:
            ContentUnavailableView {
                Label("This server no longer recognises this phone", systemImage: "lock.slash")
            } description: {
                Text("It may have been removed there, or this phone's clock is far off.")
            } actions: {
                Button("Open This Phone's Details") { presentations.isShowingDevice = true }.buttonStyle(.bordered)
            }
            .listRowBackground(Color.clear)
        case .ready:
            ready
        }
    }

    @ViewBuilder private var ready: some View {
        notices
        let waiting = model.waiting
        let hero = heroRequest(in: waiting)
        if let hero {
            Section {
                HeroCard(request: hero, model: model, presentations: presentations).id(hero.id)
                NavigationLink(value: Route.knock(hero.id)) { Label("Details", systemImage: "info.circle") }
            }
        }
        let rest = waiting.filter { $0.id != hero?.id }
        if !rest.isEmpty {
            Section("Knocking now") {
                ForEach(rest) { request in
                    KnockRowView(request: request, model: model, presentations: presentations)
                }
            }
        }
        if waiting.isEmpty {
            EmptyStateView(title: "Nobody is knocking", message: "When someone asks to be let in, you will get a notification and see them here.", illustrationSize: illustrationSize) {
                emptyFacts
            }
            .listRowBackground(Color.clear)
            .listRowSeparator(.hidden)
        }
        if !model.blocked.isEmpty {
            Section {
                ForEach(model.blocked) { blocked in BlockedRowView(blocked: blocked, model: model) }
            } header: {
                Text("Refused, still blocked")
            } footer: {
                if let failure = model.takeBackFailure { Text(Format.message(failure)).foregroundStyle(.red) }
            }
        }
        if !model.sessions.isEmpty {
            Section {
                ForEach(model.sessions) { session in
                    SessionRowView(session: session, model: model, presentations: presentations)
                }
                if model.sessions.count > 1, model.canApprove {
                    Button("End All", role: .destructive) { presentations.isConfirmingEndAll = true }
                        .disabled(model.isEndingAll)
                }
            } header: {
                Text("Let in now")
            } footer: {
                if let failure = model.sessionFailure { Text(Format.message(failure)).foregroundStyle(.red) }
            }
        }
    }

    /// The knock that fills the screen: the only one, or the one a notification named.
    private func heroRequest(in waiting: [KnockRequest]) -> KnockRequest? {
        if waiting.count == 1 { return waiting[0] }
        return waiting.first { $0.id == app.focusedRequestID }
    }

    @ViewBuilder private var notices: some View {
        if model.refreshFailure != nil || !model.canApprove || !model.hasKey {
            Section {
                if let failure = model.refreshFailure {
                    Label(failure == .offline ? String(localized: "Can't reach the server. Showing what was last seen.") : Format.message(failure), systemImage: "wifi.exclamationmark")
                        .foregroundStyle(.orange)
                }
                if !model.hasKey {
                    Label("This phone's key for this server is gone. Unpair and pair again.", systemImage: "key.slash").foregroundStyle(.red)
                }
                if !model.canApprove {
                    Label("This phone can watch but not decide.", systemImage: "eye").foregroundStyle(.secondary)
                }
            }
            .font(.footnote)
        }
    }
}
