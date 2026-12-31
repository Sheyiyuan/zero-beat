String accountDisplayName(String id, [String name = '']) =>
    name.trim().isEmpty ? id : name;

/// Detailed login state used by the account list.
String accountLoginStatus({
  required bool loggedIn,
  required String name,
  required bool expired,
}) {
  if (loggedIn) return name.isEmpty ? '已登录' : '已登录 · $name';
  if (expired) return '登录已失效，请重新登录';
  return '未登录，仍可播放公开内容';
}

/// Short login state used by the mine page entry summaries.
String accountCompactStatus({required bool loggedIn, required bool expired}) {
  if (loggedIn) return '已登录';
  if (expired) return '登录已失效';
  return '未登录';
}
