import 'package:zero_beat_core/zero_beat_core.dart';

String loginPageUrl(WebLoginPolicy policy, {required bool phone}) =>
    phone ? policy.mobileUrl : policy.wideUrl;

String loginUserAgent(WebLoginPolicy policy, {required bool phone}) =>
    phone ? policy.mobileUserAgent : policy.wideUserAgent;

bool _allowedHttps(WebLoginPolicy policy, String url) {
  final uri = Uri.tryParse(url);
  if (uri == null ||
      uri.scheme != 'https' ||
      uri.host.isEmpty ||
      uri.userInfo.isNotEmpty) {
    return false;
  }
  return policy.allowedDomains.any((domain) {
    final root = domain.trim().toLowerCase();
    return root.isNotEmpty && (uri.host == root || uri.host.endsWith('.$root'));
  });
}

bool allowedLoginNavigation(WebLoginPolicy policy, String url) =>
    url == 'about:blank' || _allowedHttps(policy, url);

List<String> loginCookieUrls(WebLoginPolicy policy) =>
    policy.cookieUrls.where((url) => _allowedHttps(policy, url)).toList();

bool canWebLogin(WebLoginPolicy policy, {required bool phone}) =>
    policy.requiredCookie.trim().isNotEmpty &&
    policy.allowedCookies.contains(policy.requiredCookie) &&
    _allowedHttps(policy, loginPageUrl(policy, phone: phone)) &&
    loginCookieUrls(policy).isNotEmpty;

Map<String, String> sessionCookies(
  WebLoginPolicy policy,
  Map<String, String> raw,
) {
  final out = <String, String>{};
  for (final entry in raw.entries) {
    final name = entry.key.trim();
    final value = entry.value.trim();
    if (!policy.allowedCookies.contains(name) || value.isEmpty) continue;
    if (name.contains(RegExp(r'[\r\n;=,]')) ||
        value.contains(RegExp(r'[\r\n;]'))) {
      continue;
    }
    out[name] = value;
  }
  if (policy.requiredCookie.isEmpty || !out.containsKey(policy.requiredCookie)) {
    return {};
  }
  return out;
}
