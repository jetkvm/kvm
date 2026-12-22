import { useMemo, useState } from "react";

import notifications from "@/notifications";
import { deleteCookie, map_locale_code_to_name } from "@/utils";
import { keyboardThemeIds, keyboardThemes } from "@components/keyboardThemes";
import { RadioThumb, RadioThumbs } from "@components/RadioThumbs";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import {
  type TerminalTheme,
  selectedTerminalTheme,
  terminalThemeNames,
  terminalThemes,
} from "@components/terminalThemes";
import { ThemeArt } from "@components/ThemeArt";
import { KeyboardThemeArt } from "@components/VirtualKeyboard";
import { useSettingsStore } from "@hooks/stores";
import usePhoneLayout from "@hooks/usePhoneLayout";
import { type Theme, useTheme } from "@hooks/useTheme";
import { m } from "@localizations/messages.js";
import { getLocale, setLocale, locales, baseLocale } from "@localizations/runtime.js";

function TerminalThemeArt({ name }: { name: TerminalTheme }) {
  const theme = terminalThemes[name];
  return (
    <span
      aria-hidden
      className="block size-full px-1.5 py-1 text-left font-mono text-[8px] leading-[9px]"
      style={{ background: theme.background, color: theme.foreground }}
    >
      <span style={{ color: theme.green }}>$</span> ls
      <span className="block" style={{ color: theme.brightBlue }}>
        bin <span style={{ color: theme.yellow }}>etc</span>
      </span>
      <span style={{ color: theme.green }}>$</span>{" "}
      <span style={{ background: theme.cursor }}>&nbsp;</span>
    </span>
  );
}

export default function SettingsAppearanceRoute() {
  const [currentTheme, setTheme] = useTheme();

  const settings = useSettingsStore();
  const isPhone = usePhoneLayout();

  const themes: { value: Theme; title: string }[] = [
    { value: "system", title: m.appearance_theme_system() },
    { value: "light", title: m.appearance_theme_light() },
    { value: "dark", title: m.appearance_theme_dark() },
  ];

  const [currentLocale, setCurrentLocale] = useState(getLocale());

  const localeOptions = useMemo(() => {
    return (["", ...locales] as const).map(code => {
      const [localizedName, nativeName] = map_locale_code_to_name(code);
      // don't repeat the name if it's the same in both locales (or blank)
      const label =
        nativeName && nativeName !== localizedName
          ? `${localizedName} - ${nativeName}`
          : localizedName;
      return { value: code, label: label };
    });
  }, []);

  const handleLocaleChange = (newLocale: string) => {
    if (newLocale === currentLocale) return;

    let validLocale = newLocale as (typeof locales)[number];

    if (newLocale !== "") {
      if (!locales.includes(validLocale)) {
        validLocale = baseLocale;
      }

      setLocale(validLocale); // tell the i18n system to change locale
    } else {
      deleteCookie("JETKVM_LOCALE", "", "/"); // delete the cookie that the i18n system uses to store the locale
      window.location.reload();
    }

    setCurrentLocale(validLocale);
    notifications.success(m.locale_change_success({ locale: validLocale || m.locale_auto() }));
  };

  return (
    <>
      <SettingsPageHeader
        title={m.appearance_title()}
        description={m.appearance_page_description()}
      />

      <SettingsSection>
        <SettingsItem title={m.appearance_theme()}>
          <RadioThumbs label={m.appearance_theme()} value={currentTheme} onChange={setTheme}>
            {themes.map(({ value, title }) => (
              <RadioThumb key={value} value={value} title={title}>
                <ThemeArt theme={value} />
              </RadioThumb>
            ))}
          </RadioThumbs>
        </SettingsItem>
        <SettingsItem
          title={m.appearance_terminal_theme()}
          className="max-[450px]:[&_[role=radiogroup]]:max-w-48"
        >
          <RadioThumbs
            label={m.appearance_terminal_theme()}
            value={selectedTerminalTheme(settings)}
            onChange={settings.setTerminalTheme}
          >
            {terminalThemeNames.map(name => (
              <RadioThumb key={name} value={name} title={name}>
                <TerminalThemeArt name={name} />
              </RadioThumb>
            ))}
          </RadioThumbs>
        </SettingsItem>
        {!isPhone && (
          <SettingsItem title={m.virtual_keyboard_header()}>
            <RadioThumbs
              label={m.virtual_keyboard_header()}
              value={settings.keyboardTheme}
              onChange={settings.setKeyboardTheme}
            >
              {keyboardThemeIds.map(id => (
                <RadioThumb key={id} value={id} title={keyboardThemes[id].name()}>
                  <KeyboardThemeArt themeId={id} />
                </RadioThumb>
              ))}
            </RadioThumbs>
          </SettingsItem>
        )}
        <SettingsItem
          badge="Beta"
          badgeTheme="info"
          title={m.user_interface_language_title()}
          description={m.user_interface_language_description()}
        >
          <Select
            size="SM"
            value={currentLocale}
            options={localeOptions}
            onChange={next => {
              handleLocaleChange(next);
            }}
          />
        </SettingsItem>
        <SettingsItem
          title={m.appearance_hide_status_bar()}
          description={m.appearance_hide_status_bar_description()}
        >
          <Switch
            checked={settings.hideStatusBar}
            onChange={e => settings.setHideStatusBar(e.target.checked)}
          />
        </SettingsItem>
      </SettingsSection>
    </>
  );
}
