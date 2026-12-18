import XCTest

/// Drives the app in demo mode the way a person would: the attempts sheet between its three heights, a row and back, the search, the "Let in" choice while the sheet
/// rests, and the confirmations. Run with the Knockie scheme on a simulator (`xcodebuild test`).
@MainActor
final class AttemptsSheetUITests: XCTestCase {
    private var app: XCUIApplication!

    override func setUp() async throws {
        continueAfterFailure = false
        app = XCUIApplication()
    }

    private func launch(_ scenario: String, appearance: String = "light") {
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

    private func drag(fromY: CGFloat, toY: CGFloat) {
        let start = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: fromY))
        start.press(forDuration: 0.1, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: toY)))
    }

    /// The title of the attempts sheet, wherever the sheet is.
    private var attemptsTitle: XCUIElement { app.staticTexts["Attempts"].firstMatch }
    private var filter: XCUIElement { app.segmentedControls.firstMatch }

    func testTheSheetRestsPullsUpToMediumAndLargeAndComesBack() throws {
        launch("one")
        // At rest: the sheet shows its title, not its list, and the screen behind stays usable.
        XCTAssertTrue(attemptsTitle.waitForExistence(timeout: 5))
        XCTAssertFalse(filter.exists)
        XCTAssertTrue(app.buttons["Let In"].firstMatch.isHittable)
        shoot("sheet-rest")

        drag(fromY: 0.945, toY: 0.55)
        XCTAssertTrue(filter.waitForExistence(timeout: 5), "pulled up to the middle")
        shoot("sheet-medium")

        drag(fromY: 0.55, toY: 0.12)
        XCTAssertTrue(app.staticTexts["Today"].waitForExistence(timeout: 5), "pulled up to the top shows the days")
        shoot("sheet-large")

        // And down again, in two steps (large, middle, rest).
        drag(fromY: 0.12, toY: 0.6)
        drag(fromY: 0.55, toY: 0.97)
        XCTAssertTrue(app.buttons["Let In"].firstMatch.waitForHittable(timeout: 5))
        XCTAssertFalse(filter.exists)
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

    func testSearchWorksWithTheKeyboardAndTheSheetSurvivesIt() throws {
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

    func testLetInFromTheHeroWhileTheSheetRestsAndTheKnockIsGone() throws {
        launch("scope")
        let hero = app.buttons["Let In"].firstMatch
        XCTAssertTrue(hero.waitForHittable(timeout: 5))
        hero.tap()
        // The choice of scope and duration, over the resting sheet.
        let everything = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "Everything")).firstMatch
        XCTAssertTrue(everything.waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Grafana"].exists)
        shoot("let-in-choice")
        everything.tap()
        let letIns = app.buttons.matching(identifier: "Let In")
        // The button of the sheet in front, not the hero's behind it.
        letIns.allElementsBoundByIndex.last { $0.isHittable }?.tap()
        XCTAssertTrue(app.staticTexts["Nobody is knocking"].waitForExistence(timeout: 10), "the knock was answered")
        XCTAssertTrue(attemptsTitle.exists, "the sheet is still there")
        // A second time, cancelled: nothing changes and nothing is stuck.
    }

    func testTheLastRowScrollsClearOfTheRestingSheet() throws {
        launch("sessions")
        let last = app.staticTexts["Everything · 6d left"].firstMatch
        XCTAssertTrue(last.waitForExistence(timeout: 5))
        for _ in 0..<3 { app.swipeUp() }
        XCTAssertTrue(attemptsTitle.exists)
        // The pill is about 20 points taller than its title on each side; the row must end above where the pill begins.
        XCTAssertLessThan(last.frame.maxY, attemptsTitle.frame.minY - 12)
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
        XCTAssertLessThan(lastRow.frame.maxY, attemptsTitle.frame.minY - 12)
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
        XCTAssertTrue(app.staticTexts["This browser is no longer in"].waitForExistence(timeout: 10))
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
    /// Whether this element and the one it is compared with do not overlap vertically: this one ends above where the other begins.
    func ends(above other: XCUIElement, by gap: CGFloat) -> Bool { frame.maxY <= other.frame.minY - gap }

    func waitForHittable(timeout: TimeInterval) -> Bool {
        let predicate = NSPredicate(format: "exists == true AND hittable == true")
        return XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: predicate, object: self)], timeout: timeout) == .completed
    }
}
