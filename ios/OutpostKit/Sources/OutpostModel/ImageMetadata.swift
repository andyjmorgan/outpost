import Foundation
import ImageIO

/// Photos carry GPS and camera details that have no business reaching a machine.
public enum ImageMetadata {
    /// The image re-encoded in its own format with only its orientation kept; nil when ImageIO can't.
    public static func stripped(_ data: Data, typeIdentifier: String) -> Data? {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil), CGImageSourceGetCount(source) == 1,
              let image = CGImageSourceCreateImageAtIndex(source, 0, nil) else { return nil }
        let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any]
        let out = NSMutableData()
        guard let destination = CGImageDestinationCreateWithData(out, typeIdentifier as CFString, 1, nil) else { return nil }
        var keep: [CFString: Any] = [kCGImageDestinationLossyCompressionQuality: 0.92]
        if let orientation = properties?[kCGImagePropertyOrientation] { keep[kCGImagePropertyOrientation] = orientation }
        CGImageDestinationAddImage(destination, image, keep as CFDictionary)
        guard CGImageDestinationFinalize(destination) else { return nil }
        return out as Data
    }
}
