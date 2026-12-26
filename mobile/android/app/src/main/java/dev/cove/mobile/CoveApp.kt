package dev.cove.mobile

import android.app.Application
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import dev.cove.mobile.data.AndroidBiometricAuthenticator
import dev.cove.mobile.data.AndroidCovePrefsStore
import dev.cove.mobile.data.AndroidNotificationHelper
import dev.cove.mobile.data.CoveAppUpdater
import dev.cove.mobile.i18n.CoveL10n
import dev.cove.mobile.store.CoveStore
import java.io.File

class CoveApp : Application() {
    lateinit var biometricAuth: AndroidBiometricAuthenticator
        private set
    private var activeStore by mutableStateOf<CoveStore?>(null)
    val store get() = checkNotNull(activeStore)

    override fun onCreate() {
        super.onCreate()
        biometricAuth = AndroidBiometricAuthenticator()
        val prefs = AndroidCovePrefsStore(this)
        val notifier = AndroidNotificationHelper(this)
        val updater = CoveAppUpdater(repoSlug = BuildConfig.GITHUB_REPO)
        activeStore = CoveStore(
            client = null,
            prefs = prefs,
            authenticator = biometricAuth,
            notifier = notifier,
            updater = updater,
            appVersion = BuildConfig.VERSION_NAME,
            updatesDirProvider = { File(cacheDir, "updates") },
            imageCacheDirProvider = { File(cacheDir, "cove-chat-images") },
            l10nFactory = { lang -> CoveL10n.fromContext(this, lang) }
        )
        store.onReplace = { activeStore = it }
    }
}
