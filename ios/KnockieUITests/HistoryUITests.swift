import XCTest

/// Access and History keep independent navigation state on the same server.
@MainActor
final class HistoryUITests: XCTestCase {
    private var app: XCUIApplication!

    override func setUp() async throws {
        continueAfterFailure = false
        app = XCUIApplication()
    }

    private func launch(_ scenario: String) {
        app.launchArguments = ["-KnockieDemo", scenario, "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launch()
        XCTAssertTrue(app.navigationBars.firstMatch.waitForExistence(timeout: 10))
    }

    /// Attaches a screenshot to the test result (and copies it to the review directory when there is one; no test depends on the files).
    private func shoot(_ name: String) {
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        // Where the screenshots of the review are kept, when that directory exists on this machine.
        let directory = URL(fileURLWithPath: "/tmp/knockie-shots/ios")
        if FileManager.default.fileExists(atPath: directory.path) {
            try? XCUIScreen.main.screenshot().pngRepresentation.write(to: directory.appendingPathComponent("ui-\(name).png"))
        }
    }

    /// Leaves a confirmation without answering it: on recent iOS it is a popover with no Cancel button, dismissed by a tap anywhere else (older ones show Cancel).
    private func dismissDialog() {
        let cancel = app.buttons["Cancel"].firstMatch
        if cancel.exists { cancel.tap() } else { app.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.12)).tap() }
    }

    private var tabs: XCUIElement { app.tabBars.firstMatch }
    private var filter: XCUIElement { app.segmentedControls.firstMatch }

    func testHistoryIsTheSecondTabAndSwitchingPreservesTheFilter() {
        launch("one")
        let access = tabs.buttons["Access"]
        let history = tabs.buttons["History"]
        XCTAssertTrue(access.waitForExistence(timeout: 5))
        XCTAssertTrue(access.isSelected)
        XCTAssertLessThan(access.frame.midX, history.frame.midX)
        XCTAssertFalse(filter.exists)
        XCTAssertTrue(app.buttons["Let In"].firstMatch.isHittable)
        shoot("access")
        history.tap()
        XCTAssertTrue(filter.waitForExistence(timeout: 5))
        XCTAssertTrue(history.isSelected)
        XCTAssertFalse(app.staticTexts["3 shown"].exists)
        filter.buttons["Refused"].tap()
        XCTAssertTrue(app.staticTexts["grafana.example.com"].waitForExistence(timeout: 5))
        shoot("history")
        access.tap()
        XCTAssertTrue(app.buttons["Let In"].firstMatch.waitForHittable(timeout: 5))
        history.tap()
        XCTAssertTrue(filter.buttons["Refused"].isSelected)
        XCTAssertTrue(app.staticTexts["grafana.example.com"].exists)
    }

    func testARowOpensItsDetailsAndBackComesBackToTheList() throws {
        launch("attempts")
        XCTAssertTrue(filter.waitForExistence(timeout: 5))
        let wiki = app.staticTexts["Wiki"].firstMatch
        XCTAssertTrue(wiki.waitForExistence(timeout: 5))
        wiki.tap()
        XCTAssertTrue(app.staticTexts["Decided by"].waitForExistence(timeout: 5), "the details of the entry")
        XCTAssertTrue(app.staticTexts["Application ID"].exists)
        shoot("entry-detail-live")
        app.navigationBars["Wiki"].buttons.firstMatch.tap()
        XCTAssertTrue(filter.waitForExistence(timeout: 5), "back at the list, filter and all")
        XCTAssertTrue(wiki.exists)
    }

    func testTheFilterChangesWhatIsListedAndTheDefaultIsLetIn() throws {
        launch("attempts")
        XCTAssertTrue(filter.waitForExistence(timeout: 5))
        XCTAssertTrue(filter.buttons["Let in"].isSelected)
        XCTAssertFalse(app.staticTexts["grafana.example.com"].exists, "a refusal is not in the default list")
        filter.buttons["Refused"].tap()
        XCTAssertTrue(app.staticTexts["grafana.example.com"].waitForExistence(timeout: 5))
        filter.buttons["All"].tap()
        XCTAssertTrue(app.staticTexts["wiki.example.com"].waitForExistence(timeout: 5))
    }

    func testSearchNarrowsHistoryAndClearingItRestoresTheList() throws {
        launch("attemptsAll")
        XCTAssertTrue(filter.waitForExistence(timeout: 5))
        let search = app.searchFields.firstMatch
        XCTAssertTrue(search.waitForExistence(timeout: 5))
        search.tap()
        search.typeText("grafana")
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["grafana.example.com"].firstMatch.waitForExistence(timeout: 5))
        XCTAssertFalse(app.staticTexts["wp-login.php"].exists)
        shoot("search-keyboard")
        search.typeText("zzz")
        XCTAssertTrue(app.staticTexts["No Results for “grafanazzz”"].waitForExistence(timeout: 5))
        // Clearing the search brings the list back.
        app.buttons["Clear text"].firstMatch.tap()
        XCTAssertTrue(app.staticTexts["Today"].waitForExistence(timeout: 5))
    }

    func testTheLastRowScrollsClearOfTheTabBar() throws {
        launch("sessions")
        let last = app.staticTexts["Everything · 6d left"].firstMatch
        XCTAssertTrue(last.waitForExistence(timeout: 5))
        for _ in 0..<3 { app.swipeUp() }
        XCTAssertTrue(tabs.exists)
        XCTAssertLessThan(last.frame.maxY, tabs.frame.minY)
        shoot("home-scrolled-to-end")
    }

    func testSessionDetailScrollsClearAndEndingNeedsAConfirmation() throws {
        launch("sessionDetail")
        let end = app.buttons["End Session"]
        XCTAssertTrue(app.staticTexts["Browser"].waitForExistence(timeout: 5))
        for _ in 0..<4 { app.swipeUp() }
        XCTAssertTrue(end.exists)
        let lastRow = app.staticTexts["Last request"].firstMatch
        XCTAssertTrue(lastRow.exists)
        XCTAssertLessThan(lastRow.frame.maxY, tabs.frame.minY)
        shoot("session-detail-scrolled-to-end")
        end.tap()
        XCTAssertTrue(app.staticTexts["End this session?"].waitForExistence(timeout: 5), "the confirmation is presented from the detail view")
        shoot("end-session-confirmation")
        dismissDialog()
        XCTAssertTrue(end.waitForHittable(timeout: 5), "cancelled: the session is still there and nothing is in the way")
        end.tap()
        XCTAssertTrue(app.staticTexts["End this session?"].waitForExistence(timeout: 5))
        // Two buttons are called "End session": the row behind (full width) and the one in the confirmation (narrower, in front).
        let inDialog = app.buttons.matching(identifier: "End Session").allElementsBoundByIndex.filter { $0.frame.width < 300 }
        XCTAssertEqual(inDialog.count, 1)
        inDialog[0].tap()
        // An ended session has nothing left to show: the app goes back to the list by itself.
        let back = NSPredicate { _, _ in !end.exists }
        XCTAssertEqual(XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: back, object: nil)], timeout: 10), .completed)
        XCTAssertFalse(app.staticTexts["This browser is no longer in"].exists)
        XCTAssertTrue(app.tabBars.buttons["Access"].isSelected)
    }

    func testEndAllAsksFirst() throws {
        launch("sessions")
        let endAll = app.buttons["End All"]
        // The row is the last of the list of sessions, below the first screen.
        var swipes = 0
        while !endAll.isHittable && swipes < 4 { app.swipeUp(velocity: .slow); swipes += 1 }
        XCTAssertTrue(endAll.waitForHittable(timeout: 5))
        endAll.tap()
        XCTAssertTrue(app.staticTexts["End all sessions?"].waitForExistence(timeout: 5))
        dismissDialog()
        XCTAssertTrue(endAll.waitForExistence(timeout: 5))
    }
}

private extension XCUIElement {
    func waitForHittable(timeout: TimeInterval) -> Bool {
        let predicate = NSPredicate(format: "exists == true AND hittable == true")
        return XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: predicate, object: self)], timeout: timeout) == .completed
    }
}
