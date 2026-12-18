import XCTest

/// "Let In" in demo mode (an in-memory fake server and an in-memory store of the defaults, so the person's real settings are never read or written): the plain button
/// answers at once with what the server is set to and says so before the tap; the button beside it opens the options for one approval, which are remembered only when
/// asked to be and only once the approval went through. Run with the Knockie scheme on a simulator (`xcodebuild test`).
@MainActor
final class LetInUITests: XCTestCase {
    private var app: XCUIApplication!

    override func setUp() async throws {
        continueAfterFailure = false
        app = XCUIApplication()
    }

    private func launch(_ scenario: String, language: String = "en", locale: String = "en_US") {
        app.launchArguments = ["-KnockieDemo", scenario, "-AppleLanguages", "(\(language))", "-AppleLocale", locale]
        app.launch()
        XCTAssertTrue(app.navigationBars.firstMatch.waitForExistence(timeout: 10))
    }

    /// Whatever element carries a label with this text (a line of a row is a text of its own and part of the row's combined label).
    private func anyElement(containing text: String) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", text)).firstMatch
    }

    private var letInOptions: XCUIElement { app.buttons["Let In Options"].firstMatch }

    /// The row of the knock for `name` (`several`): its context menu has the answers.
    private func openMenu(ofRow name: String) {
        let row = app.staticTexts[name].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 10))
        row.press(forDuration: 1.2)
    }

    private func chooseEverything() {
        let everything = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "Everything")).firstMatch
        XCTAssertTrue(everything.waitForExistence(timeout: 5))
        everything.tap()
    }

    private func enableRemembering() {
        let row = app.switches["Remember for this server"].firstMatch
        // SwiftUI exposes the whole form row as a switch, but only the trailing control toggles it.
        row.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.5)).tap()
        XCTAssertEqual(row.value as? String, "1")
    }

    /// The "Let In" of the options sheet, which sits in front of whatever is behind it.
    private func confirmInSheet() {
        let button = app.buttons.matching(identifier: "Let In").allElementsBoundByIndex.last { $0.isHittable }
        XCTAssertNotNil(button)
        button?.tap()
    }

    // MARK: The plain button

    func testLetInAnswersAtOnceWithTheDefaultsAndSaysSoBeforeTheTap() throws {
        launch("scope")
        let letIn = app.buttons["Let In"].firstMatch
        XCTAssertTrue(letIn.waitForHittable(timeout: 5))
        XCTAssertEqual(letIn.value as? String, "1 hour, Grafana")
        letIn.tap()
        // No choice in between: the knock is answered, and no options sheet was ever there.
        XCTAssertTrue(app.staticTexts["Nobody is knocking"].waitForExistence(timeout: 10))
        XCTAssertFalse(app.navigationBars["Let In Options"].exists)
        // The knock came from 198.51.100.7; once let in, that browser is listed among the sessions.
        let session = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "198.51.100.7")).firstMatch
        XCTAssertTrue(session.waitForExistence(timeout: 5), "a new browser is in")
    }

    func testOptionsShowTheCurrentChoiceAboveTwoDistinctAnswers() throws {
        launch("scope")
        let letIn = app.buttons["Let In"].firstMatch
        XCTAssertTrue(letIn.waitForHittable(timeout: 5))
        XCTAssertTrue(letInOptions.isHittable)
        XCTAssertGreaterThanOrEqual(letInOptions.frame.width, 44)
        XCTAssertGreaterThanOrEqual(letInOptions.frame.height, 44)
        let refuse = app.buttons["Refuse"].firstMatch
        XCTAssertTrue(refuse.isHittable)
        XCTAssertEqual(letInOptions.value as? String, "1 hour, Grafana")
        XCTAssertLessThanOrEqual(letInOptions.frame.maxY, letIn.frame.minY)
        XCTAssertLessThanOrEqual(refuse.frame.maxX, letIn.frame.minX)
        XCTAssertGreaterThanOrEqual(letIn.frame.height, 44)
        XCTAssertGreaterThanOrEqual(refuse.frame.height, 44)
        app.buttons["Details"].tap()
        XCTAssertTrue(app.staticTexts["Application ID"].waitForExistence(timeout: 5))
    }

    func testAWatcherHasNeitherButton() throws {
        launch("watcher")
        XCTAssertTrue(app.staticTexts["This phone can watch but not decide."].waitForExistence(timeout: 10))
        XCTAssertFalse(app.buttons["Let In"].exists)
        XCTAssertFalse(letInOptions.exists)
    }

    // MARK: The options

    func testTheOptionsOpenOnTheDefaultsAndCancelChangesNothing() throws {
        launch("several")
        XCTAssertTrue(anyElement(containing: "Let In: 1 hour · Wiki").waitForExistence(timeout: 10), "every row says what its Let In does")
        openMenu(ofRow: "Wiki")
        let options = app.buttons["Let In Options"].firstMatch
        XCTAssertTrue(options.waitForExistence(timeout: 5))
        options.tap()
        XCTAssertTrue(app.navigationBars["Let In Options"].waitForExistence(timeout: 5))
        XCTAssertEqual(app.switches["Remember for this server"].value as? String, "0", "remembering is never on to begin with")
        chooseEverything()
        enableRemembering()
        XCTAssertTrue(app.staticTexts["From now on, Let In lets browsers into every application behind this gate. Duration: 1 hour."].waitForExistence(timeout: 5))
        app.buttons["Cancel"].firstMatch.tap()
        let closed = NSPredicate { _, _ in !self.app.navigationBars["Let In Options"].exists }
        XCTAssertEqual(XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: closed, object: nil)], timeout: 10), .completed)
        XCTAssertTrue(app.staticTexts["Wiki"].waitForExistence(timeout: 5), "nobody was let in")
        XCTAssertTrue(anyElement(containing: "Let In: 1 hour · Wiki").exists, "and nothing was saved")
        XCTAssertFalse(anyElement(containing: "Everything").exists)
    }

    func testAOneOffChoiceLetsThatBrowserInAndLeavesTheDefaultsAlone() throws {
        launch("several")
        openMenu(ofRow: "Wiki")
        app.buttons["Let In Options"].firstMatch.tap()
        XCTAssertTrue(app.navigationBars["Let In Options"].waitForExistence(timeout: 5))
        chooseEverything()
        confirmInSheet()
        let gone = NSPredicate { _, _ in !self.app.staticTexts["Wiki"].exists }
        XCTAssertEqual(XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: gone, object: nil)], timeout: 10), .completed, "the Wiki knock was answered")
        XCTAssertTrue(anyElement(containing: "Let In: 1 hour · grafana.example.com").exists, "the others still use one hour and only their application")
        XCTAssertFalse(anyElement(containing: "Let In: 1 hour · Everything").exists)
    }

    func testRememberingMakesThePlainButtonUseItForTheNextKnocks() throws {
        launch("several")
        openMenu(ofRow: "Wiki")
        app.buttons["Let In Options"].firstMatch.tap()
        XCTAssertTrue(app.navigationBars["Let In Options"].waitForExistence(timeout: 5))
        chooseEverything()
        enableRemembering()
        confirmInSheet()
        XCTAssertTrue(anyElement(containing: "Let In: 1 hour · Everything").waitForExistence(timeout: 10), "the other knocks now say Everything before they are tapped")
        XCTAssertFalse(app.staticTexts["Wiki"].exists)

        // A plain Let In from a row is now the remembered one, straight away.
        openMenu(ofRow: "photos.example.com")
        let letIn = app.buttons["Let In"].firstMatch
        XCTAssertTrue(letIn.waitForExistence(timeout: 5))
        letIn.tap()
        XCTAssertFalse(app.navigationBars["Let In Options"].exists)

        // The last knock fills the screen, with the warning on its button.
        let hero = app.buttons["Let In"].firstMatch
        XCTAssertTrue(hero.waitForHittable(timeout: 10))
        XCTAssertEqual(hero.value as? String, "1 hour, Everything")
    }

    // MARK: Polish

    func testPolishHasTheSameButtonsAndTheHistoryTitle() throws {
        launch("scope", language: "pl", locale: "pl_PL")
        let letIn = app.buttons["Wpuść"].firstMatch
        XCTAssertTrue(letIn.waitForHittable(timeout: 5))
        XCTAssertTrue(app.buttons["Opcje wpuszczania"].exists)
        XCTAssertTrue(app.tabBars.buttons["Dostęp"].isSelected)
        app.tabBars.buttons["Historia"].tap()
        XCTAssertTrue(app.navigationBars["Historia"].waitForExistence(timeout: 5))
    }
}

private extension XCUIElement {
    func waitForHittable(timeout: TimeInterval) -> Bool {
        let predicate = NSPredicate(format: "exists == true AND hittable == true")
        return XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: predicate, object: self)], timeout: timeout) == .completed
    }
}
