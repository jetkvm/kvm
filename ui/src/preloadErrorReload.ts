const STORAGE_KEY = "jetkvm.preloadErrorReloadAt";
export const RELOAD_GUARD_MS = 30_000;

function shouldReload(lastReloadAt: string | null, now: number): boolean {
  const last = Number(lastReloadAt);
  if (lastReloadAt === null || !Number.isFinite(last)) return true;
  return now - last >= RELOAD_GUARD_MS || now < last;
}

export function reloadOnPreloadError(win: Window = window, now: () => number = Date.now) {
  win.addEventListener("vite:preloadError", () => {
    try {
      const at = now();
      if (!shouldReload(win.sessionStorage.getItem(STORAGE_KEY), at)) return;
      win.sessionStorage.setItem(STORAGE_KEY, String(at));
    } catch {
      return;
    }
    win.location.reload();
  });
}
