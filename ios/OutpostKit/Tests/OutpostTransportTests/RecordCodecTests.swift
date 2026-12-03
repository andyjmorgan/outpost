import Foundation
import Testing
@testable import OutpostTransport

struct RecordCodecTests {
    @Test func a120kBMessageIsThreeRecords() throws {
        var encoder = RecordEncoder()
        let records = try encoder.records(for: Data(repeating: 0x61, count: 120_000))
        #expect(records.map(\.count) == [49_152, 49_152, 21_711])
        #expect(records.map { $0[4] } == [0, 0, 1])
        #expect(records.map { $0.prefix(4) }.allSatisfy { $0 == Data([0, 0, 0, 0]) })
    }

    @Test func messageIdsAdvancePerMessage() throws {
        var encoder = RecordEncoder()
        _ = try encoder.records(for: Data("a".utf8))
        let second = try encoder.records(for: Data("b".utf8))
        #expect(second[0].prefix(5) == Data([0, 0, 0, 1, 1]))
    }

    @Test func emptyAndOversizedMessagesAreRefused() {
        var encoder = RecordEncoder()
        #expect(throws: TransportError.emptyMessage) { try encoder.records(for: Data()) }
        #expect(throws: TransportError.messageTooLarge) {
            try encoder.records(for: Data(count: RecordLimits.maxMessage + 1))
        }
    }

    @Test func interleavedMessagesReassemble() throws {
        var a = RecordEncoder(chunk: 3)
        let first = try a.records(for: Data("abcdefg".utf8))
        let second = try a.records(for: Data("hijk".utf8))
        var assembler = RecordAssembler()
        var done = [Data]()
        for record in [first[0], second[0], first[1], second[1], first[2]] {
            if let message = try assembler.accept(record) { done.append(message) }
        }
        #expect(done == [Data("hijk".utf8), Data("abcdefg".utf8)])
    }

    @Test func aRecordWithNoDataIsAProtocolError() {
        var assembler = RecordAssembler()
        #expect(throws: TransportError.protocolError) { try assembler.accept(Data([0, 0, 0, 0, 1])) }
    }

    @Test func aSeventeenthPartialIsAProtocolError() throws {
        var assembler = RecordAssembler()
        for id in 0..<UInt32(16) {
            #expect(try assembler.accept(record(id: id, last: false)) == nil)
        }
        #expect(throws: TransportError.protocolError) { try assembler.accept(record(id: 16, last: false)) }
        #expect(try assembler.accept(record(id: 3, last: true)) == Data("xx".utf8))
    }

    @Test func messageIdWraps() throws {
        var assembler = RecordAssembler()
        #expect(try assembler.accept(record(id: .max, last: true)) == Data("x".utf8))
    }

    private func record(id: UInt32, last: Bool) -> Data {
        var data = Data()
        withUnsafeBytes(of: id.bigEndian) { data.append(contentsOf: $0) }
        data.append(last ? 1 : 0)
        data.append(Data("x".utf8))
        return data
    }
}
