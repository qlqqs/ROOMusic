export default {
  testDir: "/home/qlqq/workspace/.worktrees/ROOMusic/ROOMusic/ui-polish-components/frontend/e2e",
  testIgnore: "zz-shots.spec.ts",
  fullyParallel: true,
  workers: 4,
  reporter: "line",
  outputDir: "/home/qlqq/workspace/.worktrees/ROOMusic/ROOMusic/ui-polish-components/temp/ui-polish/e2e-results",
  use: {
    baseURL: "http://127.0.0.1:4192",
    locale: "zh-CN",
    trace: "retain-on-failure",
    browserName: "chromium",
    viewport: { width: 1280, height: 720 },
    deviceScaleFactor: 1,
    isMobile: false,
    hasTouch: false,
  },
};
