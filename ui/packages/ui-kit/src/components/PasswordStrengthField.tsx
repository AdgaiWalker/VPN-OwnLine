import { useId, useMemo, useState } from "preact/hooks";
import { validatePasswordStrength } from "@ownline/core-sdk";
import type { PasswordStrengthResult } from "@ownline/core-sdk";

export interface PasswordStrengthFieldProps {
  id?: string;
  label?: string;
  value: string;
  onChange: (value: string) => void;
  onGenerate?: () => void;
  disabled?: boolean;
  placeholder?: string;
  onValidityChange?: (result: PasswordStrengthResult) => void;
}

const LEVEL_LABELS: Record<PasswordStrengthResult["level"], string> = {
  empty: "待设置",
  weak: "强度不足",
  fair: "符合要求",
  strong: "高强度",
};

export function PasswordStrengthField({
  id,
  label = "管理面板密码（至少 12 位）",
  value,
  onChange,
  onGenerate,
  disabled = false,
  placeholder = "设置至少 12 位强密码，或点击右侧自动生成",
}: PasswordStrengthFieldProps) {
  const autoId = useId();
  const inputId = id || `ownline-pw-${autoId}`;
  const hintId = `${inputId}-hint`;
  const [visible, setVisible] = useState(false);

  const result = useMemo(() => validatePasswordStrength(value), [value]);
  const showInvalid = value.length > 0 && !result.valid;

  return (
    <div className="ownline-pw-field" data-level={result.level}>
      <div className="ownline-pw-header">
        <label htmlFor={inputId}>{label}</label>
        <span className="ownline-pw-badge" data-level={result.level} aria-live="polite">
          {LEVEL_LABELS[result.level]}
        </span>
      </div>

      <div className="ownline-pw-input-row">
        <input
          id={inputId}
          type={visible ? "text" : "password"}
          value={value}
          onInput={(e) => onChange(e.currentTarget.value)}
          disabled={disabled}
          placeholder={placeholder}
          autoComplete="new-password"
          spellcheck={false}
          aria-invalid={showInvalid}
          aria-describedby={hintId}
        />
        <button
          type="button"
          className="ownline-btn-secondary"
          onClick={() => setVisible((prev) => !prev)}
          aria-pressed={visible}
          disabled={disabled}
        >
          {visible ? "隐藏" : "显示"}
        </button>
        {onGenerate && (
          <button
            type="button"
            className="ownline-btn-secondary"
            onClick={onGenerate}
            disabled={disabled}
          >
            生成强密码
          </button>
        )}
      </div>

      <div
        className="ownline-pw-meter"
        role="meter"
        aria-label="密码强度"
        aria-valuemin={0}
        aria-valuemax={4}
        aria-valuenow={result.score}
        aria-valuetext={LEVEL_LABELS[result.level]}
      >
        <div
          className="ownline-pw-meter-fill"
          data-level={result.level}
          style={{ width: `${(result.score / 4) * 100}%` }}
        />
      </div>

      <ul id={hintId} className="ownline-pw-rules" aria-label="密码安全要求">
        <li data-pass={result.lengthOk ? "true" : "false"}>
          至少 12 位字符（当前 {value.length} 位）
        </li>
        <li data-pass={result.notCommon ? "true" : "false"}>
          非弱口令黑名单或简单顺序字符
        </li>
        <li data-pass={result.hasUpper && result.hasLower && result.hasDigit ? "true" : "false"}>
          建议包含大小写字母与数字
        </li>
      </ul>

      {showInvalid && result.reason && (
        <p className="ownline-pw-error" role="alert">
          {result.reason}
        </p>
      )}
    </div>
  );
}
