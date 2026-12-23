import { decode as d } from "../../../shared/api";
import { LOCALES } from "../../../shared/i18n";

export const userRoles = ["admin", "user"] as const;
export type UserRole = (typeof userRoles)[number];

// /auth/me、/auth/login 与 /setup/admin 都返回这一结构。用户 ID 是查看者的标识；用户名唯一，但只用来显示。
const viewerDecoder = d.object({
  id: d.uuid(),
  username: d.string({ min: 1 }),
  role: d.oneOf(userRoles),
  // 账号语言：管家按它写回复；还没设过时为 null，由应用补写当前界面语言。
  locale: d.nullable(d.oneOf(LOCALES)),
});

export const decodeViewer = d.defineDecoder(viewerDecoder);
export type ViewerDTO = d.Infer<typeof viewerDecoder>;

const setupStatusDecoder = d.object({ setup_required: d.boolean() });

export const decodeSetupStatus = d.defineDecoder(setupStatusDecoder);
export type SetupStatusDTO = d.Infer<typeof setupStatusDecoder>;

// PUT /auth/me/locale 成功是 204，没有响应体。
export const decodeLocaleSaved = d.defineDecoder((): null => null);

export const decodeLoggedOut = d.defineDecoder(d.object({ logged_out: d.literal(true) }));

// POST /auth/password 成功：当前会话不变，本人的其他会话已被撤销。
export const decodePasswordChanged = d.defineDecoder(d.object({ password_changed: d.literal(true) }));
