import XCTest

/// The name a person gives a browser that is in, as they do it: from its details, in place, kept on this phone. Demo mode keeps names in memory only, so every launch
/// starts with none and nothing here touches the real settings. Run with the Knockie scheme on a simulator (`xcodebuild test`).
@MainActor
final class SessionNameUITests: XCTestCase {
    private var app: XCUIApplication!

    override func setUp() async throws {
        continueAfterFailure = false
        app = XCUIApplication()
    }

    /// Launches with the details of the first browser that is in open (it came to home.example.com, from Firefox on macOS).
    private func launchDetail() {
        app.launchArguments = ["-KnockieDemo", "sessionDetail", "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launch()
        XCTAssertTrue(app.navigationBars["home.example.com"].waitForExistence(timeout: 10))
        XCTAssertTrue(value.waitForExistence(timeout: 5))
    }

    private var value: XCUIElement { app.staticTexts["session.name.value"] }
    private var field: XCUIElement { app.textFields["session.name.field"] }
    private func button(_ name: String) -> XCUIElement { app.buttons["session.name.\(name)"] }

    /// Anything on screen whose label has `text` in it, wherever it sits (a row of the list reads as one element).
    private func anything(_ text: String) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", text)).firstMatch
    }

    private func name(_ text: String) {
        button("edit").tap()
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        field.tap()
        field.typeText(text)
        button("save").tap()
        XCTAssertTrue(value.waitForExistence(timeout: 5))
    }

    func testNamingABrowserShowsTheNameInTheDetailsAndTheListAndKeepsWhereItIsFrom() throws {
        launchDetail()
        XCTAssertEqual(value.label, "Not set")
        XCTAssertTrue(app.staticTexts["Session name"].exists)
        XCTAssertTrue(app.staticTexts["Only on this phone"].exists)

        name("  Laptop Ani  ")
        XCTAssertEqual(value.label, "Laptop Ani", "trimmed")
        XCTAssertFalse(field.exists)
        XCTAssertTrue(app.navigationBars["home.example.com"].exists, "the host stays")
        XCTAssertTrue(app.staticTexts["Address"].exists, "and so do the address and the client")
        let end = app.buttons["End Session"]
        for _ in 0..<4 where !end.isHittable { app.swipeUp() }
        XCTAssertTrue(end.isHittable, "a named session can still be ended")

        app.navigationBars["home.example.com"].buttons.firstMatch.tap()
        let namedRow = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Laptop Ani")).firstMatch
        for _ in 0..<3 where !namedRow.isHittable { app.swipeUp() }
        XCTAssertTrue(namedRow.isHittable, "the list shows the name")
        XCTAssertTrue(anything("home.example.com").exists, "with the host")
        XCTAssertTrue(anything("Firefox").exists, "and the client")
    }

    func testCancelKeepsTheNameAndSavingNothingClearsIt() throws {
        launchDetail()
        name("Desk")

        // Cancel leaves what was there.
        button("edit").tap()
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        field.tap()
        field.typeText(" and more")
        button("cancel").tap()
        XCTAssertEqual(value.label, "Desk")

        // Emptying the field and saving clears it.
        button("edit").tap()
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        field.tap()
        field.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: 20))
        button("save").tap()
        XCTAssertEqual(value.label, "Not set")

        // And the explicit way, offered only while there is a name.
        name("Kitchen")
        button("edit").tap()
        XCTAssertTrue(button("clear").waitForExistence(timeout: 5))
        button("clear").tap()
        XCTAssertEqual(value.label, "Not set")
        button("edit").tap()
        XCTAssertFalse(button("clear").exists)
    }

    func testEveryLaunchOfADemoStartsWithoutNames() throws {
        launchDetail()
        XCTAssertEqual(value.label, "Not set")
        name("Laptop Ani")
        app.terminate()
        launchDetail()
        XCTAssertEqual(value.label, "Not set", "demo mode never keeps names")
    }
}
