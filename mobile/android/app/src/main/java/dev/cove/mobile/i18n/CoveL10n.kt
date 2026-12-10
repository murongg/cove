package dev.cove.mobile.i18n

import dev.cove.mobile.model.PermissionMode
import android.content.Context
import dev.cove.mobile.model.AppLanguage
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import java.io.File
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap

class CoveL10n(
    val language: AppLanguage,
    private val catalogLoader: (AppLanguage) -> Map<String, String>
) {
    val resolvedLocale: AppLanguage = resolveLocale(language)
    private val catalog: Map<String, String> = catalogLoader(resolvedLocale)
    private val fallback: Map<String, String> =
        if (resolvedLocale == AppLanguage.EN) catalog else catalogLoader(AppLanguage.EN)

    fun t(key: String): String = catalog[key] ?: fallback[key] ?: key

    fun permissionTitle(mode: PermissionMode): String = mode.i18nKey?.let(::t) ?: mode.label

    fun tf(key: String, args: Map<String, String>): String {
        var result = t(key)
        for ((k, v) in args) {
            result = result.replace("{$k}", v)
        }
        return result
    }

    companion object {
        private val cache = ConcurrentHashMap<AppLanguage, Map<String, String>>()
        private val json = Json { ignoreUnknownKeys = true }

        fun fromContext(context: Context, language: AppLanguage): CoveL10n {
            val appCtx = context.applicationContext
            return CoveL10n(language) { lang ->
                cache.getOrPut(lang) {
                    runCatching {
                        val raw = appCtx.assets.open("locales/cove-locale-${lang.tag}.json")
                            .bufferedReader(Charsets.UTF_8).use { it.readText() }
                        parseCatalog(raw)
                    }.getOrDefault(emptyMap())
                }
            }
        }

        fun fromDirectory(dir: File, language: AppLanguage): CoveL10n {
            return CoveL10n(language) { lang ->
                val f = File(dir, "cove-locale-${lang.tag}.json")
                if (f.exists()) parseCatalog(f.readText(Charsets.UTF_8)) else emptyMap()
            }
        }

        fun parseCatalog(raw: String): Map<String, String> {
            val obj = json.parseToJsonElement(raw).jsonObject
            return obj.mapValues { (_, v) -> v.jsonPrimitive.content }
        }

        fun resolveLocale(
            override: AppLanguage,
            systemLocale: Locale = Locale.getDefault()
        ): AppLanguage {
            if (override != AppLanguage.SYSTEM) return override
            val tag = systemLocale.toLanguageTag().lowercase()
            return when {
                tag.startsWith("zh-hant") || tag.startsWith("zh-tw") || tag.startsWith("zh-hk") || tag.startsWith("zh-mo") -> AppLanguage.ZH_HANT
                tag.startsWith("zh") -> AppLanguage.ZH_HANS
                tag.startsWith("ja") -> AppLanguage.JA
                tag.startsWith("ko") -> AppLanguage.KO
                tag.startsWith("de") -> AppLanguage.DE
                tag.startsWith("es") -> AppLanguage.ES
                tag.startsWith("fr") -> AppLanguage.FR
                else -> AppLanguage.EN
            }
        }
    }
}
