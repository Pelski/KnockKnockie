import KnockieCore
import SwiftUI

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
                HomeView(app: app, model: model, presentations: presentations)
                    .id(model.id)
                    .sheet(isPresented: .constant(true)) {
                        AttemptsSheet(app: app, model: model, presentations: presentations, filter: demoFilter)
                    }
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
            if count > 0 { if demo == nil { onboardingDone = true } } else { presentations.isShowingDevice = false }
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
                if demo == .refusedList { presentations.detent = .large }
            }
        case .device: presentations.isShowingDevice = true
        case .attempts, .attemptsAll, .attemptsEmpty, .entryDetail: presentations.detent = .large
        case .knockDetail: if let id = app.selected?.waiting.first?.id { presentations.path = [.knock(id)] }
        case .sessionDetail: if let id = app.selected?.sessions.first?.id { presentations.path = [.session(id)] }
        default: break
        }
    }
    #endif
}
