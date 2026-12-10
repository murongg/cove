import Foundation
import Security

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

/// Thin Keychain wrapper so paired device bearer tokens are never stored in plaintext UserDefaults.
public enum CoveKeychainStore {
    private static let service = "dev.cove.mobile.host"
    private static let account = "primary-host"

    public static func load() -> PairedHostCredentials? {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne
        ]
        var result: AnyObject?
        let status = SecItemCopyMatching(query as CFDictionary, &result)
        guard status == errSecSuccess, let data = result as? Data else {
            return nil
        }
        return try? JSONDecoder().decode(PairedHostCredentials.self, from: data)
    }

    public static func save(_ creds: PairedHostCredentials) {
        guard let data = try? JSONEncoder().encode(creds) else { return }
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
            SecItemAdd(addQuery as CFDictionary, nil)
        }
    }

    public static func clear() {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account
        ]
        SecItemDelete(query as CFDictionary)
    }
}
