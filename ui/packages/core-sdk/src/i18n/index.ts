export type I18nLang = "en" | "zh";

const EN_DICT = {
  app_title: "OwnLine",
  status_ok: "All Nodes Operational",
  status_empty: "No Nodes Connected",
  status_degraded: "Nodes Degraded",
  btn_connect: "Connect",
  btn_refresh: "Refresh",
  btn_add_node: "Add Node",
  btn_save: "Save",
  btn_cancel: "Cancel",
  btn_copy_link: "Copy Link",
  btn_scan_qr: "Scan QR",
  quota_title: "Monthly Outbound Traffic",
  quota_status_ok: "Healthy",
  quota_status_warn: "Warning",
  quota_status_tripped: "Tripped",
  pw_title: "Change Login Credentials",
  pw_current: "Current Password",
  pw_new: "New Password",
  pw_confirm: "Confirm New Password",
  pw_save: "Save Changes",
  pw_back: "Back to Dashboard",
  pw_show: "Show password",
  pw_hide: "Hide password",
  vault_title: "Local Secure Credential Input",
  vault_submit: "Store in Local Memory Only",
  vault_cancel: "Cancel",
  setup_title: "Connect Server",
  setup_test_conn: "Connect & Check",
  setup_start_install: "Start Installation",
} as const;

export type I18nKey = keyof typeof EN_DICT;

const ZH_DICT: Record<I18nKey, string> = {
  app_title: "OwnLine",
  status_ok: "运行正常",
  status_empty: "未连接节点",
  status_degraded: "节点异常",
  btn_connect: "一键连接",
  btn_refresh: "刷新",
  btn_add_node: "添加节点",
  btn_save: "保存",
  btn_cancel: "取消",
  btn_copy_link: "复制链接",
  btn_scan_qr: "扫码连接",
  quota_title: "本月出海总流量",
  quota_status_ok: "充足",
  quota_status_warn: "偏高",
  quota_status_tripped: "已熔断",
  pw_title: "修改管理登录凭据",
  pw_current: "当前密码",
  pw_new: "新密码",
  pw_confirm: "再次输入新密码",
  pw_save: "保存更改",
  pw_back: "返回管理首页",
  pw_show: "显示密码",
  pw_hide: "隐藏密码",
  vault_title: "本机安全凭据输入",
  vault_submit: "仅存入本机内存",
  vault_cancel: "取消",
  setup_title: "接入服务器",
  setup_test_conn: "连接并检测",
  setup_start_install: "开始安装节点",
};

export const I18N: Record<I18nLang, Record<I18nKey, string>> = {
  en: EN_DICT,
  zh: ZH_DICT,
};

export function detectLang(navLang?: string): I18nLang {
  const raw =
    navLang ?? (typeof navigator !== "undefined" ? navigator.language || "" : "zh");
  return /^zh\b/i.test(raw) ? "zh" : "en";
}

export function translate(key: I18nKey, lang: I18nLang = "zh"): string {
  return I18N[lang][key] ?? I18N.en[key];
}
