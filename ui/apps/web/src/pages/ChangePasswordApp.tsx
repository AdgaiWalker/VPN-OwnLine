import type { JSX } from "preact";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import { detectLang, isValidUsername, requestJson, translate, validatePasswordStrength } from "@ownline/core-sdk";
import { BrandMark, Icon, SecretInput, useAsyncAction } from "@ownline/ui-kit";

const COPY = {
  en: {
    title: "Change Login Credentials",
    currAccount: "Current Account",
    current: "Current Password",
    optUser: "Change Login Username",
    newUser: "New Username",
    userPh: "Leave empty to keep current",
    next: "New Password",
    nextPh: "At least 6 characters",
    confirm: "Confirm New Password",
    save: "Save Changes",
    back: "Back to Dashboard",
    showPw: "Show password",
    hidePw: "Hide password",
    secReq: "Please use a secure connection approved by your browser.",
    needCurr: "Please enter your current password.",
    shortNext: "New password must be at least 6 characters.",
    weakNext: "Avoid common weak, repeated, or sequential passwords; use at least 2 character classes under 16 characters.",
    badUser: "Username supports letters, digits, dot, hyphen, underscore (1-64 chars).",
    mismatch: "Passwords must match, and the new password must differ from current.",
    noChange: "No changes detected. Please provide a new username or new password.",
    saving: "Saving changes...",
    saveFailed: "Save failed. Please check inputs and try again.",
    saved: "Credentials updated. Please log in with your new credentials.",
    unconfirmed: "Could not confirm result immediately. Please try logging in with new credentials.",
    strength: ["Strength: Weak", "Strength: Fair", "Strength: Good", "Strength: Strong"],
    matchOk: "Passwords match",
    matchBad: "Passwords do not match",
  },
  zh: {
    title: "修改管理登录凭据",
    currAccount: "当前账号",
    current: "当前密码",
    optUser: "修改登录用户名",
    newUser: "新用户名",
    userPh: "留空不修改",
    next: "新密码",
    nextPh: "至少 6 位（含字母和数字）",
    confirm: "再次输入新密码",
    save: "保存更改",
    back: "返回管理首页",
    showPw: "显示密码",
    hidePw: "隐藏密码",
    secReq: "请使用浏览器认可的安全连接访问管理网页。",
    needCurr: "请输入当前密码。",
    shortNext: "新密码至少需要 6 个字符。",
    weakNext: "请勿使用常见弱口令、重复字符或连续序列，16 位以下至少包含 2 种字符类型（如字母和数字）。",
    badUser: "用户名仅支持字母、数字、点、减号或下划线（1-64位）。",
    mismatch: "两次输入的新密码必须一致，且不能与当前密码相同。",
    noChange: "未做任何修改（如需修改请提供新密码或新用户名）",
    saving: "正在保存更改…",
    saveFailed: "保存失败，请检查输入后重试。",
    saved: "凭据已修改。请使用新凭据重新登录。",
    unconfirmed: "暂时无法确认结果，请尝试使用新凭据重新登录。",
    strength: ["密码强度：弱", "密码强度：一般", "密码强度：良好", "密码强度：极佳"],
    matchOk: "两次输入的密码一致",
    matchBad: "两次输入的密码不一致",
  },
} as const;

export function ChangePasswordApp() {
  const [lang, setLang] = useState<"en" | "zh">("zh");
  const [meta, setMeta] = useState({ user: "admin", hideBack: false });
  const [form, setForm] = useState({ current: "", username: "", next: "", confirm: "" });
  const [status, setStatus] = useState({ text: "", ok: false, invalid: "" });
  const { busy, run } = useAsyncAction();
  const refs = {
    current: useRef<HTMLInputElement>(null),
    username: useRef<HTMLInputElement>(null),
    next: useRef<HTMLInputElement>(null),
    confirm: useRef<HTMLInputElement>(null),
  };

  useEffect(() => {
    const detected = detectLang();
    setLang(detected);
    if (typeof document !== "undefined") {
      document.documentElement.lang = detected === "zh" ? "zh-CN" : "en";
      document.title = detected === "zh" ? "修改管理登录凭据 · 长青" : "Account Settings · Evergreen";
    }
    requestJson<{ username?: string }>("/api/user")
      .then((d) => { if (d?.username) setMeta((m) => ({ ...m, user: d.username! })); })
      .catch(() => {});
    requestJson<{ required?: boolean }>("/api/password/state")
      .then((d) => { if (d?.required) setMeta((m) => ({ ...m, hideBack: true })); })
      .catch(() => {});
  }, []);

  const dict = COPY[lang];
  const strength = useMemo(() => {
    if (!form.next) return { level: 0, text: "" };
    const r = validatePasswordStrength(form.next);
    const lvl = r.valid ? (r.score >= 4 ? 4 : 3) : form.next.length >= 6 ? 2 : 1;
    return { level: lvl, text: dict.strength[lvl - 1] };
  }, [form.next, dict]);

  const matchOk = form.confirm ? form.next === form.confirm : null;
  const setField = (k: keyof typeof form, v: string) => {
    setForm((f) => ({ ...f, [k]: v }));
    if (status.invalid === k) setStatus((s) => ({ ...s, invalid: "" }));
  };
  const fail = (invalid: keyof typeof refs, text: string) => {
    setStatus({ text, ok: false, invalid });
    refs[invalid].current?.focus();
  };
  const pwProps = (k: "current" | "next" | "confirm", autocomplete: string, extra: { minLength?: number; placeholder?: string } = {}) => ({
    id: k,
    inputRef: refs[k],
    autocomplete,
    required: true,
    value: form[k],
    invalid: status.invalid === k,
    describedBy: status.invalid === k ? "status" : undefined,
    showLabel: dict.showPw,
    hideLabel: dict.hidePw,
    onInput: (v: string) => setField(k, v),
    ...extra,
  });

  async function onSubmit(e: JSX.TargetedSubmitEvent<HTMLFormElement>) {
    e.preventDefault();
    if (typeof window !== "undefined" && window.isSecureContext === false) {
      return setStatus({ text: dict.secReq, ok: false, invalid: "" });
    }
    const { current, next, confirm } = form;
    const uname = form.username.trim();
    if (!current) return fail("current", dict.needCurr);
    if (uname && !isValidUsername(uname)) return fail("username", dict.badUser);
    if (next || confirm) {
      if (next.length < 6) return fail("next", dict.shortNext);
      if (!validatePasswordStrength(next).valid) return fail("next", dict.weakNext);
      if (next !== confirm || (next === current && !uname)) return fail("confirm", dict.mismatch);
    } else if (!uname || uname === meta.user) {
      return fail("next", dict.noChange);
    }

    await run(async () => {
      setStatus({ text: dict.saving, ok: false, invalid: "" });
      try {
        await requestJson("/api/password/change", {
          method: "POST",
          body: { current, new: next, confirm, username: uname },
        });
        setStatus({ text: dict.saved, ok: true, invalid: "" });
        setForm({ current: "", username: "", next: "", confirm: "" });
        if (typeof window !== "undefined") window.setTimeout(() => window.location.replace("/"), 1500);
      } catch (err) {
        const msg = err instanceof Error && err.message ? err.message : dict.unconfirmed;
        setStatus({ text: msg.startsWith("HTTP ") ? dict.saveFailed : msg, ok: false, invalid: "" });
      }
    });
  }

  return (
    <main>
      <div class="header-bar">
        <div class="brand">
          <BrandMark />
          <span class="brand-title notranslate" translate={false}>{translate("app_title", lang)}</span>
        </div>
      </div>

      <h1>
        <Icon name="lock" />
        <span id="title">{dict.title}</span>
      </h1>

      <div class="account-chip">
        <span class="account-chip-lbl">
          <Icon name="user" size={14} />
          <span id="lbl-curr-account">{dict.currAccount}</span>
        </span>
        <strong id="display-username" class="account-chip-val notranslate" translate={false}>{meta.user}</strong>
      </div>

      <form id="form" noValidate onSubmit={onSubmit}>
        <label for="current"><span id="lbl-current">{dict.current}</span></label>
        <SecretInput {...pwProps("current", "current-password")} />

        <details class="user-collapse" id="user-collapse">
          <summary>
            <Icon name="chevron-down" size={13} className="user-collapse-arrow" />
            <span id="lbl-opt-user">{dict.optUser}</span>
          </summary>
          <div class="user-collapse-body">
            <label for="username"><span id="lbl-username">{dict.newUser}</span></label>
            <input
              ref={refs.username}
              id="username"
              type="text"
              autocomplete="off"
              autocapitalize="none"
              spellcheck={false}
              data-lpignore="true"
              data-1p-ignore="true"
              placeholder={dict.userPh}
              value={form.username}
              aria-invalid={status.invalid === "username" ? "true" : undefined}
              aria-describedby={status.invalid === "username" ? "status" : undefined}
              onInput={(e) => setField("username", e.currentTarget.value)}
            />
          </div>
        </details>

        <label for="next"><span id="lbl-next">{dict.next}</span></label>
        <SecretInput {...pwProps("next", "new-password", { minLength: 6, placeholder: dict.nextPh })} />

        <div id="cp-strength-wrap" class="pwd-strength-wrap" hidden={!form.next}>
          <div class="pwd-strength-bar">
            {[1, 2, 3, 4].map((idx) => (
              <div key={idx} id={`cp-seg-${idx}`} class={`pwd-strength-seg${idx <= strength.level ? ` lvl-${strength.level}` : ""}`} />
            ))}
          </div>
          <div id="cp-strength-text" class="pwd-meta-note">{strength.text}</div>
        </div>

        <label for="confirm"><span id="lbl-confirm">{dict.confirm}</span></label>
        <SecretInput {...pwProps("confirm", "new-password", { minLength: 6 })} />

        <div id="cp-match-text" class={`pwd-meta-note${matchOk === null ? "" : matchOk ? " is-ok" : " is-bad"}`} hidden={matchOk === null}>
          {matchOk === null ? "" : matchOk ? dict.matchOk : dict.matchBad}
        </div>

        <button id="submit" type="submit" class="submit-btn" disabled={busy}>
          <Icon name="lock" />
          <span id="btn-text">{dict.save}</span>
        </button>

        <p id="status" class={status.ok ? "success" : ""} role="status" aria-live="polite">{status.text}</p>

        <a href="/" class="back-link" id="link-back" hidden={meta.hideBack}>
          <Icon name="arrow-left" size={14} />
          <span id="link-back-text">{dict.back}</span>
        </a>
      </form>
    </main>
  );
}
