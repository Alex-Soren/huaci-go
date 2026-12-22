# 划词译 · Go 版

[![check](https://github.com/Alex-Soren/huaci-go/actions/workflows/check.yml/badge.svg)](https://github.com/Alex-Soren/huaci-go/actions/workflows/check.yml) [![License: MIT](https://img.shields.io/badge/License-MIT-2F6FEB.svg)](LICENSE) [![Platform](https://img.shields.io/badge/platform-Windows-0078D4.svg)](#)

[Python 版](https://github.com/Rageer0518/huaci)的 Go 重写：功能对齐，另外多了**朗读**和**阿里云翻译**。
编出来是一个 `huaci.exe`（约 9 MB），不需要 Python，不装任何运行时。

```
在屏幕任意位置划词 → 点一下小气泡 → 就地翻译
Ctrl+Alt+S 框一块图 → 识别 → 翻译        面板上点小喇叭 → 朗读
```

## 下载 / 构建

到 [Releases](../../releases) 直接下载 `huaci.exe`，双击就能用：
单个文件，不需要安装，不需要 Python，也不需要任何配置文件。同一个 Release 里还有一个带说明和许可证的
`huaci-go-vX.Y.Z-win64.zip`。

发版很简单，打个标签推上去就行，GitHub Actions 会自动构建并把文件挂到 Release 上：

```
git tag v1.0.0
git push origin v1.0.0
```



自己编（要 Go 1.26+ 和 PowerShell）：

```powershell
cd huaci-go
powershell -ExecutionPolicy Bypass -File build.ps1          # build\huaci.exe + build\huaci-go-v1.0.0-win64.zip
powershell -ExecutionPolicy Bypass -File build.ps1 -Version 1.2.3 -Console   # 指定版本号；-Console 保留控制台窗口
```

`build.ps1` 会用 [go-winres](https://github.com/tc-hib/go-winres) 把图标、清单（按显示器缩放的高 DPI、不申请管理员权限）
和版本信息打进 exe，再打包。只想快速编译看一眼，直接 `go build .` 也行，只是没有图标和版本信息。

## 用法

| 操作 | 说明 |
|---|---|
| 划词后点气泡 | 翻译选中的文字 |
| `Ctrl+Shift+T` | 翻译当前选中的文字（不依赖气泡） |
| `Ctrl+Alt+S` | 截屏翻译：先冻结整屏，拖一个框，`Esc` 或右键取消 |
| `Ctrl+Shift+O` | 打开设置 |
| `Ctrl+Shift+Q` | 退出 |
| `Esc` | 关闭面板 / 取消框选 |
| 译文、原文旁边的小喇叭 | 各读各的：中译英时点译文旁边的喇叭，读出来的是英文。正在读的那个变成"静音"，点一下停 |
| 面板头部的语言对 | 换向重翻 |
| 面板上的齿轮 | 打开设置 |
| 拖面板头部 / 滚轮 | 移动 / 滚动 |

**设置**（`Ctrl+Shift+O`，或者点面板上的齿轮）：按功能分成几张卡片，最后一张是全部快捷键。
回车或点「保存」生效，`Esc` 或点「关闭」不保存。整个窗口都能用键盘操作：`Tab` 在各个控件之间走，
方向键在分段选择器里选，空格拨开关，有焦点的控件外面有一圈蓝环。

**外观**：默认深色。设置的「外观」里可以改成浅色或跟随系统（Windows 设置里的「应用模式」），
选了立刻生效、点保存才记住。划词气泡的深浅跟着外观走，`bubble_style` 只决定它是胶囊还是圆点。
系统调大了「文本大小」界面也跟着放大。
翻译面板和提示条是带柔和投影的浮窗，出现时淡入，从「正在翻译」到出结果是长出来的；
系统的「动画效果」关掉时这些动效也跟着不做。小图标取自系统自带的图标字体，和界面文字是一套粗细，
鼠标停一下会出提示（比如朗读时是「正在读，点一下停」）。

**托盘**（默认开启；不想要就在设置里关掉）：左键打开设置，
右键菜单有打开设置 / 暂停划词 / 开机自启 / 退出。暂停划词期间热键照常可用。

**命令行**

```
huaci.exe                         启动（常驻）
huaci.exe --quit                  让正在运行的划词译退出
huaci.exe --settings              让正在运行的划词译打开设置
huaci.exe --autostart on|off      开/关开机自启（在「启动」文件夹里放/删快捷方式）
huaci.exe --install-hotkey        在开始菜单建一个带 Ctrl+Alt+H 热键的快捷方式；没在运行时按热键启动
huaci.exe --translate "文本"       翻译一段文字（--provider google|aliyun|llm|mymemory，--json 输出 JSON）
huaci.exe --selftest              自检
huaci.exe --demo                  演示模式：不装钩子，直接显示一颗气泡和一个结果
```

## 配置

**平时不用管配置文件。** 程序的每一项设置都有内置的默认值，要改就在设置窗口里改。
只有在设置里改过东西之后才会生成 `config.json`，位置是 `%LOCALAPPDATA%\huaci`（和 `usage.json`、`huaci.log` 放在一起），
exe 旁边不长任何文件。

想带着设置走（放 U 盘里、换电脑用）也可以：在 exe 旁边放一个 `config.json`，程序就会改用它、数据也都放在 exe 旁边。
全部键见 [config.example.json](config.example.json)，前半段和 Python 版完全一样，旧的 `config.json` 可以直接拿来用。
Go 版新增的：

| 键 | 说明 |
|---|---|
| `aliyun.access_key_id` / `access_key_secret` | 阿里云机器翻译的 AccessKey（RAM 用户要授 `AliyunMTFullAccess`）。填了之后 `provider` 可以选 `aliyun`，谷歌不通时也会自动顶上 |
| `aliyun.endpoint` | 默认 `https://mt.aliyuncs.com`。开在别的区域就换成那个区域的端点，比如新加坡是 `https://mt.ap-southeast-1.aliyuncs.com` |
| `tts.provider` | `google`（谷歌朗读，要联网）或 `sapi`（Windows 自带语音，离线）。谷歌失败会自动退到本地语音 |
| `tts.auto_play` | 出结果后自动朗读译文 |
| `tts.slow` / `tts.volume` | 慢速（设置里有开关）/ 音量 0–100 |
| `vision.*` | 视觉模型（多模态）。`ocr_mode` 设成 `vision` 时截图直接交给它「识别 + 翻译」，不跑本地 OCR；连不上会退回本地识别 |
| `ocr_mode` | `ocr`（默认，本地识别后翻译）或 `vision` |
| `proxy` | 手动代理，比如 `http://127.0.0.1:7890`。留空跟随系统代理（也认 `HTTP_PROXY` 这些环境变量） |
| `appearance` | `dark`（默认）/ `light` / `system`（跟随系统）。气泡的深浅跟着它走 |

## 和 Python 版的差异

行为对齐，下面这些是顺手修的：

- **不用起 PowerShell 跑 OCR 了**：直接调 Windows 自带的 `Windows.Media.Ocr`，同一张图从约 0.95 秒降到约 0.2 秒
- **OCR 放大策略**：认不出字时按原图换 3 倍、1 倍重试（Python 版的「3 倍」其实是在 2 倍图上再乘 3）
- **截图来源一律用 OCR 提示词**，不会把短的中文行当成「单词」去查词典
- **换向重翻时保留「来自截图」的标记**；视觉模型直接翻出来的结果不能换向
- **框选期间忽略划词和翻译/设置热键**，不会报「没读到选中的文字」
- **读系统代理**：Go 默认不读 Windows 的代理设置，这里读注册表里的，也支持手动填
- **复制前后会还原剪贴板里的全部格式**（图片、文件列表都算），不只是文本
- **右键取消框选**时等松开再收窗口，那一下「松开」不会漏给下面的程序
- 托盘可以随时在设置里开关，不用重启；`--quit` 走窗口消息，不用模拟按键
- 没移植的东西：RapidOCR、热键可配置（`hotkey` 键还在，但不生效）

## 已知限制

- **本地 OCR 的质量取决于系统装了哪些语言包**：只有装了「光学字符识别」的语言才认得（设置 → 时间和语言 → 语言和区域）。
  12px 以下的小字、细体的大字（比如锁屏时钟）、带复杂背景的字，识别率会明显下降
- 提权窗口（任务管理器、以管理员身份运行的程序）里选中的文字读不到，和 Python 版一样
- 谷歌翻译和谷歌朗读都是非官方接口，偶尔会限流；翻译会自动退到 MyMemory，朗读会退到本地语音

## 开发

```
huaci-go/
├─ main.go  cli*.go          命令行、单实例、启动
├─ internal/win32/           Win32 / GDI+ / WinRT 的最小封装（窗口、钩子、剪贴板、托盘、快捷方式）
├─ internal/selectx/         取词：模拟 Ctrl+C、备份还原剪贴板（全局钩子在 win32/hooks.go）
├─ internal/translate/       谷歌 / 阿里云 / LLM / 视觉模型 / MyMemory，语言判断、分块、兜底链
├─ internal/tts/             朗读：谷歌 → Windows 语音，MP3 播放
├─ internal/capture/ ocr/    冻结帧、框选层；Windows.Media.Ocr、清洗、放大
├─ internal/theme/           设计 token：浅色 / 深色两套语义配色（对比度有测试盯着）、字号、间距、圆角、动效时长
├─ internal/ui/              气泡、面板、提示、设置窗口（全自绘）；float.go 是带投影的浮窗
├─ internal/app/             编排：事件队列、热键、工作协程
└─ tools/e2e/                端到端测试工具
```

```powershell
go vet ./...; go test ./...          # 单元测试 + 本机的实测项（要桌面的用 -short 跳过）
go test ./internal/app -run Live -v  # 真的弹窗口、联网翻译的流程测试；会动屏幕，先设 HUACI_UI_TEST=1
go run ./tools/e2e                  # 启动 huaci.exe，模拟划词/点击/热键的端到端测试（跑的时候别碰电脑）
go run . --selftest                 # 自检：环境、剪贴板、钩子、翻译、朗读、系统集成
```

改外观时先导一套预览图看看（面板几种状态、提示条、设置页、图标，浅色深色、100% 150% 各一份），全程离屏、不建窗口：

```powershell
$env:HUACI_DUMP_DIR = "$env:TEMP\huaci_dump"; go test ./internal/ui -run TestUIDump -v
```

调试日志：设环境变量 `HUACI_DEBUG=1` 再启动，`huaci.log` 里会记每个事件。

打 tag `v*` 推上去，GitHub Actions 会自动构建并建 Release（Python 版的 tag 是 `v*`，两个仓库各管各的）。

## License

[MIT](LICENSE)
