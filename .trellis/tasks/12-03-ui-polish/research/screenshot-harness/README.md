# 截图对照工具

`shots.spec.ts` 用 e2e 的受控后端（合成数据）把 75 个页面状态各截三套：1440px 浅色、1440px 深色、390px 窄屏。长页面会沿主内容滚动多截几屏。
三批样式改动都用它做改前、改后对照。不启动任何实例，不读真实数据。

## 用法（在任务工作目录里）

1. 把脚本复制成 `frontend/e2e/zz-shots.spec.ts`。用完删掉，不要提交；文件名不能是 `*.spec.ts` 以外的形式，否则默认配置找不到它。
2. 构建并预览。输出放在 `temp/` 下，不要用默认的 `backend/cmd/roomusic/web/dist`，以免影响别的会话：
   ```bash
   cd frontend
   mise exec -- npx vite build --outDir ../temp/ui-polish/build --emptyOutDir
   env -u HTTP_PROXY -u http_proxy -u HTTPS_PROXY -u https_proxy -u ALL_PROXY -u all_proxy \
     mise exec -- npx vite preview --outDir ../temp/ui-polish/build --host 127.0.0.1 --port 4192 --strictPort &
   ```
3. 写一份只给本次用的 Playwright 配置，放在 `temp/` 下，例如 `temp/ui-polish/shots.config.ts`：
   - `testDir` 指向工作目录的 `frontend/e2e`，`testMatch: "zz-shots.spec.ts"`；
   - `use.baseURL` 用 `http://127.0.0.1:4192`；
   - 不写 `webServer`。
4. 在 `frontend/` 里运行。`SHOTS_OUT` 是输出目录，相对当前目录 `frontend/`，缺省为 `../temp/ui-polish/shots`：
   ```bash
   SHOTS_OUT=../temp/ui-polish/shots-base \
   env -u HTTP_PROXY -u http_proxy -u HTTPS_PROXY -u https_proxy -u ALL_PROXY -u all_proxy NO_PROXY=127.0.0.1,localhost \
   LD_LIBRARY_PATH=<仓库>/temp/ci-browser-libs/root/usr/lib/x86_64-linux-gnu \
   mise exec -- npx playwright test --config ../temp/ui-polish/shots.config.ts
   ```
   只截一套时加 `--grep wide-light`。浏览器系统库与中文字体的准备见 `docs/development-environment.md` 的“浏览器测试与截图”。
5. 结束时停掉预览进程，删掉 `zz-shots.spec.ts`。

## 已知

- 场景 `61`–`76` 用 `page.route` 补了接口模拟里没有的数据：网络、第三方客户端、听歌同步、插件列表、局域网设备、评分、上传。样本取自 `backend/internal/app/testdata/api-samples/`。
- 2026-12-03 在 `c25525b2` 上验证：宽屏 74 个场景全部通过，共 88 张。

## e2e 与比对（第 1 批补充）

- `e2e.config.ts`：用自己的预览端口跑 e2e，不用默认配置（默认配置用共用端口 4173 并复用已有服务）。配置放在 `temp/` 下时不能 `import "@playwright/test"`，因为解析不到这个包，所以浏览器参数直接写在 `use` 里。路径按当次的工作目录改。
- 要判断失败是不是基线就有：用 `git archive <基线> frontend` 解到 `temp/` 下，把 `node_modules` 软链过去，构建后在另一个端口预览，用同样的配置（只改端口）跑失败的用例。
- `pixdiff.mjs <目录A> <目录B> <清单> <输出目录>`：逐像素比对同名截图，输出 `summary.json` 和三联图（A、B、标红差异）。左上角标志会有 2 到 5 像素的渲染噪点，可以忽略。
- `crop.mjs <目录A> <目录B> <输出目录> "<名字> x y 宽 高" …`：按原尺寸裁同一区域，A 在上、B 在下，适合目测细节。
- 两个脚本都要复制到 `frontend/` 下再用 `mise exec -- node` 运行（需要解析到 playwright），用完删掉。
