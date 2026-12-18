import XCTest

/// The icon picker: seven icons, the one in use ticked, a change only when a row is tapped. iOS confirms a change with a notice of its own, which the test dismisses.
/// The appearance is the simulator's; `KNOCKIE_SCHEME` / /tmp/knockie-dark only name the screenshots.
@MainActor
final class AppIconUITests: XCTestCase {
    private var app: XCUIApplication!
    private var scheme: String { FileManager.default.fileExists(atPath: "/tmp/knockie-dark") ? "dark" : "light" }

    override func setUp() async throws {
        continueAfterFailure = false
        app = XCUIApplication()
        addUIInterruptionMonitor(withDescription: "icon changed") { alert in
            let ok = alert.buttons["OK"]
            if ok.exists { ok.tap(); return true }
            return false
        }
    }

    /// The system keeps the icon between launches: every test starts from the primary one.
    private func launchPicker() {
        app.launchArguments = ["-KnockieDemo", "device", "-KnockieIconPicker", "1", "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launch()
        XCTAssertTrue(app.navigationBars["App Icon"].waitForExistence(timeout: 10))
        if !isTicked("Automatic") {
            row("Automatic").tap()
            app.navigationBars["App Icon"].tap()
            let back = NSPredicate { _, _ in self.isTicked("Automatic") }
            XCTAssertEqual(XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: back, object: nil)], timeout: 10), .completed)
        }
    }

    private func shoot(_ name: String) {
        sleep(1)
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        let directory = URL(fileURLWithPath: "/tmp/knockie-shots/ios/app-icon")
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try? XCUIScreen.main.screenshot().pngRepresentation.write(to: directory.appendingPathComponent("\(name)-\(scheme).png"))
    }

    private func row(_ title: String) -> XCUIElement { app.buttons[title].firstMatch }

    /// Whether the tick is in this row: the one tick on screen lies within the row's frame.
    private func isTicked(_ title: String) -> Bool {
        let ticks = app.images.matching(identifier: "icon-selected")
        return ticks.count == 1 && row(title).frame.contains(CGPoint(x: ticks.firstMatch.frame.midX, y: ticks.firstMatch.frame.midY))
    }

    func testTheListOffersSevenIconsAndTheCurrentOneIsTicked() {
        launchPicker()
        for title in ["Automatic", "Light", "Dark", "Blue", "Graphite", "Indigo", "Orange"] {
            XCTAssertTrue(row(title).exists, title)
        }
        XCTAssertTrue(isTicked("Automatic"))
        XCTAssertFalse(isTicked("Graphite"))
        shoot("picker")
    }

    func testChoosingAnIconTicksItAndAutomaticGoesBack() {
        launchPicker()
        row("Graphite").tap()
        app.navigationBars["App Icon"].tap()  // lets the interruption monitor dismiss the system's notice
        let ticked = NSPredicate { _, _ in self.isTicked("Graphite") }
        XCTAssertEqual(XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: ticked, object: nil)], timeout: 10), .completed)
        XCTAssertFalse(isTicked("Automatic"))
        shoot("picker-graphite")
        row("Automatic").tap()
        app.navigationBars["App Icon"].tap()
        let back = NSPredicate { _, _ in self.isTicked("Automatic") }
        XCTAssertEqual(XCTWaiter().wait(for: [XCTNSPredicateExpectation(predicate: back, object: nil)], timeout: 10), .completed)
    }
}
