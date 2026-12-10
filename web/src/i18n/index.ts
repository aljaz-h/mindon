// Translation layer. Strings live in catalogs keyed by a stable id; English
// is the source and the fallback. Add a language by copying en.ts to
// <code>.ts, translating the values and registering it in `catalogs`.
//
// Values may contain {name} placeholders, and plural forms as an object
// keyed by Intl.PluralRules categories ("one", "other", …) chosen by the
// `count` variable.
import { en, type Messages } from "./en";

export type MessageKey = keyof typeof en;
type Catalog = Partial<Record<MessageKey, Messages[MessageKey]>>;

const catalogs: Record<string, Catalog> = { en };

/** The best catalog for the browser's languages; English otherwise. */
function pickLocale(langs: readonly string[]): string {
  for (const l of langs) {
    const code = l.toLowerCase();
    if (catalogs[code]) return code;
    const base = code.split("-")[0];
    if (catalogs[base]) return base;
  }
  return "en";
}

let locale = pickLocale(typeof navigator === "undefined" ? [] : navigator.languages ?? [navigator.language]);

export function currentLocale() {
  return locale;
}

/** Switch language (tests, or a future language picker). */
export function setLocale(code: string) {
  locale = catalogs[code] ? code : "en";
  if (typeof document !== "undefined") document.documentElement.lang = locale;
}

/** Register a catalog at runtime. */
export function addCatalog(code: string, c: Catalog) {
  catalogs[code] = c;
}

type Vars = Record<string, string | number>;

/** Translate a message, filling {placeholders}. */
export function t(key: MessageKey, vars?: Vars): string {
  const msg = catalogs[locale]?.[key] ?? en[key];
  let s: string;
  if (typeof msg === "string") {
    s = msg;
  } else {
    const n = Number(vars?.count ?? 0);
    const forms = msg as Record<string, string>;
    s = forms[new Intl.PluralRules(locale).select(n)] ?? forms.other;
  }
  if (!vars) return s;
  return s.replace(/\{(\w+)\}/g, (m, name: string) => (name in vars ? String(vars[name]) : m));
}
