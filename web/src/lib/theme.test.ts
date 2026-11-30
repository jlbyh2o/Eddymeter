import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import script from "../../public/theme-init.js?raw";

// A stand-in for the browser's prefers-color-scheme media query, which
// jsdom does not implement.
function mockColorScheme(dark: boolean) {
  const listeners = new Set<() => void>();
  const query = {
    matches: dark,
    addEventListener: (_: string, l: () => void) => listeners.add(l),
    removeEventListener: (_: string, l: () => void) => listeners.delete(l),
  };
  vi.stubGlobal(
    "matchMedia",
    vi.fn(() => query),
  );
  return {
    set(value: boolean) {
      query.matches = value;
      for (const l of listeners) {
        l();
      }
    },
  };
}

/** Loads a fresh copy of the module, as a page load would. */
async function loadTheme() {
  vi.resetModules();
  return import("./theme");
}

const root = document.documentElement;

beforeEach(() => {
  localStorage.clear();
  root.classList.remove("dark");
  vi.spyOn(window, "addEventListener");
});

afterEach(() => {
  // Each fresh copy of the module adds its own storage listener; remove
  // them so earlier copies don't react to later tests' events.
  for (const [type, listener] of vi.mocked(window.addEventListener).mock.calls) {
    window.removeEventListener(type, listener);
  }
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("theme", () => {
  it("follows the operating system by default", async () => {
    const os = mockColorScheme(true);
    const theme = await loadTheme();
    theme.initTheme();
    expect(theme.getTheme()).toBe("system");
    expect(root).toHaveClass("dark");

    os.set(false);
    expect(theme.getResolvedTheme()).toBe("light");
    expect(root).not.toHaveClass("dark");
  });

  it("saves a fixed choice and ignores the operating system", async () => {
    const os = mockColorScheme(false);
    const theme = await loadTheme();
    theme.initTheme();
    theme.setTheme("dark");
    expect(localStorage.getItem(theme.THEME_STORAGE_KEY)).toBe("dark");
    expect(root).toHaveClass("dark");

    os.set(false);
    expect(root).toHaveClass("dark");

    theme.setTheme("light");
    expect(localStorage.getItem(theme.THEME_STORAGE_KEY)).toBe("light");
    expect(root).not.toHaveClass("dark");
  });

  it("forgets the choice when set back to system", async () => {
    mockColorScheme(false);
    const theme = await loadTheme();
    theme.setTheme("dark");
    theme.setTheme("system");
    expect(localStorage.getItem(theme.THEME_STORAGE_KEY)).toBeNull();
    expect(root).not.toHaveClass("dark");
  });

  it("restores the saved choice on the next page load", async () => {
    mockColorScheme(false);
    localStorage.setItem("flowalyzer-theme", "dark");
    const theme = await loadTheme();
    theme.initTheme();
    expect(theme.getTheme()).toBe("dark");
    expect(root).toHaveClass("dark");
  });

  it("ignores an unknown saved value", async () => {
    mockColorScheme(false);
    localStorage.setItem("flowalyzer-theme", "sepia");
    const theme = await loadTheme();
    expect(theme.getTheme()).toBe("system");
  });

  it("picks up a choice made in another tab", async () => {
    mockColorScheme(false);
    const theme = await loadTheme();
    theme.initTheme();
    localStorage.setItem(theme.THEME_STORAGE_KEY, "dark");
    window.dispatchEvent(new StorageEvent("storage", { key: theme.THEME_STORAGE_KEY }));
    expect(theme.getTheme()).toBe("dark");
    expect(root).toHaveClass("dark");
  });
});

describe("theme-init.js", () => {
  // The script runs before the app, in the page's global scope.
  const run = () => new Function(script)();

  it("applies the saved choice", () => {
    mockColorScheme(false);
    localStorage.setItem("flowalyzer-theme", "dark");
    run();
    expect(root).toHaveClass("dark");

    localStorage.setItem("flowalyzer-theme", "light");
    mockColorScheme(true);
    run();
    expect(root).not.toHaveClass("dark");
  });

  it("follows the operating system without a saved choice", () => {
    mockColorScheme(true);
    run();
    expect(root).toHaveClass("dark");
  });

  it("uses the same storage key as the app", async () => {
    const theme = await loadTheme();
    expect(script).toContain(`"${theme.THEME_STORAGE_KEY}"`);
  });
});
