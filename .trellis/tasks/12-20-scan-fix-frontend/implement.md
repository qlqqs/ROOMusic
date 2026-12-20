# 执行计划

- 主代理在独立工作目录 fix/scan-frontend 里实现。
- 实现顺序：F3 → F7 → F8 → F9 → F6 → F10 → D8 → F11 → F1 → F2 → F4 → F5 → 后端对应的界面。
- 后端对应的界面要等身份、播放子任务的接口定下来再做。
- 测试代理读本 prd 与主代理的改动说明，补 vitest 用例，重点是 F1、F2、F4、F7、F8、F11。
- 验证：
  - `npm run typecheck`；
  - `npm run lint`；
  - 只跑改动文件对应的 vitest 用例，不跑全套；
  - 动了接口解码器就跑 `src/test/api-contract.test.ts`；
  - 构建到 temp 目录，核对首屏预加载的块。
