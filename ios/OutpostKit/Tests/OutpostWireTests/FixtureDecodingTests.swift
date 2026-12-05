import Foundation
import Testing
@testable import OutpostWire

func fixture(_ name: String) throws -> Data {
    let url = try #require(Bundle.module.url(forResource: name, withExtension: nil, subdirectory: "Fixtures"),
                           "missing fixture \(name): run ios/scripts/sync-fixtures.py")
    return try Data(contentsOf: url)
}

/// One recorded exchange: a call with its params and result or error, or a notification.
struct Recorded {
    var method: String
    var params: Data?
    var result: Data?
    var isError = false
    var isNotification = false
}

enum Golden {
    /// The golden file is blocks of `== method (label)` then `-> params`, `<- result | error …`,
    /// or `== notification name` then `event …` lines. `<n>` stands for a run-dependent count, and
    /// for a revision, which is a string on the wire (internal/e2e/golden_test.go normalises both).
    static func parse(_ text: String) -> [Recorded] {
        var out: [Recorded] = []
        var current: Recorded?
        func json(_ s: Substring) -> Data {
            Data(s.replacingOccurrences(of: "\"revision\":<n>", with: "\"revision\":\"r\"")
                .replacingOccurrences(of: "<n>", with: "0").utf8)
        }
        for line in text.split(separator: "\n") {
            if line.hasPrefix("== notification ") {
                if let current { out.append(current) }
                current = nil
                let name = line.dropFirst("== notification ".count).split(separator: " ").first.map(String.init) ?? ""
                current = Recorded(method: name, isNotification: true)
            } else if line.hasPrefix("== ") {
                if let current { out.append(current) }
                current = Recorded(method: String(line.dropFirst(3).split(separator: " ").first ?? ""))
            } else if line.hasPrefix("-> ") {
                current?.params = json(line.dropFirst(3))
            } else if line.hasPrefix("<- error ") {
                current?.result = json(line.dropFirst(9))
                current?.isError = true
            } else if line.hasPrefix("<- ") {
                current?.result = json(line.dropFirst(3))
            } else if line.hasPrefix("event ") {
                // One event per line; on the wire they arrive wrapped in a batch.
                let event = String(decoding: json(line.dropFirst(6)), as: UTF8.self)
                out.append(Recorded(method: "event", params: Data(event.utf8), isNotification: true))
            }
        }
        if let current { out.append(current) }
        return out
    }
}

enum Capture {
    struct File: Decodable {
        let log: [Entry]
    }

    struct Entry: Decodable {
        let dir: String
        let method: String?
        let params: JSONValue?
        let result: JSONValue?
        let error: JSONValue?
    }

    static func load(_ name: String) throws -> [Recorded] {
        let file = try JSONDecoder().decode(File.self, from: fixture(name))
        let encoder = JSONEncoder()
        return try file.log.compactMap { entry in
            guard let method = entry.method else { return nil }
            switch entry.dir {
            case "call":
                return Recorded(method: method, params: try entry.params.map(encoder.encode),
                                result: try (entry.error ?? entry.result).map(encoder.encode), isError: entry.error != nil)
            case "notify":
                return Recorded(method: method, params: try entry.params.map(encoder.encode), isNotification: true)
            default:
                return nil
            }
        }
    }
}

struct WireError: Decodable {
    let code: Int
    let message: String
}

/// Decodes each recorded exchange with the generated type for its method, and returns what failed.
func decodeAll(_ records: [Recorded]) -> (decoded: Int, failures: [String], unknown: Set<String>) {
    var decoded = 0
    var failures: [String] = []
    var unknown: Set<String> = []
    for r in records {
        do {
            if r.method == "event" {
                _ = try JSONDecoder().decode(SessionEvent.self, from: r.params ?? Data())
            } else if r.isNotification {
                guard let codec = HostNotifications.codecs[r.method] else { unknown.insert(r.method); continue }
                if let params = r.params { try codec.decodeParams(params) }
            } else {
                guard let codec = HostMethods.codecs[r.method] else { unknown.insert(r.method); continue }
                // A refused call may have been sent invalid on purpose.
                if let params = r.params, params != Data("null".utf8), !r.isError { try codec.decodeParams(params) }
                if let result = r.result {
                    if r.isError { _ = try JSONDecoder().decode(WireError.self, from: result) } else { try codec.decodeResult(result) }
                }
            }
            decoded += 1
        } catch {
            failures.append("\(r.method): \(error)")
        }
    }
    return (decoded, failures, unknown)
}

struct FixtureDecodingTests {
    @Test func namedAgentFavoriteRoundTrips() throws {
        let old = Data(#"{"job":"Reports","iconUrl":"","revision":"r"}"#.utf8)
        var profile = try JSONDecoder().decode(SessionAgent.self, from: old)
        #expect(profile.favoritedAt == nil && profile.favoriteCleared == nil)
        profile.favoritedAt = "2026-12-05T14:18:00.123Z"
        let starred = try JSONEncoder().encode(profile)
        #expect(try JSONDecoder().decode(SessionAgent.self, from: starred) == profile)
        profile.favoritedAt = nil
        profile.favoriteCleared = true
        let cleared = try JSONEncoder().encode(profile)
        #expect(try JSONDecoder().decode(SessionAgent.self, from: cleared) == profile)
    }

    @Test func everyGoldenExchangeDecodes() throws {
        let records = Golden.parse(String(decoding: try fixture("wire.golden"), as: UTF8.self))
        #expect(records.count > 40)
        let (decoded, failures, unknown) = decodeAll(records)
        #expect(failures.isEmpty, "\(failures.joined(separator: "\n"))")
        #expect(unknown.isEmpty, "not in the catalogue: \(unknown.sorted())")
        #expect(decoded == records.count)
    }

    @Test(arguments: ["outpost-contract-capture-1.json", "outpost-contract-capture-2.json", "outpost-contract-capture-3.json"])
    func everyCapturedExchangeDecodes(_ name: String) throws {
        let records = try Capture.load(name)
        #expect(!records.isEmpty)
        let (_, failures, unknown) = decodeAll(records)
        #expect(failures.isEmpty, "\(failures.joined(separator: "\n"))")
        #expect(unknown.isEmpty, "not in the catalogue: \(unknown.sorted())")
    }

    @Test func everyCallableMethodHasACodec() {
        #expect(HostMethods.codecs.count >= 70)
        #expect(HostMethods.codecs["session.subscribe"] != nil)
        #expect(HostNotifications.codecs["session.events"] != nil)
    }

    @Test func unknownEnumValuesAreKept() throws {
        let mode = try JSONDecoder().decode([SessionSubscribeResultMode].self, from: Data(#"["replay","rewind"]"#.utf8))
        #expect(mode == [.replay, .unknown("rewind")])
        #expect(try JSONEncoder().encode(mode) == Data(#"["replay","rewind"]"#.utf8))
    }
}
