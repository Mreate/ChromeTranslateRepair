# ChromeTranslateRepair（便携版）

把 Chrome **自带的整页网页翻译**切换到 Edge（微软）翻译，保留地址栏翻译按钮、右键
“翻译成中文”和整页替换等原生体验。

单文件便携程序，不安装服务、不写自启动、不需要虚拟网卡，也不使用系统代理。
运行时有一个开关：开启后修改 hosts、信任临时本地证书并启动本地 HTTPS 服务；
关闭开关或退出程序会恢复 hosts 并移除证书。

## 使用

```text
release\ChromeTranslateRepair.exe
```

1. 双击运行，Windows 会请求管理员权限（修改 hosts 必需）；
2. 点击“开启翻译”；
3. 完全退出并重新启动 Chrome；
4. 正常使用 Chrome 自带翻译；
5. 不用时点击“关闭翻译”，或直接退出程序，系统会自动还原。

数据（公开根证书、日志、hosts 初始备份）默认放在 exe 旁的 `data\` 目录；
如果 exe 所在目录不可写，则回退到 `%LocalAppData%\ChromeTranslateRepair\portable-data`。
程序不会把 CA 私钥或域名私钥写到磁盘：每次开启都会生成临时证书，私钥只保存在内存中。

首次开启后需要重启 Chrome，因为浏览器会缓存翻译服务状态。窗口最小化后可以后台常驻。

## 启动没有反应时

- 先确认是否弹出了 UAC 提示；程序需要管理员权限才能改 hosts。
- 启动后窗口会立即出现并强制前台、临时置顶 3 秒；上次残留的 hosts/证书清理在后台进行，
  不会再阻塞窗口。清理失败只会显示提示，不会阻止程序打开。
- 重复双击不会再次弹 UAC：第二个进程会向已经运行的窗口发送一个专用的激活消息
  （`ChangeWindowMessageFilterEx` 允许跨权限传递），由旧窗口自己恢复到前台。
- 如果旧窗口已经卡死，提权后的新进程会先探测窗口是否响应；无响应时会询问是否结束
  旧进程并重新启动。结束后，旧进程的退出清理监控会恢复 hosts/证书。
- 日志在 exe 旁 `data\portable.log`，失败时窗口也会弹出带原因的错误框；
  当前实例的 PID 写在 `data\instance.pid`。
- 如果提示“单实例锁被占用”但找不到窗口，通常是上一个进程的清理监控仍在收尾；
  程序会自动等待约 12 秒。持续出现时在任务管理器中结束
  `ChromeTranslateRepair.exe` 后重试。

## 页面中出现 `<a i=1>` 这类标签

这不是网页原文，而是 Chromium 翻译脚本用来标记行内元素（链接、粗体等）的占位符。
0.4.1 起，本地服务对 HTML 段返回 Google 风格的 `[translated, source]` 对，`source`
保留原来的 `<a i=N>` 占位符，Chrome 才能把译文里的占位符映射回页面上的 `<a>` 元素。

如果升级后仍看到字面标签：

1. 完全退出 Chrome 再启动（脚本可能缓存了旧的服务状态）；
2. 确认日志中对应请求的 `format=html`、`ctt=1` 或 `dom=1` 生效；
3. 在 Chrome 的 `chrome://settings/languages` 中关闭再重新开启网页翻译。

Chrome 的译文与 Edge 自带翻译不完全一致是正常的：本工具把多个文本节点合并成带
行内占位符的 HTML 段后批量发送，模型能看到链接和上下文，因此更容易保留
“Java Edition”这类专有名词；Edge 自带翻译按文本节点/不同上下文发送，可能译成
“Java 版”。两者最终都走 Microsoft 的翻译模型，但请求分段和 HTML 模式不同。

## Chrome 提示“无法翻译此网页（重试）”

先检查 Chrome 自己的网页翻译开关，程序本身无法替代这个设置：

1. 打开 `chrome://settings/languages`；
2. 确认“提供网页翻译 / 使用 Google 翻译”已开启
   （对应 Chrome 偏好 `translate.enabled=true`）；
3. 完全退出 Chrome 后再重新打开，然后重试。

Chrome 157 的原生整页翻译已在本项目的本地服务上验证通过；如果这个开关是关闭的，
Chrome 会直接拒绝翻译，和 hosts、证书或 Edge 上游无关。程序启动时还会读取
Chrome 最后一个使用的配置文件，在界面和 `portable.log` 中提示该开关是否关闭。

如果开关已开启仍失败，查看 `data\portable.log` 中最近一次 HTTP 请求：
正常整页翻译应看到 `translate_a/element.js`、`translate_static/js/element/main.js`
和 `translate_a/t`。若只看到前者，通常是 Chrome 缓存了旧的翻译脚本，清理 Chrome
缓存或换一个全新 Chrome 配置文件后重试。

### 仍然无法翻译：本地网络访问回退

Chrome 142+（包括 Chrome 157）对公共网站访问本机回环地址增加了
**Local Network Access（本地网络访问）** 权限。程序会优先把
`198.18.0.233` 这个公网地址空间中的地址添加到本机回环接口，并让 hosts 指向它，
从而绕过该权限；地址会在关闭翻译时移除。

只有别名创建失败、程序回退到 `127.0.233.233` 时，才需要按网站授权：

1. 打开要翻译的网站；
2. 点击地址栏左侧的站点信息/调节图标 → **网站设置**；
3. 找到 **本地网络访问 / Local network access**，设为**允许**；
4. 刷新网页后重试。

也可以在 Chrome 设置 → 隐私和安全 → 网站设置 → **本地网络访问** 中管理。
该权限按网站生效。Chrome 157 的这项限制无法由本程序代替用户授予。

## 监听地址：198.18.0.233、127.0.233.233 与 ::1

程序优先创建公网地址空间的回环别名 `198.18.0.233` 并监听
`198.18.0.233:443`，hosts 写成：

```text
198.18.0.233 translate.googleapis.com
198.18.0.233 translate-pa.googleapis.com
```

这样公共网站访问它时不会被 Chrome 的 Local Network Access 权限拦截。
别名只在开启期间存在，关闭翻译或下次启动清理时会删除。

如果别名创建失败，程序回退到 `127.0.233.233:443`：

```text
127.0.233.233 translate.googleapis.com
127.0.233.233 translate-pa.googleapis.com
```

如果 IPv4 443 已被其他程序以独占方式监听，则自动回退到 `[::1]:443`，hosts 写成：

```text
::1 translate.googleapis.com
::1 translate-pa.googleapis.com
```

界面会显示实际使用的地址。

> 本机实测：Steam++ 的 `0.0.0.0:443` 会阻止绑定 `127.0.233.233:443`
> 和 `127.0.0.2:443`（`SO_REUSEADDR` 也失败），`198.18.0.233:443`
> 同样可能被独占监听阻止，但 `[::1]:443` 可以共存。
> “通配监听后仍能绑定具体 IP”只在原监听未独占、允许地址复用时成立，不是 Windows
> 的普遍保证。虚拟网卡同样无法绕过 `0.0.0.0` 通配监听。
>
> 如果一定要使用 IPv4，需要让 Steam++ 释放 443 或关闭其本地反代；
> 本程序会自动检测并使用可用的地址。回退到 `127.0.233.233`/`::1` 时，
> 公共网站还需要 Chrome 的“本地网络访问”授权。

## 工作方式

```text
Chrome 内置翻译
   │  hosts -> 198.18.0.233（失败时回退 127.0.233.233 / ::1）
   ▼
本地 HTTPS 服务 :443（本程序）
   │  内置 Brave 的 element.js + 静态资源
   │  /translate_a/t: Chromium 表单格式 -> Edge JSON 格式
   │  /translate_a/l: JSONP 语言列表（过滤 Edge 不支持的目标语言）
   ▼
https://edge.microsoft.com/translate/translatetext
```

- 只接管两个翻译域名，不修改浏览器代理、DNS 或其他 hosts 条目；
- 原 hosts 中已有的翻译规则会以注释形式暂存，关闭时恢复；
- hosts 通过临时文件原子替换，写入后立即校验；被杀毒软件或其他 hosts 管理器短暂占用时
  会退避重试，仍失败则保持服务开启并报告，而不是把 Chrome 指向一个已经停止的监听；
- 开启前会先启动一个隐藏的退出清理监控进程，因此即使主窗口在开启过程中被强制结束，
  监控进程也会恢复 hosts、移除证书和 `198.18.0.233` 别名；正常关闭并确认清理完成后
  监控进程会退出，不会长期驻留。若监控进程还在清理，新启动的程序会自动等它完成；
- 回环别名默认通过 Windows IP Helper API 添加/删除，不再调用 `netsh.exe`；仅在 API
  失败时使用隐藏、带超时的 netsh 回退。关闭时即使接口列表里看不到别名，也会主动尝试删除；
- 已处理 CORS、Private Network Access、HTML 分段、语言代码映射和并发限制；
- 语言列表只展示实测可用的 Edge 目标语言；Edge 不接受的源语言会自动改用“自动检测”重试。

## 安全与限制

- 开启期间会在“受信任的根证书颁发机构”中临时安装本地 CA，关闭后删除。
  **CA 私钥和域名私钥都不写磁盘**：每次开启都会生成新的临时 CA，私钥只在内存中；
  `data\` 里只保留公开的 `root-ca.pem`。程序启动时还会按 Subject 清理旧版本遗留的证书。
- 数据目录会用 `icacls` 收紧到当前管理员、启动本程序的用户、Administrators 和 SYSTEM。
  如果程序放在 exFAT/网络盘等不支持 ACL 的位置，会记录警告；此时更不要在共享目录运行。
- 程序需要管理员权限修改 hosts 和添加回环别名；如果系统启用了 HTTP 代理，请确保
  `198.18.0.233`、`127.0.233.233`、`::1` 在代理绕过列表中。程序访问 Edge 上游时
  不读取系统代理，需要代理才能访问 Edge 的网络环境目前会失败。
- Edge 的 `translatetext` 是浏览器内部非公开端点，可能限流或变更；
  长期使用建议替换为 Azure Translator 正式 API（需要同时处理鉴权、响应格式和语言列表）。
- 程序未签名，首次运行可能被 SmartScreen/杀毒软件提示。
- 语言列表经过本地过滤，但翻译质量和 Edge 实际支持范围仍可能变化，与 Google 翻译不完全一致。
- 页面文本会发送给 Microsoft Edge 翻译服务；程序本身不收集遥测，日志只记录语言和段数，不记录文本。

## 已验证与未验证

已验证：

- Edge 接口真实调用成功（含 HTML 分段）；
- 本地 HTTPS、TLS 证书、`element.js`、`/translate_a/t`、`/translate_a/l` JSONP 全链路通过；
- 在 Chrome 157 中模拟官方 `cr.googleTranslate` 回调，调用脚本导出的
  `TranslateService.translatePage("en", "zh-CN")` 后页面出现中文；语言列表回调也能返回本地结果；
- Chrome 157 原生整页翻译在本地测试页验证通过；Chrome 的 Local Network Access
  权限可通过 `198.18.0.233` 公网空间回环别名绕过；
- hosts 安装/卸载、重复安装、旧规则恢复和原子替换测试通过；
- 临时证书生成、叶子签名校验、无磁盘私钥、语言映射、协议转换单元测试通过；
- 便携 GUI 可正常创建窗口和消息循环；消息循环锁定在创建窗口的 OS 线程上，
  连续采样 20 秒均能响应 Windows 的窗口探测，不再出现消息循环漂移到其他线程导致的假死；
- 启动后窗口立即出现并强制前台，3 秒后自动取消置顶；启动清理在后台执行，不阻塞窗口；
- 重复启动会通过跨权限窗口消息聚焦已有窗口，不再重复弹 UAC；旧窗口卡死时可确认结束后重启；
- 开启/关闭/退出都在后台线程执行；结果通过消息回收，并带 500ms 定时器兜底，
  消息循环不会等待证书、hosts 或 HTTP 服务；
- 后台操作带 panic 恢复；HTTPS 监听意外退出时界面会自动关闭翻译并恢复 hosts；
- hosts 写入带退避重试和写后校验；开启失败、关闭、退出和下次启动都会尝试恢复；
- 退出清理监控在开启前启动，正常关闭并清理成功后退出；它清理期间新实例会等待而不是报错；
- 别名优先使用 IP Helper API，删除时不再依赖“别名当前可见”这个条件；
  结构体布局、对齐和初始化已通过单元测试；
- `[::1]:443` 可与 Steam++ 的 `0.0.0.0:443` 同时监听。

尚未验证：

- 真实的 IP Helper 别名添加/删除需要在管理员会话中做一次回归（本机当前会话不是管理员）。
  若 API 因系统差异失败，会自动回退到隐藏、带超时的 netsh，且删除时会两种方式都尝试。
- **尚未在真实 Chrome 原生翻译气泡/菜单中完成一次公网网站整页翻译**。内置脚本来自 Brave
  开源项目（`TE_20220615`），Chrome 157 的 `chrome.dll` 仍使用相同的脚本 URL 和
  回调名，但公网网站还受 Local Network Access 权限影响；请按上面的故障排查操作。
  若点击翻译无反应，先查看 `data\portable.log`：现在会记录每个 HTTP 请求的
  host/path/status，包括 404。
- `/translate_a/single` 和 `/translate_static/img/*` 尚未实现，正常整页路径不应使用它们；
  如果日志出现 404，再按实际请求补齐。

## 构建

需要 Go 1.23+，或使用本地 `.tools` 目录中的便携 Go（该目录不入库）：

```bat
build.bat
```

构建脚本会依次运行 `go test`、`go vet`、`gofmt` 检查，输出
`release\ChromeTranslateRepair.exe`（windows/amd64，CGO 关闭）。

测试：

```bat
.tools\go\bin\go.exe test .
set CTR_LIVE_TEST=1
.tools\go\bin\go.exe test -run TestLiveEdgeTranslation -v
```

开发时可用 `CTR_UI_SMOKE=1` 启动界面；此模式下点击翻译开关只会提示，
不会修改 hosts 或证书。

## 目录说明

```text
main.go / ui_windows.go  便携 GUI、管理员权限、单实例/窗口激活、DPI、异步操作和消息循环
service.go               开关、监听地址选择、hosts/证书/别名生命周期
network_windows.go       198.18.0.233 公网空间回环别名（IP Helper，netsh 仅回退）
watchdog_windows.go      主进程强制退出后的 hosts/证书/别名清理
server.go                本地 HTTPS 服务、静态脚本、Edge 协议转换、缓存/重试
cert.go                  临时 CA、域名证书（私钥仅内存）
certstore_windows.go     Windows CryptoAPI 证书信任/清理
security_windows.go      数据目录 ACL 收紧
hosts.go                 hosts 块安装/恢复（原子写入、重试、校验）
assets/static/v1/        Brave go-translate 的翻译脚本与样式（MPL-2.0，随程序嵌入）
TRANSLATION_PROTOCOLS.md Chrome 与 Edge 接口协议对比和转换说明
edge_bridge.py           早期 mitmproxy 原型（备用，不参与构建）
.tools/go/               本地便携 Go 工具链（不入库，可用系统 Go 代替）
reference/go-translate/  Brave 源码参考（本地克隆，不入库、不参与构建）
```

运行时数据：`data\portable.log`、`data\watchdog.log`、`data\instance.pid`、
`data\hosts.initial-backup` 和公开的 `data\root-ca.pem`。

第三方许可见 `THIRD_PARTY_NOTICES.md` 和 `LICENSE-BRAVE`。

## 许可证

本仓库的主项目代码以 MIT 许可证发布，见 `LICENSE`。

`assets/static/v1/` 下的 Brave 资源仍按 MPL-2.0 分发，见 `LICENSE-BRAVE` 和
`THIRD_PARTY_NOTICES.md`。
