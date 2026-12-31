package dev.sheyiyuan.zero_beat_gui

import android.webkit.CookieManager
import java.net.URI
import io.flutter.plugin.common.BinaryMessenger
import io.flutter.plugin.common.MethodChannel

/**
 * Reads cookies the official login page stored in the system WebView.
 * Only the hosts used by the in-app login are readable. Values are not logged.
 */
object WebLoginCookies {
    private const val channelName = "zero_beat/web_login"
    fun register(messenger: BinaryMessenger) {
        MethodChannel(messenger, channelName).setMethodCallHandler { call, result ->
            when (call.method) {
                "read" -> {
                    val urls = call.argument<List<String>>("urls").orEmpty()
                    val domains = call.argument<List<String>>("allowedDomains").orEmpty()
                    val names = call.argument<List<String>>("allowedCookies").orEmpty()
                    result.success(read(urls, domains, names))
                }
                "clear" -> CookieManager.getInstance().removeAllCookies {
                    CookieManager.getInstance().flush()
                    result.success(null)
                }
                else -> result.notImplemented()
            }
        }
    }

    private fun read(urls: List<String>, domains: List<String>, names: List<String>): Map<String, String> {
        val manager = CookieManager.getInstance()
        manager.flush()
        val merged = linkedMapOf<String, String>()
        for (url in urls) {
            if (!allowed(url, domains)) continue
            val header = manager.getCookie(url).orEmpty()
            for (part in header.split(';')) {
                val item = part.trim()
                val eq = item.indexOf('=')
                if (eq <= 0) continue
                val name = item.substring(0, eq).trim()
                val value = item.substring(eq + 1).trim()
                if (name in names && value.isNotEmpty()) merged[name] = value
            }
        }
        return merged
    }

    private fun allowed(url: String, domains: List<String>): Boolean {
        val uri = runCatching { URI(url) }.getOrNull() ?: return false
        if (uri.scheme != "https" || uri.rawUserInfo != null) return false
        val host = uri.host?.lowercase() ?: return false
        return domains.any {
            val root = it.trim().lowercase()
            root.isNotEmpty() && (host == root || host.endsWith(".$root"))
        }
    }
}
