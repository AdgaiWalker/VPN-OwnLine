import type { RefObject } from "preact";
import { useEffect, useState } from "preact/hooks";
import { createImeGuard } from "@ownline/core-sdk";
import { Icon } from "./Icon";

export function SecretInput({
  id,
  name,
  inputRef,
  autocomplete = "off",
  minLength,
  required,
  placeholder,
  value,
  invalid,
  describedBy,
  multiline = false,
  rows = 1,
  showLabel = "显示密码",
  hideLabel = "隐藏密码",
  onInput,
}: {
  id: string;
  name?: string;
  inputRef?: RefObject<HTMLInputElement>;
  autocomplete?: string;
  minLength?: number;
  required?: boolean;
  placeholder?: string;
  value?: string;
  invalid?: boolean;
  describedBy?: string;
  multiline?: boolean;
  rows?: number;
  showLabel?: string;
  hideLabel?: string;
  onInput?: (val: string) => void;
}) {
  const [shown, setShown] = useState(false);
  return (
    <div class={multiline ? "pw-wrap is-multiline" : "pw-wrap"}>
      {multiline ? (
        <textarea
          id={id}
          name={name || id}
          rows={rows}
          autocomplete={autocomplete}
          autocapitalize="none"
          spellcheck={false}
          minLength={minLength}
          required={required}
          placeholder={placeholder}
          value={value}
          class={shown ? undefined : "secret-masked"}
          aria-invalid={invalid ? "true" : undefined}
          aria-describedby={describedBy}
          onInput={onInput ? (e) => onInput(e.currentTarget.value) : undefined}
          onKeyDown={(e) => {
            if (
              e.key === "Enter" &&
              !e.shiftKey &&
              !e.isComposing &&
              !e.currentTarget.value.includes("\n") &&
              !/-----BEGIN /i.test(e.currentTarget.value) &&
              typeof e.currentTarget.form?.requestSubmit === "function"
            ) {
              e.preventDefault();
              e.currentTarget.form.requestSubmit();
            }
          }}
        />
      ) : (
        <input
          ref={inputRef}
          id={id}
          name={name || id}
          type={shown ? "text" : "password"}
          autocomplete={autocomplete}
          minLength={minLength}
          required={required}
          placeholder={placeholder}
          value={value}
          aria-invalid={invalid ? "true" : undefined}
          aria-describedby={describedBy}
          onInput={onInput ? (e) => onInput(e.currentTarget.value) : undefined}
        />
      )}
      <button
        type="button"
        class="pw-toggle"
        aria-label={shown ? hideLabel : showLabel}
        aria-pressed={shown ? "true" : "false"}
        onClick={() => setShown((v) => !v)}
      >
        <Icon name={shown ? "eye-off" : "eye"} size={16} />
      </button>
    </div>
  );
}

export function useAsyncAction() {
  const [busy, setBusy] = useState(false);
  async function run<T>(fn: () => Promise<T>): Promise<T | undefined> {
    if (busy) return undefined;
    setBusy(true);
    try {
      return await fn();
    } finally {
      setBusy(false);
    }
  }
  return { busy, run };
}

export function useImeGuardEffect() {
  useEffect(() => {
    const ime = createImeGuard();
    const onCompEnd = (e: Event) => ime.markCompositionEnd(e.target);
    const onKeyDown = (e: KeyboardEvent) => {
      if (ime.shouldBlockKeydown(e)) {
        e.preventDefault();
        e.stopPropagation();
      }
    };
    document.addEventListener("compositionend", onCompEnd, true);
    document.addEventListener("keydown", onKeyDown, true);
    return () => {
      document.removeEventListener("compositionend", onCompEnd, true);
      document.removeEventListener("keydown", onKeyDown, true);
    };
  }, []);
}
