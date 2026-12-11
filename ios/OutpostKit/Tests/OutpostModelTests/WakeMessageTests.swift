import Foundation
import Testing
@testable import OutpostModel

struct WakeMessageTests {
    private let notice = "<outpost-notification>\nThis is a wake up call issued by outpost\n</outpost-notification>"

    @Test func preservesCustomAndStandardReminders() {
        for body in [
            "Check the release build and report the result.",
            "Scheduled wake from Outpost. Check the latest assignment and any newer instructions in this chat. Continue only if there is work remaining.",
            "  Keep this indentation.\n\nSee https://example.com/build\n<outpost-notification>quoted text</outpost-notification>\n",
        ] {
            #expect(WakeMessage.parse("\(notice)\n\n\(body)")?.body == body)
        }
    }

    @Test func crlfAndEmptyWakes() {
        let crlf = notice.replacingOccurrences(of: "\n", with: "\r\n")
        #expect(WakeMessage.parse(" \n\(crlf)\r\n\r\nCheck the build.\r\n")?.body == "Check the build.\r\n")
        #expect(WakeMessage.parse(notice)?.body == "")
        #expect(WakeMessage.parse("\(notice)\n\n")?.body == "")
    }

    @Test func leavesOtherTextVisible() {
        for text in [
            "Check the release build.",
            "Please format this: \(notice)\n\nCheck the build.",
            "```\n\(notice)\n\nCheck the build.\n```",
            "<outpost-notification>\nA different notification\n</outpost-notification>\n\nDetails",
            "<outpost-notification>\nThis is a wake up call issued by outpost",
            notice.replacingOccurrences(of: "<outpost-notification>", with: "<outpost-notification source=\"other\">"),
            "\(notice)Not separated from the envelope",
            "\(notice)\nOnly one newline",
        ] {
            #expect(WakeMessage.parse(text) == nil)
        }
    }
}
