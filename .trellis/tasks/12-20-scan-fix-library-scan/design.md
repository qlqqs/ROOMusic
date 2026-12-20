# 设计要点

- R2：
  - 优先“prepare 时按值复制”。scanAudio 携带该文件的写回基线快照，例如 youngUntil 需要的时间与指纹。worker 只读快照，apply 仍在调用方协程里维护 map。
  - 不加锁。加锁会把扫描串行化，也掩盖了“共享可变状态”这个根因。
- R12a：
  - SplitGenres 对单条值调用，结果并入有序去重集合，集合用 map 做已见键。
  - 上限按条数设，例如 64，超出的丢弃并在解析结果里留一个可观察的标记。先看现有解析结果有没有“截断”字段；没有就只记日志，不加新字段。
- L4：用 `grep -rn O_NOFOLLOW backend/internal/library` 找现有的安全打开函数，扫描路径改用它。读取上限沿用现有常量。
- L8a：
  - 匹配函数输入音频文件名和候选文件名，输出是否为同名歌词；NFC 加不分大小写，扩展名集合只定义一处。
  - tagwriteback 不能依赖 library 时，把函数放到两者都能依赖的低层包（例如 library/parser 或已有的路径工具包），以依赖门禁为准。
- TagLib：
  - 缓存目录参考插件的 store.go，放数据目录下的子目录，权限 0700。数据目录由调用方传入，不在 third_party 里读环境变量。
  - 若 TagLib 初始化发生在拿到配置之前，改成由组合根传入。
  - 超时：用 context 加 wazero 的 `WithCloseOnContextDone(true)`。
  - 内存上限：`WithMemoryLimitPages`，每页 64 KiB。
