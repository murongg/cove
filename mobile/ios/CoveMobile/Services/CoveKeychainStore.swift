import Foundation
import Security
import UIKit

/// Credentials stored securely in the iOS Keychain after pairing with `cove serve`.
public struct PairedHostCredentials: Codable, Equatable, Sendable {
    public var baseURL: String
    public var token: String
    public var deviceID: String
    public var hostName: String

    public init(baseURL: String, token: String, deviceID: String, hostName: String) {
        self.baseURL = baseURL
        self.token = token
        self.deviceID = deviceID
        self.hostName = hostName
    }
}

struct SavedHost: Codable, Identifiable {
    let id: UUID
    var credentials: PairedHostCredentials
    var alias: String = ""
    var name: String { alias.isEmpty ? credentials.hostName : alias }
}

struct SavedHosts: Codable {
    // Most recently selected first, including when that host is unreachable.
    var entries: [SavedHost] = []

    static func decode(_ data: Data) throws -> Self {
        let decoder = JSONDecoder()
        if let hosts = try? decoder.decode(Self.self, from: data) { return hosts }
        let legacy = try decoder.decode(PairedHostCredentials.self, from: data)
        return Self(entries: [SavedHost(id: UUID(), credentials: legacy)])
    }

    mutating func pair(_ credentials: PairedHostCredentials) {
        // Relay hosts share an origin. Match the entire normalized URL.
        var entry = SavedHost(id: UUID(), credentials: credentials)
        if let index = entries.firstIndex(where: { $0.credentials.baseURL == credentials.baseURL }) {
            entry = entries.remove(at: index)
            entry.credentials = credentials
        }
        entries.insert(entry, at: 0)
    }
}

/// Thin Keychain wrapper so paired device bearer tokens are never stored in plaintext UserDefaults.
public enum CoveKeychainStore {
    private static let service = "dev.cove.mobile.host"
    private static let account = "primary-host"

    static func pairingID(stored: String?, vendor: String?) -> String {
        if let stored, !stored.isEmpty { return stored }
        if let vendor, !vendor.isEmpty { return vendor }
        return UUID().uuidString
    }

    @MainActor
    static func clientID() -> String {
        // Keep the identity separate so disconnecting only clears host credentials.
        let key = "pairing-client-id"
        let stored = (try? read(account: key)).flatMap { String(data: $0, encoding: .utf8) }
        let id = pairingID(stored: stored, vendor: UIDevice.current.identifierForVendor?.uuidString)
        if stored == nil {
            // An unavailable Keychain must never overwrite an existing identity.
            SecItemAdd([
                kSecClass as String: kSecClassGenericPassword,
                kSecAttrService as String: service,
                kSecAttrAccount as String: key,
                kSecValueData as String: Data(id.utf8),
                kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
            ] as CFDictionary, nil)
        }
        return id
    }

    private static func read(account: String) throws -> Data? {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne
        ]
        var result: AnyObject?
        let status = SecItemCopyMatching(query as CFDictionary, &result)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess, let data = result as? Data else {
            throw NSError(domain: NSOSStatusErrorDomain, code: Int(status))
        }
        return data
    }

    static func loadHosts() throws -> SavedHosts {
        guard let data = try read(account: account) else { return SavedHosts() }
        return try SavedHosts.decode(data)
    }

    static func saveHosts(_ hosts: SavedHosts) -> Bool {
        guard let data = try? JSONEncoder().encode(hosts) else { return false }
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account
        ]
        let attrs: [String: Any] = [
            kSecValueData as String: data,
            kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        ]
        let status = SecItemUpdate(query as CFDictionary, attrs as CFDictionary)
        if status == errSecItemNotFound {
            var addQuery = query
            addQuery[kSecValueData as String] = data
            addQuery[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
            return SecItemAdd(addQuery as CFDictionary, nil) == errSecSuccess
        }
        return status == errSecSuccess
    }
}
