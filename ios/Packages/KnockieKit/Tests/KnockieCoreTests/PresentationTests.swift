import Foundation
import Testing
@testable import KnockieCore

struct PresentationTests {
    @Test func flagsAndPlaces() {
        #expect(Place.flag(country: "PL") == "🇵🇱")
        #expect(Place.flag(country: "pl") == "🇵🇱")
        #expect(Place.flag(country: "P1") == nil && Place.flag(country: nil) == nil && Place.flag(country: "POL") == nil)
        #expect(Place.line(ip: "198.51.100.7", country: "PL") == "🇵🇱 198.51.100.7")
        #expect(Place.line(ip: "", country: nil) == nil)
        #expect(Place.fingerprint("010687e01558dc21") == "010687e0 1558dc21")
    }

    @Test func entriesGroupByDayNewestFirst() {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "UTC")!
        func entry(_ id: String, _ iso: String) -> LogEntry { LogEntry(id: id, kind: .page, host: "h", at: WireDate.parse(iso)!) }
        let days = LogEntry.grouped([entry("a", "2026-12-13T08:00:00Z"), entry("b", "2026-12-14T09:00:00Z"), entry("c", "2026-12-14T10:00:00Z")], calendar: calendar)
        #expect(days.map { $0.entries.map(\.id) } == [["c", "b"], ["a"]])
    }

    @Test func dotsLightAsManyAsTheDigitAndAreStablePerRequest() {
        let first = CodeDots.lit(code: "0123456789", requestID: "req-1")
        #expect(first.map(\.count) == [0, 1, 2, 3, 4, 5, 6, 7, 8, 9])
        #expect(first.allSatisfy { $0.isSubset(of: Set(0..<9)) })
        #expect(first == CodeDots.lit(code: "0123456789", requestID: "req-1"))
        #expect(first != CodeDots.lit(code: "0123456789", requestID: "req-2"))
        #expect(CodeDots.lit(code: "4x", requestID: "r").map(\.count) == [4, 0])
    }

    @Test func durationsAreTheSpecsNine() {
        #expect(LetInDuration.allCases.map(\.seconds) == [900, 3600, 10800, 28800, 86400, 259_200, 604_800, 1_209_600, 2_592_000])
    }

    @Test func fileStoreRoundTripsAndSurvivesGarbage() throws {
        let url = URL.temporaryDirectory.appending(path: "knockie-test-\(UUID().uuidString)/servers.json")
        defer { try? FileManager.default.removeItem(at: url.deletingLastPathComponent()) }
        let store = FileServerStore(url: url)
        #expect(store.load().isEmpty)
        let server = PairedServer(address: ServerAddress("https://knock.example.com")!, name: "Home", deviceID: "d", keyID: "k", approve: true, deviceName: "Phone",
                                  pairedAt: Date(timeIntervalSince1970: 1_765_740_000))
        store.save([server])
        #expect(store.load() == [server])
        try Data("garbage".utf8).write(to: url)
        #expect(store.load().isEmpty)
    }
}
