# Chrome 翻译修复 1.0.0

把 Chrome 自带的整页网页翻译切换到 Edge（微软）翻译，同时保留地址栏翻译按钮、右键翻译和整页替换等原生入口。

本说明同时适用于安装版和便携版。请根据压缩包或安装程序判断自己使用的是哪一种。

## 安装版（Setup.exe）

1. 运行 `ChromeTranslateRepair-Setup.exe`，批准 UAC；
2. 按中文向导选择安装目录，默认 `%ProgramFiles%\ChromeTranslateRepair`；
3. 安装程序会注册 Windows 服务 `ChromeTranslateRepair`，并在开始菜单创建快捷方式；
4. 从开始菜单打开“Chrome 翻译修复”，点击“开启翻译”；
5. 完全退出并重新启动 Chrome。

安装版的特点：

- 翻译由 Windows 服务执行，关闭管理界面不会停止翻译；
- 界面中的“开机自动启动”只切换 Windows 服务的启动类型，不创建计划任务；
- 服务、程序文件和 `data\` 都会在卸载时清理；
- 快捷方式启动 `ChromeTranslateRepair.exe`，它会检查文件完整性、请求管理员权限，再打开管理界面。

## 便携版（Portable ZIP）

1. 把整个 ZIP **完整解压**到一个普通文件夹（不要只把 exe 拖出来，也不要在压缩包预览窗口中直接运行）；
2. 双击 `ChromeTranslateRepair.exe`，批准 UAC；
3. 点击“开启翻译”；
4. 完全退出并重新启动 Chrome。

便携版的特点：

- 不安装 Windows 服务，不提供“开机自动启动”；界面不显示“最小化到通知区域”和“开机自动启动”设置项；
- 所有运行数据都在程序同级目录的 `data\` 中，删除该目录即可重置；
- 关闭窗口只会隐藏到通知区域，不能关闭托盘常驻；便携版把这一行为固定下来，不提供相关设置项；
- 通过界面或托盘菜单“退出程序”时，会关闭本地翻译服务，并自动恢复 hosts、临时证书和回环地址；
- 若程序被强制结束，配套的清理进程会继续做一次残留恢复；
- 便携包不包含 `ChromeTranslateRepair.CLI.exe`，避免服务安装和诊断命令被误用。

> 如果双击后提示“程序文件不完整，缺少以下文件”，说明 ZIP 没有完整解压，或 DLL 被移动/杀毒软件隔离。请重新解压整个 ZIP；安装版则重新运行安装程序修复。

## 运行要求

- Windows 10/11 x64
- .NET 8 Desktop Runtime
- Microsoft Edge WebView2 Runtime（Windows 11 通常已自带）
- 修改 hosts 和临时根证书需要管理员权限

## 文件说明

| 文件 | 用途 | 是否必需 |
| --- | --- | --- |
| `ChromeTranslateRepair.exe` | 启动器：检查文件是否完整、请求管理员权限、启动桌面壳 | 必需 |
| `ChromeTranslateRepair.Desktop.exe` | .NET WinForms + WebView2 管理界面与托盘 | 必需 |
| `ChromeTranslateRepair.Desktop.dll` | 桌面壳程序逻辑 | 必需 |
| `ChromeTranslateRepair.Desktop.deps.json` | .NET 依赖清单 | 必需 |
| `ChromeTranslateRepair.Desktop.runtimeconfig.json` | .NET 运行配置 | 必需 |
| `ChromeTranslateRepair.Backend.exe` | Go 翻译后端，同时提供本地管理页面；由桌面壳自动启动 | 必需 |
| `ChromeTranslateRepair.CLI.exe` | Go 服务宿主和命令行诊断工具；安装版用于注册服务，便携版不包含 | 安装版必需 |
| `Microsoft.Web.WebView2.Core.dll` | WebView2 核心托管库 | 必需 |
| `Microsoft.Web.WebView2.WinForms.dll` | WebView2 WinForms 控件 | 必需 |
| `WebView2Loader.dll` | WebView2 原生加载器；根目录和 `runtimes\win-x64\native\` 各一份，分别供运行时加载和 .NET 依赖解析使用 | 必需 |
| `README.md` | 本说明 | 建议保留 |
| `LICENSE` / `LICENSE-GO` | 项目与 Go 运行时许可证 | 分发时保留 |
| `THIRD_PARTY_NOTICES.md` | 第三方声明 | 分发时保留 |
| `third_party_licenses\` | WebView2 许可证与声明 | 分发时保留 |
| `data\` | 运行数据（日志、设置、WebView2 缓存、hosts 备份等） | 运行时自动创建 |
| `unins000.exe` / `unins000.dat` | 安装版卸载程序（由安装程序生成） | 安装版自动生成 |

不需要的文件不会被放入安装目录或便携包；例如 `Microsoft.Web.WebView2.Wpf.dll` 只被 WebView2 包间接引用，本项目从未加载，因此已移除。`TRANSLATION_PROTOCOLS.md` 是开发文档，也不随发行包分发。

## 数据与退出

安装版：

- 服务数据：`安装目录\data\`；
- 管理界面设置与 WebView2 缓存：`安装目录\data\ui\`；
- 真实退出只关闭管理界面，Windows 服务继续运行。

便携版：

- 所有数据：`程序目录\data\`；
- 真实退出会关闭本地翻译服务并清理系统状态；
- 关闭窗口只会隐藏到托盘。

## 故障排查

- **Chrome 提示无法翻译**：打开 `chrome://settings/languages`，确认网页翻译已开启，然后完全退出 Chrome 再启动；
- **日志**：安装版在 `安装目录\data\portable.log`，便携版在 `程序目录\data\portable.log`；
- **公共网站无法访问本地服务**：程序优先使用 `198.18.0.233`；回退到 `127.0.233.233` 或 `::1` 时，Chrome 可能要求站点授权本地网络访问；
- **443 被占用**：关闭独占 443 的本地反代软件后重试；
- **需要管理员权限**：启动器会主动请求 UAC；如果被拒绝，程序不会修改 hosts 或证书。

## 卸载

安装版：在“设置 → 应用 → 已安装的应用”中卸载“Chrome 翻译修复”，或使用开始菜单中的卸载快捷方式。卸载会停止并删除 Windows 服务、清理系统改动，并删除程序文件和 `data\`。

便携版：先退出程序，等待清理完成，再删除整个文件夹即可。
