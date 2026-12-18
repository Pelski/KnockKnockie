import CryptoKit
import Foundation
import Security
import Synchronization

/// A P-256 signing key. Everything the phone sends to a server is signed with one: the pairing proof, every API request, every decision.
/// Behind a protocol so tests use an in-memory key and the device uses the Secure Enclave.
public protocol SigningKey: Sendable {
    /// X9.63 uncompressed point: `0x04 || X || Y`, 65 bytes
    var publicKey: Data { get }
    /// ECDSA over the SHA-256 of `message`, raw `r || s` (64 bytes)
    func sign(_ message: Data) throws -> Data
}

extension SigningKey {
    /// The first 16 lowercase hex characters of the SHA-256 of the public key.
    public var keyID: String {
        SHA256.hash(data: publicKey).prefix(8).map { String(format: "%02x", $0) }.joined()
    }

    /// The public key as it goes on the wire.
    public var publicKeyText: String { Base64URL.encode(publicKey) }

    /// Signs the UTF-8 bytes of `message`; the signature as it goes on the wire.
    public func signature(of message: String) throws -> String {
        Base64URL.encode(try sign(Data(message.utf8)))
    }
}

/// A key held in memory: the simulator's key (kept in the keychain) and tests.
public struct SoftwareKey: SigningKey {
    private let privateKey: P256.Signing.PrivateKey

    public init() {
        privateKey = P256.Signing.PrivateKey()
    }

    public init(rawRepresentation: Data) throws {
        privateKey = try P256.Signing.PrivateKey(rawRepresentation: rawRepresentation)
    }

    public var rawRepresentation: Data { privateKey.rawRepresentation }
    public var publicKey: Data { privateKey.publicKey.x963Representation }

    public func sign(_ message: Data) throws -> Data {
        try privateKey.signature(for: message).rawRepresentation
    }
}

/// A key that lives in the Secure Enclave; the app keeps only its opaque blob.
public struct EnclaveKey: SigningKey {
    private let privateKey: SecureEnclave.P256.Signing.PrivateKey

    init(privateKey: SecureEnclave.P256.Signing.PrivateKey) {
        self.privateKey = privateKey
    }

    public var publicKey: Data { privateKey.publicKey.x963Representation }

    public func sign(_ message: Data) throws -> Data {
        try privateKey.signature(for: message).rawRepresentation
    }
}

/// Checks a signature the way the server does (tests, and the fake server).
public enum SignatureCheck {
    public static func verify(_ signature: String, of message: String, publicKey: String) -> Bool {
        guard let key = Base64URL.decode(publicKey).flatMap({ try? P256.Signing.PublicKey(x963Representation: $0) }),
              let raw = Base64URL.decode(signature), raw.count == 64,
              let parsed = try? P256.Signing.ECDSASignature(rawRepresentation: raw) else { return false }
        return key.isValidSignature(parsed, for: Data(message.utf8))
    }
}

/// Why a key is not there.
public enum KeyStoreFailure: Error, Sendable, Equatable {
    /// No key is stored under that id (it was never made, or the keychain lost it)
    case missing
    /// A key is stored but this device cannot use it
    case unusable
    /// This device has no secure hardware and software keys are not allowed in this build
    case noSecureHardware
}

/// Where the keys come from. Every paired server has a key of its own, named by the server's local id. Keys are made only while pairing (`makeKey`);
/// everywhere else a missing key is an error to show, never a reason to make a new one.
public protocol KeyStore: Sendable {
    /// The key of `id`. Throws `KeyStoreFailure.missing` when there is none.
    func key(for id: UUID) throws -> any SigningKey
    /// Makes the key of `id` (pairing only).
    func makeKey(for id: UUID) throws -> any SigningKey
    /// Forgets the key of `id` (unpairing, or a pairing that failed).
    func removeKey(for id: UUID)
}

/// Keys in memory (demo mode, tests).
public final class MemoryKeyStore: KeyStore, Sendable {
    private let keys = Mutex<[UUID: SoftwareKey]>([:])

    public init() {}

    public func key(for id: UUID) throws -> any SigningKey {
        guard let key = keys.withLock({ $0[id] }) else { throw KeyStoreFailure.missing }
        return key
    }

    public func makeKey(for id: UUID) throws -> any SigningKey {
        keys.withLock { keys in
            let key = SoftwareKey()
            keys[id] = key
            return key
        }
    }

    public func removeKey(for id: UUID) {
        keys.withLock { _ = $0.removeValue(forKey: id) }
    }
}

/// The device's keys: one per server, in the Secure Enclave. Software keys exist only where `allowsSoftware` says so (the simulator, which has no enclave);
/// on a device without an enclave pairing fails instead of quietly weakening the key. Stored in the keychain, readable after the first unlock (so a
/// notification action can sign in the background), never synchronised or backed up. A key that cannot be loaded is reported, never replaced.
public final class KeychainKeyStore: KeyStore, Sendable {
    public struct Failure: Error, Sendable, Equatable {
        public var status: OSStatus
    }

    /// Software keys are for the simulator only.
    public static var simulatorOnlySoftware: Bool {
        #if targetEnvironment(simulator)
        true
        #else
        false
        #endif
    }

    private let service: String
    private let useEnclave: Bool
    private let allowsSoftware: Bool
    private let cache = Mutex<[UUID: any SigningKey]>([:])

    /// - Parameters:
    ///   - service: the keychain service the keys are filed under
    ///   - useEnclave: whether keys are made in the Secure Enclave
    ///   - allowsSoftware: whether a software key may be made (and used) when there is no enclave
    public init(service: String = "media.togi.knockknockie.device-key", useEnclave: Bool = SecureEnclave.isAvailable,
                allowsSoftware: Bool = KeychainKeyStore.simulatorOnlySoftware) {
        self.service = service
        self.useEnclave = useEnclave
        self.allowsSoftware = allowsSoftware
    }

    public func key(for id: UUID) throws -> any SigningKey {
        if let key = cache.withLock({ $0[id] }) { return key }
        guard let key = try load(id) else { throw KeyStoreFailure.missing }
        cache.withLock { $0[id] = key }
        return key
    }

    public func makeKey(for id: UUID) throws -> any SigningKey {
        let key = try create(id)
        cache.withLock { $0[id] = key }
        return key
    }

    public func removeKey(for id: UUID) {
        cache.withLock { _ = $0.removeValue(forKey: id) }
        SecItemDelete(query(id) as CFDictionary)
    }

    private func query(_ id: UUID) -> [CFString: Any] {
        [kSecClass: kSecClassGenericPassword, kSecAttrService: service, kSecAttrAccount: id.uuidString]
    }

    private func load(_ id: UUID) throws -> (any SigningKey)? {
        var request = query(id)
        request[kSecReturnData] = true
        request[kSecMatchLimit] = kSecMatchLimitOne
        var item: CFTypeRef?
        let status = SecItemCopyMatching(request as CFDictionary, &item)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess, let data = item as? Data else { throw Failure(status: status) }
        if useEnclave, let key = try? SecureEnclave.P256.Signing.PrivateKey(dataRepresentation: data) { return EnclaveKey(privateKey: key) }
        if !useEnclave, allowsSoftware, let key = try? SoftwareKey(rawRepresentation: data) { return key }
        // A blob this device cannot use (restored from another one, or made by a build with other rules). It stays where it is: the person sees that the key
        // is gone and pairs again, and a stored fingerprint never quietly stops matching.
        throw KeyStoreFailure.unusable
    }

    private func create(_ id: UUID) throws -> any SigningKey {
        let key: any SigningKey
        let blob: Data
        if useEnclave {
            var error: Unmanaged<CFError>?
            guard let access = SecAccessControlCreateWithFlags(nil, kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly, .privateKeyUsage, &error) else {
                throw error?.takeRetainedValue() ?? Failure(status: errSecParam)
            }
            let made = try SecureEnclave.P256.Signing.PrivateKey(accessControl: access)
            key = EnclaveKey(privateKey: made)
            blob = made.dataRepresentation
        } else if allowsSoftware {
            let made = SoftwareKey()
            key = made
            blob = made.rawRepresentation
        } else {
            throw KeyStoreFailure.noSecureHardware
        }
        let attributes: [CFString: Any] = [kSecValueData: blob, kSecAttrAccessible: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly]
        let status = SecItemAdd(query(id).merging(attributes) { _, new in new } as CFDictionary, nil)
        guard status == errSecSuccess else { throw Failure(status: status) }
        return key
    }
}
