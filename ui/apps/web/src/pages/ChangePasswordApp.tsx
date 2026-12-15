import type { JSX, RefObject } from "preact";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import { validatePasswordStrength } from "@ownline/core-sdk/src/password";
import { isValidUsername } from "@ownline/core-sdk/src/domain/security";
import { parseJsonResponse } from "@ownline/core-sdk/src/transport";
import { Icon } from "@ownline/ui-kit/src/components/Icon";

function PasswordInput({
  id,
  labelId,
  label,
  inputRef,
  autocomplete,
  minLength,
  placeholder,
  value,
  shown,
  invalid,
  showLabel,
  hideLabel,
  onInput,
  onToggle,
}: {
  id: string;
  labelId: string;
  label: string;
  inputRef: RefObject<HTMLInputElement>;
  autocomplete: string;
  minLength?: number;
  placeholder?: string;
  value: string;
  shown: boolean;
  invalid: boolean;
  showLabel: string;
  hideLabel: string;
  onInput: (val: string) => void;
  onToggle: () => void;
}) {
  return (
    <>
      <label for={id}>
        <span id={labelId}>{label}</span>
      </label>
      <div class="pw-wrap">
        <input
          ref={inputRef}
          id={id}
          type={shown ? "text" : "password"}
          autocomplete={autocomplete}
          minLength={minLength}
          required
          placeholder={placeholder}
          value={value}
          aria-invalid={invalid ? "true" : undefined}
          aria-describedby={invalid ? "status" : undefined}
          onInput={(e) => onInput(e.currentTarget.value)}
        />
        <button
          type="button"
          class="pw-toggle"
          aria-label={shown ? hideLabel : showLabel}
          aria-pressed={shown ? "true" : "false"}
          onClick={onToggle}
        >
          <Icon name={shown ? "eye-off" : "eye"} size={16} />
        </button>
      </div>
    </>
  );
}

const COPY = {
  en: {
    title: "Change Login Credentials",
    currAccount: "Current Account",
    current: "Current Password",
    optUser: "Change Login Username",
    newUser: "New Username",
    userPh: "Leave empty to keep current",
    next: "New Password",
    nextPh: "At least 12 characters",
    confirm: "Confirm New Password",
    save: "Save Changes",
    back: "Back to Dashboard",
    showPw: "Show password",
    hidePw: "Hide password",
    secReq: "Please use a secure connection approved by your browser.",
    needCurr: "Please enter your current password.",
    shortNext: "New password must be at least 12 characters.",
    weakNext: "Password is too weak or too common.",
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
    nextPh: "至少 12 位",
    confirm: "再次输入新密码",
    save: "保存更改",
    back: "返回管理首页",
    showPw: "显示密码",
    hidePw: "隐藏密码",
    secReq: "请使用浏览器认可的安全连接访问管理网页。",
    needCurr: "请输入当前密码。",
    shortNext: "新密码至少需要 12 个字符。",
    weakNext: "请勿使用常见弱口令、重复字符或连续序列。",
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
  const [currentUser, setCurrentUser] = useState("admin");
  const [hideBack, setHideBack] = useState(false);
  const [current, setCurrent] = useState("");
  const [username, setUsername] = useState("");
  const [next, setNext] = useState("");
  const [confirm, setConfirm] = useState("");
  const [show, setShow] = useState({ current: false, next: false, confirm: false });
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState<{ text: string; ok: boolean }>({ text: "", ok: false });
  const [invalidField, setInvalidField] = useState<"" | "current" | "username" | "next" | "confirm">("");

  const curRef = useRef<HTMLInputElement>(null);
  const userRef = useRef<HTMLInputElement>(null);
  const nextRef = useRef<HTMLInputElement>(null);
  const confRef = useRef<HTMLInputElement>(null);

  const dict = COPY[lang];

  useEffect(() => {
    const isZh = typeof navigator !== "undefined" && /^zh\b/i.test(navigator.language || "");
    const detected = isZh ? "zh" : "en";
    setLang(detected);
    if (typeof document !== "undefined") {
      document.documentElement.lang = detected === "zh" ? "zh-CN" : "en";
      document.title = detected === "zh" ? "修改管理登录凭据 · OwnLine" : "Account Settings · OwnLine";
    }
    let alive = true;
    Promise.allSettled([
      fetch("/api/user", { cache: "no-store" }),
      fetch("/api/password/state", { cache: "no-store" }),
    ]).then(async ([uRes, sRes]) => {
      if (!alive) return;
      if (uRes.status === "fulfilled" && uRes.value.ok) {
        const d = await parseJsonResponse<{ username?: string }>(uRes.value).catch(() => ({} as { username?: string }));
        if (d.username) setCurrentUser(d.username);
      }
      if (sRes.status === "fulfilled" && sRes.value.ok) {
        const d = await parseJsonResponse<{ required?: boolean }>(sRes.value).catch(() => ({} as { required?: boolean }));
        if (d.required === true) setHideBack(true);
      }
    });
    return () => {
      alive = false;
    };
  }, []);

  const strength = useMemo(() => {
    if (!next) return { level: 0, text: "" };
    const r = validatePasswordStrength(next);
    const level = !r.valid ? 1 : r.score <= 1 ? 1 : r.score === 2 ? 2 : r.score === 3 ? 3 : 4;
    return { level, text: dict.strength[level - 1] };
  }, [next, dict]);

  const matchOk = confirm ? next === confirm : null;

  const clearErr = (field?: string) => {
    setStatus({ text: "", ok: false });
    if (!field || invalidField === field) setInvalidField("");
  };

  const fail = (field: "current" | "username" | "next" | "confirm", msg: string) => {
    setInvalidField(field);
    setStatus({ text: msg, ok: false });
    const map = { current: curRef, username: userRef, next: nextRef, confirm: confRef };
    map[field].current?.focus();
  };

  async function onSubmit(e: JSX.TargetedSubmitEvent<HTMLFormElement>) {
    e.preventDefault();
    setInvalidField("");
    setStatus({ text: "", ok: false });
    if (typeof window !== "undefined" && window.isSecureContext === false) {
      setStatus({ text: dict.secReq, ok: false });
      return;
    }
    if (!current) return fail("current", dict.needCurr);
    const trimmedUser = username.trim();
    const isChangingUser = Boolean(trimmedUser && trimmedUser !== currentUser);
    const isChangingPass = Boolean(next);
    if (!isChangingUser && !isChangingPass) return fail("next", dict.noChange);
    if (isChangingUser && !isValidUsername(trimmedUser)) return fail("username", dict.badUser);
    if (isChangingPass) {
      if (next.length < 12) return fail("next", dict.shortNext);
      const res = validatePasswordStrength(next);
      if (!res.valid) return fail("next", dict.weakNext);
      if (next !== confirm) return fail("confirm", dict.mismatch);
      if (next === current && !isChangingUser) return fail("next", dict.mismatch);
    }

    setBusy(true);
    setStatus({ text: dict.saving, ok: false });
    try {
      const payload: Record<string, string> = { current };
      if (isChangingPass) {
        payload.new = next;
        payload.confirm = confirm;
      }
      if (isChangingUser) payload.username = trimmedUser;
      const resp = await fetch("/api/password/change", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
        cache: "no-store",
      });
      const data = await parseJsonResponse<{ ok?: boolean; error?: string }>(resp).catch(
        () => ({} as { ok?: boolean; error?: string }),
      );
      if (!resp.ok || !data.ok) {
        setStatus({ text: data.error || dict.saveFailed, ok: false });
        return;
      }
      setStatus({ text: dict.saved, ok: true });
      setCurrent("");
      setUsername("");
      setNext("");
      setConfirm("");
      setShow({ current: false, next: false, confirm: false });
      if (typeof window !== "undefined") {
        window.setTimeout(() => window.location.replace("/"), 1500);
      }
    } catch {
      setStatus({ text: dict.unconfirmed, ok: false });
    } finally {
      setBusy(false);
    }
  }

  return (
    <main>
      <div class="header-bar">
        <div class="brand">
          <div class="evergreen-icon" aria-hidden="true">
            <svg width="16" height="16" viewBox="0 0 32 32" fill="none">
              <path
                d="M9 11.5C6.5 11.5 4.8 13.4 4.8 16C4.8 18.6 6.5 20.5 9 20.5C12.8 20.5 15.6 16 16 16C16.4 16 19.2 20.5 23 20.5C25.5 20.5 27.2 18.6 27.2 16C27.2 13.4 25.5 11.5 23 11.5C19.2 11.5 16.4 16 16 16C15.6 16 12.8 11.5 9 11.5Z"
                stroke="#ffffff"
                stroke-width="2.6"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </div>
          <span class="brand-title">OwnLine</span>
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
        <strong id="display-username" class="account-chip-val">
          {currentUser}
        </strong>
      </div>

      <form id="form" noValidate onSubmit={onSubmit}>
        <PasswordInput
          id="current"
          labelId="lbl-current"
          label={dict.current}
          inputRef={curRef}
          autocomplete="current-password"
          value={current}
          shown={show.current}
          invalid={invalidField === "current"}
          showLabel={dict.showPw}
          hideLabel={dict.hidePw}
          onInput={(v) => {
            setCurrent(v);
            clearErr("current");
          }}
          onToggle={() => setShow((s) => ({ ...s, current: !s.current }))}
        />

        <details class="user-collapse" id="user-collapse">
          <summary>
            <Icon name="chevron-down" size={13} className="user-collapse-arrow" />
            <span id="lbl-opt-user">{dict.optUser}</span>
          </summary>
          <div class="user-collapse-body">
            <label for="username">
              <span id="lbl-username">{dict.newUser}</span>
            </label>
            <input
              ref={userRef}
              id="username"
              type="text"
              autocomplete="off"
              autocapitalize="none"
              spellcheck={false}
              data-lpignore="true"
              data-1p-ignore="true"
              placeholder={dict.userPh}
              value={username}
              aria-invalid={invalidField === "username" ? "true" : undefined}
              aria-describedby={invalidField === "username" ? "status" : undefined}
              onInput={(e) => {
                setUsername(e.currentTarget.value);
                clearErr("username");
              }}
            />
          </div>
        </details>

        <PasswordInput
          id="next"
          labelId="lbl-next"
          label={dict.next}
          inputRef={nextRef}
          autocomplete="new-password"
          minLength={12}
          placeholder={dict.nextPh}
          value={next}
          shown={show.next}
          invalid={invalidField === "next"}
          showLabel={dict.showPw}
          hideLabel={dict.hidePw}
          onInput={(v) => {
            setNext(v);
            clearErr("next");
          }}
          onToggle={() => setShow((s) => ({ ...s, next: !s.next }))}
        />

        <div id="cp-strength-wrap" class="pwd-strength-wrap" hidden={!next}>
          <div class="pwd-strength-bar">
            {[1, 2, 3, 4].map((idx) => (
              <div
                key={idx}
                id={`cp-seg-${idx}`}
                class={`pwd-strength-seg${idx <= strength.level ? ` lvl-${strength.level}` : ""}`}
              />
            ))}
          </div>
          <div id="cp-strength-text" class="pwd-meta-note">
            {strength.text}
          </div>
        </div>

        <PasswordInput
          id="confirm"
          labelId="lbl-confirm"
          label={dict.confirm}
          inputRef={confRef}
          autocomplete="new-password"
          minLength={12}
          value={confirm}
          shown={show.confirm}
          invalid={invalidField === "confirm"}
          showLabel={dict.showPw}
          hideLabel={dict.hidePw}
          onInput={(v) => {
            setConfirm(v);
            clearErr("confirm");
          }}
          onToggle={() => setShow((s) => ({ ...s, confirm: !s.confirm }))}
        />

        <div
          id="cp-match-text"
          class={`pwd-meta-note${matchOk === null ? "" : matchOk ? " is-ok" : " is-bad"}`}
          hidden={matchOk === null}
        >
          {matchOk === null ? "" : matchOk ? dict.matchOk : dict.matchBad}
        </div>

        <button id="submit" type="submit" class="submit-btn" disabled={busy}>
          <Icon name="lock" />
          <span id="btn-text">{dict.save}</span>
        </button>

        <p id="status" class={status.ok ? "success" : ""} role="status" aria-live="polite">
          {status.text}
        </p>

        <a href="/" class="back-link" id="link-back" hidden={hideBack}>
          <Icon name="arrow-left" size={14} />
          <span id="link-back-text">{dict.back}</span>
        </a>
      </form>
    </main>
  );
}
