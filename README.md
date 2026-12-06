# ChromeTranslateRepair

把 Chrome 自带的整页网页翻译切换到 Edge（微软）翻译，同时保留地址栏翻译按钮、右键翻译和整页替换等原生入口。

程序提供两种正式分发形式：

- **安装版**：`ChromeTranslateRepair-Setup.exe`，安装 Windows 服务，翻译由服务执行；
- **便携版**：`ChromeTranslateRepair-Portable.zip`，不安装服务，数据放在程序同级的 `data\`，退出时自动清理。

两种形式共用同一个 .NET WinForms + WebView2 管理界面和 Go 翻译后端：

- **桌面壳**：内嵌 WebView2 管理页，不启动外部 Edge/Chrome 浏览器；
- **Windows 服务**：仅安装版使用，由 SCM 管理，启动时自动开启翻译，停止时自动还原；
- **命令行模式**：安装版保留 `start` / `stop` / `status` 用于诊断和自动化。

## 项目结构

```text
.
├─ cmd/ChromeTranslateRepair/   Go 翻译后端、服务宿主与 CLI（同一 main 包）
├─ cmd/ChromeTranslateRepairLauncher/  Go 启动器（完整性检查 + UAC + 启动桌面壳）
├─ internal/assets/             编译进二进制的静态资源
│  ├─ ui/                       WebView2 管理界面（HTML / CSS / JS，含 Node 测试）
│  └─ translate_assets/         本地 HTTPS 翻译入口使用的浏览器脚本
├─ desktop/                     .NET WinForms 桌面壳、托盘与偏好设置
├─ docs/                       发行版使用说明
├─ installer/                   Inno Setup 安装包定义与编译器还原
├─ scripts/                     桌面后端握手冒烟测试
├─ third_party_licenses/        分发所需的第三方许可
├─ reference/                   本地参考资料（不参与构建，已被 .gitignore 排除）
├─ release/                     发布目录（安装包、便携包与校验和）
├─ .tools/                      本地 Go 工具链（构建脚本优先使用；系统装有 Go 时可删除）
├─ build/                       构建中间产物（可随时删除，已被 .gitignore 忽略）
└─ build.bat / build.ps1        构建入口
```

Go 采用标准的 `cmd/` + `internal/` 布局；静态资源通过 `internal/assets` 包嵌入。

安装版的所有运行数据都放在安装目录的 `data\` 下：服务数据（hosts 备份、根证书所有权记录、运行日志）在 `data\`，桌面壳的日志、设置和 WebView2 缓存在 `data\ui\`。卸载时会连同 `data\` 一起删除，不保留任何数据。`build/`、`desktop/**/bin`、`desktop/**/obj` 都可安全删除并重新生成。

## 运行要求

- Windows 10/11 x64
- Chrome 稳定版、Beta 或 Chromium
- 桌面模式需要 .NET 8 Desktop Runtime 和 Microsoft Edge WebView2 Runtime
- 修改 hosts 和信任临时根证书需要管理员权限
- 能访问 Microsoft Edge 的非公开 `translatetext` 端点

## 安装版与桌面模式

```text
release\ChromeTranslateRepair-Setup.exe
```

1. 双击安装程序并批准 UAC；
2. 中文安装向导默认安装到 `%ProgramFiles%\ChromeTranslateRepair`，也可以点击“浏览”选择其他目录；安装同时注册 Windows 服务 `ChromeTranslateRepair`（默认手动启动，不会立即开启翻译）；
3. 从开始菜单打开“Chrome 翻译修复”；
4. 点击“开启翻译”；
5. 完全退出并重新启动 Chrome；
6. 正常使用 Chrome 自带翻译。

安装目录中的 `ChromeTranslateRepair.exe` 是启动器：它先检查桌面壳、后端和 WebView2 文件是否齐全，再通过 UAC 启动 `ChromeTranslateRepair.Desktop.exe`。因此缺少 DLL 时会显示明确的“程序文件不完整，缺少以下文件”提示，而不是 .NET 或系统的原始错误。

桌面壳启动同目录的 Go 后端，仅用于提供管理页面和调用 SCM；翻译本身由 Windows 服务执行。再次双击启动器会激活已有窗口。桌面 UI 提供“关闭窗口时最小化到通知区域”选项：

- 关闭选项开启时，点击窗口右上角关闭按钮只会隐藏到托盘，翻译继续运行；
- 双击托盘图标或再次运行 exe 可恢复窗口；
- “退出程序”和托盘菜单中的“退出”始终执行真实退出；
- 安装版真实退出只关闭管理界面，Windows 服务继续运行。

## 便携版

```text
release\ChromeTranslateRepair-Portable.zip
```

便携版不注册服务、不提供开机自启，界面也不显示“最小化到通知区域”和“开机自动启动”选项：

1. 把整个 ZIP **完整解压**到普通文件夹，不要直接在压缩包预览中运行；
2. 双击 `ChromeTranslateRepair.exe`，批准 UAC；
3. 点击“开启翻译”，然后完全退出并重新启动 Chrome。

便携版的所有数据都写在程序同级的 `data\` 中；真实退出（界面按钮或托盘菜单）会关闭本地翻译服务，并恢复 hosts、临时证书和回环地址。关闭窗口只会隐藏到托盘，必须从托盘菜单或界面中退出。若进程被强制结束，配套清理进程会继续做一次残留恢复。

便携包不包含 `ChromeTranslateRepair.CLI.exe`，避免误用服务安装命令；`ChromeTranslateRepair.Backend.exe` 仍然是必需的本地翻译后端和管理页面服务。

桌面 UI 的“开启翻译”直接启动/停止 Windows 服务，“开机自动启动”则修改服务的启动类型：开启为 `AUTO_START`，关闭为 `DEMAND_START`。开启后，Windows 启动时会由 SCM 自动启动服务并开启翻译，不需要用户登录，也不弹 UAC；关闭后当前翻译状态不受影响，只是下次开机不再自动启动。

UI 不再暴露安装、启动、停止、重启或卸载服务的管理按钮。服务的安装和卸载完全由安装程序负责，普通用户只需要操作“开启翻译”和“开机自动启动”。

桌面壳不会调用 `msedge.exe` 或 `chrome.exe`。
UI 支持响应式布局、深浅色主题、长错误文本换行、键盘操作和减少动画偏好。

## 命令行 CLI

安装后的命令行工具位于 `%ProgramFiles%\ChromeTranslateRepair\ChromeTranslateRepair.CLI.exe`，主要用于诊断：

```bat
ChromeTranslateRepair.CLI.exe help
ChromeTranslateRepair.CLI.exe start
ChromeTranslateRepair.CLI.exe stop
ChromeTranslateRepair.CLI.exe status
ChromeTranslateRepair.CLI.exe status --json
```

- `start`：恢复残留后在前台开启翻译，Ctrl+C 或 SIGTERM 时完整清理并退出；
- `stop`：停止当前翻译；如果 Windows 服务正在运行，则停止服务；
- `status`：只读查看本地与 Windows 服务状态（无需管理员）；
- `--json`：输出单行可解析 JSON，方便脚本读取；默认输出清晰的中文提示。

帮助、状态和错误提示均为 UTF-8：在控制台中直接显示中文，重定向到文件时也保持 UTF-8，外部工具的 ANSI 错误信息会自动正确转换，不会出现乱码。
不带参数时只显示帮助，不会创建数据目录、请求 UAC 或修改系统。
前台操作需要管理员权限。安装版日志位于安装目录的 `data\portable.log`。

`service` 子命令仅作为维护入口保留，安装和卸载由安装程序自动完成，普通用户不需要手动管理服务。

## Windows Service

安装程序会自动注册服务，卸载程序会自动停止并删除服务。

- 服务名：`ChromeTranslateRepair`，以 LocalSystem 运行；
- 安装后默认启动类型为手动（`DEMAND_START`），不会立即开启翻译；
- UI 的“开启翻译”启动服务，“关闭翻译”停止服务；
- UI 的“开机自动启动”把服务启动类型切换为 `AUTO_START` / `DEMAND_START`；
- 服务启动：恢复残留 → 开启翻译 → 向 SCM 报告 Running；
- 服务停止：恢复 hosts → 停止 HTTPS → 删除精确证书 → 释放自有别名 → 报告 Stopped；
- 服务数据目录：安装目录下的 `data\`；
- 卸载时会停止服务、清理系统改动，并删除服务、程序文件和 `data\`。

服务状态请使用 `status`，它同时显示本地翻译与 Windows 服务状态。
未指定 `--data-dir` 且服务未运行时，本地 `status` 返回“状态未知”，不会创建或修改数据目录。

退出码：`0` 成功，`1` 操作失败，`2` 参数错误，`3` 权限不足，`4` 被取消，`5` 超时。

## 工作方式

```text
Chrome 内置翻译
   │ hosts -> 198.18.0.233（失败时 127.0.233.233 / ::1）
   ▼
本地 HTTPS :443
   │ /translate_a/element.js（Chromium 原生入口）
   │ /_/translate_http/_/js/.../m=el_main（生成式加载兼容）
   │ 项目自研 element.js / main.js + onTranslateElementLoad 就绪握手
   │ /translate_a/t: Chrome 表单 -> Edge JSON
   │ /translate_a/l: 本地语言列表
   ▼
https://edge.microsoft.com/translate/translatetext
```

浏览器脚本位于 `internal/assets/translate_assets/`，是本项目自研、无第三方依赖的实现。它只修改文本节点的 `nodeValue`，不解析或注入译文 HTML，并支持取消、动态节点观察和精确恢复。

## 数据与安全

- CA 私钥和域名私钥只保存在内存中，不写磁盘；
- 根证书所有权记录在管理员-only 的 `data\owned-roots.json`，清理只删除精确指纹；
- 数据目录使用 Win32 句柄固定身份，拒绝 junction、符号链接和路径重定向；通过 CLI 指定 `--data-id` 时还会校验目录身份；
- ACL 只作用于已验证的数据目录根，不再对用户可控路径执行递归 `icacls /T`；
- `198.18.0.233` 只接受回环接口上且管理员-only 租约匹配的地址；外来地址既不绑定也不删除；
- hosts 支持多别名行，未闭合、嵌套或重复管理块会被拒绝且不改写文件；
- 翻译入口限制段数、总字符数和语言代码；缓存同时限制条目数与字节数；
- 请求日志只记录截断后的路径，不记录查询文本、页面正文、Host、Cookie 或请求头；日志运行时自动轮转；
- 服务或本地模式启动时都会先恢复残留；停止服务或前台进程退出时清理并确认结果。

安装版的服务数据位于安装目录下的 `data\`；桌面壳的 UI 日志、一次性地址、设置和 WebView2 缓存位于 `data\ui\`。便携版全部放在程序同级的 `data\`，不写注册表、不使用 ProgramData，也不需要服务。也可用 `CTR_DATA_DIR` 或 `--data-dir` 指定其他目录。

## 故障排查

### Chrome 提示无法翻译

1. 打开 `chrome://settings/languages`；
2. 确认“提供网页翻译 / 使用 Google 翻译”已开启；
3. 完全退出 Chrome 后重新启动；
4. 查看安装目录下的 `data\portable.log`。

### 公共网站无法访问本地服务

程序优先使用公网空间回环别名 `198.18.0.233`。回退到 `127.0.233.233` 或 `::1` 时，Chrome 142+ 可能要求站点授权“本地网络访问”。

### 443 被占用

程序会自动尝试 `198.18.0.233:443`、`127.0.233.233:443` 和 `[::1]:443`。全部失败时请关闭独占 443 的本地反代软件。

### 数据目录验证失败

不要通过 junction 或符号链接重定向数据目录。安装版的数据目录固定在安装目录下的 `data\`，不要手动移动或替换它；如确需改路径，请重新安装程序。

## 构建

需要 Go 1.23+、.NET SDK 8+、Node.js 20+；Inno Setup 6.4.3 编译器由 NuGet 包 `Tools.InnoSetup` 自动还原（不需要单独安装 Inno Setup，也不依赖 GitHub；简体中文翻译随 `installer/Languages/ChineseSimplified.isl` 一起提供）。或使用本地 `.tools\go\bin\go.exe`：

```bat
build.bat
```

构建会运行 Go/JS/.NET 测试、`go vet` 和 `gofmt`，最终只在 `release\` 保留两个分发文件和校验和：

```text
release\ChromeTranslateRepair-Setup.exe       Inno Setup 安装包（安装版）
release\ChromeTranslateRepair-Portable.zip    便携版（不注册服务，不含 CLI）
release\SHA256SUMS.txt                       上述两个文件的 SHA-256
```

构建中间目录：

```text
build\bin\                 Go 后端、CLI 和启动器
build\desktop\             dotnet publish 输出
build\package-install\     安装包源目录（launcher + 桌面壳 + 后端 + CLI + 文档）
build\package-portable\    便携包源目录（launcher + 桌面壳 + 后端 + 文档，无 CLI）
```

安装包和便携包都使用同一套启动器。发行版 README 来自 `docs\README-Distribution.md`，构建时按原字节复制，避免 Windows PowerShell 按 ANSI 读取 UTF-8 造成中文乱码。

正式分发使用 `ChromeTranslateRepair-Setup.exe`。双击后会显示中文安装向导（欢迎、许可协议、安装目录、确认、进度、完成），默认安装到 `%ProgramFiles%\ChromeTranslateRepair`，也可以选择其他目录；安装时注册服务，卸载时停止并删除服务。开始菜单中同时提供“卸载 Chrome 翻译修复”快捷方式，卸载器为 `unins000.exe`，也可以从“应用和功能”卸载。

如果之前安装过旧 MSI 版本，请先在“应用和功能”中卸载旧 MSI，再运行新的 Inno Setup 安装包；安装程序检测到旧 MSI 时会提示并阻止继续，避免两个卸载器互相删除文件。

`release\` 不应直接压缩分发；安装包和便携 ZIP 已经是仅有的两个发布物。构建会重建 `release\`；如果你直接在 `release` 里运行过便携版，产生的 `data\` 只是本机运行状态，不属于发布内容。

浏览器脚本测试：

```bat
node --test internal\assets\translate_assets\test\*.test.js internal\assets\ui\test\*.test.js
node scripts\smoke-desktop-backend.mjs build\bin\ChromeTranslateRepair.Backend.exe
```

后端握手冒烟测试使用 `CTR_UI_SMOKE=1`，不会修改 hosts、证书或回环地址。

Go 测试：

```bat
.tools\go\bin\go.exe test -count=1 ./...
.tools\go\bin\go.exe test -count=5 -shuffle=on ./...
.tools\go\bin\go.exe vet ./...
```

.NET 桌面壳测试：

```bat
dotnet test desktop\ChromeTranslateRepair.Desktop.Tests\ChromeTranslateRepair.Desktop.Tests.csproj -c Release
```

## 限制

- Edge `translatetext` 是非公开浏览器端点，可能限流或变更；
- 自研浏览器客户端保留核心整页翻译契约，但不保证复刻官方脚本的全部动画和边缘交互；
- 真实 Chrome 原生气泡、Service 开关、强制结束恢复和跨账号 UAC 仍应在管理员虚拟机中做最终回归；
- 程序未签名，首次运行可能触发 SmartScreen 或杀毒软件提示；
- 页面文本会发送到 Microsoft 翻译服务；程序本身不收集遥测。

## 许可证

主项目代码采用 MIT，见 `LICENSE`；Go 标准库许可见 `LICENSE-GO`。第三方说明见 `THIRD_PARTY_NOTICES.md`。
