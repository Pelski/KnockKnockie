import XCTest

/// Drives the onboarding the way a person does, by swiping and by tapping its one button, and checks the promise of its design: nothing but the content moves
/// between pages. Also that the pairing screen keeps its button where the onboarding has it. Screenshots go to the review directory when it exists.
@MainActor
final class OnboardingUITests: XCTestCase {
    private var app: XCUIApplication!

    private let titles = ["Decide who gets in", "Answer from your phone", "Never miss a knock", "You stay in charge"]
    private let buttons = ["Continue", "Continue", "Turn On Notifications", "Get Started"]

    override func setUp() async throws {
        continueAfterFailure = false
        app = XCUIApplication()
    }

    /// The appearance is the simulator's (set it with `xcrun simctl ui <device> appearance dark|light`); `dark` only names the screenshots.
    private func launch(_ scenario: String, dark: Bool, extra: [String] = []) {
        app.launchArguments = ["-KnockieDemo", scenario, "-AppleLanguages", "(en)", "-AppleLocale", "en_US"] + extra
        app.launch()
    }

    private func shoot(_ name: String) {
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        let directory = URL(fileURLWithPath: "/tmp/knockie-shots/ios/onboarding")
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        if FileManager.default.fileExists(atPath: directory.path) {
            try? XCUIScreen.main.screenshot().pngRepresentation.write(to: directory.appendingPathComponent("\(name).png"))
        }
    }

    private func waitForPage(_ index: Int) {
        XCTAssertTrue(app.staticTexts[titles[index]].waitForExistence(timeout: 5), "page \(index) title")
        // The page has settled once its title is on screen and its button carries its label.
        XCTAssertTrue(app.buttons[buttons[index]].waitForExistence(timeout: 5), "page \(index) button")
        let title = app.staticTexts[titles[index]]
        let settled = NSPredicate { _, _ in title.isHittable && abs(title.frame.midX - self.app.frame.midX) < 2 }
        let expectation = XCTNSPredicateExpectation(predicate: settled, object: nil)
        XCTAssertEqual(XCTWaiter().wait(for: [expectation], timeout: 5), .completed, "page \(index) settled")
    }

    /// The vertical positions that must be identical on every page.
    private func anchors(_ index: Int) -> (title: CGFloat, button: CGFloat, buttonWidth: CGFloat, indicator: CGFloat) {
        (app.staticTexts[titles[index]].frame.minY, app.buttons[buttons[index]].frame.minY, app.buttons[buttons[index]].frame.width, app.pageIndicators.firstMatch.frame.minY)
    }

    private func assertFixedLayout(tapping: Bool, dark: Bool) {
        launch("onboarding", dark: dark)
        let scheme = dark ? "dark" : "light"
        waitForPage(0)
        let first = anchors(0)
        shoot("page0-\(scheme)")
        for index in 1..<titles.count {
            if tapping { app.buttons[buttons[index - 1]].tap() } else { app.swipeLeft() }
            waitForPage(index)
            let now = anchors(index)
            XCTAssertEqual(now.title, first.title, accuracy: 0.5, "title y on page \(index)")
            XCTAssertEqual(now.button, first.button, accuracy: 0.5, "button y on page \(index)")
            XCTAssertEqual(now.buttonWidth, first.buttonWidth, accuracy: 0.5, "button width on page \(index)")
            XCTAssertEqual(now.indicator, first.indicator, accuracy: 0.5, "indicator y on page \(index)")
            XCTAssertEqual(app.pageIndicators.firstMatch.value as? String, "page \(index + 1) of \(titles.count)")
            if tapping { shoot("page\(index)-\(scheme)") }
        }
    }

    func testTappingTheButtonThroughEveryPageKeepsTheLayoutLight() { assertFixedLayout(tapping: true, dark: false) }
    func testTappingTheButtonThroughEveryPageKeepsTheLayoutDark() { assertFixedLayout(tapping: true, dark: true) }
    func testSwipingThroughEveryPageKeepsTheLayout() { assertFixedLayout(tapping: false, dark: false) }

    func testSwipingBackReturnsToThePreviousPage() {
        launch("onboarding", dark: false)
        waitForPage(0)
        app.swipeLeft()
        waitForPage(1)
        app.swipeRight()
        waitForPage(0)
    }

    func testSkipIsOnEveryPageButTheLast() {
        launch("onboarding", dark: false)
        for index in 0..<3 {
            waitForPage(index)
            XCTAssertTrue(app.buttons["Skip"].exists, "Skip on page \(index)")
            app.buttons[buttons[index]].tap()
        }
        waitForPage(3)
        XCTAssertFalse(app.buttons["Skip"].exists && app.buttons["Skip"].isEnabled, "Skip is gone from the last page")
    }

    func testPairingKeepsItsButtonWhereTheOnboardingHasIt() {
        launch("onboarding", dark: false)
        waitForPage(0)
        let onboarding = anchors(0)
        app.terminate()
        launch("pairing", dark: false)
        XCTAssertTrue(app.buttons["Scan Code"].waitForExistence(timeout: 10))
        XCTAssertEqual(app.buttons["Scan Code"].frame.minY, onboarding.button, accuracy: 0.5)
        XCTAssertEqual(app.buttons["Scan Code"].frame.width, onboarding.buttonWidth, accuracy: 0.5)
        XCTAssertEqual(app.staticTexts["Pair with your server"].frame.minY, onboarding.title, accuracy: 0.5)
        shoot("pairing-light")
        app.buttons["Enter Code"].tap()
        XCTAssertTrue(app.navigationBars["Enter Code"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.textFields["Code"].exists)
        XCTAssertFalse(app.buttons["Continue"].isEnabled, "nothing typed yet")
        shoot("enter-code-light")
    }

    /// For the screen recording of one transition: taps the button once and keeps the app up while it is filmed.
    func testOneTransitionForTheRecording() throws {
        guard ProcessInfo.processInfo.environment["KNOCKIE_RECORDING"] != nil || FileManager.default.fileExists(atPath: "/tmp/knockie-recording") else {
            throw XCTSkip("Only runs while a recording is being made")
        }
        launch("onboarding", dark: false)
        waitForPage(0)
        sleep(1)
        app.buttons["Continue"].tap()
        waitForPage(1)
        sleep(1)
        app.swipeLeft()
        waitForPage(2)
        sleep(1)
    }
}
