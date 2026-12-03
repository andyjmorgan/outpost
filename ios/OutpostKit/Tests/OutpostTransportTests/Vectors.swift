import Foundation
import Testing
@testable import OutpostTransport

/// From the spec note "Outpost iOS - Transport - Test vectors", generated with flynn/noise v1.1.0.
enum Vectors {
    static let clientStaticPrivate = hex("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f")
    static let clientStaticPublic = hex("8f40c5adb68f25624ae5b214ea767a6ec94d829d3d7b5e1ad1ba6f3e2138285f")
    static let hostStaticPrivate = hex("202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f")
    static let hostStaticPublic = hex("358072d6365880d1aeea329adf9121383851ed21a28e3b75e965d0d2cd166254")
    static let clientEphemeralPrivate = hex("404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f")
    static let clientEphemeralPublic = hex("79a631eede1bf9c98f12032cdeadd0e7a079398fc786b88cc846ec89af85a51a")
    static let hostEphemeralPrivate = hex("606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f")
    static let hostEphemeralPublic = hex("675dd574ed7789310b3d2e7681f3790b466c773b1521fecf36577958371ea52f")
    static let hostId = "dev-00000000-0000-4000-8000-000000000001"
    static let clientId = "eedd883da0a9451593dc0a38e583fb77"
    static let keyNonce = "7t2IPaCpRRWT3Ao45YP7dw-ifbvtIJwgQE4HXmjE8Mk"

    static let request = Data(#"{"jsonrpc":"2.0","id":"host.info:00000000-0000-4000-8000-000000000000","method":"host.info"}"#.utf8)
    static let response = Data(#"{"jsonrpc":"2.0","id":"host.info:00000000-0000-4000-8000-000000000000","result":{"hostId":"dev-00000000-0000-4000-8000-000000000001"}}"#.utf8)

    struct Pattern: Sendable, CustomTestStringConvertible {
        let pattern: NoisePattern
        let prologue: Data
        let message1: Data
        let message2: Data
        let intermediates: [String: Data]
        let handshakeHash: Data
        let k1: Data
        let k2: Data
        let clientRecords: [Data]
        let hostRecord: Data

        var testDescription: String { pattern.rawValue }
    }

    static let ik = Pattern(
        pattern: .ik,
        prologue: hex("""
            00096f7574706f73742f310002494b00286465762d30303030303030302d3030\
            30302d343030302d383030302d30303030303030303030303100206565646438\
            383364613061393435313539336463306133386535383366623737
            """),
        message1: hex("""
            79a631eede1bf9c98f12032cdeadd0e7a079398fc786b88cc846ec89af85a51a\
            7e9232488899909b08d1fa72a80e3d522f7bf021397325c4e2fb1e9593dd7da1\
            a7eb2f0c0d08887c9bb73bc730aead24bd88d31348bf2314614b1e52b63259ed
            """),
        message2: hex("""
            675dd574ed7789310b3d2e7681f3790b466c773b1521fecf36577958371ea52f\
            c3a8187b5293182441a68305ecf4fdbb
            """),
        intermediates: [
            "h after pre-messages": hex("c0f317967bd5affff450b91f21d8043a6e17acd82cdf0100b8f9b9e4fdaa06c9"),
            "ck after es": hex("db391020fd821d512d1d814a1d82f6732d2be207a765a41ca2d9733ede161b28"),
            "k after es": hex("8a2f9cc00410b41aa3b38bf1069a21979833581300799f476799d07cbbcf491c"),
            "encrypted s": hex("7e9232488899909b08d1fa72a80e3d522f7bf021397325c4e2fb1e9593dd7da1a7eb2f0c0d08887c9bb73bc730aead24"),
            "ck after ss": hex("c6da09aea96ce00fb34a5be40e3047e02f24abf19b8fb90a422972676080d0bd"),
            "k after ss": hex("de7c095676727322dc1e19ecc15fb458a5a5444f5a172dbf5001e9b2f6fb9fdc"),
            "h after msg1": hex("2157ae54bd3eb04cc79349b7606b32e96df28fd1fa9be96d074e05eb0fd0849b"),
            "ck after ee": hex("b667cf9559f1c01732a08279d95833d1010463763fd3063f8dcb3cde063256eb"),
            "ck after se": hex("f748654170c0cb20b3e4b71a7c9cc69d079825ad34366a9d9124571910a5c1f0"),
            "k after se": hex("91411c745be5e1d16e2086ed80f15aafc617f8aa2dee8bfd5217ddb370328e52"),
        ],
        handshakeHash: hex("19ebf39964f29b443a532be3265f9808250259bb7dde25facfef7ba2bc874fd9"),
        k1: hex("5fc4eaf1ab1e3f58d6c6c197bdb5ee84f26cd33f0c313dd72a8c6ecbeb12caa7"),
        k2: hex("45ed05c4069cb0d7ec7bde339ca0c5340b33eeeaba4154cefa12d20d1e4f82c1"),
        clientRecords: [
            hex("""
                d30384aa875b69d9a3b45c0364f900efed8d3500020a5575cb03a10a4dee784f\
                bf43ac0bcd8a1ad15e9dce79cb5c665baaca44bf97b40ee74677e31c7e24cafa\
                e8a40c56243b9ce4b14716ea875fdf748969d23587a1bddf61b7ee6888ac570d\
                75302d1511e02abb91357a8329d32b102d
                """),
            hex("""
                03d2823295863672f286749c0e24111cdadf21f971e70338d0b7b61f52750041\
                319e58dca5394aba3387e2422113ddd61f6204b461ff00eff1c2396d18
                """),
            hex("""
                b913c09408854ca91f8df16a3bec787347f5d2038edeb8563a8fa44c18c77d62\
                d365aafac1e652f2f9bdcdfdc27a437965627383e21ef2c8636f565c2b83e7bd\
                fb4780a0011e45d35a
                """),
        ],
        hostRecord: hex("""
            844a9df3055628311e44f22a0007b831fae38f68b88b22f04f850db611874d92\
            e4b974c1f2e2663183bfd04e02c629c76bc8bdf87b730ae922dc1a33755f2849\
            49c949f5d48c3df0cb07c29674e74ef70d0f631212352e1b9fa6a2b273f94d4d\
            de9ed9eed6096d2af2b5d32f267d10663117bc7bbcdad8acc35cfa6ebe4c8a94\
            057ea928d6725f4b1051b28abbd03c6bf732bfb4a46453fa26363e
            """)
    )

    static let kk = Pattern(
        pattern: .kk,
        prologue: hex("""
            00096f7574706f73742f3100024b4b00286465762d30303030303030302d3030\
            30302d343030302d383030302d30303030303030303030303100206565646438\
            383364613061393435313539336463306133386535383366623737
            """),
        message1: hex("""
            79a631eede1bf9c98f12032cdeadd0e7a079398fc786b88cc846ec89af85a51a\
            ed24321c88d3a5b88e80fd28a161c567
            """),
        message2: hex("""
            675dd574ed7789310b3d2e7681f3790b466c773b1521fecf36577958371ea52f\
            1af78588864c2958658d1d3e5a21643a
            """),
        intermediates: [
            "h after pre-messages": hex("36ceb242ff3ac9c50c3bf6feb8b4b2bb0fd28a5566e58f93bbd90895ae677d7c"),
            "ck after es": hex("ee28da5ea1881b0f38a02f9096982b48e3be2e731753e1dea6df2ea8c2fcc244"),
            "k after es": hex("029ef0f6528763b2f8497335063fbc139d9ca105f315738dfbc52199b355b817"),
            "ck after ss": hex("def9dd8bfa60cbb3162bfdf8763c33cb21d26fa1b29a8967f84984b96cec4024"),
            "k after ss": hex("ddf86211d2f11453d12fd04a8d6a7ab689dfc94ed7226d3f86e26ec849eb997d"),
            "h after msg1": hex("1c7fc4df8f90529f2f332f15acd9792224830478a41d02664c502de679352c3b"),
            "ck after ee": hex("df19aee281e4a8fec0697bade5acf1383c75c1e1310cc618b871426ae4b5d6b5"),
            "ck after se": hex("bf1dd7c3f3d89955f19cda1f9d7b27b7e1ca706781d3aa368c60b653f30fd0bd"),
            "k after se": hex("d7bf1e98b951219f82df00b6f9e557da0057d5c78d027cd1270fce2b201759ee"),
        ],
        handshakeHash: hex("c9f6e45cd2359570935af654413d914df010ef610de1ca309b12fdce886507d1"),
        k1: hex("da5367fc209caac1f12982fc9e5e47d082fd68a1b6811ee10932b045dfea4362"),
        k2: hex("1a07dae2df2e030d7cddf9a5f16bf8dc17c12716678841770da0ac621449555a"),
        clientRecords: [
            hex("""
                3fc3fd81403dec3f2a9362122a76b7adb8bb85f66813c0ed1ab8ae0d85cc2f65\
                92fc6c9086b6d9a7489523c472c8a42175654a2694b90f1a013de3874e26ddda\
                fc6d6cd0f200b1f2268a65cda1aea9da035306dbd04dc325b2cbba3e3487cb29\
                19cb12fed7a9231a72de527f120462ec2f
                """),
            hex("""
                f9d110b35f99884920036903167e2465f59a087e8ec359607f7eef8c3abb0f77\
                456938217a3bd70c99c7c43c5a4fc9c3deef4d0aa311508c744bb7d1a7
                """),
            hex("""
                95812d8f4e31cd72c8801587b4afb12142111c3a2f48096abe95a46ed27fcf65\
                be2dabb19b9f6aab112d411fd7dd2ecdd5d126ac4aaebd36c9d67f08b0c79719\
                42b0b3722563e27535
                """),
        ],
        hostRecord: hex("""
            6cefddc3bf8c036f8fcf599bcaa0b40570a0093524950cd5566abb0ae825e493\
            acdc17a0601cf646a4927c565793ee35ad8bc85e9b4fabd465c48fc5d43180fe\
            a5eb1ca7aa4a53ae9fccc3ff6a1c184b488cada5a6480c9cf4e701011a24f9c2\
            ab7a8bfbe342494092b5ec66237fdca2236ff1be37ff241c5f5b9ba6e3c68007\
            b93ea15717ceb809d7f6e16d9ca22a781199c81da58274489cd49a
            """)
    )

    static let all = [ik, kk]

    static func hex(_ s: String) -> Data {
        Data(hex: s)!
    }
}
