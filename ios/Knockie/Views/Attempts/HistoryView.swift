import KnockieCore
import SwiftUI

/// The selected server's history keeps its own search, filter and navigation stack across tab switches.
struct HistoryView: View {
    let model: ServerModel
    @State private var filter: AttemptFilter
    @State private var search = ""
    @State private var path: [LogEntry] = []

    init(model: ServerModel, filter: AttemptFilter = .letIn) {
        self.model = model
        _filter = State(initialValue: filter)
    }

    var body: some View {
        let entries = LogEntry.visible(model.entries, filter: filter, search: search)
        NavigationStack(path: $path) {
            List {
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
            // Filtering and searching move rows in and out instead of swapping the list at once.
            .animation(.smooth(duration: 0.25), value: entries.map(\.id))
            .navigationTitle("History")
            .navigationDestination(for: LogEntry.self) { EntryDetailView(entry: $0, model: model) }
            .searchable(text: $search, placement: .navigationBarDrawer(displayMode: .always), prompt: Text("Host, address, application"))
            .refreshable { await model.refresh() }
        }
        #if DEBUG
        .task(id: model.entries.count) {
            if AppContext.shared.demo == .entryDetail, path.isEmpty, let first = model.entries.first(where: { $0.matches(.letIn) }) { path = [first] }
        }
        #endif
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
