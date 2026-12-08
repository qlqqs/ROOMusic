# DFF 支持 DST 压缩：技术设计

## 1. 边界与依赖方向

```
library/parser ──┐
playback (render_source / analysis / fingerprints) ──┤
playback/dsdpcm ─┴─> playback/dsdio ──> playback/dsdio/dst（新）
```

- 新包 `backend/internal/playback/dsdio/dst`：纯 DST 帧解码，不认识 DFF 容器、不读文件、不做 PCM 转换。只依赖标准库。
- `playback/dsdio`：负责 DST 的容器事实（Probe）和帧定位，`Reader` 内部调用 `dst.Decoder`，对外接口不变。
- 上层（parser、dsdpcm、render、分析）只通过 `dsdio.Layout` 和 `dsdio.Reader` 接触 DST，不导入 `dst` 包。唯一例外是 parser 的指纹类型要按 `Layout.Encoding` 区分。
- 实现完成后删掉 dsdio 中 DST 的 `UnsupportedEncodingError` 分支；`UnsupportedEncodingError` 类型保留给其他未知压缩类型。

## 2. `dst` 包接口

```go
package dst

// Decoder 解码单个 DST 帧。帧之间没有状态依赖，任意帧可单独解码；不可并发调用。
type Decoder struct { /* 滤波表、概率表、状态，全部预分配 */ }

// NewDecoder 校验 channels 为 1–6、sampleRate 为 44100 的 64/128/256 倍。
func NewDecoder(channels, sampleRate int) (*Decoder, error)

// FrameBytes 是每声道每帧的字节数：588 × (sampleRate/44100) / 8。
func (d *Decoder) FrameBytes() int

// Decode 把一帧解到 out，len(out) 必须为 FrameBytes()*channels。
// 输出按 DFF 交错排列：第 i 个字节帧中声道 ch 的字节位于 out[i*channels+ch]，MSB 在前。
// 未压缩帧负载必须正好一帧，否则返回 ErrCorrupt（不补静音，见 R7）。
func (d *Decoder) Decode(frame []byte, out []byte) error

var (
	ErrCorrupt     = errors.New("dst: corrupt frame")      // 位流越界、表值越界、保留位非零等
	ErrUnsupported = errors.New("dst: unsupported feature") // FFmpeg 也不支持的三类分段
)
```

返回的错误用 `fmt.Errorf("%w: ...", ErrCorrupt)` 附带具体原因，调用方用 `errors.Is` 区分。

### 算法要点（对照 `temp/dst-research/dstdec.c`）

- 位读取器：MSB 在前，读越界返回 `ErrCorrupt`（FFmpeg 的 get_bits 越界会读到零，Go 版要显式报错，否则损坏帧会静默输出杂音）。
- 帧头：第 1 位为 0 表示未压缩帧，之后 1 位跳过、6 位必须为 0，余下字节是交错的 DSD 数据。
- 分段三个标志位必须都为 1，否则返回 `ErrUnsupported`。
- 映射 `read_map`、半概率、滤波系数表（长度 7 位、系数 9 位有符号）、概率表（长度 6 位、系数 7 位无符号加 1）、预测编码（`code_pred_coeff` 三组系数与 Rice 编码 `get_ur_golomb_jpegls` 加符号位）与 FFmpeg 一致。
- `build_filter` 把每组系数展开成 16×256 的查表；结果超出 int16 时返回 `ErrCorrupt`。
- 算术解码 `ac_init` / `ac_get` 与 FFmpeg 一致；状态寄存器每帧初始化为 0xAA，每声道 128 位，用两个 `uint64` 表示，移位方式与 FFmpeg 的 `status` 数组等价。
- 性能：滤波查表和状态都放在 Decoder 里预分配，Decode 中不分配内存。预测值的 16 次查表展开写，不用闭包或接口调用。达不到 R8 时再考虑按字节批量更新状态等优化，先测再改。

### 许可

`dst` 包的源文件头写明：基于 FFmpeg `libavcodec/dstdec.c`（Copyright (c) 2014 Peter Ross，LGPL-2.1-or-later），依 LGPL-2.1 第 3 条改按 GPL 发布，与本项目一起以 AGPL-3.0 分发。`THIRD-PARTY-NOTICES.md` 增加一行。

## 3. `dsdio` 改动

### Layout

```go
type Encoding uint8
const (
	EncodingDSD Encoding = iota // 零值即未压缩，DSF 与原始 DFF 不用改
	EncodingDST
)

type Layout struct {
	// ... 现有字段
	Encoding  Encoding
	DSTFrames uint32 // FRTE 帧数；仅 DST
	DSTIndex  Chunk  // DSTI 块的范围；没有时为零值
}
```

- `Layout` 必须保持可用 `==` 比较（`render/decoder_dsd.go:61` 按值比较 Layout），不能加切片或指针。帧偏移缓存放在 `Reader` 里。
- DST 时 `DataStart/DataEnd` 是 `DST ` 块负载范围；`Samples = DSTFrames × 588 × (Rate/44100)`；`BitOrder=MSBFirst`。
- `validate()` 对 DST 跳过“ByteFrames 不超过负载字节数”的检查，改为校验 `DSTFrames > 0`、`Rate` 为 44100 的 64/128/256 倍、`Channels` 为 1–6。

### Probe

- `PROP/SND ` 中 `CMPR` 为 `DST ` 时记为 `EncodingDST`；`DSD ` 记为 `EncodingDSD`；其他仍返回 `UnsupportedEncodingError`。
- 顶层 `DST ` 块：第一个子块必须是 `FRTE`（4 字节帧数 + 2 字节帧率，帧率必须为 75），否则视为损坏。只读这一个子块头，不遍历全部帧。
- 顶层 `DSTI` 块：记录范围，不读内容。
- `CMPR` 与音频块类型必须一致：`CMPR=DSD ` 配 `DSD ` 块、`CMPR=DST ` 配 `DST ` 块，否则视为损坏。

### Reader

- DST 时 `NewReader` 创建 `dst.Decoder`，分配一帧的解码缓冲。
- 读取：按当前位置算出帧号 `position / FrameBytes()`；当前缓冲不是这一帧时，定位帧负载并解码；然后按 DFF 现有的交错与声道重排逻辑复制到 `dst`。复用现有的声道排序代码，不复制一份。
- 帧定位：`offsets []int64` 缓存已知帧的 `DSTF` 负载起点。
  1. 第一次需要定位时，如果有 `DSTI`：读入索引（每项 8 字节偏移 + 4 字节长度，按 DSDIFF 1.5 规范核对偏移指向的是负载起点还是块头），项数必须等于 `DSTFrames`，抽查首、末和目标帧处确实是 `DSTF` 块且长度一致；全部通过才采用，否则丢弃索引改为遍历。
  2. 遍历：从已知的最后一帧往后走 `DST ` 块的子块，跳过 `DSTC` 和其他块，遇到 `DSTF` 就记一帧，直到目标帧。遍历不受 `WalkDFFChunks` 的 1 万块上限约束，单独写一个只认帧头的循环，但仍做边界检查。
  3. 顺序播放时每解一帧顺便记下下一帧的位置，不额外读取。
- 帧数与 `FRTE` 不符（帧不够）时，读到缺失帧返回 `io.ErrUnexpectedEOF`；多出的帧忽略。
- 解码错误原样（包一层帧号）返回，`dsdpcm` 和渲染层按现有“读取失败”处理（`decode_failed`）。

## 4. parser 改动

- `parser/dsd.go`：DST 时码率改用 `estimatedBitrateKbps(fileSize, duration)`，与 FLAC 一致；其他字段沿用。
- `parser/fingerprint_dsd.go`：DST 时指纹类型为 `dff-dst-v1`，哈希范围仍是 `DataStart..DataEnd`（即 `DST ` 块负载）。
- 补扫（R5）：旧版本判为不支持的文件不写解析缓存、诊断不进目录签名，目录不变也会被重读，不需要升 `.dff` 解析版本（升版本会让每个根首次增量扫描退回整根扫描，已撤回）。

## 5. 测试数据（测试代理负责）

- 测试用 DST 编码器和 DST DFF 写出函数放在新的仅测试包 `playback/dsdio/dst/dsttest`（沿用 `parser/parsertest`、`zones/zonestest` 的做法，目录结构文档同步登记；生产代码不得导入，依赖门禁覆盖）。dsdio、parser、dsdpcm、render 的测试共用它。
- 编码器内容：算术编码（`ac_get` 的逆过程）、滤波和概率表的直接编码与 Rice 预测编码、相同与分开映射、半概率、未压缩帧，可选写入 `DSTI`。系数可以很简单（例如固定低阶预测），重点是覆盖解码器的每条分支，不追求压缩率。
- 合成 DSD 用现有 `dsp/sdm` 调制器把正弦或噪声调制成 DSD。
- 用 FFmpeg 交叉验证测试编码器（AC2）：测试写出 DST DFF 和同数据的未压缩 DFF，用 `ROOMUSIC_TEST_FFMPEG` 指向的 ffmpeg 解成 f32le，比较两者完全相同。未设置时跳过，与 `parser/lossless_ffmpeg_test.go` 的做法一致。

## 6. 兼容与回退

- 数据库、接口、前端都不变；未压缩 DSF/DFF 的读取路径不变（`Encoding` 零值）。
- `.dff` 解析版本不变，未压缩 DFF 的缓存和目录签名不受影响。
- 回退：回滚版本后 DST 文件重新被判为不支持；已入库的 DST 曲目在下一次扫描时被标为不支持并按现有规则处理，与新增文件后删除的效果相同。

## 7. 风险

- 真实 DST 流若用到 FFmpeg 不支持的分段特性，播放时报错。本机没有真实样本，只能靠合成数据和 FFmpeg 交叉验证；qlqq 如有真实 DST 文件，可在生产上补验。
- DSTI 索引的偏移语义各工具写法可能不同，所以只在核对通过时采用，否则回退遍历。
- 编码器与解码器同出一人之手可能犯同样的错，AC2 的 FFmpeg 交叉验证用来覆盖这一点；实现与测试也由不同代理完成。
