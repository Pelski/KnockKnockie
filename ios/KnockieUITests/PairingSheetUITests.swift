import XCTest

/// The pairing confirmation is a drawer rising from the bottom, the same one from the question through the progress to the confirmation or the failure.
/// The appearance is the simulator's (`xcrun simctl ui <device> appearance dark|light`); `scheme` only names the screenshots.
@MainActor
final class PairingSheetUITests: XCTestCase {
    private var app: XCUIApplication!
    private var scheme: String { ProcessInfo.processInfo.environment["KNOCKIE_SCHEME"] ?? (FileManager.default.fileExists(atPath: "/tmp/knockie-dark") ? "dark" : "light") }

    override func setUp() async throws {
        continueAfterFailure = false
        app = XCUIApplication()
    }

    private func launch(_ scenario: String, start: Bool = false) {
        app.launchArguments = ["-KnockieDemo", scenario, "-AppleLanguages", "(en)", "-AppleLocale", "en_US"] + (start ? ["-KnockiePairStart", "1"] : [])
        app.launch()
    }

    private func shoot(_ name: String) {
        sleep(1)  // let the drawer settle
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        let directory = URL(fileURLWithPath: "/tmp/knockie-shots/ios/pairing-sheet")
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try? XCUIScreen.main.screenshot().pngRepresentation.write(to: directory.appendingPathComponent("\(name)-\(scheme).png"))
    }

    private func assertIsADrawer(_ title: String, file: StaticString = #filePath, line: UInt = #line) {
        XCTAssertTrue(app.staticTexts[title].waitForExistence(timeout: 10), "the drawer says \(title)", file: file, line: line)
        XCTAssertEqual(app.alerts.count, 0, "not an alert", file: file, line: line)
        // A drawer: its primary button hugs the bottom edge, below the middle of the screen.
        let primary = app.buttons.matching(NSPredicate(format: "label IN %@", ["Pair", "Done", "Try Again"])).firstMatch
        XCTAssertTrue(primary.exists, file: file, line: line)
        XCTAssertGreaterThan(primary.frame.midY, app.frame.height * 0.75, "the primary button is pinned at the bottom", file: file, line: line)
    }

    func testTheQuestionIsADrawerWithTheAddressToCheck() {
        launch("pairConfirm")
        assertIsADrawer("Pair with knock.example.com?")
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@ AND label != %@", "knock.example.com", "Pair with knock.example.com?")).firstMatch.exists, "the address is the fact to check")
        XCTAssertTrue(app.buttons["Pair"].isEnabled)
        XCTAssertTrue(app.buttons["Cancel"].exists)
        shoot("1-question")
        app.buttons["Cancel"].tap()
        XCTAssertTrue(app.buttons["Scan Code"].waitForHittable(timeout: 5), "back on the pairing screen, nothing sent")
    }

    func testPairingTurnsTheSameDrawerIntoTheConfirmation() {
        launch("pairConfirm")
        assertIsADrawer("Pair with knock.example.com?")
        app.buttons["Pair"].tap()
        // The drawer is not closed and opened again: its handle stays on screen throughout.
        assertIsADrawer("Paired with Home")
        XCTAssertTrue(app.staticTexts["Fingerprint"].exists)
        XCTAssertFalse(app.buttons["Cancel"].exists && app.buttons["Cancel"].isEnabled)
        shoot("3-paired")
        app.buttons["Done"].tap()
        XCTAssertTrue(app.tabBars.buttons["Access"].waitForExistence(timeout: 10), "the home screen takes over after Done")
    }

    func testWhileWaitingTheDrawerShowsProgressAndCannotBeCancelled() {
        launch("pairWorking", start: true)
        XCTAssertTrue(app.staticTexts["Pairing…"].waitForExistence(timeout: 10))
        XCTAssertFalse(app.buttons["Cancel"].exists && app.buttons["Cancel"].isEnabled)
        XCTAssertFalse(app.buttons["Pair"].isEnabled)
        shoot("2-working")
    }

    func testAFailureIsToldInTheDrawerWithTryAgain() {
        launch("pairFailed", start: true)
        assertIsADrawer("Pairing did not work")
        XCTAssertTrue(app.buttons["Try Again"].isEnabled)
        shoot("4-failed")
        app.buttons["Try Again"].tap()
        assertIsADrawer("Pairing did not work")
    }

    func testSwipingTheQuestionAwayCancelsIt() {
        launch("pairConfirm")
        assertIsADrawer("Pair with knock.example.com?")
        // Swiping it down is cancelling: drag from the title well past the bottom of the screen.
        let title = app.staticTexts["Pair with knock.example.com?"]
        let start = title.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
        start.press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 1.2)), withVelocity: .fast, thenHoldForDuration: 0)
        XCTAssertTrue(app.buttons["Scan Code"].waitForHittable(timeout: 5))
    }
}

private extension XCUIElement {
    func waitForHittable(timeout: TimeInterval) -> Bool {
        let predicate = NSPredicate { _, _ in self.exists && self.isHittable }
        return XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: predicate, object: nil)], timeout: timeout) == .completed
    }
}
