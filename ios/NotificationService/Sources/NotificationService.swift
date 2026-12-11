import Intents
import OutpostPush
import UIKit
import UserNotifications

/// Shows an agent's notification as a message from the agent: its name, and its icon as the
/// picture with Outpost's icon as a badge (a communication notification). The relay sends the
/// sender only to owners who turned on "Agent icons in notifications"; any other push, and any
/// failure here, is delivered exactly as it arrived.
final class NotificationService: UNNotificationServiceExtension {
    private let lock = NSLock()
    private var deliver: ((UNNotificationContent) -> Void)?
    private var original: UNNotificationContent?
    private var work: Task<Void, Never>?

    override func didReceive(_ request: UNNotificationRequest,
                             withContentHandler contentHandler: @escaping (UNNotificationContent) -> Void) {
        let content = request.content
        lock.withLock {
            deliver = contentHandler
            original = content
        }
        work = Task {
            let presentation = await PushIcon.presentation(for: content.userInfo, fetch: { try await PushIcon.download($0) })
            let shown = await Self.content(for: presentation, original: content)
            self.finish(shown)
        }
    }

    override func serviceExtensionTimeWillExpire() {
        work?.cancel()
        if let original = lock.withLock({ original }) {
            finish(original)
        }
    }

    /// Hands the system one notification, once.
    private func finish(_ content: UNNotificationContent) {
        let handler: ((UNNotificationContent) -> Void)? = lock.withLock {
            defer { deliver = nil }
            return deliver
        }
        handler?(content)
    }

    static func content(for presentation: PushPresentation, original: UNNotificationContent) async -> UNNotificationContent {
        guard case let .message(sender, image) = presentation,
              let picture = image.map({ INImage(imageData: $0) }) ?? genericPicture() else { return original }
        let person = INPerson(personHandle: INPersonHandle(value: sender.conversation, type: .unknown),
                              nameComponents: nil, displayName: sender.name, image: picture,
                              contactIdentifier: nil, customIdentifier: sender.conversation)
        let intent = INSendMessageIntent(recipients: nil, outgoingMessageType: .outgoingMessageText, content: original.body,
                                         speakableGroupName: nil, conversationIdentifier: sender.conversation,
                                         serviceName: nil, sender: person, attachments: nil)
        intent.setImage(picture, forParameterNamed: \.sender)
        let interaction = INInteraction(intent: intent, response: nil)
        interaction.direction = .incoming
        do {
            try await interaction.donate()
            return try original.updating(from: intent)
        } catch {
            return original
        }
    }

    /// Outpost's mark, for a session that is not a named agent.
    static func genericPicture() -> INImage? {
        guard let mark = UIImage(named: "GenericSender", in: Bundle(for: NotificationService.self),
                                 compatibleWith: UITraitCollection(userInterfaceStyle: .light)),
              mark.size.width > 0, mark.size.height > 0 else { return nil }
        let side = CGFloat(PushIcon.maxPixels)
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        let png = UIGraphicsImageRenderer(size: CGSize(width: side, height: side), format: format).pngData { _ in
            let k = min(side / mark.size.width, side / mark.size.height)
            let size = CGSize(width: mark.size.width * k, height: mark.size.height * k)
            mark.draw(in: CGRect(x: (side - size.width) / 2, y: (side - size.height) / 2, width: size.width, height: size.height))
        }
        return INImage(imageData: png)
    }
}
