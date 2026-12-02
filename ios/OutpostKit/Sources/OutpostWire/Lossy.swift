import Foundation

private struct Lossy<T: Decodable>: Decodable {
    let value: T?

    init(from decoder: Decoder) throws {
        value = try? T(from: decoder)
    }
}

extension KeyedDecodingContainer {
    /// An array that is missing or null is nil; an element that fails to decode is dropped, so one
    /// malformed entry from a newer host doesn't lose the rest.
    func decodeLossyArray<T: Decodable>(_ type: T.Type, forKey key: Key) throws -> [T]? {
        guard contains(key), try !decodeNil(forKey: key) else { return nil }
        return try decode([Lossy<T>].self, forKey: key).compactMap(\.value)
    }
}
