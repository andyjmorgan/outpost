import Foundation

public enum RecordLimits {
    public static let maxPlaintextRecord = 49_152
    public static let header = 5
    public static let chunk = maxPlaintextRecord - header
    public static let maxMessage = 33_554_432
    public static let maxPartial = 16
}

/// Splits outgoing messages into record plaintexts: `u32be messageId ‖ flags ‖ data`, flag bit 0 marking the last.
public struct RecordEncoder: Sendable {
    private var nextMessageId: UInt32 = 0
    let chunk: Int

    public init(chunk: Int = RecordLimits.chunk) {
        precondition(chunk > 0 && chunk <= RecordLimits.chunk)
        self.chunk = chunk
    }

    public mutating func records(for message: Data) throws -> [Data] {
        guard !message.isEmpty else { throw TransportError.emptyMessage }
        guard message.count <= RecordLimits.maxMessage else { throw TransportError.messageTooLarge }
        let id = nextMessageId
        nextMessageId &+= 1
        var out = [Data]()
        var offset = message.startIndex
        while offset < message.endIndex {
            let end = min(offset + chunk, message.endIndex)
            var record = Data(capacity: RecordLimits.header + end - offset)
            withUnsafeBytes(of: id.bigEndian) { record.append(contentsOf: $0) }
            record.append(end == message.endIndex ? 0x01 : 0x00)
            record.append(message[offset..<end])
            out.append(record)
            offset = end
        }
        return out
    }
}

/// Reassembles record plaintexts into messages. Records of different messages may interleave.
public struct RecordAssembler: Sendable {
    private var partials: [UInt32: Data] = [:]

    public init() {}

    /// Returns the complete message when this record was its last, otherwise nil.
    public mutating func accept(_ record: Data) throws -> Data? {
        guard record.count > RecordLimits.header else { throw TransportError.protocolError }
        let bytes = [UInt8](record.prefix(RecordLimits.header))
        let id = UInt32(bytes[0]) << 24 | UInt32(bytes[1]) << 16 | UInt32(bytes[2]) << 8 | UInt32(bytes[3])
        let last = bytes[4] & 0x01 != 0
        if partials[id] == nil && partials.count >= RecordLimits.maxPartial { throw TransportError.protocolError }
        var buffer = partials[id] ?? Data()
        buffer.append(record.dropFirst(RecordLimits.header))
        guard buffer.count <= RecordLimits.maxMessage else { throw TransportError.protocolError }
        if last {
            partials[id] = nil
            return buffer
        }
        partials[id] = buffer
        return nil
    }
}
