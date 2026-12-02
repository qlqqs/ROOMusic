# 设计：排队标签页接管出声锁

## 边界

只改前端 `frontend/src/features/player/zones/`，服务端不动。

- `device.ts`：`LockManagerLike.request` 的选项增加 `steal?: boolean`。
- 新增 `output-lock.ts`：负责持有、排队、抢锁和被抢检测，不依赖 store，方便用假锁和假计时器单测。
- `controller.ts`：`requestOutput` 改为调用 `output-lock.ts`，传入
  - 何时可以接管：本机设备 `online === false`，且页面可见；
  - 状态变化的订阅：store 变化和页面可见性变化；
  - 拿到锁后创建输出端；
  - 锁被抢后停掉输出端。

## 流程

1. `request(name, {ifAvailable: true})` 拿到锁：创建输出端（`takeover: false`），一直持有，直到 `stopOutput` 释放。
2. 拿不到锁：用独立的 `AbortController` 排队等锁（`signal` 跟随卸载）。同时订阅状态变化：
   - 条件成立就开始计时 5 秒，条件不成立就取消计时；
   - 计时结束时再核对一次条件，然后中止排队请求，改发 `request(name, {steal: true})`，拿到后以 `takeover: true` 创建输出端。
3. 被抢：锁请求以 AbortError 结束，且当时正持有锁，就调用 `onLost`：
   - 控制器清掉 `releaseOutputLock`，调用 `stopOutput`；
   - 然后重新走 `requestOutput`，排在新持有者后面。
   - 自己中止的排队请求不算被抢，用“是否正持有”这个标志区分。
4. 卸载（`signal` 中止）：清掉计时器和订阅，中止排队；正持有时按原逻辑由 `stopOutput` 释放。

## 竞态

- 冻结的页面醒来时，可能先收到事件流快照，后收到锁被抢的通知：
  - 若它先按“设备不在本会话”重新认领，会顶掉新页面的会话；
  - 新页面回报时收到 `output_superseded`，走原有的 `onSuperseded` 停声，并释放锁；
  - 旧页面随后收到被抢通知，停声并重新排队，再拿到空出来的锁、认领出声。
  - 最终只有一个页面出声，不会卡住。这一点记录在案，不另加处理。
- 服务端对旧会话的迟到释放不做处理（`ReleaseOutput` 遇到 `outputError` 直接返回），新会话不受影响。

## 回滚

撤销本次前端提交即可，没有数据或接口变化。
