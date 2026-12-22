// shared/i18n 的公开入口：界面语言、词条与按语言的格式化器。
export { perLocale, regionNames, textCollator } from "./format";
export {
  applyLocale,
  currentLocale,
  LOCALE_STORAGE_KEY,
  LOCALE_SWITCH_ENABLED,
  LOCALES,
  resolveLocale,
  setAccountLocaleSync,
  setLocalePreference,
  useLocale,
  type Locale,
  type LocalePreference,
} from "./locale";
export { defineMessages, messagesFor, useMessages, type MessageCatalog, type Translation } from "./messages";
export { punct, punctuation } from "./punctuation";
