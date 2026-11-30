import { useSyncExternalStore } from "react";

/** The theme a user picks: a fixed one, or the operating system's. */
export type Theme = "light" | "dark" | "system";

/** The theme in effect once "system" is resolved. */
export type ResolvedTheme = "light" | "dark";

/**
 * The localStorage key holding the user's choice. public/theme-init.js
 * reads the same key before the app loads.
 */
export const THEME_STORAGE_KEY = "flowalyzer-theme";

export const themeOptions: { value: Theme; label: string }[] = [
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
  { value: "system", label: "System" },
];

function isTheme(v: unknown): v is Theme {
  return v === "light" || v === "dark" || v === "system";
}

function readStoredTheme(): Theme {
  try {
    const v = localStorage.getItem(THEME_STORAGE_KEY);
    return isTheme(v) ? v : "system";
  } catch {
    return "system";
  }
}

function darkQuery(): MediaQueryList | undefined {
  return typeof window.matchMedia === "function"
    ? window.matchMedia("(prefers-color-scheme: dark)")
    : undefined;
}

let current: Theme | undefined;
const listeners = new Set<() => void>();

/** Returns the user's theme choice; "system" when none is saved. */
export function getTheme(): Theme {
  current ??= readStoredTheme();
  return current;
}

/** Returns the theme in effect, following the OS for "system". */
export function getResolvedTheme(): ResolvedTheme {
  const theme = getTheme();
  if (theme !== "system") {
    return theme;
  }
  return darkQuery()?.matches ? "dark" : "light";
}

function update() {
  document.documentElement.classList.toggle("dark", getResolvedTheme() === "dark");
  for (const l of listeners) {
    l();
  }
}

/** Saves the user's theme choice for this browser and applies it. */
export function setTheme(theme: Theme) {
  current = theme;
  try {
    if (theme === "system") {
      localStorage.removeItem(THEME_STORAGE_KEY);
    } else {
      localStorage.setItem(THEME_STORAGE_KEY, theme);
    }
  } catch {
    // Without storage, the choice lasts until the page is reloaded.
  }
  update();
}

let started = false;

/**
 * Applies the theme and keeps it current: it follows OS changes while the
 * choice is "system", and choices made in other tabs. Call once at startup.
 */
export function initTheme() {
  update();
  if (started) {
    return;
  }
  started = true;
  darkQuery()?.addEventListener("change", () => {
    if (getTheme() === "system") {
      update();
    }
  });
  window.addEventListener("storage", (e) => {
    if (e.key === THEME_STORAGE_KEY || e.key === null) {
      current = readStoredTheme();
      update();
    }
  });
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/** The user's theme choice, updated when it changes. */
export function useTheme(): Theme {
  return useSyncExternalStore(subscribe, getTheme);
}

/** The theme in effect, updated when the choice or the OS theme changes. */
export function useResolvedTheme(): ResolvedTheme {
  return useSyncExternalStore(subscribe, getResolvedTheme);
}
