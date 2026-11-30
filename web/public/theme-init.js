// Applies the saved theme before the page renders, so a dark theme doesn't
// flash light while the app loads. It is a separate file rather than an
// inline script because the Content-Security-Policy allows only scripts
// from the server itself. Keep the storage key and values in sync with
// src/lib/theme.ts.
(() => {
  let theme = null;
  try {
    theme = localStorage.getItem("flowalyzer-theme");
  } catch {
    // Storage can be unavailable (for example, blocked by the browser).
  }
  const dark =
    theme === "dark" ||
    (theme !== "light" &&
      typeof matchMedia === "function" &&
      matchMedia("(prefers-color-scheme: dark)").matches);
  document.documentElement.classList.toggle("dark", dark);
})();
