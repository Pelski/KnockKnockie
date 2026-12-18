import KnockieCore
import SwiftUI

/// The history of attempts, pulled up from the bottom. At rest it shows only its handle, title and count; pulled up it lists what happened, by default only the
/// browsers that were let in. It is also where everything else the home screen presents comes from (see `Presentations`).
struct AttemptsSheet: View {
    let app: AppModel
    let model: ServerModel
    @Bindable var presentations: Presentations
    @State private var filter: AttemptFilter
    @State private var search = ""
    @State private var path: [LogEntry] = []

    /// `filter` is where the sheet starts (the demo scenarios start elsewhere).
    init(app: AppModel, model: ServerModel, presentations: Presentations, filter: AttemptFilter = .letIn) {
        self.app = app
        self.model = model
        self.presentations = presentations
        _filter = State(initialValue: filter)
    }

    private var isResting: Bool { presentations.detent == Presentations.resting }
    private var entries: [LogEntry] { LogEntry.visible(model.entries, filter: filter, search: search) }

    var body: some View {
        NavigationStack(path: $path) {
            List {
                // At rest the sheet shows only its title and count: nothing of the list is built, so nothing of it can be reached by VoiceOver or touch.
                if !isResting {
                    Section {
                        Picker("Show", selection: $filter) {
                            Text("attempts.filter.letIn").tag(AttemptFilter.letIn)
                            Text("attempts.filter.refused").tag(AttemptFilter.refused)
                            Text("attempts.filter.all").tag(AttemptFilter.all)
                        }
                        .pickerStyle(.segmented)
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets())
                    }
                    if entries.isEmpty {
                        empty.listRowBackground(Color.clear)
                    } else {
                        ForEach(LogEntry.grouped(entries)) { day in
                            Section(Format.dayTitle(day.day)) {
                                ForEach(day.entries) { entry in
                                    NavigationLink(value: entry) { EntryRowView(entry: entry) }
                                        .swipeActions(edge: .trailing) {
                                            if let id = entry.requestID, entry.refusalStatus() != nil, model.canTakeBack(id) {
                                                Button("Let Them Ask Again") { Task { await model.takeBack(requestID: id) } }.tint(.blue)
                                            }
                                        }
                                }
                            }
                        }
                    }
                }
            }
            .contentMargins(.top, 0, for: .scrollContent)
            .navigationTitle("Attempts")
            .navigationBarTitleDisplayMode(.inline)
            .navigationDestination(for: LogEntry.self) { EntryDetailView(entry: $0, model: model) }
            .modifier(SearchWhenExpanded(text: $search, isExpanded: !isResting))
            .toolbar {
                ToolbarItem(placement: .principal) {
                    HStack(spacing: 8) {
                        Text("Attempts").font(.headline)
                        Text("\(entries.count)")
                            .font(.subheadline.monospacedDigit())
                            .foregroundStyle(.secondary)
                            .accessibilityLabel(Text("\(entries.count) shown"))
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityAddTraits(.isHeader)
                }
            }
        }
        .task(id: model.entries.count) {
            #if DEBUG
            // Demo `entryDetail`: the first line of the history is open once it is there.
            if AppContext.shared.demo == .entryDetail, path.isEmpty, let first = model.entries.first(where: { $0.matches(.letIn) }) { path = [first] }
            #endif
        }
        .presentationDetents([Presentations.resting, .medium, .large], selection: $presentations.detent)
        .presentationBackgroundInteraction(.enabled(upThrough: Presentations.resting))
        .presentationDragIndicator(.visible)
        .interactiveDismissDisabled()
        // The other sheets and dialogs of the home screen are presented from here.
        .sheet(item: $presentations.letIn) { request in
            LetInSheet(request: request, model: model)
                .presentationDetents([.large])
                .presentationDragIndicator(.visible)
        }
        .sheet(isPresented: $presentations.isShowingDevice) {
            DeviceSheet(app: app, model: model) { presentations.isPairingAnother = true }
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

    @ViewBuilder private var empty: some View {
        if !search.isEmpty {
            ContentUnavailableView.search
        } else {
            switch filter {
            case .letIn:
                EmptyStateView(title: "No one has been let in yet", message: "Browsers you let in are listed here.", illustrationSize: 150, isAnimated: false) { EmptyView() }
            case .refused:
                EmptyStateView(title: "Nobody has been refused", message: "Browsers you refuse, and the ones turned away at the gate, are listed here.", illustrationSize: 150, isAnimated: false) { EmptyView() }
            case .all:
                EmptyStateView(title: "No attempts yet", message: "Every visit to your gated sites is listed here.", illustrationSize: 150, isAnimated: false) { EmptyView() }
            }
        }
    }
}

/// The search field, but only once the sheet is pulled up: at rest the sheet shows its title and count, not a field.
private struct SearchWhenExpanded: ViewModifier {
    @Binding var text: String
    let isExpanded: Bool

    func body(content: Content) -> some View {
        if isExpanded {
            content.searchable(text: $text, prompt: Text("Host, address, application"))
        } else {
            content
        }
    }
}
