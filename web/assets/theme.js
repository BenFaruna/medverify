// Light and dark mode for every page.
//
// This file is a plain (parser-blocking) script in <head> on purpose: it sets
// data-theme before the first paint, so the correct palette is already in
// place when styles.css lands and there is no flash of the wrong theme.
//
// A stored choice wins. Without one the page follows the operating system,
// and keeps following it if it changes. The buttons start hidden in the
// markup and are revealed here, so a browser without JavaScript never shows a
// control that cannot work. The CSS keeps a prefers-color-scheme fallback for
// exactly that case.

(function () {
  "use strict";

  var STORAGE_KEY = "medverify-theme";
  var root = document.documentElement;
  var media =
    typeof window.matchMedia === "function"
      ? window.matchMedia("(prefers-color-scheme: dark)")
      : null;

  function readStored() {
    try {
      var value = window.localStorage.getItem(STORAGE_KEY);
      if (value === "light" || value === "dark") return value;
    } catch (error) {
      // Private mode or a blocked storage API: fall through to the system.
    }
    return null;
  }

  function systemTheme() {
    return media && media.matches ? "dark" : "light";
  }

  var stored = readStored();

  function syncButtons() {
    var isDark = root.dataset.theme === "dark";
    var label = isDark ? "Switch to light theme" : "Switch to dark theme";
    var buttons = document.querySelectorAll("[data-theme-toggle]");
    for (var i = 0; i < buttons.length; i += 1) {
      buttons[i].hidden = false;
      buttons[i].setAttribute("aria-label", label);
      buttons[i].title = label;
    }
  }

  function apply(theme) {
    root.dataset.theme = theme;
    root.style.colorScheme = theme;
    syncButtons();
  }

  // Before paint. Buttons are not parsed yet, so only the attribute is set.
  root.dataset.theme = stored || systemTheme();
  root.style.colorScheme = root.dataset.theme;

  function onToggle() {
    var next = root.dataset.theme === "dark" ? "light" : "dark";
    stored = next;
    try {
      window.localStorage.setItem(STORAGE_KEY, next);
    } catch (error) {
      // The choice still applies for this page view.
    }
    apply(next);
  }

  function start() {
    var buttons = document.querySelectorAll("[data-theme-toggle]");
    for (var i = 0; i < buttons.length; i += 1) {
      buttons[i].addEventListener("click", onToggle);
    }
    syncButtons();
  }

  function onSystemChange() {
    // Only follow the system while the visitor has not made a choice.
    if (!stored) apply(systemTheme());
  }

  if (media) {
    if (typeof media.addEventListener === "function") {
      media.addEventListener("change", onSystemChange);
    } else if (typeof media.addListener === "function") {
      media.addListener(onSystemChange);
    }
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", start, { once: true });
  } else {
    start();
  }
})();
