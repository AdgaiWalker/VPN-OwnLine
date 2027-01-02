export const formVal = (e: Event, k: string) =>
  String(new FormData(e.currentTarget as HTMLFormElement).get(k) || "");

export const syncApplied = (mode: unknown) =>
  mode === "applied_local" || mode === "applied_remote";

export function isIosClient(): boolean {
  if (typeof navigator === "undefined") return false;
  return /iPhone|iPad|iPod/i.test(navigator.userAgent || "");
}

export function maskSubUrl(url: string): string {
  if (!url) return "订阅链接未就绪";
  return url.replace(/(\/s\/)([^/?#]+)/, "$1••••••••");
}
