import Testing
@testable import KnockieCore

@MainActor
final class FakeIcons: AppIconSwitching {
    var supportsAlternateIcons = true
    var currentAlternateName: String?
    var requests: [String?] = []
    var refuses = false

    struct Refused: Error {}

    func setAlternateName(_ name: String?) async throws {
        requests.append(name)
        if refuses { throw Refused() }
        currentAlternateName = name
    }
}

@MainActor
struct AppIconTests {
    @Test func theDefaultIsAutomaticAndAsksForTheSystemsPrimaryIcon() {
        let model = AppIconModel(system: FakeIcons())
        #expect(model.selection == .automatic)
        #expect(AppIconChoice.automatic.alternateName == nil)
    }

    @Test func theSelectionStartsAsTheIconInUse() {
        let system = FakeIcons()
        system.currentAlternateName = "AppIcon-Graphite"
        #expect(AppIconModel(system: system).selection == .graphite)
    }

    @Test func anIconThisVersionDoesNotKnowCountsAsAutomatic() {
        let system = FakeIcons()
        system.currentAlternateName = "AppIcon-FromTheFuture"
        #expect(AppIconModel(system: system).selection == .automatic)
    }

    @Test func choosingSwitchesTheSystemIconAndTheSelection() async {
        let system = FakeIcons()
        let model = AppIconModel(system: system)
        await model.choose(.indigo)
        #expect(system.requests == ["AppIcon-Indigo"])
        #expect(model.selection == .indigo)
        await model.choose(.automatic)
        #expect(system.requests == ["AppIcon-Indigo", nil])
        #expect(model.selection == .automatic)
    }

    @Test func choosingTheIconInUseChangesNothing() async {
        let system = FakeIcons()
        let model = AppIconModel(system: system)
        await model.choose(.automatic)
        await model.choose(.dark)
        await model.choose(.dark)
        #expect(system.requests == ["AppIcon-Dark"])
    }

    @Test func aRefusalKeepsTheSelectionAndSaysSo() async {
        let system = FakeIcons()
        let model = AppIconModel(system: system)
        system.refuses = true
        await model.choose(.orange)
        #expect(model.selection == .automatic)
        #expect(model.failure != nil)
        system.refuses = false
        await model.choose(.orange)
        #expect(model.selection == .orange)
        #expect(model.failure == nil)
    }

    @Test func everyChoiceHasItsOwnNameAndTheNamesRoundTrip() {
        let names = AppIconChoice.allCases.map(\.alternateName)
        #expect(Set(names).count == AppIconChoice.allCases.count)
        for choice in AppIconChoice.allCases { #expect(AppIconChoice(alternateName: choice.alternateName) == choice) }
        #expect(AppIconChoice.allCases.count == 7)
    }
}
