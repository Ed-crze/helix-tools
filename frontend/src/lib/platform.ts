/** The few things that read differently on a Mac. */
export const isMac = typeof navigator !== "undefined" && /Mac/i.test(navigator.platform || navigator.userAgent);

/** The modifier key in shortcuts: ⌘ on a Mac, Ctrl elsewhere. */
export const modKey = isMac ? "⌘" : "Ctrl";
