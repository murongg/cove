package dev.cove.mobile.data

import android.content.Context
import android.provider.Settings
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import dev.cove.mobile.model.AgentProvider
import dev.cove.mobile.model.AppLanguage
import dev.cove.mobile.model.AppThemeMode
import dev.cove.mobile.model.PairedHostCredentials
import dev.cove.mobile.model.PermissionMode
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import java.security.KeyStore
import java.security.MessageDigest
import java.util.UUID
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

internal fun pairingClientId(stored: String?, androidId: String?): String {
    // Keep existing installations paired under their original UUID.
    if (!stored.isNullOrBlank()) return stored
    if (androidId.isNullOrBlank()) return UUID.randomUUID().toString()
    val digest = MessageDigest.getInstance("SHA-256")
        .digest("dev.cove.mobile:pairing:$androidId".toByteArray(Charsets.UTF_8))
    return digest.joinToString("") { "%02x".format(it) }
}

interface CovePrefsStore {
    fun loadHosts(): SavedHosts
    fun saveHosts(hosts: SavedHosts): Boolean

    fun getOrCreateClientId(): String

    var themeMode: AppThemeMode
    var language: AppLanguage
    var notifyApprovals: Boolean
    var requireBiometrics: Boolean
    var permissionMode: PermissionMode
    var lastTaskRepoPath: String?
    var lastTaskAgent: String?
    fun taskPermission(provider: AgentProvider): String?
    fun saveTaskPermission(provider: AgentProvider, value: String)
}

/** Pure in-memory store for deterministic JVM unit tests. */
class InMemoryPrefsStore : CovePrefsStore {
    private var hosts = SavedHosts(emptyList())
    private val clientId = "test-client-" + UUID.randomUUID().toString()

    override fun loadHosts() = hosts
    override fun saveHosts(hosts: SavedHosts): Boolean {
        this.hosts = hosts
        return true
    }
    override fun getOrCreateClientId(): String = clientId

    override var themeMode: AppThemeMode = AppThemeMode.SYSTEM
    override var language: AppLanguage = AppLanguage.SYSTEM
    override var notifyApprovals: Boolean = true
    override var requireBiometrics: Boolean = true
    override var permissionMode: PermissionMode = PermissionMode.HOST
    override var lastTaskRepoPath: String? = null
    override var lastTaskAgent: String? = null
    private val taskPermissions = mutableMapOf<AgentProvider, String>()
    override fun taskPermission(provider: AgentProvider): String? = taskPermissions[provider]
    override fun saveTaskPermission(provider: AgentProvider, value: String) { taskPermissions[provider] = value }
}

data class HostSummary(val id: String, val name: String, val address: String)

@Serializable
data class SavedHost(val id: String, val credentials: PairedHostCredentials, val alias: String = "") {
    val name get() = alias.ifEmpty { credentials.hostName }
}

// Most recently selected first, including when that host is unreachable.
@Serializable
data class SavedHosts(val entries: List<SavedHost>) {
    fun summaries() = entries.map { HostSummary(it.id, it.name, it.credentials.baseURL) }

    fun pair(creds: PairedHostCredentials): SavedHosts {
        // Keep the Relay path when matching hosts that share an origin.
        val existing = entries.firstOrNull { it.credentials.baseURL == creds.baseURL }
        val host = existing?.copy(credentials = creds) ?: SavedHost(UUID.randomUUID().toString(), creds)
        return SavedHosts(listOf(host) + entries.filterNot { it.id == host.id })
    }

    fun encode() = json.encodeToString(serializer(), this)

    companion object {
        private val json = Json { ignoreUnknownKeys = true }
        fun decode(raw: String): SavedHosts = runCatching {
            json.decodeFromString(serializer(), raw)
        }.getOrElse {
            SavedHosts(emptyList()).pair(json.decodeFromString(PairedHostCredentials.serializer(), raw))
        }
    }
}

/**
 * Persists host credentials encrypted with an Android Keystore AES-256-GCM key,
 * alongside user preferences in private SharedPreferences.
 */
class AndroidCovePrefsStore(context: Context) : CovePrefsStore {
    private val resolver = context.applicationContext.contentResolver
    private val prefs = context.applicationContext.getSharedPreferences("cove_mobile_prefs", Context.MODE_PRIVATE)

    companion object {
        private const val KEY_ALIAS = "cove_mobile_creds_aes_v1"
        private const val ANDROID_KEYSTORE = "AndroidKeyStore"
        private const val TRANSFORMATION = "AES/GCM/NoPadding"

        private const val PREF_CREDS_ENC = "creds_enc"
        private const val PREF_CREDS_IV = "creds_iv"
        private const val PREF_CLIENT_ID = "client_id"
        private const val PREF_THEME = "theme_mode"
        private const val PREF_LANG = "language"
        private const val PREF_NOTIFY = "notify_approvals"
        private const val PREF_BIOMETRIC = "require_biometrics"
        private const val PREF_PERM_MODE = "permission_mode"
    }

    private fun getOrCreateKey(): SecretKey {
        val ks = KeyStore.getInstance(ANDROID_KEYSTORE).apply { load(null) }
        (ks.getKey(KEY_ALIAS, null) as? SecretKey)?.let { return it }
        val gen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, ANDROID_KEYSTORE)
        gen.init(
            KeyGenParameterSpec.Builder(
                KEY_ALIAS,
                KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT
            )
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build()
        )
        return gen.generateKey()
    }

    override fun loadHosts(): SavedHosts {
        val encrypted = prefs.getString(PREF_CREDS_ENC, null) ?: return SavedHosts(emptyList())
        val iv = requireNotNull(prefs.getString(PREF_CREDS_IV, null))
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.DECRYPT_MODE, getOrCreateKey(), GCMParameterSpec(128, Base64.decode(iv, Base64.NO_WRAP)))
        val plain = cipher.doFinal(Base64.decode(encrypted, Base64.NO_WRAP))
        return SavedHosts.decode(String(plain, Charsets.UTF_8))
    }

    override fun saveHosts(hosts: SavedHosts): Boolean = runCatching {
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.ENCRYPT_MODE, getOrCreateKey())
        val encrypted = cipher.doFinal(hosts.encode().toByteArray(Charsets.UTF_8))
        prefs.edit()
            .putString(PREF_CREDS_ENC, Base64.encodeToString(encrypted, Base64.NO_WRAP))
            .putString(PREF_CREDS_IV, Base64.encodeToString(cipher.iv, Base64.NO_WRAP))
            .apply()
        true
    }.getOrDefault(false)

    override fun getOrCreateClientId(): String {
        val stored = prefs.getString(PREF_CLIENT_ID, null)
        val id = pairingClientId(stored, Settings.Secure.getString(resolver, Settings.Secure.ANDROID_ID))
        if (id != stored) prefs.edit().putString(PREF_CLIENT_ID, id).apply()
        return id
    }

    override var themeMode: AppThemeMode
        get() = AppThemeMode.fromKey(prefs.getString(PREF_THEME, null))
        set(value) { prefs.edit().putString(PREF_THEME, value.key).apply() }

    override var language: AppLanguage
        get() = AppLanguage.fromTag(prefs.getString(PREF_LANG, null))
        set(value) { prefs.edit().putString(PREF_LANG, value.tag).apply() }

    override var notifyApprovals: Boolean
        get() = prefs.getBoolean(PREF_NOTIFY, true)
        set(value) { prefs.edit().putBoolean(PREF_NOTIFY, value).apply() }

    override var requireBiometrics: Boolean
        get() = prefs.getBoolean(PREF_BIOMETRIC, true)
        set(value) { prefs.edit().putBoolean(PREF_BIOMETRIC, value).apply() }

    override fun taskPermission(provider: AgentProvider): String? =
        prefs.getString("task_permission_${provider.apiId}", null)

    override fun saveTaskPermission(provider: AgentProvider, value: String) {
        prefs.edit().putString("task_permission_${provider.apiId}", value).apply()
    }

    override var lastTaskRepoPath: String?
        get() = prefs.getString("last_task_repo_path", null)
        set(value) { prefs.edit().putString("last_task_repo_path", value).apply() }

    override var lastTaskAgent: String?
        get() = prefs.getString("last_task_agent", null)
        set(value) { prefs.edit().putString("last_task_agent", value).apply() }

    override var permissionMode: PermissionMode
        get() = PermissionMode.fromKey(prefs.getString(PREF_PERM_MODE, null))
        set(value) { prefs.edit().putString(PREF_PERM_MODE, value.key).apply() }
}
