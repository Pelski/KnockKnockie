import XCTest

/// Refusing offers an Undo for a few seconds; later the refusal is in "Refused, still blocked" with the way to let them ask again. The appearance is the
/// simulator's (`/tmp/knockie-dark` only names the screenshots).
@MainActor
final class UndoRefusalUITests: XCTestCase {
    private var app: XCUIApplication!
    private var scheme: String { FileManager.default.fileExists(atPath: "/tmp/knockie-dark") ? "dark" : "light" }

    override func setUp() async throws {
        continueAfterFailure = false
        app = XCUIApplication()
    }

    private func shoot(_ name: String) {
        sleep(1)
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        let directory = URL(fileURLWithPath: "/tmp/knockie-shots/ios/undo")
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try? XCUIScreen.main.screenshot().pngRepresentation.write(to: directory.appendingPathComponent("\(name)-\(scheme).png"))
    }

    private func launch(_ scenario: String) {
        app.launchArguments = ["-KnockieDemo", scenario, "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launch()
    }

    func testRefusingOffersUndoWhichBringsTheKnockBackOffTheBlockList() {
        launch("one")
        let refuse = app.buttons["Refuse"]
        XCTAssertTrue(refuse.waitForHittable(timeout: 10))
        refuse.tap()
        let undo = app.buttons["Undo"]
        XCTAssertTrue(undo.waitForExistence(timeout: 5), "the Undo banner appears right after refusing")
        XCTAssertTrue(app.staticTexts["Refused photos.example.com"].exists || app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH 'Refused '")).firstMatch.exists)
        XCTAssertTrue(app.staticTexts["Refused, still blocked"].exists, "and the address is listed as blocked")
        shoot("1-banner")
        undo.tap()
        let gone = NSPredicate { _, _ in !self.app.buttons["Undo"].exists && !self.app.staticTexts["Refused, still blocked"].exists }
        XCTAssertEqual(XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: gone, object: nil)], timeout: 10), .completed, "taking it back lifts the block")
    }

    func testTheBannerGoesAwayByItself() {
        launch("one")
        XCTAssertTrue(app.buttons["Refuse"].waitForHittable(timeout: 10))
        app.buttons["Refuse"].tap()
        XCTAssertTrue(app.buttons["Undo"].waitForExistence(timeout: 5))
        let gone = NSPredicate { _, _ in !self.app.buttons["Undo"].exists }
        XCTAssertEqual(XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: gone, object: nil)], timeout: 14), .completed)
        XCTAssertTrue(app.staticTexts["Refused, still blocked"].exists, "the refusal can still be taken back from the list")
    }

    func testALaterRefusalIsTakenBackFromTheList() {
        launch("refused")
        XCTAssertTrue(app.staticTexts["Refused, still blocked"].waitForExistence(timeout: 10))
        XCTAssertFalse(app.buttons["Undo"].exists)
        shoot("2-blocked")
        let ask = app.buttons["Let Them Ask Again"].firstMatch
        XCTAssertTrue(ask.waitForHittable(timeout: 5))
        ask.tap()
        let gone = NSPredicate { _, _ in !self.app.staticTexts["Refused, still blocked"].exists }
        XCTAssertEqual(XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: gone, object: nil)], timeout: 10), .completed)
    }
}

private extension XCUIElement {
    func waitForHittable(timeout: TimeInterval) -> Bool {
        let predicate = NSPredicate { _, _ in self.exists && self.isHittable }
        return XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: predicate, object: nil)], timeout: timeout) == .completed
    }
}
