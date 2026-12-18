import Foundation
import Testing
@testable import KnockieCore

/// The server holds an approval's duration to its shortest and longest session and says what it gave.
@MainActor
struct ApprovalLimitTests {
    @Test func theAnswerCarriesTheDurationTheServerGave() throws {
        let json = #"{"request":{"id":"r1","challenge":"c","code":"47","state":"approved","host":"h","app":{"id":"h","name":"h"},"createdAt":"2026-12-14T10:00:00Z","expiresAt":"2026-12-14T10:02:00Z"},"ttlSeconds":300}"#
        #expect(try WireCoding.decoder().decode(DecisionAnswer.self, from: Data(json.utf8)).ttlSeconds == 300)
        // An older server says nothing.
        let old = #"{"request":{"id":"r1","challenge":"c","code":"47","state":"approved","host":"h","app":{"id":"h","name":"h"},"createdAt":"2026-12-14T10:00:00Z","expiresAt":"2026-12-14T10:02:00Z"}}"#
        #expect(try WireCoding.decoder().decode(DecisionAnswer.self, from: Data(old.utf8)).ttlSeconds == nil)
    }

    @Test func aLongerApprovalThanTheServerAllowsIsSaidAfterwards() async throws {
        let world = await World.paired()
        world.server.setSessionBounds(1800...86400)
        world.server.knock()
        await world.model.refresh()
        await world.model.approve(world.model.pending[0], for: .week)
        let notice = try #require(world.model.approvalNotice)
        #expect(notice.askedSeconds == 604_800 && notice.grantedSeconds == 86400)
        // What was signed is what the person chose; the session lasts what the server gave.
        #expect(world.server.decisions.map(\.ttlSeconds) == [604_800])
        let grant = try #require(world.model.sessions.first?.grants.first)
        #expect(grant.expiresAt.timeIntervalSince(try #require(world.model.sessions.first?.createdAt)) <= 86400 + 1)
        world.model.clearApprovalNotice()
        #expect(world.model.approvalNotice == nil)
    }

    @Test func aShorterApprovalThanTheServerAllowsIsSaidToo() async throws {
        let world = await World.paired()
        world.server.setSessionBounds(1800...86400)
        world.server.knock()
        await world.model.refresh()
        await world.model.approve(world.model.pending[0], for: .quarterHour)
        let notice = try #require(world.model.approvalNotice)
        #expect(notice.askedSeconds == 900 && notice.grantedSeconds == 1800)
    }

    @Test func nothingIsSaidWhenTheServerGaveWhatWasAskedOrDoesNotSay() async {
        let world = await World.paired()
        world.server.setSessionBounds(1800...86400)
        world.server.knock()
        await world.model.refresh()
        await world.model.approve(world.model.pending[0], for: .hour)
        #expect(world.model.approvalNotice == nil)

        // A server that predates the answer: the duration is clamped there, but nobody tells the phone.
        world.server.setSessionBounds(nil)
        world.server.knock(host: "b.example.com", code: "08")
        await world.model.refresh()
        await world.model.approve(world.model.pending[0], for: .week)
        #expect(world.model.approvalNotice == nil)
    }

    @Test func theNextDecisionTakesTheNoticeAway() async {
        let world = await World.paired()
        world.server.setSessionBounds(1800...86400)
        world.server.knock()
        await world.model.refresh()
        await world.model.approve(world.model.pending[0], for: .week)
        #expect(world.model.approvalNotice != nil)
        world.server.knock(host: "b.example.com", code: "08")
        await world.model.refresh()
        await world.model.deny(world.model.pending[0])
        #expect(world.model.approvalNotice == nil)
    }
}
