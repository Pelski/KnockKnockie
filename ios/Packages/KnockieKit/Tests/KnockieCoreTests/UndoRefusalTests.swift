import Foundation
import Testing
@testable import KnockieCore

@MainActor
struct UndoRefusalTests {
    private func refused(approve: Bool = true) async -> (World, KnockRequest) {
        let world = await World.paired(approve: approve)
        let request = world.server.knock(ip: "198.51.100.7")
        await world.model.refresh()
        return (world, request)
    }

    @Test func refusingOffersToTakeItBack() async {
        let (world, request) = await refused()
        await world.model.deny(world.model.pending[0])
        #expect(world.model.refusalOffer?.request.id == request.id)
        #expect(world.model.canTakeBack(request.id))
        #expect(world.model.blocked.map(\.requestID) == [request.id])
        #expect(world.model.entries.first?.refusalStatus() != nil)
    }

    @Test func lettingInDoesNotOfferAnything() async {
        let (world, _) = await refused()
        await world.model.approve(world.model.pending[0], for: .hour)
        #expect(world.model.refusalOffer == nil && world.model.blocked.isEmpty)
    }

    @Test func takingBackLiftsTheBlockSignedAndWithoutPresence() async {
        let (world, request) = await refused()
        await world.model.deny(world.model.pending[0])
        world.presence.answer = false
        await world.model.takeBack(requestID: request.id)
        #expect(world.presence.asked.isEmpty)
        #expect(world.server.undos == [request.id])
        #expect(world.server.blocks.isEmpty && world.model.blocked.isEmpty)
        #expect(world.model.refusalOffer == nil)
        #expect(world.model.takeBackFailure == nil)
        // Nothing was let in.
        #expect(world.server.sessions.isEmpty)
        let entry = world.model.entries.first { $0.requestID == request.id }
        #expect(entry?.refusalStatus() == .takenBack(by: "Test Phone", at: entry?.undoneAt))
    }

    @Test func aRefusalFromTheListCanBeTakenBackLater() async {
        let (world, request) = await refused()
        await world.model.deny(world.model.pending[0])
        world.model.clearRefusalOffer()
        // Another reading, as after the app was closed: the challenge comes from the server's list of blocked addresses.
        await world.model.refresh()
        #expect(world.model.canTakeBack(request.id))
        await world.model.takeBack(requestID: request.id)
        #expect(world.server.undos == [request.id])
    }

    @Test func takingBackTwiceSendsOnlyOnce() async {
        let (world, request) = await refused()
        await world.model.deny(world.model.pending[0])
        await world.model.takeBack(requestID: request.id)
        let calls = world.server.calls.count
        await world.model.takeBack(requestID: request.id)
        #expect(world.server.calls.count == calls && world.server.undos == [request.id])
    }

    @Test func aPhoneThatMayOnlyWatchCannotTakeBack() async {
        let (world, request) = await refused()
        await world.model.deny(world.model.pending[0])
        world.server.setApprove(false)
        await world.model.refresh()
        #expect(!world.model.canTakeBack(request.id))
        await world.model.takeBack(requestID: request.id)
        #expect(world.server.undos.isEmpty)
    }

    @Test func aBlockThatRanOutIsNothingToUndoAndTheScreenCatchesUp() async {
        let (world, request) = await refused()
        await world.model.deny(world.model.pending[0])
        world.server.failNext(status: 409, code: "nothing_to_undo", path: "/v1/undo")
        await world.model.takeBack(requestID: request.id)
        #expect(world.model.takeBackFailure == .nothingToUndo)
        #expect(world.model.refusalOffer == nil)
    }

    @Test func aFailureToReachTheServerKeepsTheOffer() async {
        let (world, request) = await refused()
        await world.model.deny(world.model.pending[0])
        world.server.setUnreachable(true)
        await world.model.takeBack(requestID: request.id)
        #expect(world.model.takeBackFailure == .offline)
        #expect(world.model.refusalOffer?.request.id == request.id)
        world.server.setUnreachable(false)
        await world.model.takeBack(requestID: request.id)
        #expect(world.model.takeBackFailure == nil && world.server.undos == [request.id])
    }

    @Test func aWrongSignatureIsRefusedByTheServer() async throws {
        let (world, request) = await refused()
        await world.model.deny(world.model.pending[0])
        let key = try world.keys.key(for: world.model.id)
        let api = KnockAPI(base: world.model.server.address.url, key: key, transport: world.server)
        let wrong = try KnockSigner(key: key).undo(requestID: request.id, challenge: "not-the-challenge")
        await #expect(throws: APIError.self) { _ = try await api.undo(wrong) }
        #expect(world.server.undos.isEmpty)
    }

    @Test func theServerAnswersARepeatedUndoWithTheSameRequest() async throws {
        let (world, request) = await refused()
        await world.model.deny(world.model.pending[0])
        let key = try world.keys.key(for: world.model.id)
        let api = KnockAPI(base: world.model.server.address.url, key: key, transport: world.server)
        let input = try KnockSigner(key: key).undo(requestID: request.id, challenge: request.challenge)
        let first = try await api.undo(input)
        let again = try await api.undo(input)
        #expect(first.undone == true && again.undone == true && world.server.undos == [request.id])
    }

    @Test func theMessageIsThreeLinesWithoutATrailingNewline() {
        #expect(KnockMessage.undo(requestID: "r1", challenge: "c1") == "kk-undo-v1\nr1\nc1")
        #expect(throws: KnockFailure.self) { try KnockSigner(key: try SoftwareKey()).undo(requestID: "r\n1", challenge: "c") }
    }

    @Test func oldServersSendNothingOfItAndTheHistoryStillReads() throws {
        let json = #"{"id":"e1","kind":"denied","host":"a.example.com","app":{"id":"a","name":"A"},"count":1,"at":"2026-01-01T10:00:00Z"}"#
        let entry = try WireCoding.decoder().decode(LogEntry.self, from: Data(json.utf8))
        #expect(entry.refusalStatus() == nil && entry.undoable == nil)
        let state = #"{"serverName":"S","device":{"name":"d","approve":true},"pending":[],"sessions":[],"entries":[]}"#
        #expect(try WireCoding.decoder().decode(ServerState.self, from: Data(state.utf8)).blocked.isEmpty)
    }

    @Test func aRefusalStatusIsBlockedOnlyWhileTheBlockLasts() {
        let now = Date()
        var entry = LogEntry(id: "e", kind: .denied, host: "a", at: now, undoable: true, blockedUntil: now.addingTimeInterval(60))
        #expect(entry.refusalStatus(now: now) == .blocked(until: now.addingTimeInterval(60)))
        #expect(entry.refusalStatus(now: now.addingTimeInterval(61)) == nil)
        entry.undone = true
        #expect(entry.refusalStatus(now: now) == .takenBack(by: nil, at: nil))
    }
}
