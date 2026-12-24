import { clearToken } from "../api/token";
import { LOCALES, useI18n, type Locale } from "../i18n";
import { THEMES, useTheme, type ThemePreference } from "../theme";
import { Icon } from "./ui/icons";

/** The reader's settings, in the header of the console and of the portal: language, theme, sign out. */
export function Settings() {
  const { t, locale, setLocale } = useI18n();
  const { theme, setTheme } = useTheme();
  return (
    <div className="settings">
      <label>
        <span className="sr-only">{t("settings.language")}</span>
        <select value={locale} onChange={(e) => setLocale(e.target.value as Locale)}>
          {LOCALES.map((l) => (
            <option key={l} value={l} lang={l}>
              {l.toUpperCase()}
            </option>
          ))}
        </select>
      </label>
      <label>
        <span className="sr-only">{t("settings.theme")}</span>
        <select value={theme} onChange={(e) => setTheme(e.target.value as ThemePreference)}>
          {THEMES.map((th) => (
            <option key={th} value={th}>
              {t(`theme.${th}`)}
            </option>
          ))}
        </select>
      </label>
      <button type="button" className="ghost" onClick={clearToken}>
        <Icon name="signOut" />
        {t("settings.signOut")}
      </button>
    </div>
  );
}
