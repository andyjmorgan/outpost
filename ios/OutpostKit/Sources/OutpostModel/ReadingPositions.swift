import Foundation
import OutpostTransport

/// Where the person was in each conversation, kept on this device per account, machine and session.
/// A port of web/src/session/readingPosition.ts.
public struct ReadingPosition: Codable, Equatable, Sendable {
    public struct Anchor: Codable, Equatable, Sendable {
        public var id: String
        public var ordinal: Int
        public init(id: String, ordinal: Int) {
            self.id = id
            self.ordinal = ordinal
        }
    }

    public struct Seen: Codable, Equatable, Sendable {
        public var id: String
        public var ordinal: Int
        public var stamp: String
        public var complete: Bool
        public init(id: String, ordinal: Int, stamp: String, complete: Bool) {
            self.id = id
            self.ordinal = ordinal
            self.stamp = stamp
            self.complete = complete
        }
    }

    public var anchor: Anchor
    public var seen: Seen?
    public var following: Bool
    public var at: Date

    public init(anchor: Anchor, seen: Seen?, following: Bool, at: Date = .now) {
        self.anchor = anchor
        self.seen = seen
        self.following = following
        self.at = at
    }
}

public enum Reading {
    /// Ids survive streaming; a small fingerprint also notices a reply growing while away.
    public static func stamp(_ item: SessionItem) -> String {
        let encoder = JSONEncoder()
        encoder.outputFormatting = .sortedKeys
        let data = (try? encoder.encode([JSONValue.string(item.status.rawValue), item.body])) ?? Data()
        var hash: UInt32 = 2166136261
        for byte in data { hash = (hash ^ UInt32(byte)) &* 16777619 }
        return String(hash, radix: 36)
    }

    /// The last item of a block on screen. It counts as read through only when its foot is in view and it has stopped changing.
    public static func seen(_ item: SessionItem, footInView: Bool) -> ReadingPosition.Seen {
        ReadingPosition.Seen(id: item.id, ordinal: item.ordinal, stamp: stamp(item),
                             complete: footInView && item.status != .running && item.body["streaming"] != .bool(true))
    }

    /// Rereading history moves the anchor, but never moves the seen boundary backwards.
    public static func farther(_ previous: ReadingPosition.Seen?, _ next: ReadingPosition.Seen?) -> ReadingPosition.Seen? {
        guard let next else { return previous }
        if let previous, previous.ordinal > next.ordinal { return previous }
        if let previous, previous.id == next.id, previous.stamp == next.stamp, previous.complete { return previous }
        return next
    }

    /// Where the unseen part starts. A partially seen or changed reply starts it at that reply.
    public static func unseenOrdinal(_ items: [SessionItem], seen: ReadingPosition.Seen?) -> Double? {
        guard let seen else { return nil }
        let item = items.first { $0.id == seen.id }
        let ordinal = Double(item?.ordinal ?? seen.ordinal)
        return seen.complete && (item.map { stamp($0) == seen.stamp } ?? true) ? ordinal + 0.5 : ordinal
    }
}

/// Kept in UserDefaults, the 200 most recent.
@MainActor
public final class ReadingPositions {
    public static let shared = ReadingPositions()
    private static let key = "outpost.readingPositions.v1"
    private let defaults: UserDefaults
    private var all: [String: ReadingPosition]

    public init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        all = defaults.data(forKey: Self.key).flatMap { try? JSONDecoder().decode([String: ReadingPosition].self, from: $0) } ?? [:]
    }

    public static func key(account: String, host: String, session: String) -> String {
        [account, host, session].joined(separator: "\n")
    }

    public subscript(key: String) -> ReadingPosition? { all[key] }

    public func save(_ position: ReadingPosition, for key: String) {
        var next = position
        next.seen = Reading.farther(all[key]?.seen, position.seen)
        all[key] = next
        if all.count > 200 {
            all = Dictionary(uniqueKeysWithValues: all.sorted { $0.value.at > $1.value.at }.prefix(200).map { ($0.key, $0.value) })
        }
        if let data = try? JSONEncoder().encode(all) { defaults.set(data, forKey: Self.key) }
    }

    public func forget() {
        all = [:]
        defaults.removeObject(forKey: Self.key)
    }
}
