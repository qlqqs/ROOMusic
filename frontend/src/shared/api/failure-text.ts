import { messagesFor } from "../i18n";
import { failureOf, type ApiFailure } from "./errors";
import { apiMessages } from "./messages";

export type FailureContext = "read" | "write";

export type FailureTextOptions = {
  /** 写请求遇到网络失败时结果未知，措辞不同于读请求。 */
  context?: FailureContext | undefined;
  /** 按错误码覆盖后端错误的文案；只对 http 失败生效。 */
  messages?: Readonly<Record<string, string>> | undefined;
};

export type FailureDescription = { message: string; requestId: string | null };

/** 后端错误码对应的通用文案；origin_*：写请求的 Origin 与服务器信任的访问地址不一致（例如经 IP 访问而部署配置了公网地址）。 */
function httpMessage(code: string): string | undefined {
  const m = messagesFor(apiMessages);
  switch (code) {
    case "unauthorized":
      return m.unauthorized;
    case "forbidden":
      return m.forbidden;
    case "not_found":
      return m.notFound;
    case "method_not_allowed":
      return m.methodNotAllowed;
    case "database_unavailable":
      return m.databaseUnavailable;
    case "origin_forbidden":
    case "origin_required":
      return m.wrongOrigin;
    default:
      return undefined;
  }
}

/** 把请求失败转成当前界面语言的文字；界面按错误码选文案，不比较后端 message 的字符串。未知错误码时显示后端原文。 */
export function describeFailure(failure: ApiFailure, options: FailureTextOptions = {}): FailureDescription {
  const m = messagesFor(apiMessages);
  switch (failure.kind) {
    case "aborted":
      return { message: m.aborted, requestId: null };
    case "network":
      if (failure.notSent === true) return { message: m.offline, requestId: null };
      return {
        message:
          options.context === "write"
            ? m.writeOutcomeUnknown
            : m.unreachable,
        requestId: failure.requestId,
      };
    case "invalid_response":
      return {
        message: m.invalidResponse,
        requestId: failure.requestId,
      };
    case "http": {
      const requestId = failure.requestId === "" ? null : failure.requestId;
      const override = options.messages?.[failure.code];
      if (override !== undefined) return { message: override, requestId };
      const known = httpMessage(failure.code);
      if (known !== undefined) return { message: known, requestId };
      if (failure.status >= 500) return { message: m.serverError, requestId };
      return { message: failure.message === "" ? m.requestFailed : failure.message, requestId };
    }
  }
}

/** 任意抛出的错误：不是 ApiError 时按未预期的错误显示。 */
export function describeError(error: unknown, options: FailureTextOptions = {}): FailureDescription {
  const failure = failureOf(error);
  return failure === null ? { message: messagesFor(apiMessages).unknownError, requestId: null } : describeFailure(failure, options);
}
