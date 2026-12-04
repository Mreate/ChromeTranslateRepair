# ChromeTranslateRepair

把 Chrome 自带的整页网页翻译切换到 Edge（微软）翻译，同时保留地址栏翻译按钮、右键翻译和整页替换等原生入口。

程序提供三种运行方式：

- **桌面模式**：.NET WinForms 桌面壳内嵌 WebView2 管理页，不启动外部 Edge/Chrome 浏览器；
- **命令行模式**：在前台运行，Ctrl+C 或进程终止时自动清理；
- **Windows Service**：由 SCM 管理，启动时自动开启翻译，停止时自动还原。

## 项目结构

```text
.
├─ cmd/ChromeTranslateRepair/   Go 入口与全部源码（Backend 与 CLI 共用同一 main 包）
├─ internal/assets/             编译进二进制的静态资源
│  ├─ ui/                       WebView2 管理界面（HTML / CSS / JS，含 Node 测试）
│  └─ translate_assets/         本地 HTTPS 翻译入口使用的浏览器脚本
├─ desktop/                     .NET WinForms 桌面壳、托盘与偏好设置
├─ scripts/                     桌面后端握手冒烟测试
├─ third_party_licenses/        分发所需的第三方许可
├─ reference/                   本地参考资料（不参与构建）
├─ release/                     可运行的发布目录；其中 data/ 是本机运行状态，请勿随意删除
├─ .tools/                      本地 Go 工具链（构建脚本优先使用；系统装有 Go 时可删除）
├─ build/                       构建中间产物（可随时删除，已被 .gitignore 忽略）
└─ build.bat / build.ps1        构建入口
```

Go 采用标准的 `cmd/` + `internal/` 布局；静态资源通过 `internal/assets` 包嵌入。

`release/data/` 保存当前 hosts 备份、根证书和运行状态；删除后程序将无法自动恢复系统改动，清理构建产物时必须保留。`build/`、`desktop/**/bin`、`desktop/**/obj` 都可安全删除并重新生成。

## 运行要求

- Windows 10/11 x64
- Chrome 稳定版、Beta 或 Chromium
- 桌面模式需要 .NET 8 Desktop Runtime 和 Microsoft Edge WebView2 Runtime
- 修改 hosts 和信任临时根证书需要管理员权限
- 能访问 Microsoft Edge 的非公开 `translatetext` 端点

## 桌面模式

```text
release\ChromeTranslateRepair.exe
```

1. 双击运行并批准 UAC；
2. .NET 桌面壳启动同目录的 Go 翻译后端，并在内嵌 WebView2 中打开管理页；
3. 点击“开启翻译”；
4. 完全退出并重新启动 Chrome；
5. 正常使用 Chrome 自带翻译。

再次双击 exe 会激活已有窗口。桌面 UI 提供“关闭窗口时最小化到通知区域”选项：

- 关闭选项开启时，点击窗口右上角关闭按钮只会隐藏到托盘，翻译继续运行；
- 双击托盘图标或再次运行 exe 可恢复窗口；
- “退出程序”和托盘菜单中的“退出”始终执行真实退出；
- 本地模式下真实退出会恢复 hosts、临时证书和回环地址；服务模式下只关闭管理界面，Windows 服务继续运行。

桌面 UI 还提供“开机自动启动”开关。开启后会创建一个当前用户登录时运行的计划任务；登录 Windows 后，程序以管理员权限直接在通知区域启动，不弹 UAC，也不打开主窗口。开关状态直接读取 Windows 任务计划，关闭开关会删除该任务。命令行或高级用户仍可在“高级：使用 Windows 服务”面板中管理服务。

桌面壳不会调用 `msedge.exe` 或 `chrome.exe`。
UI 支持响应式布局、深浅色主题、长错误文本换行、键盘操作和减少动画偏好。

## 命令行 CLI

```bat
release\ChromeTranslateRepair.CLI.exe help
release\ChromeTranslateRepair.CLI.exe start
release\ChromeTranslateRepair.CLI.exe stop
release\ChromeTranslateRepair.CLI.exe status
release\ChromeTranslateRepair.CLI.exe status --json
```

只有四个命令：`start`、`stop`、`status`、`service`。

- `start`：恢复残留后在前台开启翻译，Ctrl+C 或 SIGTERM 时完整清理并退出；
- `stop`：停止当前本地翻译；如果 Windows 服务正在运行，则停止服务；
- `status`：只读查看本地与 Windows 服务状态（无需管理员）；
- `--json`：输出单行可解析 JSON，方便脚本读取；默认输出清晰的中文提示。

帮助、状态和错误提示均为 UTF-8：在控制台中直接显示中文，重定向到文件时也保持 UTF-8，外部工具的 ANSI 错误信息会自动正确转换，不会出现乱码。
不带参数时只显示帮助，不会创建数据目录、请求 UAC 或修改系统。
前台操作需要管理员权限。日志位于数据目录的 `portable.log`。

## Windows Service

桌面 UI 的“高级：使用 Windows 服务”面板可直接安装、启动、停止、重启和卸载服务，也可在服务停止后切回本地模式。普通用户优先使用“开机自动启动”。CLI 等价命令：

```bat
release\ChromeTranslateRepair.CLI.exe service install
release\ChromeTranslateRepair.CLI.exe service start
release\ChromeTranslateRepair.CLI.exe service stop
release\ChromeTranslateRepair.CLI.exe service restart
release\ChromeTranslateRepair.CLI.exe service uninstall
release\ChromeTranslateRepair.CLI.exe status
```

服务名为 `ChromeTranslateRepair`，以 LocalSystem 运行。

- GUI 启动服务：先关闭本地翻译，再启动服务，并设为开机自动启动；
- GUI 停止服务：等待服务停止，设为手动启动，再切回本地模式；
- CLI `service stop` 只停止当前服务，不修改服务的启动类型；
- 服务启动：恢复残留 → 开启翻译 → 向 SCM 报告 Running；
- 服务停止：恢复 hosts → 停止 HTTPS → 删除精确证书 → 释放自有别名 → 报告 Stopped；
- 默认服务数据目录：`%ProgramData%\ChromeTranslateRepair\state`；
- 可用 `service install --data-dir <路径> --data-id <标识>` 固定其他目录；
- 服务运行时打开桌面 UI，会自动进入只管理服务的模式，不会干扰服务状态。

服务状态请统一使用 `status`，它同时显示本地翻译与 Windows 服务状态。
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
- 根证书所有权记录在管理员-only 的 `%ProgramData%\ChromeTranslateRepair\owned-roots.json`，清理只删除精确指纹；
- 数据目录使用 Win32 句柄固定身份，拒绝 junction、符号链接、路径重定向和身份不匹配；
- ACL 只作用于已验证的数据目录根，不再对用户可控路径执行递归 `icacls /T`；
- `198.18.0.233` 只接受回环接口上且管理员-only 租约匹配的地址；外来地址既不绑定也不删除；
- hosts 支持多别名行，未闭合、嵌套或重复管理块会被拒绝且不改写文件；
- 翻译入口限制段数、总字符数和语言代码；缓存同时限制条目数与字节数；
- 请求日志只记录截断后的路径，不记录查询文本、页面正文、Host、Cookie 或请求头；日志运行时自动轮转；
- 开启前启动退出清理监控；正常关闭并确认清理后监控退出。

便携数据默认位于 exe 旁的 `data\`；不可写时回退到 `%LocalAppData%\ChromeTranslateRepair\portable-data`。也可用 `CTR_DATA_DIR` 或 `--data-dir` 指定。

## 故障排查

### Chrome 提示无法翻译

1. 打开 `chrome://settings/languages`；
2. 确认“提供网页翻译 / 使用 Google 翻译”已开启；
3. 完全退出 Chrome 后重新启动；
4. 查看 `data\portable.log` 或服务数据目录日志。

### 公共网站无法访问本地服务

程序优先使用公网空间回环别名 `198.18.0.233`。回退到 `127.0.233.233` 或 `::1` 时，Chrome 142+ 可能要求站点授权“本地网络访问”。

### 443 被占用

程序会自动尝试 `198.18.0.233:443`、`127.0.233.233:443` 和 `[::1]:443`。全部失败时请关闭独占 443 的本地反代软件。

### 数据目录验证失败

不要通过 junction 或符号链接重定向数据目录。移动便携目录后，旧目录的固定身份不能复用；桌面模式重新启动即可，Service 模式需要重新安装服务以记录新身份。

## 构建

需要 Go 1.23+、.NET SDK 8+ 和 Node.js 20+，或使用本地 `.tools\go\bin\go.exe`：

```bat
build.bat
```

构建会运行测试、vet、gofmt 和源码卫生检查，生成：

```text
release\ChromeTranslateRepair.exe             .NET 桌面壳
release\ChromeTranslateRepair.dll            桌面壳逻辑（必须与 exe 同目录）
release\ChromeTranslateRepair.deps.json      .NET 依赖清单
release\ChromeTranslateRepair.runtimeconfig.json
release\Microsoft.Web.WebView2.*.dll         WebView2 SDK
release\WebView2Loader.dll                   WebView2 加载器
release\runtimes\win-x64\native\              WebView2 原生依赖
release\ChromeTranslateRepair.Backend.exe    翻译后端
release\ChromeTranslateRepair.CLI.exe        命令行工具（本地运行与服务管理）
release\data\                                本机运行状态（日志与 hosts 备份，分发时不包含）
release\ChromeTranslateRepair.zip            干净的分发包（不含运行时 data）
release\SHA256SUMS.txt
release\LICENSE / LICENSE-GO / THIRD_PARTY_NOTICES.md / TRANSLATION_PROTOCOLS.md
```

分发时应使用 `ChromeTranslateRepair.zip`，不要直接压缩整个构建输出目录；
后者可能包含本机运行日志或 hosts 备份。

浏览器脚本测试：

```bat
node --test internal\assets\translate_assets\test\*.test.js internal\assets\ui\test\*.test.js
node scripts\smoke-desktop-backend.mjs release\ChromeTranslateRepair.Backend.exe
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
