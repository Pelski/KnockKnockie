import KnockieCore
import SwiftUI

/// A tab that becomes selected fades in and rises a few points, so its content does not jump into place.
/// Tabs switch tens of times a day: 200 ms, strong ease-out. With Reduce Motion only the fade is kept.
/// The resting state is always fully visible: if the animation never runs, the content is still there.
private struct TabEntrance: ViewModifier {
    let isSelected: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var isEntering = false

    func body(content: Content) -> some View {
        content
            .opacity(isEntering ? 0 : 1)
            .offset(y: isEntering && !reduceMotion ? 8 : 0)
            .onChange(of: isSelected) { _, selected in
                guard selected else { return }
                isEntering = true
                // The next turn of the run loop, so the start state is drawn before it animates away.
                Task { @MainActor in
                    withAnimation(.timingCurve(0.23, 1, 0.32, 1, duration: 0.2)) { isEntering = false }
                }
            }
    }
}

private extension View {
    func tabEntrance(_ isSelected: Bool) -> some View { modifier(TabEntrance(isSelected: isSelected)) }
}

/// Onboarding on the first launch, the pairing screen until a server is paired, then the home screen of the selected server.
struct RootView: View {
    let app: AppModel
    var demo: DemoScenario?
    @AppStorage("onboardingDone") private var onboardingDone = false
    @State private var presentations = Presentations()
    @State private var isBooted = false
    /// The first server is being paired on the pairing screen: it stays up behind the confirmation until the person has seen it, then the home screen takes over.
    @State private var isPairingFromScratch = false

    var body: some View {
        Group {
            if let model = app.selected, !isFinishingFirstPairing {
                serverTabs(model)
            } else if isBooted {
                if !showsOnboarding {
                    PairingView(app: app, onPaired: askForPush)
                        .pairingSheet($presentations.incoming, app: app, onPaired: askForPush)
                        .onAppear { isPairingFromScratch = true }
                } else {
                    OnboardingView(initialPage: demoPage, asksForNotifications: askForNotifications) { onboardingDone = true }
                }
            } else {
                Color(.systemGroupedBackground).ignoresSafeArea()
            }
        }
        .onOpenURL { url in
            // A link only proposes a pairing; a stranger's link must not pair the phone on its own.
            if let invite = PairingInvite(link: url) { presentations.incoming = PairingProposal(invite: invite) }
        }
        .task {
            // Demo servers are paired and filled in before the first real frame.
            if demo == .paired { isPairingFromScratch = true }
            await AppContext.shared.boot()
            isBooted = true
            #if DEBUG
            await demoPresentations()
            #endif
        }
        .onChange(of: app.lastPaired) { _, server in
            if server == nil { isPairingFromScratch = false }
        }
        .onChange(of: app.servers.count) { _, count in
            if count > 0 { if demo == nil { onboardingDone = true } } else { presentations.tab = .access }
        }
    }

    private func serverTabs(_ model: ServerModel) -> some View {
        TabView(selection: $presentations.tab) {
            Tab("Access", systemImage: "door.left.hand.open", value: ServerTab.access) {
                HomeView(app: app, model: model, presentations: presentations)
                    .id(model.id)
                    .tabEntrance(presentations.tab == .access)
            }
            .badge(model.pending.count)
            Tab("History", systemImage: "clock.arrow.circlepath", value: ServerTab.history) {
                HistoryView(model: model, filter: demoFilter)
                    .id(model.id)
                    .tabEntrance(presentations.tab == .history)
            }
            Tab("Settings", systemImage: "gearshape", value: ServerTab.settings) {
                SettingsView(app: app, model: model) { presentations.isPairingAnother = true }
                    .id(model.id)
                    .tabEntrance(presentations.tab == .settings)
            }
        }
        .onChange(of: model.id) { presentations.showAccess() }
        .onChange(of: app.focusedRequestID) { _, id in
            if id != nil { presentations.showAccess() }
        }
        .sheet(item: $presentations.letInOptions) { request in
            LetInSheet(request: request, model: model)
                .presentationDetents([.large])
                .presentationDragIndicator(.visible)
        }
        .sheet(isPresented: $presentations.isPairingAnother) {
            PairingView(app: app, onCancel: { presentations.isPairingAnother = false }, onPaired: { presentations.isPairingAnother = false })
        }
        .confirmationDialog("End all sessions?", isPresented: $presentations.isConfirmingEndAll, titleVisibility: .visible) {
            Button("End All", role: .destructive) { Task { await model.endAll() } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("Every browser will see the gate again.")
        }
        .confirmationDialog(Self.endTitle(presentations.confirmingEnd), isPresented: Binding(get: { presentations.confirmingEnd != nil }, set: { if !$0 { presentations.confirmingEnd = nil } }),
                            titleVisibility: .visible, presenting: presentations.confirmingEnd) { pending in
            switch pending {
            case .session(let session): Button("End Session", role: .destructive) { Task { await model.end(session) } }
            case .grant(let grant, let session): Button("End \(Format.title(of: grant))", role: .destructive) { Task { await model.end(grant: grant, of: session) } }
            }
            Button("Cancel", role: .cancel) {}
        } message: { pending in
            switch pending {
            case .session: Text("The browser sees the gate again and has to ask again.")
            case .grant(let grant, _): Text("The browser can no longer get into \(Format.title(of: grant)). Its other access stays.")
            }
        }
        .pairingSheet($presentations.incoming, app: app)
    }

    private static func endTitle(_ pending: PendingEnd?) -> LocalizedStringKey {
        switch pending {
        case .grant: "End this access?"
        default: "End this session?"
        }
    }

    private var isFinishingFirstPairing: Bool { isPairingFromScratch && app.lastPaired != nil }

    /// The first launch only; never again once a server is paired. (Demo mode shows it on request and leaves the stored flag alone.)
    private var showsOnboarding: Bool { demo == nil ? !onboardingDone : demo == .onboarding }

    private var demoFilter: AttemptFilter { demo == .attemptsAll || demo == .entryDetail ? .all : demo == .refusedList ? .refused : .letIn }

    private var demoPage: Int { UserDefaults.standard.integer(forKey: "KnockiePage") }

    private func askForPush() {
        guard demo == nil else { return }
        Task { await PushSetup.registerIfAllowed(askIfNeeded: true) }
    }

    private func askForNotifications() async {
        guard demo == nil else { return }
        await PushSetup.registerIfAllowed(askIfNeeded: true)
    }

    #if DEBUG
    private static let demoProposal = PairingProposal(invite: PairingInvite(address: ServerAddress("https://knock.example.com")!, token: "DEMO"))

    /// Demo scenarios that start with something open (screenshots).
    private func demoPresentations() async {
        await app.selected?.refresh()
        switch demo {
        case .paired: presentations.incoming = Self.demoProposal
        case .pairConfirm, .pairWorking, .pairFailed: presentations.incoming = Self.demoProposal
        case .refusal, .refused, .refusedList:
            if let model = app.selected, let request = model.pending.first {
                await model.deny(request)
                if demo != .refusal { model.clearRefusalOffer() }
                if demo == .refusedList { presentations.tab = .history }
            }
        case .device: presentations.tab = .settings
        case .attempts, .attemptsAll, .attemptsEmpty, .entryDetail: presentations.tab = .history
        case .knockDetail: if let id = app.selected?.waiting.first?.id { presentations.path = [.knock(id)] }
        case .sessionDetail: if let id = app.selected?.sessions.first?.id { presentations.path = [.session(id)] }
        default: break
        }
    }
    #endif
}
