// Four themes. The colours themselves live in app.css as CSS variables, so a
// theme is nothing more than a data-theme attribute on <html>.
export type ThemeId = "burgundy" | "glacier" | "silver" | "black";

export interface ThemeInfo {
  id: ThemeId;
  name: string;
  note: string;
}

export const THEMES: ThemeInfo[] = [
  { id: "burgundy", name: "Burgundy", note: "Deep wine and rose" },
  { id: "glacier", name: "Glacier", note: "Pale icy blue" },
  { id: "silver", name: "Silver", note: "Soft brushed grey" },
  { id: "black", name: "Black", note: "Pure dark, the default" },
];

const KEY = "helix.theme";
const isTheme = (v: unknown): v is ThemeId => THEMES.some((t) => t.id === v);

class ThemeStore {
  current = $state<ThemeId>("black");

  /** Call once at startup, before the first paint. */
  init() {
    try {
      const saved = localStorage.getItem(KEY);
      if (isTheme(saved)) this.current = saved;
    } catch {
      /* storage unavailable: stay on the default */
    }
    this.apply();
  }

  set(id: ThemeId) {
    this.current = id;
    this.apply();
    try {
      localStorage.setItem(KEY, id);
    } catch {
      /* not fatal: the theme just will not be remembered */
    }
  }

  private apply() {
    document.documentElement.dataset.theme = this.current;
  }
}

export const theme = new ThemeStore();
