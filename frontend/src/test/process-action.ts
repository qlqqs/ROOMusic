import { fireEvent, within } from "@testing-library/react";

type Scope = Pick<ReturnType<typeof within>, "findByRole" | "getByRole">;

/**
 * 处理表一行的做法下拉：在 scope 里找到含 label 这一项的下拉，选中它，返回读屏名为“开始{label}”的按钮。
 * 默认选中的那一项也可以用它取按钮。
 */
export async function processStart(scope: Scope, label: string): Promise<HTMLElement> {
  const option = (await scope.findByRole("option", { name: label })) as HTMLOptionElement;
  const select = option.closest("select");
  if (select === null) throw new Error(`“${label}”不在下拉里`);
  if (select.value !== option.value) fireEvent.change(select, { target: { value: option.value } });
  return scope.getByRole("button", { name: `开始${label}` });
}
