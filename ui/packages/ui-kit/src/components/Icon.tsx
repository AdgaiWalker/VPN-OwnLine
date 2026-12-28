export type IconName =
  | "lock"
  | "user"
  | "chevron-down"
  | "arrow-left"
  | "eye"
  | "eye-off"
  | "shield"
  | "check"
  | "zap"
  | "server"
  | "terminal"
  | "cloud"
  | "copy"
  | "qr"
  | "refresh"
  | "external-link"
  | "activity"
  | "alert"
  | "download"
  | "globe"
  | "hard-drive"
  | "home"
  | "mail"
  | "message-square"
  | "plus"
  | "settings"
  | "smartphone"
  | "upload"
  | "pencil"
  | "trash-2"
  | "power"
  | "wifi"
  | "monitor"
  | "link"
  | "chevron-right"
  | "gauge"
  | "more-horizontal"
  | "x";

export function Icon({
  name,
  size,
  className = "",
}: {
  name: IconName;
  size?: number;
  className?: string;
}) {
  const cls = className ? `ico ${className}` : "ico";
  return (
    <svg class={cls} width={size} height={size} aria-hidden="true">
      <use href={`#i-${name}`} />
    </svg>
  );
}

export function BrandMark({ size = 16 }: { size?: number }) {
  return (
    <span class="evergreen-icon" aria-hidden="true">
      <svg width={size} height={size} viewBox="0 0 32 32" fill="none">
        <path
          d="M9 11.5C6.5 11.5 4.8 13.4 4.8 16C4.8 18.6 6.5 20.5 9 20.5C12.8 20.5 15.6 16 16 16C16.4 16 19.2 20.5 23 20.5C25.5 20.5 27.2 18.6 27.2 16C27.2 13.4 25.5 11.5 23 11.5C19.2 11.5 16.4 16 16 16C15.6 16 12.8 11.5 9 11.5Z"
          stroke="currentColor"
          stroke-width="2.6"
          stroke-linecap="round"
          stroke-linejoin="round"
        />
      </svg>
    </span>
  );
}
