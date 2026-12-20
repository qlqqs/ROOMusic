# 设计要点

- F1：
  - 进度条组件内部维护 dragging 和预览值。拖动时显示预览值，onChange 不调 engine.seek；pointerup、键盘操作结束或 change 结束时提交一次。
  - controller 的命令链里，同类 seek 只保留最后一条：未发出的旧 seek 被替换。
- F2：start 同步切到 starting。createBatch 失败就回到 selecting 并显示错误；成功后进入 sending。轮询遇到 4xx 就终止。
- F4：
  - 行高固定的话，用简单的窗口化：容器 scrollTop 除以行高，得出可见区间，再加上下各 10 行的余量。
  - 行高不固定的话，改为每次渲染 200 条，滚到底部时再追加 200 条，打开时先把当前项所在的那一段渲染出来。
- F5：answer 的 Markdown 渲染用 React.memo，按回合 ID 和内容比较；run-store 的选择器只选当前会话。
